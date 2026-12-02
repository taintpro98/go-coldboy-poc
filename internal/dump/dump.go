// Package dump là nghiệp vụ luồng ghi: với mỗi namespace, tìm các ngày chưa archive, đọc Oracle nguồn, ghi
// RocksDB ở ổ cục bộ, publish lên NAS rồi ghi catalog. Package này không biết ai gọi nó; lịch chạy nằm ở
// internal/trigger/scheduler. Chỉ một tiến trình chạy dump (single writer).
//
// Value của mỗi key là một mảng JSON các bản ghi có key đó (thường một phần tử; key trùng trong ngày không bị
// mất). Catalog chỉ ghi sau khi archive đã hoàn chỉnh trên NAS, nên dừng ở bất kỳ bước nào thì ngày đó vẫn
// "chưa archive" và lượt sau làm lại.
package dump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"go.uber.org/fx"

	"coldboy/configs"
	"coldboy/internal/archive"
	"coldboy/internal/source"
	"coldboy/internal/storage"
)

// Module cung cấp *Service cho fx.
var Module = fx.Module("dump", fx.Provide(
	func(cfg configs.Config, store storage.Store, src *source.Source, arc archive.Store, log *slog.Logger) *Service {
		return New(cfg, store, src, arc, log)
	},
))

// RowSource đọc dòng của một ngày (internal/source.Source cài đặt).
type RowSource interface {
	Stream(ctx context.Context, ns configs.Namespace, day time.Time, fn source.RowFunc) (source.Stats, error)
}

// Service chạy dump.
type Service struct {
	cfg   configs.Config
	store storage.Store
	src   RowSource
	arc   archive.Store
	log   *slog.Logger
	now   func() time.Time

	mu   sync.Mutex
	stop context.CancelFunc // khác nil khi đang có lượt chạy; gọi để yêu cầu dừng êm
}

// New tạo Service.
func New(cfg configs.Config, store storage.Store, src RowSource, arc archive.Store, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: store, src: src, arc: arc, log: log.With("component", "dump"), now: time.Now}
}

// SetNow đổi đồng hồ (test).
func (s *Service) SetNow(now func() time.Time) { s.now = now }

// ErrBusy: đã có một lượt dump đang chạy (single writer: lịch và API admin không chạy chồng nhau).
var ErrBusy = errors.New("dump is already running")

// ErrNotRunning: không có lượt dump nào đang chạy để dừng.
var ErrNotRunning = errors.New("dump is not running")

// begin đăng ký một lượt chạy (single writer). ctx trả về bị huỷ khi lượt hết hạn hoặc khi gọi Stop; end gỡ đăng ký.
func (s *Service) begin(parent context.Context) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		return nil, nil, ErrBusy
	}
	ctx, cancel := context.WithCancel(parent)
	s.stop = cancel
	return ctx, func() {
		cancel()
		s.mu.Lock()
		s.stop = nil
		s.mu.Unlock()
	}, nil
}

// Run chạy một lượt: mọi namespace, mọi ngày còn thiếu (cũ trước). Lỗi một ngày được ghi log và gom lại, các
// ngày khác vẫn chạy. Dừng êm (graceful): ctx hết hạn/bị huỷ hoặc Stop được gọi thì không bắt đầu ngày mới,
// ngày đang dump được chạy nốt (tối đa dump.grace). Trả ErrBusy nếu đang có lượt khác chạy.
func (s *Service) Run(ctx context.Context) error {
	ctx, end, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	return s.run(ctx)
}

// Trigger chạy một lượt ở nền (API admin), không chờ kết thúc; timeout tính từ lúc bắt đầu. Trả ErrBusy nếu
// đang có lượt khác chạy. Kết quả chỉ ghi log. Tắt service giữa chừng thì ngày dở vẫn "chưa archive", lượt sau làm lại.
func (s *Service) Trigger(timeout time.Duration) error {
	tctx, tcancel := context.WithTimeout(context.Background(), timeout)
	ctx, end, err := s.begin(tctx)
	if err != nil {
		tcancel()
		return err
	}
	go func() {
		defer tcancel()
		defer end()
		start := time.Now()
		s.log.Info("manual run started")
		if err := s.run(ctx); err != nil {
			s.log.Error("manual run failed", "err", err, "duration", time.Since(start).String())
			return
		}
		s.log.Info("manual run done", "duration", time.Since(start).String())
	}()
	return nil
}

// Stop yêu cầu lượt đang chạy (do lịch hay API) dừng êm: không bắt đầu ngày mới, ngày đang dump được chạy nốt
// (tối đa dump.grace) rồi lượt kết thúc. Trả ngay, không chờ. Trả ErrNotRunning nếu không có lượt nào chạy.
func (s *Service) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop == nil {
		return ErrNotRunning
	}
	s.log.Warn("stop requested: will finish the current day, then stop")
	s.stop()
	return nil
}

func (s *Service) run(ctx context.Context) error {
	var errs []error
	for _, ns := range s.cfg.Namespaces {
		if err := ctx.Err(); err != nil {
			s.log.WarnContext(ctx, "stop requested or time is up, not starting new namespace", "namespace", ns.Name)
			return errors.Join(append(errs, err)...)
		}
		days, err := s.pendingDays(ctx, ns)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ns.Name, err))
			continue
		}
		if len(days) > 0 {
			s.log.InfoContext(ctx, "days to dump", "namespace", ns.Name, "count", len(days),
				"first", days[0].Format(time.DateOnly), "last", days[len(days)-1].Format(time.DateOnly))
		}
		for i, day := range days {
			if err := ctx.Err(); err != nil {
				s.log.WarnContext(ctx, "stop requested or time is up, stopping before next day", "namespace", ns.Name, "next_day", day.Format(time.DateOnly))
				return errors.Join(append(errs, err)...)
			}
			s.log.InfoContext(ctx, "dump day started", "namespace", ns.Name, "day", day.Format(time.DateOnly),
				"progress", fmt.Sprintf("%d/%d", i+1, len(days)))
			// Ngày đang dump không bị huỷ theo ctx của lượt: chạy nốt, chỉ bị giới hạn bởi dump.grace.
			err := s.dumpDayGraceful(ctx, ns, day)
			if err != nil {
				s.log.ErrorContext(ctx, "dump day failed", "namespace", ns.Name, "day", day.Format(time.DateOnly), "err", err)
				errs = append(errs, fmt.Errorf("%s %s: %w", ns.Name, day.Format(time.DateOnly), err))
			}
		}
	}
	return errors.Join(errs...)
}

// dumpDayGraceful chạy DumpDay tách khỏi việc huỷ của ctx lượt (giữ giá trị), chỉ giới hạn bởi dump.grace.
func (s *Service) dumpDayGraceful(ctx context.Context, ns configs.Namespace, day time.Time) error {
	dayCtx := context.WithoutCancel(ctx)
	if g := s.cfg.Dump.Grace; g > 0 {
		var cancel context.CancelFunc
		dayCtx, cancel = context.WithTimeout(dayCtx, g)
		defer cancel()
	}
	return s.DumpDay(dayCtx, ns, day)
}

// pendingDays trả các ngày từ start_date tới (hôm nay - min_age_days) chưa có trong catalog, tối đa
// max_days_per_run ngày.
func (s *Service) pendingDays(ctx context.Context, ns configs.Namespace) ([]time.Time, error) {
	today := storage.Date(s.now().In(s.cfg.Dump.Location))
	last := today.AddDate(0, 0, -ns.MinAgeDays)
	if last.Before(ns.Start) {
		return nil, nil
	}
	done, err := s.store.ArchivedDates(ctx, ns.Name, ns.Start, last)
	if err != nil {
		return nil, err
	}
	archived := make(map[time.Time]bool, len(done))
	for _, d := range done {
		archived[d] = true
	}
	var days []time.Time
	for d := ns.Start; !d.After(last); d = d.AddDate(0, 0, 1) {
		if archived[d] {
			continue
		}
		days = append(days, d)
		if s.cfg.Dump.MaxDaysPerRun > 0 && len(days) == s.cfg.Dump.MaxDaysPerRun {
			break
		}
	}
	return days, nil
}

// DumpDay archive một ngày của namespace: nguồn → RocksDB cục bộ → NAS → catalog.
func (s *Service) DumpDay(ctx context.Context, ns configs.Namespace, day time.Time) error {
	start := time.Now()
	local, err := s.arc.LocalPath(ns.Name, ns.Prefix, day)
	if err != nil {
		return err
	}
	dst, err := s.arc.DayPath(ns.Name, ns.Prefix, day)
	if err != nil {
		return err
	}
	// Dọn bản dở của lần chạy trước (ổ cục bộ, chỉ dump dùng).
	os.RemoveAll(local)
	os.Remove(local + ".sst")

	w, err := archive.CreateWriter(local, s.arc.WriterLogDir(), s.arc.Options)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			w.Abort()
		}
	}()

	// Gom các dòng liên tiếp cùng key (nguồn đã sắp theo key) thành một mảng JSON.
	var key, group []byte
	has := false
	prog := newProgress(s.log, s.cfg.Dump.ProgressInterval, "namespace", ns.Name, "day", day.Format(time.DateOnly))
	flush := func() error {
		if !has {
			return nil
		}
		group = append(group, ']')
		return w.Put(key, group)
	}
	st, err := s.src.Stream(ctx, ns, day, func(k, record []byte) error {
		if has && bytes.Equal(k, key) {
			group = append(group, ',')
			group = append(group, record...)
			prog.row(ctx, false)
			return nil
		}
		prog.row(ctx, true)
		if err := flush(); err != nil {
			return err
		}
		key = append(key[:0], k...)
		group = append(append(group[:0], '['), record...)
		has = true
		return nil
	})
	if err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	streamDur := time.Since(start)
	s.log.InfoContext(ctx, "dump day stream done, finishing archive", "namespace", ns.Name, "day", day.Format(time.DateOnly),
		"rows", st.Rows, "keys", prog.keys, "duration", streamDur.Round(time.Millisecond).String())

	t := time.Now()
	stats, err := w.Finish()
	if err != nil {
		return err
	}
	finishDur := time.Since(t)
	ok = true
	defer os.RemoveAll(local)

	s.log.InfoContext(ctx, "publishing archive to NAS", "namespace", ns.Name, "day", day.Format(time.DateOnly),
		"bytes", stats.Bytes, "path", dst)
	t = time.Now()
	res, err := archive.Publish(ctx, local, dst)
	if err != nil {
		return err
	}
	publishDur := time.Since(t)
	if res.Orphan != "" {
		s.log.WarnContext(ctx, "archive with the same name already on NAS (not in catalog), moved aside as orphan for operators to check",
			"namespace", ns.Name, "day", day.Format(time.DateOnly), "orphan", res.Orphan)
	}
	if err := s.store.InsertArchive(ctx, storage.Archive{
		Namespace: ns.Name, Date: day, Path: dst, Records: st.Rows, Checksum: stats.Manifest.String(),
		SizeBytes: stats.Bytes, Status: "ARCHIVED", CreatedAt: s.now(),
	}); err != nil {
		return fmt.Errorf("write catalog (archive is at %s): %w", dst, err)
	}
	s.log.InfoContext(ctx, "dump day done", "namespace", ns.Name, "day", day.Format(time.DateOnly), "rows", st.Rows,
		"keys", stats.Records, "skipped_null_key", st.SkippedNullKey, "bytes", stats.Bytes, "path", dst,
		"duration", time.Since(start).Round(time.Millisecond).String(),
		"stream", streamDur.Round(time.Millisecond).String(), "finish", finishDur.Round(time.Millisecond).String(),
		"publish", publishDur.Round(time.Millisecond).String())
	return nil
}
