//go:build integration

package integration

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Màu ANSI cho log test. NO_COLOR=1 (chuẩn no-color.org) để tắt, ví dụ trên CI không hỗ trợ màu.
var useColor = os.Getenv("NO_COLOR") == ""

const (
	cReset  = "\033[0m"
	cBold   = "\033[1m"
	cDim    = "\033[2m"
	cRed    = "\033[31m"
	cGreen  = "\033[32m"
	cYellow = "\033[33m"
	cCyan   = "\033[36m"
	cWhite  = "\033[37m"
	bgGreen = "\033[42m"
	bgRed   = "\033[41m"
)

func paint(s string, codes ...string) string {
	if !useColor {
		return s
	}
	return strings.Join(codes, "") + s + cReset
}

// steps chạy kịch bản theo từng bước đánh số; bước lỗi thì dừng các bước sau.
type steps struct {
	t     *testing.T
	total int
	n     int
	began time.Time
}

func newSteps(t *testing.T, total int) *steps {
	t.Logf("%s", paint(fmt.Sprintf(" ColdBoy E2E — %d steps ", total), cBold, cWhite, "\033[44m"))
	return &steps{t: t, total: total, began: time.Now()}
}

// run chạy một bước như một subtest: ▶ khi bắt đầu, ✔ xanh khi qua, ✘ đỏ khi lỗi.
func (s *steps) run(title string, fn func(t *testing.T)) {
	s.t.Helper()
	s.n++
	tag := fmt.Sprintf("[%d/%d]", s.n, s.total)
	name := fmt.Sprintf("%02d_%s", s.n, strings.Join(strings.Fields(title), "_"))
	ok := s.t.Run(name, func(t *testing.T) {
		t.Logf("%s %s %s", paint("▶", cBold, cCyan), paint(tag, cCyan), paint(title, cBold))
		start := time.Now()
		defer func() {
			d := time.Since(start).Round(time.Millisecond)
			if t.Failed() {
				t.Logf("%s %s %s %s", paint("✘", cBold, cRed), paint(tag, cRed), paint(title, cBold, cRed), paint(d.String(), cDim))
			} else {
				t.Logf("%s %s %s %s", paint("✔", cBold, cGreen), paint(tag, cGreen), paint(title, cGreen), paint(d.String(), cDim))
			}
		}()
		fn(t)
	})
	if !ok {
		s.t.FailNow()
	}
}

// summary in dòng tổng kết: PASSED xanh hoặc FAILED đỏ (gọi bằng defer ở đầu test).
func (s *steps) summary() {
	d := time.Since(s.began).Round(time.Millisecond)
	if s.t.Failed() {
		s.t.Logf("%s", paint(fmt.Sprintf(" ✘ E2E FAILED at step %d/%d (%s) ", s.n, s.total, d), cBold, cWhite, bgRed))
		return
	}
	s.t.Logf("%s", paint(fmt.Sprintf(" ✔ E2E PASSED — %d/%d steps (%s) ", s.n, s.total, d), cBold, cWhite, bgGreen))
}

// info in một dòng chi tiết trong bước.
func info(t *testing.T, format string, args ...any) {
	t.Helper()
	t.Logf("    %s %s", paint("•", cDim), fmt.Sprintf(format, args...))
}

// note in một dòng nổi bật (vàng), ví dụ chỗ giữ archive.
func note(t *testing.T, format string, args ...any) {
	t.Helper()
	t.Logf("%s %s", paint("➜", cBold, cYellow), paint(fmt.Sprintf(format, args...), cYellow))
}

// errorf / fatalf / must: lỗi in màu đỏ.
func errorf(t *testing.T, format string, args ...any) {
	t.Helper()
	t.Errorf("%s", paint("✘ "+fmt.Sprintf(format, args...), cRed))
}

func fatalf(t *testing.T, format string, args ...any) {
	t.Helper()
	t.Fatalf("%s", paint("✘ "+fmt.Sprintf(format, args...), cRed))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		fatalf(t, "%v", err)
	}
}
