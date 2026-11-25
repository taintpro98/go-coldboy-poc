package source

import (
	"encoding/base64"
	"strings"
	"time"
	"unicode/utf8"
)

// Kiểu cột sau khi phân loại DatabaseTypeName của Oracle.
type kind int

const (
	kindString      kind = iota // VARCHAR2, CHAR, CLOB, NVARCHAR2... → chuỗi JSON
	kindNumber                  // NUMBER, FLOAT, BINARY_* → số JSON, giữ nguyên chữ số
	kindDate                    // DATE → "YYYY-MM-DDTHH:MM:SS" (giờ trong DB, không múi giờ)
	kindTimestamp               // TIMESTAMP(n) → "YYYY-MM-DDTHH:MM:SS.ffffff"
	kindTimestampTZ             // TIMESTAMP WITH (LOCAL) TIME ZONE → RFC 3339
	kindBytes                   // RAW, BLOB → base64
)

func classify(dbType string) kind {
	t := strings.ToUpper(dbType)
	switch {
	case t == "NUMBER" || t == "FLOAT" || strings.HasPrefix(t, "BINARY_"):
		return kindNumber
	case t == "DATE":
		return kindDate
	case strings.HasPrefix(t, "TIMESTAMP") && strings.Contains(t, "TIME ZONE"):
		return kindTimestampTZ
	case strings.HasPrefix(t, "TIMESTAMP"):
		return kindTimestamp
	case t == "RAW" || t == "LONG RAW" || t == "BLOB":
		return kindBytes
	}
	return kindString
}

// appendTime ghi thời điểm theo kiểu cột. Giờ đọc ra là giờ ghi trong DB (pkg/oracle đặt múi UTC, không đổi).
func appendTime(b []byte, k kind, t time.Time) []byte {
	b = append(b, '"')
	switch k {
	case kindDate:
		b = t.AppendFormat(b, "2006-01-02T15:04:05")
	case kindTimestamp:
		b = t.AppendFormat(b, "2006-01-02T15:04:05.000000")
	default:
		b = t.AppendFormat(b, time.RFC3339Nano)
	}
	return append(b, '"')
}

// appendNumber ghi số Oracle (dạng chữ) thành số JSON, giữ nguyên mọi chữ số (không qua float). Oracle có thể
// trả ".5" hoặc "-.5"; JSON cần "0.5". Chữ không phải số hợp lệ (vd "~" của BINARY_DOUBLE vô cực) ghi thành chuỗi.
func appendNumber(b []byte, s string) []byte {
	switch {
	case strings.HasPrefix(s, "."):
		s = "0" + s
	case strings.HasPrefix(s, "-."):
		s = "-0" + s[1:]
	}
	if !validNumber(s) {
		return appendString(b, s)
	}
	return append(b, s...)
}

// validNumber kiểm cú pháp số JSON: -?(0|[1-9]\d*)(\.\d+)?([eE][+-]?\d+)?
func validNumber(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	if s[i] == '0' {
		i++
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}

func appendBytes(b, v []byte) []byte {
	b = append(b, '"')
	b = base64.StdEncoding.AppendEncode(b, v)
	return append(b, '"')
}

const hex = "0123456789abcdef"

// appendString ghi chuỗi JSON: thoát ", \, ký tự điều khiển; UTF-8 lỗi thành U+FFFD. Viết tay vì đây là
// đường nóng (10M dòng x 82 cột mỗi ngày), encoding/json cấp phát cho từng giá trị.
func appendString(b []byte, s string) []byte {
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != '\\' {
				i++
				continue
			}
			b = append(b, s[start:i]...)
			switch c {
			case '"', '\\':
				b = append(b, '\\', c)
			case '\n':
				b = append(b, '\\', 'n')
			case '\r':
				b = append(b, '\\', 'r')
			case '\t':
				b = append(b, '\\', 't')
			default:
				b = append(b, '\\', 'u', '0', '0', hex[c>>4], hex[c&0xF])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b = append(b, s[start:i]...)
			b = append(b, `�`...)
			i += size
			start = i
			continue
		}
		i += size
	}
	b = append(b, s[start:]...)
	return append(b, '"')
}
