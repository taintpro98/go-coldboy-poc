// Command gen sinh dữ liệu giả cho bảng IBFT2_TRANSACTION_LOG (86 cột, đúng thứ tự và kiểu trong
// docs/SYSTEM_DESIGN.md) ra file CSV, để nạp vào Oracle và đo dump/nén.
//
//	go run ./scripts/gen -n 1000000 -days 1 -start 2026-11-01 -o data/seed.csv   (hoặc: make gen 1000000)
//
// Dữ liệu lặp nhiều như thật (trạng thái, kênh, mã ngân hàng, tiền tệ lặp; cột dài phần lớn NULL), vì dữ liệu
// ngẫu nhiên hoàn toàn làm sai số đo nén. Key TRANSACTION_REFERENCE_NUMBER: ~0,1% trùng dòng trước, ~0,05% NULL.
// Cùng -seed thì cùng dữ liệu.
//
// CSV: dòng đầu là tên cột; NULL là ô trống; DATE "YYYY-MM-DD HH24:MI:SS"; TIMESTAMP thêm ".FF6"; chuỗi có dấu
// phẩy, ngoặc kép hoặc xuống dòng được đặt trong ngoặc kép (RFC 4180). Mã hoá UTF-8.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"
)

func main() {
	n := flag.Int64("n", 1000, "number of rows")
	days := flag.Int("days", 1, "number of CREATED_AT days, rows split evenly")
	start := flag.String("start", "", "first day (YYYY-MM-DD), default yesterday")
	out := flag.String("o", "data/seed.csv", "output CSV file")
	seed := flag.Uint64("seed", 20261126, "random seed (same seed, same data)")
	flag.Parse()

	day := time.Now().AddDate(0, 0, -1)
	if *start != "" {
		var err error
		if day, err = time.Parse(time.DateOnly, *start); err != nil {
			fail(fmt.Errorf("-start must be YYYY-MM-DD: %w", err))
		}
	}
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	if *n < 1 || *days < 1 {
		fail(fmt.Errorf("-n and -days must be >= 1"))
	}
	if err := run(*n, *days, day, *out, *seed); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gen:", err)
	os.Exit(1)
}

func run(n int64, days int, start time.Time, out string, seed uint64) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(f, 4<<20)

	for i, c := range columns {
		if i > 0 {
			w.WriteByte(',')
		}
		w.WriteString(c.name)
	}
	w.WriteByte('\n')

	g := &gen{rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
	began := time.Now()
	var buf []byte
	for i := range n {
		// Chia đều dòng cho các ngày; trong ngày, thời điểm tăng dần có nhiễu (giống log giao dịch).
		d := int(i * int64(days) / n)
		perDay := n / int64(days)
		if perDay == 0 {
			perDay = 1
		}
		pos := i - int64(d)*perDay
		sec := int64(86400) * pos / perDay
		g.next(i, start.AddDate(0, 0, d).Add(time.Duration(sec)*time.Second+time.Duration(g.rng.IntN(1000))*time.Millisecond))

		buf = buf[:0]
		for j, c := range columns {
			if j > 0 {
				buf = append(buf, ',')
			}
			buf = appendField(buf, c.value(g))
		}
		buf = append(buf, '\n')
		if _, err := w.Write(buf); err != nil {
			return err
		}
		if (i+1)%1_000_000 == 0 {
			fmt.Fprintf(os.Stderr, "gen: %d/%d rows (%s)\n", i+1, n, time.Since(began).Round(time.Second))
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	info, _ := f.Stat()
	fmt.Fprintf(os.Stderr, "gen: %d rows, %d days from %s -> %s (%.1f MB, %s)\n", n, days, start.Format(time.DateOnly),
		out, float64(info.Size())/(1<<20), time.Since(began).Round(time.Millisecond))
	return nil
}

// null là giá trị NULL (ô trống).
const null = "\x00null"

// appendField ghi một ô CSV; đặt trong ngoặc kép khi cần (RFC 4180).
func appendField(b []byte, v string) []byte {
	if v == null || v == "" {
		return b
	}
	quote := false
	for i := 0; i < len(v); i++ {
		if c := v[i]; c == ',' || c == '"' || c == '\n' || c == '\r' {
			quote = true
			break
		}
	}
	if !quote {
		return append(b, v...)
	}
	b = append(b, '"')
	for i := 0; i < len(v); i++ {
		if v[i] == '"' {
			b = append(b, '"')
		}
		b = append(b, v[i])
	}
	return append(b, '"')
}
