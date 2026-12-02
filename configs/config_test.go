package configs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// archiveYAML là phần archive + nguồn + namespace tối thiểu cho các đoạn cấu hình trong test.
const archiveYAML = `archive: {root: /nas, work_dir: /work}
source: {oracle: {username: r, password: p, connect_string: "db:1521/src"}}
namespaces:
  - {name: ns1, prefix: p1, table: T, key_column: K, date_column: D, start_date: "2025-01-01"}
`

// File mẫu trong repo phải đọc được và khớp mặc định ở những chỗ quan trọng.
func TestLoadSampleFile(t *testing.T) {
	t.Setenv("COLDBOY_SOURCE_PASSWORD", "x")
	c, err := Load("config.yml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Database.Driver != DriverSQLite || c.Database.SQLite.Path == "" {
		t.Errorf("database: %+v", c.Database)
	}
	if c.Dump.Spec != "0 1 * * *" || c.Dump.Timeout != 6*time.Hour || c.Lookup.Timeout != 5*time.Minute ||
		c.Dump.ProgressInterval != 30*time.Second {
		t.Errorf("schedules: dump %+v lookup %+v", c.Dump, c.Lookup)
	}
	if c.Dump.Location == nil || c.Dump.Location.String() != "Asia/Ho_Chi_Minh" || c.Lookup.Location != c.Dump.Location {
		t.Errorf("timezone not applied to schedules")
	}
	if c.Archive.Root == "" || c.Archive.RocksDB.ZstdDictBytes != 64<<10 || c.Archive.RocksDB.BlockSize != 64<<10 {
		t.Errorf("archive: %+v", c.Archive)
	}
	n, ok := c.Namespace("ms-pp-ibft2")
	if !ok || n.KeyColumn != "TRANSACTION_REFERENCE_NUMBER" || n.MinAgeDays != 1 || n.QueryLimitPerMonth != 2000 ||
		!n.Start.Equal(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)) || n.IDColumn != "ID" {
		t.Errorf("namespace: %+v", n)
	}
	if c.Lookup.MaxRetries != 5 || c.Webhook.MaxAttempts != 10 || c.Source.FetchSize != 1000 {
		t.Errorf("lookup/webhook/source: %+v %+v %+v", c.Lookup, c.Webhook, c.Source)
	}
	if c.Database.Oracle.Pool.MaxOpenConns != 10 || c.Database.Oracle.Pool.MaxIdleTime != 5*time.Minute {
		t.Errorf("oracle pool: %+v", c.Database.Oracle.Pool)
	}
}

func TestEmptyFileUsesDefaults(t *testing.T) {
	_, err := Parse(nil)
	// Mặc định không có driver: lỗi phải nói đúng chỗ thiếu, không phải lỗi YAML.
	if err == nil || !strings.Contains(err.Error(), "database.driver") {
		t.Fatalf("err=%v", err)
	}
	c, err := Parse([]byte("database: {driver: sqlite, sqlite: {path: x.db}}\n" + archiveYAML))
	if err != nil {
		t.Fatal(err)
	}
	if !c.API.Enabled || c.API.Addr != ":8080" || c.Lookup.Spec != "@every 10s" || c.Database.SQLite.Synchronous != "FULL" {
		t.Errorf("defaults not applied: %+v", c)
	}
}

func TestUnknownKeyIsError(t *testing.T) {
	_, err := Parse([]byte("database: {driver: sqlite, sqlite: {path: x.db}}\napi: {adr: ':1'}"))
	if err == nil || !strings.Contains(err.Error(), "adr") {
		t.Fatalf("misspelled key must fail, err=%v", err)
	}
}

func TestEnvAndPasswordFile(t *testing.T) {
	t.Setenv("TEST_ORACLE_PW", "tu-env")
	c, err := Parse([]byte(archiveYAML + `
database:
  driver: oracle
  oracle: {username: u, password: "${TEST_ORACLE_PW}", connect_string: "db:1521/svc"}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Database.Oracle.Password != "tu-env" || string(c.Database.OracleConfig().Password) != "tu-env" {
		t.Errorf("password from env: %q", c.Database.Oracle.Password)
	}

	file := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(file, []byte("tu-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = Parse([]byte(archiveYAML + `
database:
  driver: oracle
  oracle: {username: u, password_file: "` + file + `", connect_string: "db:1521/svc"}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Database.Oracle.Password != "tu-file" {
		t.Errorf("password from file: %q", c.Database.Oracle.Password)
	}

	_, err = Parse([]byte(`
database:
  driver: oracle
  oracle: {username: u, password: p, password_file: "` + file + `", connect_string: "db:1521/svc"}`))
	if err == nil || !strings.Contains(err.Error(), "password_file") {
		t.Fatalf("setting both must fail, err=%v", err)
	}
}

func TestValidateCollectsErrors(t *testing.T) {
	_, err := Parse([]byte(`
api: {enabled: false}
dump: {schedule: "sai", timeout: 0s}
lookup: {enabled: false}
database: {driver: mysql}`))
	for _, want := range []string{"dump.schedule", "dump.timeout", "database.driver", "archive.root"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing error %s: %v", want, err)
		}
	}
}

func TestLocalFileLoads(t *testing.T) {
	t.Setenv("COLDBOY_ORACLE_PASSWORD", "x")
	if _, err := Load("config.local.yml"); err != nil {
		t.Fatal(err)
	}
}

func TestNamespaceValidation(t *testing.T) {
	_, err := Parse([]byte(`archive: {root: /nas, work_dir: /work}
source: {oracle: {username: r, password: p, connect_string: "db:1521/src"}}
database: {driver: sqlite, sqlite: {path: x.db}}
namespaces:
  - {name: "../x", prefix: "a/b", table: "T; DROP", key_column: "K", date_column: "D", start_date: "2025-13-01", min_age_days: 0}
  - {name: ns, prefix: p, table: S.T, key_column: K, date_column: D, start_date: "2025-01-01"}
  - {name: ns, prefix: p, table: S.T, key_column: K, date_column: D, start_date: "2025-01-01"}
`))
	for _, want := range []string{"invalid name", "invalid prefix", "table", "start_date", "min_age_days", "duplicate name"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing error %q: %v", want, err)
		}
	}
}
