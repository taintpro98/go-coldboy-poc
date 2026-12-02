package dump

import (
	"context"
	"log/slog"
	"time"
)

// progressCheckRows: cứ bao nhiêu dòng mới xem đồng hồ một lần, để callback stream gần như không tốn thêm.
const progressCheckRows = 10_000

// progress ghi log tiến trình stream của một ngày theo thời gian (mỗi every), không theo số dòng: nguồn nhanh
// hay chậm thì số dòng log vẫn đều. Không có % vì không biết trước tổng số dòng (đếm trước tốn thêm một lần
// quét Oracle). every <= 0 thì chỉ đếm, không ghi log.
type progress struct {
	log        *slog.Logger
	attrs      []any
	every      time.Duration
	checkRows  int64
	start      time.Time
	last       time.Time
	rows, keys int64
}

func newProgress(log *slog.Logger, every time.Duration, attrs ...any) *progress {
	now := time.Now()
	return &progress{log: log, attrs: attrs, every: every, checkRows: progressCheckRows, start: now, last: now}
}

// row đếm một dòng; newKey: dòng mở đầu một key mới.
func (p *progress) row(ctx context.Context, newKey bool) {
	p.rows++
	if newKey {
		p.keys++
	}
	if p.every <= 0 || p.rows%p.checkRows != 0 {
		return
	}
	now := time.Now()
	if now.Sub(p.last) < p.every {
		return
	}
	p.last = now
	elapsed := now.Sub(p.start)
	rate := int64(0)
	if sec := elapsed.Seconds(); sec > 0 {
		rate = int64(float64(p.rows) / sec)
	}
	args := append(append(make([]any, 0, len(p.attrs)+8), p.attrs...),
		"rows", p.rows, "keys", p.keys, "rows_per_sec", rate, "elapsed", elapsed.Round(time.Second).String())
	p.log.InfoContext(ctx, "dump day progress", args...)
}
