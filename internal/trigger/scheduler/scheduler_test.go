package scheduler

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"coldboy/configs"
)

type jobFunc func(ctx context.Context) error

func (f jobFunc) Run(ctx context.Context) error { return f(ctx) }

func cfg(spec string) configs.Schedule {
	return configs.Schedule{Enabled: true, Spec: spec, Location: time.UTC, Timeout: time.Minute}
}

func TestRunsOnScheduleWithoutOverlap(t *testing.T) {
	var runs, running, overlap atomic.Int32
	job := jobFunc(func(ctx context.Context) error {
		if running.Add(1) > 1 {
			overlap.Add(1)
		}
		defer running.Add(-1)
		runs.Add(1)
		time.Sleep(1500 * time.Millisecond) // dài hơn chu kỳ 1s: lượt kế tiếp phải bị bỏ qua
		return nil
	})
	s, err := New("test", cfg("@every 1s"), job, slog.New(slog.DiscardHandler), slog.LevelInfo)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for runs.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() < 2 {
		t.Fatalf("job must run at least twice, ran %d", runs.Load())
	}
	if overlap.Load() != 0 {
		t.Fatal("two runs overlapped")
	}
}

func TestStopCancelsRunningJob(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	job := jobFunc(func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	})
	s, err := New("test", cfg("@every 1s"), job, slog.New(slog.DiscardHandler), slog.LevelInfo)
	if err != nil {
		t.Fatal(err)
	}
	s.Start(context.Background())
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("job did not run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	default:
		t.Fatal("Stop must cancel the running job ctx and wait for it")
	}
}

func TestInvalidSchedule(t *testing.T) {
	if _, err := New("test", cfg("not a cron spec"), jobFunc(nil), slog.New(slog.DiscardHandler), slog.LevelInfo); err == nil {
		t.Fatal("invalid schedule must fail on create")
	}
}
