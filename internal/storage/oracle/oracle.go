// Package oracle là biến thể Oracle của storage.Store. Kết nối mở bởi pkg/oracle (godror).
package oracle

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/godror/godror"

	"coldboy/internal/storage"
)

// Dialect là cú pháp Oracle (12.2+): tham số :n, TO_DATE/TO_TIMESTAMP, FOR UPDATE, FETCH FIRST, CLOB.
var Dialect = storage.Dialect{
	Name:    "oracle",
	Rebind:  storage.RebindNumbered,
	DateIn:  `TO_DATE(?, 'YYYY-MM-DD')`,
	TimeIn:  `TO_TIMESTAMP(?, 'YYYY-MM-DD"T"HH24:MI:SS.FF3')`,
	DateOut: `TO_CHAR(%s, 'YYYY-MM-DD')`,
	TimeOut: `TO_CHAR(%s, 'YYYY-MM-DD"T"HH24:MI:SS.FF3')`,
	FormatTime: func(t time.Time) string {
		return t.Format("2006-01-02T15:04:05.000")
	},
	ForUpdate: " FOR UPDATE",
	Limit:     func(n int) string { return fmt.Sprintf(" FETCH FIRST %d ROWS ONLY", n) },
	// Bind chuỗi dài hơn giới hạn VARCHAR2 vào CLOB phải qua LOB.
	Clob: func(s string) any { return godror.Lob{Reader: strings.NewReader(s), IsClob: true} },
}

// New tạo Store trên Oracle.
func New(db *sql.DB) *storage.SQLStore { return storage.NewSQLStore(db, Dialect) }
