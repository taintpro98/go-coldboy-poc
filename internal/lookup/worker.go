package lookup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"coldboy/configs"
	"coldboy/internal/archive"
	"coldboy/internal/storage"
)

// Mã lỗi ghi vào ERROR_MESSAGE.
const (
	ErrCodeNotFound     = "NOT_FOUND"         // archive của ngày không có key này
	ErrCodeArchive      = "ARCHIVE_ERROR"     // đọc archive lỗi quá số lần cho phép
	ErrCodeArchiveWait  = "ARCHIVE_NOT_READY" // ngày chưa được dump, đang chờ
	maxBackoff          = time.Hour
	webhookConcurrency  = 8
	maxResponseBodySize = 4 << 10
)

// Worker xử lý một lượt: chốt các yêu cầu PENDING đến hạn rồi gửi webhook đến hạn.
type Worker struct {
	cfg    configs.Config
	store  storage.Store
	reader *archive.Reader
	client *http.Client
	log    *slog.Logger
	now    func() time.Time
}

// NewWorker tạo Worker.
func NewWorker(cfg configs.Config, store storage.Store, reader *archive.Reader, log *slog.Logger) *Worker {
	return &Worker{cfg: cfg, store: store, reader: reader, log: log.With("component", "lookup"), now: time.Now,
		client: &http.Client{Timeout: cfg.Webhook.Timeout}}
}

// Run xử lý một lượt. Dừng sớm khi ctx bị huỷ; việc chưa làm vẫn PENDING cho lượt sau.
func (w *Worker) Run(ctx context.Context) error {
	return errors.Join(w.processRequests(ctx), w.deliverWebhooks(ctx))
}

// ---- chốt yêu cầu ----

func (w *Worker) processRequests(ctx context.Context) error {
	reqs, err := w.store.DuePending(ctx, w.now(), w.cfg.Lookup.BatchSize)
	if err != nil {
		return fmt.Errorf("fetch PENDING requests: %w", err)
	}
	var errs []error
	// DuePending đã sắp theo (namespace, ngày): mỗi nhóm liên tiếp là một archive, mở một lần, MultiGet một lần.
	for start := 0; start < len(reqs); {
		end := start
		for end < len(reqs) && reqs[end].Namespace == reqs[start].Namespace && reqs[end].Date.Equal(reqs[start].Date) {
			end++
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.processGroup(ctx, reqs[start:end]); err != nil {
			errs = append(errs, err)
		}
		start = end
	}
	return errors.Join(errs...)
}

func (w *Worker) processGroup(ctx context.Context, group []storage.Request) error {
	ns, day := group[0].Namespace, group[0].Date
	now := w.now()
	arc, err := w.store.GetArchive(ctx, ns, day)
	if errors.Is(err, storage.ErrNotFound) {
		// Ngày chưa được dump: chờ, không tính là lỗi.
		next := now.Add(w.cfg.Lookup.WaitBackoff)
		var errs []error
		for _, r := range group {
			errs = append(errs, w.store.DeferRequest(ctx, r.ID, 0, ErrCodeArchiveWait, next, now))
		}
		return errors.Join(errs...)
	}
	if err != nil {
		return fmt.Errorf("catalog %s %s: %w", ns, day.Format(time.DateOnly), err)
	}

	values, err := w.read(arc.Path, group)
	if err != nil {
		w.log.WarnContext(ctx, "archive read failed", "namespace", ns, "day", day.Format(time.DateOnly), "path", arc.Path, "err", err)
		return w.retryGroup(ctx, group, err, now)
	}
	var errs []error
	validated := 0
	for i, r := range group {
		if values[i] == nil {
			errs = append(errs, w.store.CompleteRequest(ctx, r.ID, storage.StatusFailed, nil, ErrCodeNotFound, now))
			continue
		}
		errs = append(errs, w.store.CompleteRequest(ctx, r.ID, storage.StatusValidated, values[i], "", now))
		validated++
	}
	w.log.InfoContext(ctx, "archive looked up", "namespace", ns, "day", day.Format(time.DateOnly),
		"keys", len(group), "found", validated)
	return errors.Join(errs...)
}

// read mở archive (chỉ đọc) và tra mọi key của nhóm một lần.
func (w *Worker) read(path string, group []storage.Request) ([][]byte, error) {
	db, err := w.reader.Open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	keys := make([][]byte, len(group))
	for i, r := range group {
		keys[i] = []byte(r.Key)
	}
	return db.MultiGet(keys)
}

// retryGroup: đọc archive lỗi (NAS, file hỏng...). Thử lại có backoff; quá max_retries thì FAILED.
func (w *Worker) retryGroup(ctx context.Context, group []storage.Request, cause error, now time.Time) error {
	var errs []error
	for _, r := range group {
		if r.RetryCount+1 >= w.cfg.Lookup.MaxRetries {
			errs = append(errs, w.store.CompleteRequest(ctx, r.ID, storage.StatusFailed, nil,
				ErrCodeArchive+": "+cause.Error(), now))
			continue
		}
		next := now.Add(backoff(w.cfg.Lookup.RetryBackoff, r.RetryCount))
		errs = append(errs, w.store.DeferRequest(ctx, r.ID, 1, ErrCodeArchive+": "+cause.Error(), next, now))
	}
	return errors.Join(errs...)
}

// backoff trả base * 2^n, tối đa maxBackoff.
func backoff(base time.Duration, n int) time.Duration {
	d := base
	for range n {
		d *= 2
		if d >= maxBackoff {
			return maxBackoff
		}
	}
	return d
}

// ---- gửi webhook ----

// Callback là body ColdBoy POST tới webhook: một bản ghi mỗi lần gửi.
type Callback struct {
	RequestID string          `json:"requestId"`
	Namespace string          `json:"namespace"`
	Reference string          `json:"reference"`
	Date      string          `json:"date"`
	Status    string          `json:"status"`
	Snapshot  json.RawMessage `json:"snapshot"`
	Error     string          `json:"error,omitempty"`
}

// CallbackOf dựng body webhook từ yêu cầu đã chốt.
func CallbackOf(r storage.Request) Callback {
	snap := r.Snapshot
	if snap == nil {
		snap = json.RawMessage("null")
	}
	return Callback{RequestID: r.ID, Namespace: r.Namespace, Reference: r.Key, Date: r.Date.Format(time.DateOnly),
		Status: r.Status, Snapshot: snap, Error: r.Error}
}

func (w *Worker) deliverWebhooks(ctx context.Context) error {
	ds, err := w.store.DueDeliveries(ctx, w.now(), w.cfg.Webhook.BatchSize)
	if err != nil {
		return fmt.Errorf("fetch webhook deliveries: %w", err)
	}
	var mu sync.Mutex
	var errs []error
	sem := make(chan struct{}, webhookConcurrency)
	var wg sync.WaitGroup
	for _, d := range ds {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			if err := w.deliver(ctx, d); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// deliver gửi một lượt và ghi kết quả: 2xx là SENT; lỗi thì thử lại có backoff, quá max_attempts thì FAILED.
func (w *Worker) deliver(ctx context.Context, d storage.Delivery) error {
	sendErr := w.post(ctx, d)
	now := w.now()
	attempts := d.Attempts + 1
	switch {
	case sendErr == nil:
		return w.store.UpdateDelivery(ctx, d.RequestID, d.WebhookID, storage.DeliverySent, attempts, now, "", now)
	case attempts >= w.cfg.Webhook.MaxAttempts:
		w.log.WarnContext(ctx, "webhook delivery failed, giving up", "url", d.URL, "request_id", d.RequestID,
			"attempts", attempts, "err", sendErr)
		return w.store.UpdateDelivery(ctx, d.RequestID, d.WebhookID, storage.DeliveryFailed, attempts, now, sendErr.Error(), now)
	default:
		next := now.Add(backoff(w.cfg.Webhook.Backoff, d.Attempts))
		w.log.WarnContext(ctx, "webhook delivery failed, will retry", "url", d.URL, "request_id", d.RequestID,
			"attempt", attempts, "max_attempts", w.cfg.Webhook.MaxAttempts, "next_attempt", next.UTC().Format(time.RFC3339), "err", sendErr)
		return w.store.UpdateDelivery(ctx, d.RequestID, d.WebhookID, storage.DeliveryPending, attempts, next, sendErr.Error(), now)
	}
}

func (w *Worker) post(ctx context.Context, d storage.Delivery) error {
	body, err := json.Marshal(CallbackOf(d.Request))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "coldboy")
	req.Header.Set("X-ColdBoy-Request-Id", d.RequestID)
	req.Header.Set("X-ColdBoy-Attempt", fmt.Sprint(d.Attempts+1))
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBodySize))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}
