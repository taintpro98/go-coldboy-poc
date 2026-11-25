// Package migrations nhúng các file SQL và chạy chúng theo thứ tự cho Oracle hoặc SQLite.
//
// Quy ước: mỗi dialect một thư mục, file đặt tên NNNN_mo_ta.sql (chạy theo thứ tự tên). Một file đã chạy thì
// không sửa nữa: bảng COLD_SCHEMA_MIGRATION lưu sha256 của file, lệch là báo lỗi; thay đổi schema thì thêm
// file mới. Câu lệnh tách theo ';' (bỏ qua ';' trong chuỗi và comment); không hỗ trợ khối PL/SQL.
//
// SQLite: cả file chạy trong một transaction, lỗi thì không để lại gì. Oracle: DDL tự commit từng câu, file
// lỗi giữa chừng sẽ để lại các câu đã chạy; lỗi báo rõ câu số mấy để dọn tay rồi chạy lại.
// Chỉ chạy một tiến trình migrate tại một thời điểm (Job riêng trước khi deploy), không chạy song song.
package migrations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"sort"
	"strings"
)

//go:embed oracle/*.sql sqlite/*.sql
var files embed.FS

// Dialect là loại DB đích, trùng tên thư mục chứa file SQL.
type Dialect string

const (
	Oracle Dialect = "oracle"
	SQLite Dialect = "sqlite"
)

// ParseDialect đổi chuỗi cấu hình thành Dialect.
func ParseDialect(s string) (Dialect, error) {
	switch d := Dialect(strings.ToLower(s)); d {
	case Oracle, SQLite:
		return d, nil
	}
	return "", fmt.Errorf("dialect phải là oracle hoặc sqlite, đang là %q", s)
}

// Migration là một file SQL.
type Migration struct {
	Version  string // tên file bỏ đuôi .sql, ví dụ 0001_init
	Checksum string // sha256 hex của nội dung file
	SQL      string
}

// Load đọc các file của dialect, sắp theo tên.
func Load(d Dialect) ([]Migration, error) {
	entries, err := fs.ReadDir(files, string(d))
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		data, err := fs.ReadFile(files, path.Join(string(d), e.Name()))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		out = append(out, Migration{
			Version:  strings.TrimSuffix(e.Name(), ".sql"),
			Checksum: hex.EncodeToString(sum[:]),
			SQL:      string(data),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// State là trạng thái một migration trong DB.
type State struct {
	Version   string
	Applied   bool
	AppliedAt string // trống nếu chưa chạy
}

// Runner chạy migration trên một DB.
type Runner struct {
	DB      *sql.DB
	Dialect Dialect
	Log     *slog.Logger
}

const table = "COLD_SCHEMA_MIGRATION"

func (r Runner) logger() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// placeholder trả tham số vị trí thứ n (bắt đầu từ 1) theo cú pháp của dialect.
func (r Runner) placeholder(n int) string {
	if r.Dialect == Oracle {
		return fmt.Sprintf(":%d", n)
	}
	return "?"
}

// ensureTable tạo bảng theo dõi nếu chưa có.
func (r Runner) ensureTable(ctx context.Context) error {
	switch r.Dialect {
	case Oracle:
		var n int
		if err := r.DB.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM USER_TABLES WHERE TABLE_NAME = '"+table+"'").Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		_, err := r.DB.ExecContext(ctx, `CREATE TABLE `+table+` (
  VERSION     VARCHAR2(200)  NOT NULL,
  CHECKSUM    VARCHAR2(64)   NOT NULL,
  APPLIED_AT  TIMESTAMP      DEFAULT SYSTIMESTAMP NOT NULL,
  CONSTRAINT `+table+`_PK PRIMARY KEY (VERSION)
)`)
		return err
	case SQLite:
		_, err := r.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+table+` (
  VERSION     TEXT  NOT NULL,
  CHECKSUM    TEXT  NOT NULL,
  APPLIED_AT  TEXT  NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  CONSTRAINT `+table+`_PK PRIMARY KEY (VERSION)
) STRICT`)
		return err
	}
	return fmt.Errorf("dialect không hỗ trợ: %q", r.Dialect)
}

type appliedRow struct{ checksum, appliedAt string }

func (r Runner) applied(ctx context.Context) (map[string]appliedRow, error) {
	at := "APPLIED_AT"
	if r.Dialect == Oracle {
		at = `TO_CHAR(APPLIED_AT, 'YYYY-MM-DD"T"HH24:MI:SS.FF3')`
	}
	rows, err := r.DB.QueryContext(ctx, "SELECT VERSION, CHECKSUM, "+at+" FROM "+table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]appliedRow{}
	for rows.Next() {
		var v string
		var a appliedRow
		if err := rows.Scan(&v, &a.checksum, &a.appliedAt); err != nil {
			return nil, err
		}
		out[v] = a
	}
	return out, rows.Err()
}

// check đối chiếu file với DB: file đã chạy bị sửa, DB có bản không còn file, hoặc chạy lệch thứ tự đều là lỗi.
func check(ms []Migration, done map[string]appliedRow) error {
	known := map[string]bool{}
	for _, m := range ms {
		known[m.Version] = true
	}
	for v := range done {
		if !known[v] {
			return fmt.Errorf("DB đã chạy migration %s nhưng không có file tương ứng (binary cũ hơn DB?)", v)
		}
	}
	pending := ""
	for _, m := range ms {
		a, ok := done[m.Version]
		if !ok {
			if pending == "" {
				pending = m.Version
			}
			continue
		}
		if pending != "" {
			return fmt.Errorf("migration %s đã chạy nhưng %s trước nó thì chưa", m.Version, pending)
		}
		if a.checksum != m.Checksum {
			return fmt.Errorf("migration %s đã chạy nhưng file bị sửa sau đó (checksum lệch); hãy thêm file mới thay vì sửa", m.Version)
		}
	}
	return nil
}

// Status trả trạng thái từng migration.
func (r Runner) Status(ctx context.Context) ([]State, error) {
	ms, err := Load(r.Dialect)
	if err != nil {
		return nil, err
	}
	if err := r.ensureTable(ctx); err != nil {
		return nil, err
	}
	done, err := r.applied(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]State, len(ms))
	for i, m := range ms {
		a, ok := done[m.Version]
		out[i] = State{Version: m.Version, Applied: ok, AppliedAt: a.appliedAt}
	}
	return out, check(ms, done)
}

// Up chạy mọi migration chưa chạy, theo thứ tự; trả danh sách version vừa chạy.
func (r Runner) Up(ctx context.Context) ([]string, error) {
	ms, err := Load(r.Dialect)
	if err != nil {
		return nil, err
	}
	if err := r.ensureTable(ctx); err != nil {
		return nil, err
	}
	done, err := r.applied(ctx)
	if err != nil {
		return nil, err
	}
	if err := check(ms, done); err != nil {
		return nil, err
	}
	var ran []string
	for _, m := range ms {
		if _, ok := done[m.Version]; ok {
			continue
		}
		r.logger().InfoContext(ctx, "migration bắt đầu", "version", m.Version, "dialect", r.Dialect)
		if err := r.apply(ctx, m); err != nil {
			return ran, err
		}
		r.logger().InfoContext(ctx, "migration xong", "version", m.Version)
		ran = append(ran, m.Version)
	}
	return ran, nil
}

// execer là phần chung của *sql.DB và *sql.Tx.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (r Runner) apply(ctx context.Context, m Migration) error {
	stmts := Split(m.SQL)
	record := fmt.Sprintf("INSERT INTO %s (VERSION, CHECKSUM) VALUES (%s, %s)", table, r.placeholder(1), r.placeholder(2))
	run := func(ex execer) error {
		for i, s := range stmts {
			if _, err := ex.ExecContext(ctx, s); err != nil {
				return fmt.Errorf("migration %s, câu %d/%d: %w\n%s", m.Version, i+1, len(stmts), err, s)
			}
		}
		_, err := ex.ExecContext(ctx, record, m.Version, m.Checksum)
		return err
	}
	if r.Dialect == SQLite {
		tx, err := r.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := run(tx); err != nil {
			tx.Rollback()
			return err
		}
		return tx.Commit()
	}
	if err := run(r.DB); err != nil {
		return fmt.Errorf("%w\n(Oracle tự commit DDL: các câu trước câu lỗi đã chạy, cần dọn tay trước khi chạy lại)", err)
	}
	return nil
}

// Split tách script thành từng câu theo ';', bỏ comment '--' và '/* */', không tách ';' trong chuỗi '...'
// hay tên "...". Câu trả về không có ';' cuối (Oracle không nhận ';' qua driver).
func Split(script string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(script); i++ {
		c := script[i]
		switch {
		case c == '-' && i+1 < len(script) && script[i+1] == '-':
			for i < len(script) && script[i] != '\n' {
				i++
			}
			cur.WriteByte('\n')
		case c == '/' && i+1 < len(script) && script[i+1] == '*':
			end := strings.Index(script[i+2:], "*/")
			if end < 0 {
				i = len(script)
			} else {
				i += end + 3
			}
			cur.WriteByte(' ')
		case c == '\'' || c == '"':
			// Chuỗi hoặc tên trong ngoặc: chép nguyên tới dấu đóng; '' và "" là ký tự thoát.
			cur.WriteByte(c)
			for i++; i < len(script); i++ {
				cur.WriteByte(script[i])
				if script[i] == c {
					if i+1 < len(script) && script[i+1] == c {
						i++
						cur.WriteByte(c)
						continue
					}
					break
				}
			}
		case c == ';':
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return out
}
