// Package oracle cấu hình và mở kết nối Oracle qua godror.
//
// godror bọc ODPI-C, thư viện C chính chủ của Oracle: lúc chạy cần Oracle Instant Client (LibDir trên macOS;
// trên Linux cài vào đường dẫn ldconfig). Lúc build chỉ cần cgo, không cần Instant Client.
// Kết nối dùng session pool của driver (không phải standalone), database/sql chỉ giới hạn số kết nối mở.
package oracle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/godror/godror"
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
	// ConnectString: EZConnect "host:port/service", "tcps://host:port/service" (TLS),
	// alias trong tnsnames.ora, hoặc chuỗi DESCRIPTION đầy đủ.
	ConnectString string
	// ConfigDir: thư mục chứa tnsnames.ora / sqlnet.ora / wallet (TCPS, mã hoá đường truyền).
	// Trống thì ODPI-C tự tìm theo TNS_ADMIN.
	ConfigDir string
	// LibDir: thư mục Oracle Instant Client. Trống thì tìm theo đường dẫn thư viện của hệ điều hành.
	LibDir string

	PoolMinSessions    int
	PoolMaxSessions    int
	PoolIncrement      int
	PoolWaitTimeout    time.Duration // chờ lấy session khi pool đầy
	PoolMaxLifetime    time.Duration // session sống quá lâu thì đóng và mở lại
	PoolSessionTimeout time.Duration // session rảnh quá lâu thì đóng
	StmtCacheSize      int           // 0 = mặc định của driver, -1 = tắt

	// SessionInit chạy một lần trên mỗi session mới, ví dụ "ALTER SESSION SET NLS_SORT = BINARY".
	SessionInit []string
}

// DefaultConfig trả cấu hình pool mặc định; Username, Password, ConnectString phải tự điền.
func DefaultConfig() Config {
	return Config{
		PoolMinSessions:    1,
		PoolMaxSessions:    10,
		PoolIncrement:      1,
		PoolWaitTimeout:    5 * time.Second,
		PoolMaxLifetime:    time.Hour,
		PoolSessionTimeout: 5 * time.Minute,
	}
}

// Validate kiểm cấu hình trước khi mở kết nối, trả mọi lỗi cùng lúc.
func (c Config) Validate() error {
	var errs []error
	if c.Username == "" {
		errs = append(errs, errors.New("oracle: thiếu Username"))
	}
	if c.Password == "" {
		errs = append(errs, errors.New("oracle: thiếu Password"))
	}
	if c.ConnectString == "" {
		errs = append(errs, errors.New("oracle: thiếu ConnectString"))
	}
	if c.PoolMaxSessions < 1 {
		errs = append(errs, fmt.Errorf("oracle: PoolMaxSessions phải >= 1, đang là %d", c.PoolMaxSessions))
	}
	if c.PoolMinSessions < 0 || c.PoolMinSessions > c.PoolMaxSessions {
		errs = append(errs, fmt.Errorf("oracle: PoolMinSessions phải trong [0, PoolMaxSessions], đang là %d", c.PoolMinSessions))
	}
	if c.PoolIncrement < 1 {
		errs = append(errs, fmt.Errorf("oracle: PoolIncrement phải >= 1, đang là %d", c.PoolIncrement))
	}
	if c.PoolWaitTimeout < 0 || c.PoolMaxLifetime < 0 || c.PoolSessionTimeout < 0 {
		errs = append(errs, errors.New("oracle: các timeout của pool không được âm"))
	}
	return errors.Join(errs...)
}

// LogValue ghi log cấu hình, không lộ mật khẩu.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("username", c.Username),
		slog.String("connect_string", c.ConnectString),
		slog.String("config_dir", c.ConfigDir),
		slog.Int("pool_min", c.PoolMinSessions),
		slog.Int("pool_max", c.PoolMaxSessions),
	)
}

// Open mở pool và ping thử trong thời hạn của ctx. Lỗi thì không để lại pool mở.
//
// Giờ đọc ra theo UTC, không chuyển múi: giá trị DATE/TIMESTAMP giữ đúng như ghi trong bảng.
func Open(ctx context.Context, c Config) (*sql.DB, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var p godror.ConnectionParams
	p.Username = c.Username
	p.Password = godror.NewPassword(string(c.Password))
	p.ConnectString = c.ConnectString
	p.ConfigDir = c.ConfigDir
	p.LibDir = c.LibDir
	p.Timezone, p.NoTZCheck = time.UTC, true
	p.StmtCacheSize = c.StmtCacheSize
	p.OnInitStmts = c.SessionInit
	p.InitOnNewConn = true
	p.StandaloneConnection = sql.NullBool{Bool: false, Valid: true}
	p.MinSessions = c.PoolMinSessions
	p.MaxSessions = c.PoolMaxSessions
	p.SessionIncrement = c.PoolIncrement
	p.WaitTimeout = c.PoolWaitTimeout
	p.MaxLifeTime = c.PoolMaxLifetime
	p.SessionTimeout = c.PoolSessionTimeout

	db := sql.OpenDB(godror.NewConnector(p))
	// database/sql không mở quá số session của pool driver: request thừa chờ ở phía Go, có ctx huỷ được.
	db.SetMaxOpenConns(c.PoolMaxSessions)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("oracle: kết nối %s@%s: %w", c.Username, c.ConnectString, err)
	}
	return db, nil
}
