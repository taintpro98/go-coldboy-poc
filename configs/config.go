// Package configs đọc cấu hình ColdBoy từ file YAML (mẫu: configs/config.yml) vào một struct Config duy nhất.
//
// Thứ tự: giá trị mặc định (Default) → đè bằng file YAML → kiểm tra (Validate). Key lạ trong file là lỗi, để
// gõ sai tên không bị bỏ qua âm thầm. Trong file được dùng ${TEN_BIEN} để lấy biến môi trường (ví dụ mật
// khẩu), hoặc trỏ password_file tới file secret; không ghi mật khẩu thẳng vào file.
//
// Đường dẫn file: biến môi trường COLDBOY_CONFIG, mặc định configs/config.yml (chạy từ thư mục gốc repo).
package configs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // nhúng dữ liệu múi giờ: mọi binary đọc cấu hình chạy được trên image không có tzdata

	"github.com/robfig/cron/v3"
	"go.yaml.in/yaml/v3"

	"coldboy/pkg/oracle"
	"coldboy/pkg/sqlite"
)

// EnvPath là biến môi trường chứa đường dẫn file cấu hình; DefaultPath dùng khi biến trống.
const (
	EnvPath     = "COLDBOY_CONFIG"
	DefaultPath = "configs/config.yml"
)

// Config là toàn bộ cấu hình ColdBoy.
type Config struct {
	// Timezone là múi giờ của mọi lịch (tên IANA).
	Timezone   string      `yaml:"timezone"`
	API        API         `yaml:"api"`
	Dump       Dump        `yaml:"dump"`
	Lookup     Lookup      `yaml:"lookup"`
	Webhook    Webhook     `yaml:"webhook"`
	Database   Database    `yaml:"database"`
	Source     Source      `yaml:"source"`
	Archive    Archive     `yaml:"archive"`
	Namespaces []Namespace `yaml:"namespaces"`
}

// API là cấu hình luồng HTTP.
type API struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
	Swagger bool   `yaml:"swagger"`
	// AdminAPIKey: API key của route /v1/admin (HTTP Basic: username "admin", password là key này).
	// Trống = API admin bị khoá (403). Đặt qua biến môi trường: admin_api_key: ${COLDBOY_ADMIN_API_KEY}.
	AdminAPIKey string `yaml:"admin_api_key"`
}

// Schedule là cấu hình một luồng chạy theo lịch.
type Schedule struct {
	Enabled bool `yaml:"enabled"`
	// Spec: cron 5 trường (phút giờ ngày tháng thứ), hoặc @every 10s, @hourly, @daily.
	Spec    string        `yaml:"schedule"`
	Timeout time.Duration `yaml:"timeout"`
	// Location lấy từ Config.Timezone khi Load, không đọc từ file.
	Location *time.Location `yaml:"-"`
}

// Dump là cấu hình luồng dump.
type Dump struct {
	Schedule `yaml:",inline"`
	// MaxDaysPerRun: số ngày tối đa dump trong một lượt (0 = mọi ngày còn thiếu), để lượt đầu khi có nhiều
	// ngày tồn đọng không chạy quá timeout.
	MaxDaysPerRun int `yaml:"max_days_per_run"`
	// Grace: thời gian tối đa để chạy nốt ngày đang dump sau khi hết timeout của lượt (graceful stop: hết giờ
	// thì không bắt đầu ngày mới, ngày đang dump được chạy nốt). 0 = không giới hạn.
	Grace time.Duration `yaml:"grace"`
	// ProgressInterval: khoảng thời gian giữa hai dòng log tiến trình khi đang stream một ngày (số dòng, số
	// key, tốc độ). 0 = tắt.
	ProgressInterval time.Duration `yaml:"progress_interval"`
}

// Lookup là cấu hình luồng worker tra cứu.
type Lookup struct {
	Schedule `yaml:",inline"`
	// BatchSize: số yêu cầu PENDING tối đa xử lý một lượt.
	BatchSize int `yaml:"batch_size"`
	// MaxRetries: số lần đọc archive lỗi tối đa trước khi chốt FAILED; RetryBackoff: chờ trước lần thử lại
	// (nhân đôi mỗi lần, tối đa 1 giờ).
	MaxRetries   int           `yaml:"max_retries"`
	RetryBackoff time.Duration `yaml:"retry_backoff"`
	// WaitBackoff: ngày chưa được dump thì yêu cầu chờ, kiểm lại sau khoảng này (không tính là lỗi).
	WaitBackoff time.Duration `yaml:"wait_backoff"`
}

// Webhook là cấu hình gửi kết quả về client.
type Webhook struct {
	Timeout     time.Duration `yaml:"timeout"`      // thời gian chờ một lần POST
	MaxAttempts int           `yaml:"max_attempts"` // quá số lần này thì lượt gửi FAILED
	Backoff     time.Duration `yaml:"backoff"`      // chờ trước lần gửi lại (nhân đôi mỗi lần, tối đa 1 giờ)
	BatchSize   int           `yaml:"batch_size"`   // số lượt gửi tối đa một lượt worker
}

// Source là Oracle chứa các bảng nguồn để dump (có thể cùng hoặc khác DB của ColdBoy).
type Source struct {
	Oracle Oracle `yaml:"oracle"`
	// FetchSize: số dòng mỗi lô đọc từ Oracle (POC: 1000 cân bằng RAM và tốc độ).
	FetchSize int `yaml:"fetch_size"`
}

// Namespace là một phạm vi dữ liệu: bảng nguồn, cột key/ngày, tên archive, hạn mức tra cứu.
type Namespace struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	// Prefix: tên archive <prefix>-YYYYMMDD.
	Prefix string `yaml:"prefix"`
	// Table: bảng nguồn (có thể kèm schema: SCHEMA.TABLE).
	Table string `yaml:"table"`
	// KeyColumn: cột client tra (REFERENCE). DateColumn: cột chia ngày (CREATED_AT). IDColumn: cột phụ để sắp
	// thứ tự các dòng trùng key.
	KeyColumn  string `yaml:"key_column"`
	DateColumn string `yaml:"date_column"`
	IDColumn   string `yaml:"id_column"`
	// StartDate: ngày đầu tiên cần archive (YYYY-MM-DD).
	StartDate string `yaml:"start_date"`
	// MinAgeDays: chỉ archive ngày cũ hơn hôm nay ít nhất từng này ngày (mặc định 1 = từ hôm qua trở về).
	MinAgeDaysRaw *int `yaml:"min_age_days"`
	// QueryLimitPerMonth: hạn mức số key tra trong một tháng (mặc định 2000).
	QueryLimitRaw *int `yaml:"query_limit_per_month"`

	// Giá trị đã chuẩn hoá khi Load.
	Start              time.Time `yaml:"-"` // StartDate, 00:00 UTC
	MinAgeDays         int       `yaml:"-"`
	QueryLimitPerMonth int       `yaml:"-"`
}

// Namespace trả cấu hình namespace theo tên.
func (c Config) Namespace(name string) (Namespace, bool) {
	for _, n := range c.Namespaces {
		if n.Name == name {
			return n, true
		}
	}
	return Namespace{}, false
}

// Database là cấu hình DB của ColdBoy: driver chọn phần nào được dùng.
type Database struct {
	Driver string `yaml:"driver"` // oracle | sqlite
	Oracle Oracle `yaml:"oracle"`
	SQLite SQLite `yaml:"sqlite"`
}

const (
	DriverOracle = "oracle"
	DriverSQLite = "sqlite"
)

// Oracle là phần cấu hình Oracle trong file; đổi sang pkg/oracle.Config bằng OracleConfig.
type Oracle struct {
	Username string `yaml:"username"`
	// Password: thường là "${COLDBOY_ORACLE_PASSWORD}". Chỉ đặt một trong Password và PasswordFile.
	Password     string `yaml:"password"`
	PasswordFile string `yaml:"password_file"`
	// ConnectString: "host:port/service" hoặc (DESCRIPTION=...).
	ConnectString string `yaml:"connect_string"`
	// Options: tham số kết nối go-ora, ví dụ SSL: "true", WALLET: /path (TLS), TIMEOUT: "30".
	Options map[string]string `yaml:"options"`
	Pool    OraclePool        `yaml:"pool"`
}

// OraclePool là tham số pool kết nối (pool của database/sql).
type OraclePool struct {
	MaxOpenConns int           `yaml:"max_open_conns"`
	MaxIdleConns int           `yaml:"max_idle_conns"`
	MaxLifetime  time.Duration `yaml:"max_lifetime"`
	MaxIdleTime  time.Duration `yaml:"max_idle_time"`
}

// SQLite là phần cấu hình SQLite trong file; đổi sang pkg/sqlite.Config bằng SQLiteConfig.
type SQLite struct {
	Path         string        `yaml:"path"`
	BusyTimeout  time.Duration `yaml:"busy_timeout"`
	Synchronous  string        `yaml:"synchronous"`
	MaxOpenConns int           `yaml:"max_open_conns"`
}

// Archive là cấu hình lưu archive RocksDB.
type Archive struct {
	// Root: thư mục gốc archive trên NAS; archive một ngày ở <root>/<namespace>/YYYY/MM/<prefix>-YYYYMMDD.
	Root string `yaml:"root"`
	// WorkDir: thư mục cục bộ (không phải NAS) cho archive đang ghi và file LOG của RocksDB.
	WorkDir string  `yaml:"work_dir"`
	RocksDB RocksDB `yaml:"rocksdb"`
}

// RocksDB là tham số RocksDB của archive (ý nghĩa: internal/archive.Options). Đổi tham số nén chỉ ảnh hưởng
// archive ghi sau; archive cũ vẫn đọc được.
type RocksDB struct {
	BlockSize           int  `yaml:"block_size"`
	BloomBitsPerKey     int  `yaml:"bloom_bits_per_key"`
	BlockCacheBytes     int  `yaml:"block_cache_bytes"`
	PartitionedIndex    bool `yaml:"partitioned_index"`
	MetadataBlockSize   int  `yaml:"metadata_block_size"`
	ZstdLevel           int  `yaml:"zstd_level"`
	ZstdDictBytes       int  `yaml:"zstd_dict_bytes"`
	ZstdTrainBytes      int  `yaml:"zstd_train_bytes"`
	ZstdDictBufferBytes int  `yaml:"zstd_dict_buffer_bytes"`
}

// Default trả cấu hình mặc định; file YAML chỉ cần ghi phần khác mặc định.
func Default() Config {
	o := oracle.DefaultConfig()
	s := sqlite.DefaultConfig()
	c := Config{
		Timezone: "Asia/Ho_Chi_Minh",
		API:      API{Enabled: true, Addr: ":8080", Swagger: true},
		Dump: Dump{Schedule: Schedule{Enabled: true, Spec: "0 1 * * *", Timeout: 6 * time.Hour}, Grace: 2 * time.Hour,
			ProgressInterval: 30 * time.Second},
		Lookup: Lookup{
			Schedule:  Schedule{Enabled: true, Spec: "@every 10s", Timeout: 5 * time.Minute},
			BatchSize: 1000, MaxRetries: 5, RetryBackoff: time.Minute, WaitBackoff: 10 * time.Minute,
		},
		Webhook: Webhook{Timeout: 10 * time.Second, MaxAttempts: 10, Backoff: 30 * time.Second, BatchSize: 500},
		Source:  Source{FetchSize: 1000},
		Archive: Archive{
			// Như internal/archive.DefaultOptions (cấu hình đã đo ở POC). Lặp lại ở đây để configs không phụ
			// thuộc cgo; test của internal/archive kiểm hai bên khớp nhau.
			RocksDB: RocksDB{
				BlockSize: 64 << 10, BloomBitsPerKey: 10, BlockCacheBytes: 64 << 20,
				PartitionedIndex: true, MetadataBlockSize: 4 << 10,
				ZstdLevel: 3, ZstdDictBytes: 64 << 10, ZstdTrainBytes: 6400 << 10, ZstdDictBufferBytes: 64 << 20,
			},
		},
		Database: Database{
			SQLite: SQLite{BusyTimeout: s.BusyTimeout, Synchronous: s.Synchronous, MaxOpenConns: s.MaxOpenConns},
		},
	}
	for _, p := range []*OraclePool{&c.Database.Oracle.Pool, &c.Source.Oracle.Pool} {
		p.MaxOpenConns, p.MaxIdleConns = o.MaxOpenConns, o.MaxIdleConns
		p.MaxLifetime, p.MaxIdleTime = o.ConnMaxLifetime, o.ConnMaxIdleTime
	}
	return c
}

// Path trả đường dẫn file cấu hình theo COLDBOY_CONFIG, mặc định DefaultPath.
func Path() string {
	if p := os.Getenv(EnvPath); p != "" {
		return p
	}
	return DefaultPath
}

// LoadDefault đọc file tại Path().
func LoadDefault() (Config, error) { return Load(Path()) }

// Load đọc file YAML tại path, đè lên Default, rồi kiểm tra.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	c, err := Parse(data)
	if err != nil {
		return c, fmt.Errorf("config %s: %w", path, err)
	}
	return c, nil
}

// Parse đọc nội dung YAML (đã thay ${BIEN} bằng biến môi trường), đè lên Default, rồi kiểm tra.
func Parse(data []byte) (Config, error) {
	c := Default()
	dec := yaml.NewDecoder(bytes.NewReader([]byte(os.ExpandEnv(string(data)))))
	dec.KnownFields(true)
	// File rỗng (io.EOF) là hợp lệ: dùng toàn bộ mặc định.
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return c, err
	}
	if err := c.Database.Oracle.resolvePassword("database.oracle"); err != nil {
		return c, err
	}
	if err := c.Source.Oracle.resolvePassword("source.oracle"); err != nil {
		return c, err
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return c, fmt.Errorf("timezone: %w", err)
	}
	c.Dump.Location, c.Lookup.Location = loc, loc
	if err := c.normalizeNamespaces(); err != nil {
		return c, err
	}
	return c, c.Validate()
}

// Validate kiểm toàn bộ cấu hình, trả mọi lỗi cùng lúc.
func (c Config) Validate() error {
	var errs []error
	if !c.API.Enabled && !c.Dump.Enabled && !c.Lookup.Enabled {
		errs = append(errs, errors.New("at least one flow must be enabled: api, dump or lookup"))
	}
	if c.API.Enabled && c.API.Addr == "" {
		errs = append(errs, errors.New("api.addr is empty"))
	}
	errs = append(errs, c.Dump.validate("dump"), c.Lookup.validate("lookup"), c.Database.Validate(), c.Archive.validate())
	if c.Lookup.Enabled && (c.Lookup.BatchSize < 1 || c.Lookup.MaxRetries < 1 || c.Lookup.RetryBackoff <= 0 || c.Lookup.WaitBackoff <= 0) {
		errs = append(errs, errors.New("lookup: batch_size, max_retries must be >= 1; retry_backoff, wait_backoff must be > 0"))
	}
	if c.Webhook.Timeout <= 0 || c.Webhook.MaxAttempts < 1 || c.Webhook.Backoff <= 0 || c.Webhook.BatchSize < 1 {
		errs = append(errs, errors.New("webhook: timeout, backoff must be > 0; max_attempts, batch_size must be >= 1"))
	}
	if c.Dump.Grace < 0 {
		errs = append(errs, errors.New("dump.grace must not be negative"))
	}
	if c.Dump.ProgressInterval < 0 {
		errs = append(errs, errors.New("dump.progress_interval must not be negative"))
	}
	if c.Dump.MaxDaysPerRun < 0 {
		errs = append(errs, errors.New("dump.max_days_per_run must not be negative"))
	}
	if c.Dump.Enabled {
		if err := c.SourceOracleConfig().Validate(); err != nil {
			errs = append(errs, fmt.Errorf("source: %w", err))
		}
		if c.Source.FetchSize < 1 {
			errs = append(errs, errors.New("source.fetch_size must be >= 1"))
		}
	}
	if (c.Dump.Enabled || c.Lookup.Enabled) && len(c.Namespaces) == 0 {
		errs = append(errs, errors.New("namespaces is empty: at least one namespace is required"))
	}
	return errors.Join(errs...)
}

var (
	// safeName: tên namespace/prefix nằm trong đường dẫn archive.
	safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// oracleIdent: tên bảng/cột Oracle không ngoặc kép (ghép thẳng vào SQL nên phải chặn ký tự lạ).
	oracleIdent = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_$#]{0,127}$`)
)

// normalizeNamespaces điền mặc định, đọc start_date và kiểm từng namespace.
func (c *Config) normalizeNamespaces() error {
	var errs []error
	seen := map[string]bool{}
	for i := range c.Namespaces {
		n := &c.Namespaces[i]
		at := fmt.Sprintf("namespaces[%d] (%s)", i, n.Name)
		if !safeName.MatchString(n.Name) || len(n.Name) > 64 {
			errs = append(errs, fmt.Errorf("%s: invalid name", at))
		}
		if seen[n.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate name", at))
		}
		seen[n.Name] = true
		if !safeName.MatchString(n.Prefix) {
			errs = append(errs, fmt.Errorf("%s: invalid prefix", at))
		}
		if n.IDColumn == "" {
			n.IDColumn = "ID"
		}
		table := strings.Split(n.Table, ".")
		if len(table) > 2 {
			errs = append(errs, fmt.Errorf("%s: invalid table %q", at, n.Table))
		}
		for _, part := range table {
			if !oracleIdent.MatchString(part) {
				errs = append(errs, fmt.Errorf("%s: invalid table %q", at, n.Table))
				break
			}
		}
		for name, col := range map[string]string{"key_column": n.KeyColumn, "date_column": n.DateColumn, "id_column": n.IDColumn} {
			if !oracleIdent.MatchString(col) {
				errs = append(errs, fmt.Errorf("%s: invalid %s %q", at, name, col))
			}
		}
		start, err := time.Parse("2006-01-02", n.StartDate)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: start_date %q must be YYYY-MM-DD", at, n.StartDate))
		}
		n.Start = start
		n.MinAgeDays, n.QueryLimitPerMonth = 1, 2000
		if n.MinAgeDaysRaw != nil {
			n.MinAgeDays = *n.MinAgeDaysRaw
		}
		if n.QueryLimitRaw != nil {
			n.QueryLimitPerMonth = *n.QueryLimitRaw
		}
		if n.MinAgeDays < 1 {
			errs = append(errs, fmt.Errorf("%s: min_age_days must be >= 1 (today is not complete yet)", at))
		}
		if n.QueryLimitPerMonth < 0 {
			errs = append(errs, fmt.Errorf("%s: query_limit_per_month must not be negative", at))
		}
	}
	return errors.Join(errs...)
}

// resolvePassword đọc password_file (nếu có) vào Password.
func (o *Oracle) resolvePassword(at string) error {
	if o.PasswordFile == "" {
		return nil
	}
	if o.Password != "" {
		return fmt.Errorf("%s: set only one of password and password_file", at)
	}
	b, err := os.ReadFile(o.PasswordFile)
	if err != nil {
		return fmt.Errorf("%s.password_file: %w", at, err)
	}
	o.Password = strings.TrimRight(string(b), "\r\n")
	return nil
}

func (s Schedule) validate(name string) error {
	if !s.Enabled {
		return nil
	}
	var errs []error
	if _, err := cron.ParseStandard(s.Spec); err != nil {
		errs = append(errs, fmt.Errorf("%s.schedule %q: %w", name, s.Spec, err))
	}
	if s.Timeout <= 0 {
		errs = append(errs, fmt.Errorf("%s.timeout must be > 0", name))
	}
	if s.Location == nil {
		errs = append(errs, fmt.Errorf("%s: timezone is not set", name))
	}
	return errors.Join(errs...)
}

func (a Archive) validate() error {
	var errs []error
	if a.Root == "" {
		errs = append(errs, errors.New("archive.root is empty"))
	}
	if a.WorkDir == "" {
		errs = append(errs, errors.New("archive.work_dir is empty"))
	}
	if a.Root != "" && a.WorkDir != "" && filepath.Clean(a.Root) == filepath.Clean(a.WorkDir) {
		errs = append(errs, errors.New("archive.work_dir must differ from archive.root (work_dir is local disk)"))
	}
	return errors.Join(errs...)
}

// Validate kiểm phần của driver được chọn.
func (d Database) Validate() error {
	switch d.Driver {
	case DriverOracle:
		return d.OracleConfig().Validate()
	case DriverSQLite:
		return d.SQLiteConfig().Validate()
	}
	return fmt.Errorf("database.driver must be oracle or sqlite, got %q", d.Driver)
}

// OracleConfig đổi sang cấu hình của pkg/oracle.
func (d Database) OracleConfig() oracle.Config { return d.Oracle.config() }

// SourceOracleConfig trả cấu hình pkg/oracle của Oracle nguồn.
func (c Config) SourceOracleConfig() oracle.Config { return c.Source.Oracle.config() }

func (o Oracle) config() oracle.Config {
	p := o.Pool
	return oracle.Config{
		Username:        o.Username,
		Password:        oracle.Secret(o.Password),
		ConnectString:   o.ConnectString,
		Options:         o.Options,
		MaxOpenConns:    p.MaxOpenConns,
		MaxIdleConns:    p.MaxIdleConns,
		ConnMaxLifetime: p.MaxLifetime,
		ConnMaxIdleTime: p.MaxIdleTime,
	}
}

// SQLiteConfig đổi sang cấu hình của pkg/sqlite.
func (d Database) SQLiteConfig() sqlite.Config {
	s := d.SQLite
	return sqlite.Config{Path: s.Path, BusyTimeout: s.BusyTimeout, Synchronous: s.Synchronous, MaxOpenConns: s.MaxOpenConns}
}
