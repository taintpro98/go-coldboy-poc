package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	migrate "github.com/rubenv/sql-migrate"

	"coldboy/configs"
)

// MigrationsTable là bảng lịch sử migration (sql-migrate tự tạo).
const MigrationsTable = "COLD_SCHEMA_MIGRATIONS"

// EnvMigrationsDir là biến môi trường chứa thư mục migrations (thay cho cờ -dir của lệnh migrate).
const EnvMigrationsDir = "COLDBOY_MIGRATIONS_DIR"

// MigrationsDir trả thư mục gốc chứa migrations/<oracle|sqlite>/*.sql: COLDBOY_MIGRATIONS_DIR, mặc định "migrations".
func MigrationsDir() string {
	if d := os.Getenv(EnvMigrationsDir); d != "" {
		return d
	}
	return "migrations"
}

// Migrator chạy migration bằng sql-migrate, đọc file SQL từ <Dir>/<driver>/ lúc chạy (không nhúng vào binary).
type Migrator struct {
	DB     *sql.DB
	Driver string // configs.DriverOracle | configs.DriverSQLite
	Dir    string // thư mục gốc, ví dụ "migrations"
}

var migrationSet = migrate.MigrationSet{TableName: MigrationsTable}

func (m Migrator) dialect() (string, error) {
	switch m.Driver {
	case configs.DriverOracle:
		// "godror" chỉ là tên dialect Oracle của sql-migrate (không liên quan driver); chạy được với go-ora.
		return "godror", nil
	case configs.DriverSQLite:
		return "sqlite3", nil
	}
	return "", fmt.Errorf("unsupported driver: %q", m.Driver)
}

func (m Migrator) source() (migrate.MigrationSource, error) {
	dir := filepath.Join(m.Dir, m.Driver)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("migrations directory %s not found", dir)
	}
	return &migrate.FileMigrationSource{Dir: dir}, nil
}

// Up chạy mọi migration chưa chạy, theo thứ tự; trả số migration vừa chạy.
func (m Migrator) Up(ctx context.Context) (int, error) {
	d, err := m.dialect()
	if err != nil {
		return 0, err
	}
	src, err := m.source()
	if err != nil {
		return 0, err
	}
	return migrationSet.ExecContext(ctx, m.DB, d, src, migrate.Up)
}

// Down hoàn tác steps migration gần nhất; trả số migration đã hoàn tác.
func (m Migrator) Down(ctx context.Context, steps int) (int, error) {
	if steps < 1 {
		return 0, fmt.Errorf("steps must be >= 1, got %d", steps)
	}
	d, err := m.dialect()
	if err != nil {
		return 0, err
	}
	src, err := m.source()
	if err != nil {
		return 0, err
	}
	return migrationSet.ExecMaxContext(ctx, m.DB, d, src, migrate.Down, steps)
}

// MigrationState là trạng thái một migration.
type MigrationState struct {
	Version   string
	Applied   bool
	AppliedAt time.Time // zero nếu chưa chạy
}

// Status trả trạng thái từng migration, theo thứ tự chạy.
func (m Migrator) Status(ctx context.Context) ([]MigrationState, error) {
	d, err := m.dialect()
	if err != nil {
		return nil, err
	}
	src, err := m.source()
	if err != nil {
		return nil, err
	}
	all, err := src.FindMigrations()
	if err != nil {
		return nil, err
	}
	records, err := migrationSet.GetMigrationRecords(m.DB, d)
	if err != nil {
		return nil, err
	}
	applied := make(map[string]time.Time, len(records))
	for _, r := range records {
		applied[r.Id] = r.AppliedAt
	}
	out := make([]MigrationState, len(all))
	for i, mg := range all {
		at, ok := applied[mg.Id]
		out[i] = MigrationState{Version: mg.Id, Applied: ok, AppliedAt: at}
	}
	return out, nil
}
