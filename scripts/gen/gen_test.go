package main

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"
)

// Cột sinh ra phải đúng tên và thứ tự DDL trong docs/SYSTEM_DESIGN.md.
func TestColumnsMatchDDL(t *testing.T) {
	doc, err := os.ReadFile("../../docs/SYSTEM_DESIGN.md")
	if err != nil {
		t.Fatal(err)
	}
	start := regexp.MustCompile(`CREATE TABLE "IBFT2_TRANSACTION_LOG"`).FindIndex(doc)
	end := regexp.MustCompile(`CONSTRAINT "IBFT2_TRANSACTION_ONLINE_PK_NEW"`).FindIndex(doc)
	var want []string
	for _, m := range regexp.MustCompile(`(?m)^\s+"([A-Z0-9_]+)"\s+[A-Z]`).FindAllSubmatch(doc[start[1]:end[0]], -1) {
		want = append(want, string(m[1]))
	}
	var got []string
	for _, c := range columns {
		got = append(got, c.name)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("columns differ from DDL:\n got %v\nwant %v", got, want)
	}
}

func TestGenerateCSV(t *testing.T) {
	out := filepath.Join(t.TempDir(), "seed.csv")
	const n = 20000
	if err := run(n, 2, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), out, 1); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(out)
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatalf("invalid CSV: %v", err)
	}
	if len(rows) != n+1 || len(rows[0]) != 86 || rows[0][0] != "ID" {
		t.Fatalf("want %d rows x 86 columns + header, got %d rows, header %d columns", n, len(rows)-1, len(rows[0]))
	}
	col := map[string]int{}
	for i, name := range rows[0] {
		col[name] = i
	}
	days := map[string]int{}
	keys := map[string]int{}
	nullKeys := 0
	for _, r := range rows[1:] {
		if len(r) != 86 {
			t.Fatalf("row missing columns: %d", len(r))
		}
		if _, err := time.Parse("2006-01-02 15:04:05", r[col["CREATED_AT"]]); err != nil {
			t.Fatalf("CREATED_AT %q", r[col["CREATED_AT"]])
		}
		days[r[col["CREATED_AT"]][:10]]++
		if k := r[col["TRANSACTION_REFERENCE_NUMBER"]]; k == "" {
			nullKeys++
		} else {
			keys[k]++
		}
	}
	if len(days) != 2 || days["2026-11-01"] != n/2 {
		t.Errorf("rows per day: %v", days)
	}
	dups := 0
	for _, c := range keys {
		if c > 1 {
			dups++
		}
	}
	if dups == 0 || nullKeys == 0 {
		t.Errorf("must have duplicate and NULL keys: duplicate %d, NULL %d", dups, nullKeys)
	}

	// Cùng seed cùng dữ liệu.
	out2 := filepath.Join(t.TempDir(), "seed.csv")
	run(n, 2, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), out2, 1)
	a, _ := os.ReadFile(out)
	b, _ := os.ReadFile(out2)
	if string(a) != string(b) {
		t.Error("same seed must produce the same data")
	}
}
