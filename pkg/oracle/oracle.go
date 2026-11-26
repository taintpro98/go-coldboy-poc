// Package oracle cấu hình và mở kết nối Oracle qua go-ora (github.com/sijms/go-ora): driver Go thuần, không cần
// Oracle Instant Client hay cgo. Pool kết nối là pool của database/sql.
package oracle

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	goora "github.com/sijms/go-ora/v2"
)

// Secret giữ mật khẩu; in ra hay ghi log đều thành "***".
type Secret string

func (Secret) String() string                 { return "***" }
func (Secret) GoString() string               { return `"***"` }
func (Secret) LogValue() slog.Value           { return slog.StringValue("***") }
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Config là cấu hình một pool kết nối Oracle.
type Config struct {
	Username string
	Password Secret
	// ConnectString: EZConnect "host:port/service" hoặc chuỗi (DESCRIPTION=...) đầy đủ.
	ConnectString string
	// Options: tham số kết nối của go-ora, ví dụ SSL=true, "SSL VERIFY"=true, WALLET=/path (TLS, mã hoá đường
	// truyền), TIMEOUT, PREFETCH_ROWS (số dòng mỗi lô fetch).
	Options map[string]string

	MaxOpenConns    int           // số kết nối mở tối đa
	MaxIdleConns    int           // số kết nối rảnh giữ lại
	ConnMaxLifetime time.Duration // kết nối sống quá lâu thì đóng và mở lại
	ConnMaxIdleTime time.Duration // kết nối rảnh quá lâu thì đóng

	// SessionInit chạy trên mỗi kết nối mới, ví dụ "ALTER SESSION SET NLS_SORT = BINARY".
	SessionInit []string
}

// DefaultConfig trả cấu hình pool mặc định; Username, Password, ConnectString phải tự điền.
func DefaultConfig() Config {
	return Config{
		MaxOpenConns:    10,
		MaxIdleConns:    2,
		ConnMaxLifetime: time.Hour,
		ConnMaxIdleTime: 5 * time.Minute,
	}
}

// Validate kiểm cấu hình trước khi mở kết nối, trả mọi lỗi cùng lúc.
func (c Config) Validate() error {
	var errs []error
	if c.Username == "" {
		errs = append(errs, errors.New("oracle: Username is required"))
	}
	if c.Password == "" {
		errs = append(errs, errors.New("oracle: Password is required"))
	}
	if c.ConnectString == "" {
		errs = append(errs, errors.New("oracle: ConnectString is required"))
	}
	if c.MaxOpenConns < 1 {
		errs = append(errs, fmt.Errorf("oracle: MaxOpenConns must be >= 1, got %d", c.MaxOpenConns))
	}
	if c.MaxIdleConns < 0 || c.MaxIdleConns > c.MaxOpenConns {
		errs = append(errs, fmt.Errorf("oracle: MaxIdleConns must be in [0, MaxOpenConns], got %d", c.MaxIdleConns))
	}
	if c.ConnMaxLifetime < 0 || c.ConnMaxIdleTime < 0 {
		errs = append(errs, errors.New("oracle: pool durations must not be negative"))
	}
	return errors.Join(errs...)
}

// LogValue ghi log cấu hình, không lộ mật khẩu.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("username", c.Username),
		slog.String("connect_string", c.ConnectString),
		slog.Int("max_open_conns", c.MaxOpenConns),
		slog.Int("max_idle_conns", c.MaxIdleConns),
	)
}

// Open mở pool và ping thử trong thời hạn của ctx. Lỗi thì không để lại pool mở.
func Open(ctx context.Context, c Config) (*sql.DB, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	// LOB FETCH=POST: đọc trọn CLOB/BLOB sau khi fetch. Mặc định của go-ora (INLINE) cắt LOB ở 32.768 byte, làm
	// hỏng SNAPSHOT lớn (nhiều bản ghi trùng key). Cấu hình vẫn ghi đè được.
	opts := map[string]string{"LOB FETCH": "POST"}
	for k, v := range c.Options {
		opts[k] = v
	}
	url, err := buildURL(c, opts)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(initConnector{Connector: goora.NewConnector(url), init: c.SessionInit})
	db.SetMaxOpenConns(c.MaxOpenConns)
	db.SetMaxIdleConns(c.MaxIdleConns)
	db.SetConnMaxLifetime(c.ConnMaxLifetime)
	db.SetConnMaxIdleTime(c.ConnMaxIdleTime)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("oracle: connect %s@%s: %w", c.Username, c.ConnectString, err)
	}
	return db, nil
}

// buildURL dựng URL go-ora: chuỗi (DESCRIPTION=...) qua BuildJDBC; EZConnect "[//]host[:port]/service" tự tách
// (BuildJDBC của go-ora không nhận EZConnect).
func buildURL(c Config, opts map[string]string) (string, error) {
	cs := strings.TrimSpace(c.ConnectString)
	if strings.HasPrefix(cs, "(") {
		return goora.BuildJDBC(c.Username, string(c.Password), cs, opts), nil
	}
	cs = strings.TrimPrefix(cs, "//")
	hostPort, service, ok := strings.Cut(cs, "/")
	if !ok || hostPort == "" || service == "" {
		return "", fmt.Errorf("oracle: ConnectString %q must be host[:port]/service or (DESCRIPTION=...)", c.ConnectString)
	}
	host, port := hostPort, 1521
	if h, p, found := strings.Cut(hostPort, ":"); found {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("oracle: invalid port in ConnectString %q", c.ConnectString)
		}
		host, port = h, n
	}
	return goora.BuildUrl(host, port, service, c.Username, string(c.Password), opts), nil
}

// initConnector chạy SessionInit trên mỗi kết nối mới mà pool mở (go-ora không có hook khởi tạo session).
type initConnector struct {
	driver.Connector
	init []string
}

func (c initConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil || len(c.init) == 0 {
		return conn, err
	}
	for _, q := range c.init {
		if err := execOn(ctx, conn, q); err != nil {
			conn.Close()
			return nil, fmt.Errorf("oracle: session init %q: %w", q, err)
		}
	}
	return conn, nil
}

func execOn(ctx context.Context, conn driver.Conn, query string) error {
	if ex, ok := conn.(driver.ExecerContext); ok {
		_, err := ex.ExecContext(ctx, query, nil)
		return err
	}
	stmt, err := conn.Prepare(query)
	if err != nil {
		return err
	}
	defer stmt.Close()
	_, err = stmt.Exec(nil) //nolint:staticcheck // driver.Stmt cũ, chỉ dùng khi driver không có ExecerContext
	return err
}
