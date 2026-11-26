// Package source đọc bảng nguồn Oracle theo từng ngày và mã hoá mỗi dòng thành một object JSON giữ kiểu:
// chuỗi → chuỗi, NUMBER → số (giữ nguyên chữ số), DATE/TIMESTAMP → chuỗi giờ như trong DB, RAW/BLOB → base64,
// NULL → null. Tên thuộc tính là tên cột. Đọc đủ mọi cột (SELECT *), nên bảng thêm cột thì archive tự có.
//
// Dòng được trả theo key tăng dần theo byte (NLS_SORT=BINARY), các dòng trùng key theo cột ID, đúng thứ tự
// archive.Writer cần. Dòng có key NULL không tra được nên bị bỏ qua (đếm trong Stats.SkippedNullKey).
package source

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/fx"

	"coldboy/configs"
	"coldboy/pkg/oracle"
)

// Module cung cấp *Source cho fx. Kết nối Oracle nguồn mở ở lần đọc đầu tiên, đóng khi tắt service.
var Module = fx.Module("source", fx.Provide(newFromConfig))

// Stats là kết quả đọc một ngày.
type Stats struct {
	Rows           int64 // số dòng đã trả (có key)
	SkippedNullKey int64 // số dòng key NULL bị bỏ qua
}

// RowFunc nhận một dòng: key và object JSON. record chỉ hợp lệ trong lúc gọi (bộ đệm dùng lại); cần giữ thì
// phải chép.
type RowFunc func(key []byte, record []byte) error

// Source đọc bảng nguồn.
type Source struct {
	cfg       oracle.Config
	fetchSize int
	log       *slog.Logger

	once sync.Once
	db   *sql.DB
	err  error
}

// New tạo Source; chưa kết nối.
func New(cfg oracle.Config, fetchSize int, log *slog.Logger) *Source {
	// So sánh và sắp xếp chuỗi theo byte, khớp thứ tự key của RocksDB.
	cfg.SessionInit = append(cfg.SessionInit, "ALTER SESSION SET NLS_SORT = BINARY", "ALTER SESSION SET NLS_COMP = BINARY")
	// Số dòng mỗi lô fetch (go-ora giải mã cả lô vào RAM; POC đo lô 1.000 là cân bằng).
	opts := map[string]string{}
	for k, v := range cfg.Options {
		opts[k] = v
	}
	opts["PREFETCH_ROWS"] = strconv.Itoa(fetchSize)
	cfg.Options = opts
	return &Source{cfg: cfg, fetchSize: fetchSize, log: log.With("component", "source")}
}

func newFromConfig(lc fx.Lifecycle, cfg configs.Config, log *slog.Logger) *Source {
	s := New(cfg.SourceOracleConfig(), cfg.Source.FetchSize, log)
	lc.Append(fx.StopHook(s.Close))
	return s
}

func (s *Source) open(ctx context.Context) (*sql.DB, error) {
	s.once.Do(func() { s.db, s.err = oracle.Open(ctx, s.cfg) })
	if s.err != nil {
		// Lần sau thử kết nối lại (Oracle có thể chỉ tạm thời không tới được).
		err := s.err
		s.once = sync.Once{}
		return nil, fmt.Errorf("source: %w", err)
	}
	return s.db, nil
}

// Ping kiểm kết nối Oracle nguồn (mở pool nếu chưa).
func (s *Source) Ping(ctx context.Context) error {
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	return db.PingContext(ctx)
}

// Close đóng kết nối (nếu đã mở).
func (s *Source) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// Stream đọc mọi dòng của ngày day (00:00 UTC, là ngày lịch trong DB) của namespace, gọi fn cho từng dòng.
func (s *Source) Stream(ctx context.Context, ns configs.Namespace, day time.Time, fn RowFunc) (Stats, error) {
	var st Stats
	db, err := s.open(ctx)
	if err != nil {
		return st, err
	}
	// Ngày truyền dạng chuỗi + TO_DATE: so với cột DATE đúng giờ trong DB, không qua múi giờ của driver.
	// Tên bảng/cột đã được configs kiểm (chỉ chữ, số, _ $ #).
	query := fmt.Sprintf(`SELECT * FROM %s WHERE %s >= TO_DATE(:1, 'YYYY-MM-DD') AND %s < TO_DATE(:2, 'YYYY-MM-DD')
		ORDER BY %s, %s`, ns.Table, ns.DateColumn, ns.DateColumn, ns.KeyColumn, ns.IDColumn)
	from, to := day.Format("2006-01-02"), day.AddDate(0, 0, 1).Format("2006-01-02")
	rows, err := db.QueryContext(ctx, query, from, to)
	if err != nil {
		return st, fmt.Errorf("source: query %s day %s: %w", ns.Table, from, err)
	}
	defer rows.Close()

	types, err := rows.ColumnTypes()
	if err != nil {
		return st, err
	}
	cols := make([]column, len(types))
	keyIdx := -1
	for i, ct := range types {
		cols[i] = newColumn(ct.Name(), classify(ct.DatabaseTypeName()))
		if strings.EqualFold(ct.Name(), ns.KeyColumn) {
			keyIdx = i
		}
	}
	if keyIdx < 0 {
		return st, fmt.Errorf("source: table %s has no key column %s", ns.Table, ns.KeyColumn)
	}
	if cols[keyIdx].kind != kindString {
		return st, fmt.Errorf("source: key column %s must be a string type", ns.KeyColumn)
	}
	dest := make([]any, len(cols))
	for i := range cols {
		dest[i] = cols[i].dest()
	}

	var buf []byte
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return st, fmt.Errorf("source: read row: %w", err)
		}
		key := cols[keyIdx].str
		if isNull(key) {
			st.SkippedNullKey++
			continue
		}
		buf = buf[:0]
		buf = append(buf, '{')
		for i := range cols {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = append(buf, cols[i].nameJSON...)
			buf = cols[i].append(buf)
		}
		buf = append(buf, '}')
		if err := fn([]byte(key.String), buf); err != nil {
			return st, err
		}
		st.Rows++
	}
	if err := rows.Err(); err != nil {
		return st, fmt.Errorf("source: %w", err)
	}
	return st, nil
}

// column giữ chỗ scan cho một cột và cách ghi ra JSON.
type column struct {
	nameJSON []byte // "TEN_COT":
	kind     kind
	str      sql.NullString
	time     sql.NullTime
	bytes    []byte
}

func newColumn(name string, k kind) column {
	n := appendString(nil, name)
	return column{nameJSON: append(n, ':'), kind: k}
}

func (c *column) dest() any {
	switch c.kind {
	case kindDate, kindTimestamp, kindTimestampTZ:
		return &c.time
	case kindBytes:
		return &c.bytes
	}
	return &c.str // chuỗi và số (NUMBER đọc dạng chữ, không mất chữ số)
}

func (c *column) append(b []byte) []byte {
	switch c.kind {
	case kindDate, kindTimestamp, kindTimestampTZ:
		if !c.time.Valid {
			return append(b, "null"...)
		}
		return appendTime(b, c.kind, c.time.Time)
	case kindBytes:
		if c.bytes == nil {
			return append(b, "null"...)
		}
		return appendBytes(b, c.bytes)
	case kindNumber:
		if !c.str.Valid {
			return append(b, "null"...)
		}
		return appendNumber(b, c.str.String)
	}
	if isNull(c.str) {
		return append(b, "null"...)
	}
	return appendString(b, c.str.String)
}

// isNull: Oracle không phân biệt chuỗi rỗng và NULL (chuỗi rỗng IS NULL luôn đúng); tuỳ driver, NULL của cột
// chuỗi có thể đọc ra "" hợp lệ. Coi cả hai là NULL để JSON ghi null như giá trị thật trong DB.
func isNull(s sql.NullString) bool { return !s.Valid || s.String == "" }
