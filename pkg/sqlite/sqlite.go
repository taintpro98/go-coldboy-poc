// Package sqlite cấu hình và mở kết nối SQLite qua modernc.org/sqlite (Go thuần, không cần cgo).
//
// Mỗi kết nối luôn bật: foreign_keys, journal WAL (đọc song song với ghi), busy_timeout (chờ khoá thay vì
// lỗi SQLITE_BUSY ngay) và BEGIN IMMEDIATE (transaction lấy khoá ghi ngay từ đầu, không bị lỗi khi nâng khoá
// đọc lên khoá ghi giữa chừng). SQLite là file cục bộ: chỉ một tiến trình nên ghi, không chia sẻ giữa các pod.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // driver "sqlite"
)

// Memory là Path cho DB trong RAM (test). Chỉ dùng một kết nối, vì mỗi kết nối sẽ thấy một DB riêng.
const Memory = ":memory:"

// Config là cấu hình một DB SQLite.
type Config struct {
	Path        string        // đường dẫn file, hoặc Memory
	BusyTimeout time.Duration // chờ khoá tối đa trước khi báo SQLITE_BUSY
	// Synchronous: FULL (mặc định) fsync mỗi commit, mất điện không mất transaction đã commit;
	// NORMAL nhanh hơn nhưng có thể mất vài commit cuối khi mất điện (không hỏng file).
	Synchronous  string
	MaxOpenConns int
}

// DefaultConfig trả cấu hình mặc định; Path phải tự điền.
func DefaultConfig() Config {
	return Config{
		BusyTimeout:  5 * time.Second,
		Synchronous:  "FULL",
		MaxOpenConns: 4,
	}
}

// Validate kiểm cấu hình trước khi mở, trả mọi lỗi cùng lúc.
func (c Config) Validate() error {
	var errs []error
	if c.Path == "" {
		errs = append(errs, errors.New("sqlite: Path is required"))
	}
	if strings.ContainsRune(c.Path, '?') {
		errs = append(errs, errors.New("sqlite: Path must not contain '?'"))
	}
	if c.BusyTimeout < 0 {
		errs = append(errs, errors.New("sqlite: BusyTimeout must not be negative"))
	}
	switch strings.ToUpper(c.Synchronous) {
	case "FULL", "NORMAL", "EXTRA":
	default:
		errs = append(errs, fmt.Errorf("sqlite: Synchronous must be FULL, NORMAL or EXTRA, got %q", c.Synchronous))
	}
	if c.MaxOpenConns < 1 {
		errs = append(errs, fmt.Errorf("sqlite: MaxOpenConns must be >= 1, got %d", c.MaxOpenConns))
	}
	return errors.Join(errs...)
}

// LogValue ghi log cấu hình.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("path", c.Path),
		slog.String("busy_timeout", c.BusyTimeout.String()),
		slog.String("synchronous", c.Synchronous),
		slog.Int("max_open_conns", c.MaxOpenConns),
	)
}

// dsn ghép đường dẫn với tham số của driver; driver bỏ phần sau '?' trước khi mở file.
func (c Config) dsn() string {
	q := url.Values{}
	q.Set("_busy_timeout", strconv.FormatInt(c.BusyTimeout.Milliseconds(), 10))
	q.Set("_journal_mode", "WAL")
	q.Set("_synchronous", strings.ToUpper(c.Synchronous))
	q.Set("_foreign_keys", "1")
	q.Set("_txlock", "immediate")
	return c.Path + "?" + q.Encode()
}

// Open mở DB, kiểm foreign_keys đã bật và ping thử trong thời hạn của ctx. Không tự tạo thư mục cha.
func Open(ctx context.Context, c Config) (*sql.DB, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", c.dsn())
	if err != nil {
		return nil, err
	}
	if c.Path == Memory {
		// Một kết nối duy nhất và không bao giờ đóng, nếu không DB trong RAM mất theo kết nối.
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(0)
		db.SetConnMaxIdleTime(0)
	} else {
		db.SetMaxOpenConns(c.MaxOpenConns)
		db.SetMaxIdleConns(c.MaxOpenConns)
	}
	var fk int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite: open %s: %w", c.Path, err)
	}
	if fk != 1 {
		db.Close()
		return nil, fmt.Errorf("sqlite: %s: foreign_keys is not enabled", c.Path)
	}
	return db, nil
}
