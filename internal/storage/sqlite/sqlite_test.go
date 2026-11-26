package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"

	"coldboy/internal/database"
	"coldboy/internal/storage/sqlite"
	"coldboy/internal/storage/storagetest"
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
	if _, err := (database.Migrator{DB: db, Driver: "sqlite", Dir: "../../../migrations"}).Up(ctx); err != nil {
		t.Fatal(err)
	}
	storagetest.Run(t, sqlite.New(db))
}
