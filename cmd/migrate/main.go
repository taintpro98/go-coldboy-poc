// Command migrate chạy migration schema của ColdBoy (sql-migrate) trên Oracle hoặc SQLite. File SQL đọc từ
// <-dir>/<oracle|sqlite>/ lúc chạy (mặc định COLDBOY_MIGRATIONS_DIR hoặc "migrations").
//
//	migrate [-config configs/config.yml] [-timeout 5m] up              chạy các migration chưa chạy
//	migrate [-config configs/config.yml] [-timeout 5m] down [-steps 1] hoàn tác migration gần nhất
//	migrate [-config configs/config.yml] [-timeout 5m] status          liệt kê trạng thái từng migration
//
// Cấu hình DB lấy từ phần database của file cấu hình (mặc định theo COLDBOY_CONFIG). Thoát mã 1 khi lỗi.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"
	"time"

	"coldboy/configs"
	"coldboy/internal/database"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log, os.Args[1:]); err != nil {
		log.Error("migrate failed", "err", err)
		os.Exit(1)
	}
}

const usage = "usage: migrate [-config configs/config.yml] [-dir migrations] [-timeout 5m] up | down [-steps 1] | status"

func run(log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	path := fs.String("config", configs.Path(), "YAML config file")
	timeout := fs.Duration("timeout", 5*time.Minute, "maximum duration of the whole run")
	dir := fs.String("dir", database.MigrationsDir(), "migrations root directory (contains oracle/ and sqlite/)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		fs.Usage()
		return fmt.Errorf("a command is required: up, down or status")
	}
	cmd, rest := fs.Arg(0), fs.Args()[1:]
	steps := 1
	switch cmd {
	case "up", "status":
		if len(rest) > 0 {
			return fmt.Errorf("%s takes no arguments", cmd)
		}
	case "down":
		down := flag.NewFlagSet("down", flag.ContinueOnError)
		down.IntVar(&steps, "steps", 1, "number of migrations to roll back")
		if err := down.Parse(rest); err != nil {
			return err
		}
	default:
		fs.Usage()
		return fmt.Errorf("unknown command %q", cmd)
	}

	cfg, err := configs.Load(*path)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	db, err := database.Open(ctx, cfg.Database, log)
	if err != nil {
		return err
	}
	defer db.Close()
	runner := database.Migrator{DB: db, Driver: cfg.Database.Driver, Dir: *dir}

	switch cmd {
	case "up":
		n, err := runner.Up(ctx)
		if err != nil {
			return err
		}
		log.Info("migrate up done", "driver", cfg.Database.Driver, "applied", n)
	case "down":
		n, err := runner.Down(ctx, steps)
		if err != nil {
			return err
		}
		log.Info("migrate down done", "driver", cfg.Database.Driver, "rolled_back", n)
	case "status":
		states, err := runner.Status(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "VERSION\tSTATE\tAPPLIED_AT")
		for _, s := range states {
			state, at := "pending", ""
			if s.Applied {
				state, at = "applied", s.AppliedAt.UTC().Format(time.RFC3339)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", s.Version, state, at)
		}
		w.Flush()
	}
	return nil
}
