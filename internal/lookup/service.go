// Package lookup là nghiệp vụ luồng đọc: nhận yêu cầu tra cứu (Service, gọi từ API) và xử lý yêu cầu PENDING
// + gửi webhook (Worker, gọi theo lịch từ internal/trigger/scheduler).
package lookup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"
	"unicode/utf8"

	"go.uber.org/fx"

	"coldboy/configs"
	"coldboy/internal/storage"
)

// Module cung cấp *Service và *Worker cho fx.
var Module = fx.Module("lookup", fx.Provide(NewService, NewWorker))

// ErrInvalid: yêu cầu sai (ngày, key...). Lỗi bọc nó mang thông điệp cho client.
var ErrInvalid = errors.New("invalid request")

// MaxReferences là số key tối đa một lần tra.
const MaxReferences = 1000

// maxKeyBytes: cột RECORD_KEY là VARCHAR2(100) byte.
const maxKeyBytes = 100

// Service nhận yêu cầu tra cứu và đăng ký webhook.
type Service struct {
	cfg   configs.Config
	store storage.Store
	log   *slog.Logger
	now   func() time.Time
}

// NewService tạo Service.
func NewService(cfg configs.Config, store storage.Store, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: store, log: log.With("component", "lookup"), now: time.Now}
}

// Result là kết quả của một key.
type Result struct {
	Reference string
	RequestID string
	Status    string
	// Async: true = chưa có kết quả, sẽ gửi qua webhook; false = đã chốt (VALIDATED/FAILED), trả luôn.
	Async    bool
	Snapshot json.RawMessage
	Error    string
}

func (s *Service) loc() *time.Location { return s.cfg.Lookup.Location }

// ParseDate đọc ngày archive: "YYYY-MM-DD", hoặc timestamp RFC 3339 (đổi về ngày theo múi giờ cấu hình).
func (s *Service) ParseDate(v string) (time.Time, error) {
	if t, err := time.Parse(time.DateOnly, v); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return storage.Date(t.In(s.loc())), nil
	}
	return time.Time{}, fmt.Errorf("%w: date %q must be YYYY-MM-DD or an RFC 3339 timestamp", ErrInvalid, v)
}

// Submit nhận một lần tra: kiểm namespace, ngày, key; key đã có kết quả trả luôn, key mới tạo PENDING (trong
// hạn mức tháng). Trả một Result mỗi key (key trùng trong request gộp lại, giữ thứ tự xuất hiện đầu).
func (s *Service) Submit(ctx context.Context, namespace, date string, refs []string) ([]Result, error) {
	ns, ok := s.cfg.Namespace(namespace)
	if !ok {
		return nil, fmt.Errorf("namespace %q: %w", namespace, storage.ErrNotFound)
	}
	day, err := s.ParseDate(date)
	if err != nil {
		return nil, err
	}
	now := s.now()
	today := storage.Date(now.In(s.loc()))
	if day.Before(ns.Start) || day.After(today) {
		return nil, fmt.Errorf("%w: date %s is outside the archive range [%s, %s]", ErrInvalid,
			day.Format(time.DateOnly), ns.Start.Format(time.DateOnly), today.Format(time.DateOnly))
	}
	keys, err := normalizeKeys(refs)
	if err != nil {
		return nil, err
	}
	reqs, err := s.store.SubmitLookup(ctx, namespace, day, keys, monthStart(now, s.loc()), now)
	if err != nil {
		return nil, err
	}
	out := make([]Result, len(reqs))
	created := 0
	for i, r := range reqs {
		out[i] = toResult(r)
		if r.New {
			created++
		}
	}
	s.log.InfoContext(ctx, "lookup submitted", "namespace", namespace, "date", day.Format(time.DateOnly),
		"keys", len(keys), "new", created)
	return out, nil
}

func toResult(r storage.Request) Result {
	return Result{Reference: r.Key, RequestID: r.ID, Status: r.Status, Async: r.Status == storage.StatusPending,
		Snapshot: r.Snapshot, Error: r.Error}
}

func normalizeKeys(refs []string) ([]string, error) {
	if len(refs) == 0 || len(refs) > MaxReferences {
		return nil, fmt.Errorf("%w: references must have 1-%d keys", ErrInvalid, MaxReferences)
	}
	seen := make(map[string]bool, len(refs))
	keys := make([]string, 0, len(refs))
	for _, k := range refs {
		if k == "" || len(k) > maxKeyBytes || !utf8.ValidString(k) {
			return nil, fmt.Errorf("%w: reference %q must be a UTF-8 string of 1-%d bytes", ErrInvalid, k, maxKeyBytes)
		}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys, nil
}

// monthStart trả 00:00 ngày đầu tháng (theo múi giờ cấu hình) của now.
func monthStart(now time.Time, loc *time.Location) time.Time {
	t := now.In(loc)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
}

// Get trả một yêu cầu.
func (s *Service) Get(ctx context.Context, id string) (storage.Request, error) {
	return s.store.GetRequest(ctx, id)
}

// RegisterWebhook đăng ký (hoặc bật/tắt) URL nhận kết quả của namespace.
func (s *Service) RegisterWebhook(ctx context.Context, namespace, raw string, active bool) (storage.Webhook, error) {
	if _, ok := s.cfg.Namespace(namespace); !ok {
		return storage.Webhook{}, fmt.Errorf("namespace %q: %w", namespace, storage.ErrNotFound)
	}
	if u, err := url.Parse(raw); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 1000 {
		return storage.Webhook{}, fmt.Errorf("%w: url %q must be http(s)://host/... with at most 1000 characters", ErrInvalid, raw)
	}
	w, err := s.store.UpsertWebhook(ctx, namespace, raw, active, s.now())
	if err == nil {
		s.log.InfoContext(ctx, "webhook registered", "namespace", namespace, "url", raw, "active", active, "id", w.ID)
	}
	return w, err
}
