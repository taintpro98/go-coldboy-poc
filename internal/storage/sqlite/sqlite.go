// Package sqlite là biến thể SQLite của storage.Store. Kết nối mở bởi pkg/sqlite (transaction BEGIN IMMEDIATE
// đã khoá ghi cả DB, nên không cần FOR UPDATE).
package sqlite

import (
	"database/sql"
	"fmt"
	"time"

	"coldboy/internal/storage"
)

// Dialect là cú pháp SQLite: ngày TEXT 'YYYY-MM-DD', thời điểm TEXT ISO 8601 UTC có hậu tố Z (khớp mặc định
// strftime('%Y-%m-%dT%H:%M:%fZ') của migration, so sánh chuỗi đúng thứ tự thời gian).
var Dialect = storage.Dialect{
	Name:    "sqlite",
	Rebind:  func(q string) string { return q },
	DateIn:  `?`,
	TimeIn:  `?`,
	DateOut: `%s`,
	TimeOut: `%s`,
	FormatTime: func(t time.Time) string {
		return t.Format("2006-01-02T15:04:05.000Z")
	},
	ForUpdate: "",
	Limit:     func(n int) string { return fmt.Sprintf(" LIMIT %d", n) },
	Clob:      func(s string) any { return s },
}

// New tạo Store trên SQLite.
func New(db *sql.DB) *storage.SQLStore { return storage.NewSQLStore(db, Dialect) }
