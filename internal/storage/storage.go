// Package storage đọc/ghi các bảng của ColdBoy (COLD_NAMESPACE, COLD_ARCHIVE, COLD_ARCHIVE_REQUEST,
// COLD_WEBHOOK, COLD_WEBHOOK_DELIVERY) qua interface Store.
//
// Một cài đặt SQL dùng chung (SQLStore) chạy trên cả Oracle và SQLite; khác biệt cú pháp nằm trong Dialect, do
// storage/oracle và storage/sqlite cung cấp. Ngày và thời điểm truyền qua driver dưới dạng chuỗi (Oracle đổi
// bằng TO_DATE/TO_TIMESTAMP), không phụ thuộc cách driver xử lý múi giờ. Mọi thời điểm lưu theo UTC; ngày là
// ngày lịch (time.Time 00:00 UTC).
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var (
	// ErrNotFound: không có bản ghi (namespace, archive, yêu cầu...).
	ErrNotFound = errors.New("không tìm thấy")
	// ErrQuotaExceeded: tra vượt hạn mức tháng của namespace.
	ErrQuotaExceeded = errors.New("vượt hạn mức tra cứu trong tháng")
)

// Trạng thái yêu cầu tra cứu.
const (
	StatusPending   = "PENDING"
	StatusValidated = "VALIDATED"
	StatusFailed    = "FAILED"
)

// Trạng thái một lần gửi webhook.
const (
	DeliveryPending = "PENDING"
	DeliverySent    = "SENT"
	DeliveryFailed  = "FAILED"
)

// Namespace là phạm vi dữ liệu + hạn mức tra cứu.
type Namespace struct {
	Name               string
	Description        string
	QueryLimitPerMonth int
	CreatedAt          time.Time
}

// Archive là một dòng catalog: archive của một ngày thuộc một namespace.
type Archive struct {
	Namespace string
	Date      time.Time // ngày lịch
	Path      string
	Records   int64
	Checksum  string // định dạng sha256sum
	SizeBytes int64
	Status    string // ARCHIVED
	CreatedAt time.Time
}

// Request là một yêu cầu tra cứu một key.
type Request struct {
	ID            string
	Namespace     string
	Key           string
	Date          time.Time // ngày lịch
	Status        string
	RetryCount    int
	Snapshot      json.RawMessage // nil khi chưa có
	Error         string
	NextAttemptAt time.Time // zero = xử lý ngay
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// New: vừa được tạo bởi SubmitLookup (không lưu DB).
	New bool
}

// Webhook là URL nhận kết quả của namespace.
type Webhook struct {
	ID        string
	Namespace string
	URL       string
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Delivery là một lần gửi kết quả của một yêu cầu tới một webhook, kèm dữ liệu cần gửi.
type Delivery struct {
	RequestID string
	WebhookID string
	URL       string
	Attempts  int
	Request   Request
}

// Store là mọi thao tác DB của ColdBoy. An toàn khi dùng đồng thời.
type Store interface {
	// Ping kiểm kết nối DB.
	Ping(ctx context.Context) error

	// UpsertNamespace tạo hoặc cập nhật mô tả + hạn mức (đồng bộ từ cấu hình lúc khởi động).
	UpsertNamespace(ctx context.Context, ns Namespace, now time.Time) error
	GetNamespace(ctx context.Context, name string) (Namespace, error)

	// ArchivedDates trả các ngày trong [from, to] đã có trong catalog.
	ArchivedDates(ctx context.Context, namespace string, from, to time.Time) ([]time.Time, error)
	GetArchive(ctx context.Context, namespace string, date time.Time) (Archive, error)
	// InsertArchive ghi catalog sau khi archive đã hoàn chỉnh trên NAS.
	InsertArchive(ctx context.Context, a Archive) error

	// SubmitLookup, trong một transaction có khoá theo namespace: tìm yêu cầu đã có của từng key; key chưa có
	// thì kiểm hạn mức (số yêu cầu tạo từ monthStart + số key mới <= hạn mức, nếu không trả ErrQuotaExceeded,
	// không ghi gì) rồi tạo PENDING. Trả một Request mỗi key, cùng thứ tự. keys không được trùng nhau.
	SubmitLookup(ctx context.Context, namespace string, date time.Time, keys []string, monthStart, now time.Time) ([]Request, error)
	GetRequest(ctx context.Context, id string) (Request, error)
	// DuePending trả tối đa limit yêu cầu PENDING đến hạn xử lý, sắp theo namespace, ngày, key.
	DuePending(ctx context.Context, now time.Time, limit int) ([]Request, error)
	// CompleteRequest chốt yêu cầu PENDING (VALIDATED hoặc FAILED) và tạo lượt gửi cho mọi webhook đang bật
	// của namespace, trong cùng transaction. Yêu cầu không còn PENDING thì không làm gì.
	CompleteRequest(ctx context.Context, id, status string, snapshot json.RawMessage, errMsg string, now time.Time) error
	// DeferRequest hoãn yêu cầu tới next; addRetry: cộng 1 vào RETRY_COUNT (lỗi), 0 (chỉ chờ).
	DeferRequest(ctx context.Context, id string, addRetry int, errMsg string, next, now time.Time) error

	// UpsertWebhook đăng ký (hoặc bật/tắt lại) URL cho namespace; namespace phải tồn tại.
	UpsertWebhook(ctx context.Context, namespace, url string, active bool, now time.Time) (Webhook, error)
	// DueDeliveries trả tối đa limit lượt gửi PENDING đến hạn, của webhook đang bật.
	DueDeliveries(ctx context.Context, now time.Time, limit int) ([]Delivery, error)
	// UpdateDelivery ghi kết quả một lượt gửi.
	UpdateDelivery(ctx context.Context, requestID, webhookID, status string, attempts int, next time.Time, lastErr string, now time.Time) error
}

// Date trả ngày lịch của t (theo múi giờ của t) dưới dạng 00:00 UTC.
func Date(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
