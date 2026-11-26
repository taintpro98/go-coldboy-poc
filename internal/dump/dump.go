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
}

// New tạo Service.
func New(cfg configs.Config, store storage.Store, src RowSource, arc archive.Store, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: store, src: src, arc: arc, log: log.With("component", "dump"), now: time.Now}
}

// SetNow đổi đồng hồ (test).
func (s *Service) SetNow(now func() time.Time) { s.now = now }

// Run chạy một lượt: mọi namespace, mọi ngày còn thiếu (cũ trước). Lỗi một ngày được ghi log và gom lại, các
// ngày khác vẫn chạy; ctx bị huỷ thì dừng ngay.
func (s *Service) Run(ctx context.Context) error {
	var errs []error
	for _, ns := range s.cfg.Namespaces {
		days, err := s.pendingDays(ctx, ns)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", ns.Name, err))
			continue
		}
		if len(days) > 0 {
			s.log.InfoContext(ctx, "days to dump", "namespace", ns.Name, "count", len(days),
				"first", days[0].Format(time.DateOnly), "last", days[len(days)-1].Format(time.DateOnly))
		}
		for _, day := range days {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(errs, err)...)
			}
			if err := s.DumpDay(ctx, ns, day); err != nil {
				s.log.ErrorContext(ctx, "dump day failed", "namespace", ns.Name, "day", day.Format(time.DateOnly), "err", err)
				errs = append(errs, fmt.Errorf("%s %s: %w", ns.Name, day.Format(time.DateOnly), err))
			}
		}
	}
	return errors.Join(errs...)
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
			return nil
		}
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
	stats, err := w.Finish()
	if err != nil {
		return err
	}
	ok = true
	defer os.RemoveAll(local)

	res, err := archive.Publish(ctx, local, dst)
	if err != nil {
		return err
	}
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
		"duration", time.Since(start).Round(time.Millisecond).String())
	return nil
}
