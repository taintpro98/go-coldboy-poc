// Package scheduler là trigger của các luồng chạy theo lịch trong tiến trình. Mỗi luồng một module:
//
//   - DumpModule:   lịch dump (dump.Service), mặc định 1 giờ sáng; chỉ MỘT instance được bật (single writer).
//   - LookupModule: lịch worker tra cứu (lookup.Worker), mặc định 10 giây một lượt.
//
// Mỗi luồng có cron riêng nên độc lập với nhau. Trong một luồng, lượt chưa xong thì lượt kế tiếp bị bỏ qua
// (không chạy chồng). Khi tắt service, lượt đang chạy nhận ctx bị huỷ và được chờ trong StopTimeout của fx.
package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/robfig/cron/v3"
	"go.uber.org/fx"

	"coldboy/configs"
	"coldboy/internal/dump"
	"coldboy/internal/lookup"
)

// DumpModule gắn lịch dump vào vòng đời fx khi dump.enabled bật.
var DumpModule = fx.Module("scheduler.dump", fx.Invoke(
	func(lc fx.Lifecycle, cfg configs.Config, log *slog.Logger, s *dump.Service) error {
		return register(lc, log, "dump", cfg.Dump.Schedule, s, slog.LevelInfo)
	},
))

// LookupModule gắn lịch worker tra cứu vào vòng đời fx khi lookup.enabled bật.
var LookupModule = fx.Module("scheduler.lookup", fx.Invoke(
	func(lc fx.Lifecycle, cfg configs.Config, log *slog.Logger, w *lookup.Worker) error {
		return register(lc, log, "lookup", cfg.Lookup.Schedule, w, slog.LevelDebug)
	},
))

// Job là việc được chạy theo lịch.
type Job interface {
	Run(ctx context.Context) error
}

// level là mức log của mỗi lượt (bắt đầu/xong): Info cho luồng thưa như dump, Debug cho luồng dày như lookup.
// Lượt lỗi luôn ở mức Error.
func register(lc fx.Lifecycle, log *slog.Logger, name string, cfg configs.Schedule, job Job, level slog.Level) error {
	log = log.With("component", "scheduler", "job", name)
	if !cfg.Enabled {
		log.Info("flow disabled")
		return nil
	}
	s, err := New(name, cfg, job, log, level)
	if err != nil {
		return err
	}
	lc.Append(fx.Hook{OnStart: s.Start, OnStop: s.Stop})
	return nil
}

// Scheduler chạy một Job theo lịch cron.
type Scheduler struct {
	name    string
	cron    *cron.Cron
	cfg     configs.Schedule
	job     Job
	log     *slog.Logger
	level   slog.Level
	base    context.Context
	cancel  context.CancelFunc
	entryID cron.EntryID
}

// New tạo Scheduler, kiểm lịch ngay để cấu hình sai thì lỗi lúc khởi động.
func New(name string, cfg configs.Schedule, job Job, log *slog.Logger, level slog.Level) (*Scheduler, error) {
	cl := cronLogger{log}
	s := &Scheduler{
		name: name,
		cron: cron.New(
			cron.WithLocation(cfg.Location),
			cron.WithChain(cron.Recover(cl), cron.SkipIfStillRunning(cl)),
			cron.WithLogger(cl),
		),
		cfg:   cfg,
		job:   job,
		log:   log,
		level: level,
	}
	s.base, s.cancel = context.WithCancel(context.Background())
	id, err := s.cron.AddFunc(cfg.Spec, s.runOnce)
	if err != nil {
		s.cancel()
		return nil, err
	}
	s.entryID = id
	return s, nil
}

// runOnce chạy một lượt với timeout, ghi log kết quả.
func (s *Scheduler) runOnce() {
	ctx, cancel := context.WithTimeout(s.base, s.cfg.Timeout)
	defer cancel()
	start := time.Now()
	s.log.Log(ctx, s.level, "run started")
	if err := s.job.Run(ctx); err != nil {
		s.log.ErrorContext(ctx, "run failed", "err", err, "duration", time.Since(start).String())
		return
	}
	s.log.Log(ctx, s.level, "run done", "duration", time.Since(start).String())
}

// Start bắt đầu lịch.
func (s *Scheduler) Start(context.Context) error {
	s.cron.Start()
	s.log.Info("schedule started", "schedule", s.cfg.Spec, "timezone", s.cfg.Location.String(),
		"timeout", s.cfg.Timeout.String(), "next", s.cron.Entry(s.entryID).Next.Format(time.RFC3339))
	return nil
}

// Stop dừng lịch, huỷ lượt đang chạy và chờ nó thoát (tối đa tới hạn của ctx).
func (s *Scheduler) Stop(ctx context.Context) error {
	s.cancel()
	done := s.cron.Stop()
	select {
	case <-done.Done():
		s.log.Info("schedule stopped")
		return nil
	case <-ctx.Done():
		s.log.Error("running job did not stop before shutdown deadline")
		return ctx.Err()
	}
}

// cronLogger chuyển log của cron sang slog.
type cronLogger struct{ log *slog.Logger }

func (l cronLogger) Info(msg string, kv ...any) { l.log.Debug("cron: "+msg, kv...) }
func (l cronLogger) Error(err error, msg string, kv ...any) {
	l.log.Error("cron: "+msg, append(kv, "err", err)...)
}
