package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenAppliesPragmas(t *testing.T) {
	ctx := context.Background()
	c := DefaultConfig()
	c.Path = filepath.Join(t.TempDir(), "x.db")
	db, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for pragma, want := range map[string]string{
		"journal_mode": "wal",
		"foreign_keys": "1",
		"busy_timeout": "5000",
		"synchronous":  "2", // FULL
	} {
		var got string
		if err := db.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("PRAGMA %s = %s, muốn %s", pragma, got, want)
		}
	}
}

func TestMemorySharesOneDatabase(t *testing.T) {
	ctx := context.Background()
	c := DefaultConfig()
	c.Path = Memory
	db, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE T (X INTEGER)"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM T").Scan(&n); err != nil {
		t.Fatalf("bảng phải thấy được từ lần truy vấn sau: %v", err)
	}
}

func TestValidate(t *testing.T) {
	c := Config{Path: "a?b", Synchronous: "OFF"}
	err := c.Validate()
	for _, want := range []string{"'?'", "Synchronous", "MaxOpenConns"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Validate phải báo lỗi %s, err=%v", want, err)
		}
	}
}
