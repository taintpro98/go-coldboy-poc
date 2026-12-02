package dump

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// recordHandler giữ lại các bản ghi log để test kiểm.
type recordHandler struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recs = append(h.recs, r)
	return nil
}
func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordHandler) WithGroup(string) slog.Handler      { return h }

func attrs(r slog.Record) map[string]slog.Value {
	m := map[string]slog.Value{}
	r.Attrs(func(a slog.Attr) bool { m[a.Key] = a.Value; return true })
	return m
}

func TestProgressLogsByTime(t *testing.T) {
	h := &recordHandler{}
	p := newProgress(slog.New(h), time.Nanosecond, "namespace", "ns")
	p.checkRows = 2
	ctx := context.Background()
	p.row(ctx, true)
	p.row(ctx, false) // dòng thứ 2: tới lượt xem đồng hồ
	p.row(ctx, true)
	time.Sleep(time.Millisecond)
	p.row(ctx, true) // dòng thứ 4
	if len(h.recs) != 2 {
		t.Fatalf("want 2 progress logs, got %d", len(h.recs))
	}
	a := attrs(h.recs[1])
	if h.recs[1].Message != "dump day progress" || a["namespace"].String() != "ns" ||
		a["rows"].Int64() != 4 || a["keys"].Int64() != 3 {
		t.Errorf("record: %s %v", h.recs[1].Message, a)
	}
}

func TestProgressIntervalNotReached(t *testing.T) {
	h := &recordHandler{}
	p := newProgress(slog.New(h), time.Hour)
	p.checkRows = 1
	for range 100 {
		p.row(context.Background(), true)
	}
	if len(h.recs) != 0 || p.rows != 100 || p.keys != 100 {
		t.Errorf("logs=%d rows=%d keys=%d", len(h.recs), p.rows, p.keys)
	}
}

func TestProgressDisabled(t *testing.T) {
	h := &recordHandler{}
	p := newProgress(slog.New(h), 0)
	p.checkRows = 1
	time.Sleep(time.Millisecond)
	p.row(context.Background(), true)
	if len(h.recs) != 0 || p.rows != 1 {
		t.Errorf("logs=%d rows=%d", len(h.recs), p.rows)
	}
}
