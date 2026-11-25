package migrations

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coldboy/pkg/sqlite"
)

func TestSplit(t *testing.T) {
	got := Split(`-- comment; không tách
CREATE TABLE A (X VARCHAR2(10) DEFAULT 'a;b');
/* block; */ INSERT INTO "B;C" VALUES ('it''s;');
  ;
SELECT 1`)
	want := []string{
		"CREATE TABLE A (X VARCHAR2(10) DEFAULT 'a;b')",
		`INSERT INTO "B;C" VALUES ('it''s;')`,
		"SELECT 1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Split:\n got %q\nwant %q", got, want)
	}
}

func TestLoadBothDialectsHaveSameVersions(t *testing.T) {
	versions := func(d Dialect) []string {
		ms, err := Load(d)
		if err != nil {
			t.Fatal(err)
		}
		var v []string
		for _, m := range ms {
			v = append(v, m.Version)
		}
		return v
	}
	o, s := versions(Oracle), versions(SQLite)
	if len(o) == 0 || !reflect.DeepEqual(o, s) {
		t.Fatalf("oracle %v và sqlite %v phải có cùng danh sách migration", o, s)
	}
}

func TestUpSQLite(t *testing.T) {
	ctx := context.Background()
	cfg := sqlite.DefaultConfig()
	cfg.Path = filepath.Join(t.TempDir(), "coldboy.db")
	db, err := sqlite.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := Runner{DB: db, Dialect: SQLite}

	ran, err := r.Up(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) == 0 {
		t.Fatal("lần đầu phải chạy ít nhất một migration")
	}
	ran, err = r.Up(ctx)
	if err != nil || len(ran) != 0 {
		t.Fatalf("chạy lại phải không làm gì: ran=%v err=%v", ran, err)
	}
	states, err := r.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range states {
		if !s.Applied || s.AppliedAt == "" {
			t.Fatalf("migration %s chưa được ghi nhận", s.Version)
		}
	}

	// Ràng buộc của schema có hiệu lực (foreign key bật qua pkg/sqlite).
	if _, err := db.ExecContext(ctx, `INSERT INTO COLD_ARCHIVE_REQUEST (ID, NAMESPACE, RECORD_KEY, ARCHIVE_DATE)
		VALUES ('1', 'không-có', 'R1', '2025-05-01')`); err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("thiếu namespace phải lỗi foreign key, err=%v", err)
	}

	// File đã chạy bị sửa: checksum lệch phải báo lỗi.
	if _, err := db.ExecContext(ctx, `UPDATE COLD_SCHEMA_MIGRATION SET CHECKSUM = 'x'`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Up(ctx); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("checksum lệch phải lỗi, err=%v", err)
	}
}
