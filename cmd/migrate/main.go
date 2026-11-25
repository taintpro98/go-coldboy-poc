// Command migrate chạy migration schema của ColdBoy trên Oracle hoặc SQLite.
//
//	migrate [-config configs/config.yml] [-timeout 5m] up       chạy các migration chưa chạy
//	migrate [-config configs/config.yml] [-timeout 5m] status   liệt kê trạng thái từng migration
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
	"coldboy/migrations"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("migrate thất bại", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	path := fs.String("config", configs.Path(), "file cấu hình YAML")
	timeout := fs.Duration("timeout", 5*time.Minute, "thời gian tối đa cho cả lần chạy")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: migrate [-config configs/config.yml] [-timeout 5m] up|status")
		fs.PrintDefaults()
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 1 || (fs.Arg(0) != "up" && fs.Arg(0) != "status") {
		fs.Usage()
		return fmt.Errorf("cần đúng một lệnh: up hoặc status")
	}

	cfg, err := configs.Load(*path)
	if err != nil {
		return err
	}
	dialect, err := migrations.ParseDialect(cfg.Database.Driver)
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

	runner := migrations.Runner{DB: db, Dialect: dialect, Log: log}
	if fs.Arg(0) == "status" {
		states, err := runner.Status(ctx)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "VERSION\tSTATE\tAPPLIED_AT")
		for _, s := range states {
			state := "pending"
			if s.Applied {
				state = "applied"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", s.Version, state, s.AppliedAt)
		}
		w.Flush()
		return err
	}
	ran, err := runner.Up(ctx)
	if err != nil {
		return err
	}
	log.Info("migrate xong", "dialect", dialect, "applied", len(ran), "versions", ran)
	return nil
}
