package oracle_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"coldboy/internal/database"
	"coldboy/internal/storage/oracle"
	"coldboy/internal/storage/storagetest"
	pkgoracle "coldboy/pkg/oracle"
)

// TestContract chạy trên Oracle thật khi đặt COLDBOY_TEST_ORACLE (connect string), ví dụ Oracle của
// docker-compose.dev.yml: COLDBOY_TEST_ORACLE=localhost:1522/FREEPDB1. User/mật khẩu: COLDBOY_TEST_ORACLE_USER /
// COLDBOY_TEST_ORACLE_PASSWORD (mặc định coldboy/coldboy).
func TestContract(t *testing.T) {
	connect := os.Getenv("COLDBOY_TEST_ORACLE")
	if connect == "" {
		t.Skip("set COLDBOY_TEST_ORACLE to run against a real Oracle")
	}
	cfg := pkgoracle.DefaultConfig()
	cfg.ConnectString = connect
	cfg.Username = envOr("COLDBOY_TEST_ORACLE_USER", "coldboy")
	cfg.Password = pkgoracle.Secret(envOr("COLDBOY_TEST_ORACLE_PASSWORD", "coldboy"))
	ctx := context.Background()
	db, err := pkgoracle.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() }) // đăng ký trước nên chạy sau bước dọn dữ liệu
	if _, err := (database.Migrator{DB: db, Driver: "oracle", Dir: "../../../migrations"}).Up(ctx); err != nil {
		t.Fatal(err)
	}
	// Dọn dữ liệu test (namespace test-*) để không để lại yêu cầu/webhook giả trên DB dùng chung (vd Oracle dev).
	t.Cleanup(func() { cleanup(t, db) })
	storagetest.Run(t, oracle.New(db))
}

func cleanup(t *testing.T, db *sql.DB) {
	for _, q := range []string{
		`DELETE FROM COLD_WEBHOOK_DELIVERY WHERE REQUEST_ID IN (SELECT ID FROM COLD_ARCHIVE_REQUEST WHERE NAMESPACE LIKE 'test-%')`,
		`DELETE FROM COLD_ARCHIVE_REQUEST WHERE NAMESPACE LIKE 'test-%'`,
		`DELETE FROM COLD_WEBHOOK WHERE NAMESPACE LIKE 'test-%'`,
		`DELETE FROM COLD_ARCHIVE WHERE NAMESPACE LIKE 'test-%'`,
		`DELETE FROM COLD_NAMESPACE WHERE NAMESPACE LIKE 'test-%'`,
	} {
		if _, err := db.ExecContext(context.Background(), q); err != nil {
			t.Errorf("clean up test data: %v", err)
		}
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
