package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"

	"coldboy/internal/storage/sqlite"
	"coldboy/internal/storage/storagetest"
	"coldboy/migrations"
	pkgsqlite "coldboy/pkg/sqlite"
)

func TestContract(t *testing.T) {
	ctx := context.Background()
	cfg := pkgsqlite.DefaultConfig()
	cfg.Path = filepath.Join(t.TempDir(), "coldboy.db")
	db, err := pkgsqlite.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := (migrations.Runner{DB: db, Dialect: migrations.SQLite}).Up(ctx); err != nil {
		t.Fatal(err)
	}
	storagetest.Run(t, sqlite.New(db))
}
