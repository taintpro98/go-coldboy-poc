package source

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAppendString(t *testing.T) {
	for _, s := range []string{"", "abc", `a"b\c`, "dòng\nmới\ttab\r", "\x00\x1f", "tiếng Việt có dấu ✓", "bad\xffutf8"} {
		got := appendString(nil, s)
		var back string
		if err := json.Unmarshal(got, &back); err != nil {
			t.Fatalf("%q → %s: JSON không hợp lệ: %v", s, got, err)
		}
		want := s
		if s == "bad\xffutf8" {
			want = "bad�utf8"
		}
		if back != want {
			t.Errorf("%q → %s → %q", s, got, back)
		}
	}
}

func TestAppendNumber(t *testing.T) {
	cases := map[string]string{
		"0": "0", "123": "123", "-5": "-5", "12.345": "12.345", ".5": "0.5", "-.25": "-0.25",
		"1E+20": "1E+20", "99999999999999999999.999": "99999999999999999999.999", "~": `"~"`,
	}
	for in, want := range cases {
		if got := string(appendNumber(nil, in)); got != want {
			t.Errorf("%q → %s, muốn %s", in, got, want)
		}
		if !json.Valid(appendNumber(nil, in)) {
			t.Errorf("%q: JSON không hợp lệ", in)
		}
	}
}

func TestClassifyAndTime(t *testing.T) {
	for typ, want := range map[string]kind{
		"VARCHAR2": kindString, "CHAR": kindString, "CLOB": kindString, "NUMBER": kindNumber,
		"BINARY_DOUBLE": kindNumber, "DATE": kindDate, "TIMESTAMP": kindTimestamp,
		"TIMESTAMP WITH TIME ZONE": kindTimestampTZ, "RAW": kindBytes, "BLOB": kindBytes,
	} {
		if got := classify(typ); got != want {
			t.Errorf("%s → %v, muốn %v", typ, got, want)
		}
	}
	ts := time.Date(2025, 5, 1, 13, 4, 5, 123456000, time.UTC)
	if got := string(appendTime(nil, kindDate, ts)); got != `"2025-05-01T13:04:05"` {
		t.Errorf("DATE: %s", got)
	}
	if got := string(appendTime(nil, kindTimestamp, ts)); got != `"2025-05-01T13:04:05.123456"` {
		t.Errorf("TIMESTAMP: %s", got)
	}
}

func TestColumnRecord(t *testing.T) {
	cols := []column{newColumn("ID", kindString), newColumn("AMOUNT", kindNumber), newColumn("CREATED_AT", kindDate),
		newColumn("NOTE", kindString), newColumn("RAW", kindBytes)}
	cols[0].str.String, cols[0].str.Valid = "A1", true
	cols[1].str.String, cols[1].str.Valid = "12.500", true
	cols[2].time.Time, cols[2].time.Valid = time.Date(2025, 5, 1, 0, 0, 1, 0, time.UTC), true
	cols[3].str.String, cols[3].str.Valid = "", true // godror trả NULL của VARCHAR2 thành "": phải ghi null
	// RAW NULL
	var b []byte
	b = append(b, '{')
	for i := range cols {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, cols[i].nameJSON...)
		b = cols[i].append(b)
	}
	b = append(b, '}')
	want := `{"ID":"A1","AMOUNT":12.500,"CREATED_AT":"2025-05-01T00:00:01","NOTE":null,"RAW":null}`
	if string(b) != want || !json.Valid(b) {
		t.Fatalf("\n got %s\nwant %s", b, want)
	}
}
