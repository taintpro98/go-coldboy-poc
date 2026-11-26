// Package database cung cấp *sql.DB và storage.Store của ColdBoy cho fx theo database.driver trong cấu hình
// (Oracle hoặc SQLite), và đồng bộ các namespace trong cấu hình vào COLD_NAMESPACE lúc khởi động.
//
// Mở DB lỗi thì service không khởi động. Đóng khi tắt.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"go.uber.org/fx"

	"coldboy/configs"
	"coldboy/internal/storage"
	storageoracle "coldboy/internal/storage/oracle"
	storagesqlite "coldboy/internal/storage/sqlite"
	"coldboy/pkg/oracle"
	"coldboy/pkg/sqlite"
)

// Module cung cấp *sql.DB, storage.Store và đồng bộ namespace khi khởi động.
var Module = fx.Module("database",
	fx.Provide(New, NewStore),
	fx.Invoke(registerNamespaceSync),
)

// New mở DB theo cấu hình và gắn việc đóng vào vòng đời fx.
func New(lc fx.Lifecycle, cfg configs.Config, log *slog.Logger) (*sql.DB, error) {
	db, err := Open(context.Background(), cfg.Database, log)
	if err != nil {
		return nil, err
	}
	lc.Append(fx.StopHook(db.Close))
	return db, nil
}

// Open mở DB theo driver đã cấu hình. Dùng chung cho service và cmd/migrate.
func Open(ctx context.Context, cfg configs.Database, log *slog.Logger) (*sql.DB, error) {
	switch cfg.Driver {
	case configs.DriverOracle:
		o := cfg.OracleConfig()
		log.Info("connecting to Oracle", "oracle", o)
		return oracle.Open(ctx, o)
	case configs.DriverSQLite:
		s := cfg.SQLiteConfig()
		log.Info("opening SQLite", "sqlite", s)
		return sqlite.Open(ctx, s)
	}
	return nil, fmt.Errorf("unsupported driver: %q", cfg.Driver)
}

// NewStore tạo storage.Store theo driver.
func NewStore(db *sql.DB, cfg configs.Config) (storage.Store, error) {
	switch cfg.Database.Driver {
	case configs.DriverOracle:
		return storageoracle.New(db), nil
	case configs.DriverSQLite:
		return storagesqlite.New(db), nil
	}
	return nil, fmt.Errorf("unsupported driver: %q", cfg.Database.Driver)
}

// registerNamespaceSync ghi mô tả + hạn mức của mọi namespace trong cấu hình vào COLD_NAMESPACE khi khởi động.
// Cấu hình là nguồn chuẩn; namespace có trong DB mà bỏ khỏi cấu hình thì giữ nguyên (dữ liệu cũ còn tham chiếu).
func registerNamespaceSync(lc fx.Lifecycle, store storage.Store, cfg configs.Config, log *slog.Logger) {
	lc.Append(fx.StartHook(func(ctx context.Context) error {
		now := time.Now()
		for _, ns := range cfg.Namespaces {
			if err := store.UpsertNamespace(ctx, storage.Namespace{Name: ns.Name, Description: ns.Description,
				QueryLimitPerMonth: ns.QueryLimitPerMonth}, now); err != nil {
				return fmt.Errorf("sync namespace %s: %w", ns.Name, err)
			}
		}
		log.Info("namespaces synced", "count", len(cfg.Namespaces))
		return nil
	}))
}
