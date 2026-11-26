package source

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"coldboy/configs"
	"coldboy/pkg/oracle"
)

// TestStreamOracle chạy trên Oracle thật có bảng IBFT2 dev (scripts/dev/oracle-init) khi đặt
// COLDBOY_TEST_ORACLE (connect string). User/mật khẩu mặc định coldboy/coldboy.
func TestStreamOracle(t *testing.T) {
	connect := os.Getenv("COLDBOY_TEST_ORACLE")
	if connect == "" {
		t.Skip("set COLDBOY_TEST_ORACLE to run against a real Oracle")
	}
	cfg := oracle.DefaultConfig()
	cfg.ConnectString, cfg.Username, cfg.Password = connect, "coldboy", "coldboy"
	src := New(cfg, 100, slog.New(slog.DiscardHandler))
	defer src.Close()
	ns := configs.Namespace{Name: "ns", Table: "IBFT2_TRANSACTION_LOG", KeyColumn: "TRANSACTION_REFERENCE_NUMBER",
		DateColumn: "CREATED_AT", IDColumn: "ID"}
	// Ngày gần nhất có dữ liệu mẫu: hôm qua theo giờ DB (dữ liệu sinh theo TRUNC(SYSDATE) - 1..5).
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)

	var keys []string
	var first map[string]any
	st, err := src.Stream(context.Background(), ns, day, func(k, rec []byte) error {
		keys = append(keys, string(k))
		if first == nil {
			if err := json.Unmarshal(rec, &first); err != nil {
				t.Fatalf("record is not JSON: %v\n%s", err, rec)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %d rows, %d NULL keys; first record: %v", day.Format(time.DateOnly), st.Rows, st.SkippedNullKey, first)
	if st.Rows != 498 || st.SkippedNullKey != 2 {
		t.Fatalf("stats: %+v", st)
	}
	for i, k := range keys {
		if k == "" || (i > 0 && k < keys[i-1]) {
			t.Fatalf("key %d %q empty or out of order", i, k)
		}
	}
	if len(first) < 80 || first["TRANSACTION_REFERENCE_NUMBER"] != keys[0] {
		t.Fatalf("first record missing columns or key mismatch: %d columns", len(first))
	}
	if _, ok := first["SETTLEMENT_AMOUNT"].(float64); !ok {
		t.Errorf("NUMBER must be a JSON number: %T", first["SETTLEMENT_AMOUNT"])
	}
}
