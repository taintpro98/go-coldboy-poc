package httpapi

import "encoding/json"

// LookupRequest là body của POST /v1/records:lookup.
type LookupRequest struct {
	Namespace string `json:"namespace" binding:"required" example:"ms-pp-ibft2"`
	// Date: ngày archive "YYYY-MM-DD", hoặc timestamp RFC 3339 (ColdBoy tự đổi về ngày theo múi giờ cấu hình).
	Date       string   `json:"date" binding:"required" example:"2025-05-01"`
	References []string `json:"references" binding:"required,min=1,max=1000,dive,required" example:"R1,R2"`
}

// LookupResult là kết quả của một key.
type LookupResult struct {
	Reference string `json:"reference" example:"R1"`
	// Async: true = chưa có kết quả (PENDING), sẽ gửi qua webhook; false = đã chốt, kết quả nằm ở đây.
	Async     bool   `json:"async" example:"false"`
	RequestID string `json:"requestId" example:"019a8f6e-8a1f-7f63-9d3c-2a4b1f0e7c11"`
	Status    string `json:"status" enums:"PENDING,VALIDATED,FAILED" example:"VALIDATED"`
	// Snapshot: mảng các bản ghi có key này trong ngày (thường một phần tử), mỗi bản ghi đủ mọi cột của bảng
	// nguồn. null khi chưa có hoặc FAILED.
	Snapshot json.RawMessage `json:"snapshot" swaggertype:"array,object"`
	// Error: lý do FAILED (NOT_FOUND: ngày đó không có key; ARCHIVE_ERROR: đọc archive lỗi).
	Error string `json:"error,omitempty" example:""`
}

// LookupResponse là response của POST /v1/records:lookup, một phần tử mỗi key (key trùng gộp lại).
type LookupResponse struct {
	Results []LookupResult `json:"results"`
}

// RequestStatus là response của GET /v1/requests/{requestId}.
type RequestStatus struct {
	RequestID  string          `json:"requestId" example:"019a8f6e-8a1f-7f63-9d3c-2a4b1f0e7c11"`
	Namespace  string          `json:"namespace" example:"ms-pp-ibft2"`
	Reference  string          `json:"reference" example:"R2"`
	Date       string          `json:"date" example:"2025-05-01"`
	Status     string          `json:"status" enums:"PENDING,VALIDATED,FAILED" example:"VALIDATED"`
	Snapshot   json.RawMessage `json:"snapshot" swaggertype:"array,object"`
	Error      string          `json:"error,omitempty" example:""`
	RetryCount int             `json:"retryCount" example:"0"`
	CreatedAt  string          `json:"createdAt" example:"2025-06-10T08:30:15.123Z"`
	UpdatedAt  string          `json:"updatedAt" example:"2025-06-10T08:30:20.456Z"`
}

// WebhookCallback là body ColdBoy POST tới webhook của client, một bản ghi mỗi lần gửi
// (header X-ColdBoy-Request-Id, X-ColdBoy-Attempt). Trả 2xx là nhận; khác 2xx thì ColdBoy gửi lại có backoff.
type WebhookCallback struct {
	RequestID string          `json:"requestId" example:"019a8f6e-8a1f-7f63-9d3c-2a4b1f0e7c11"`
	Namespace string          `json:"namespace" example:"ms-pp-ibft2"`
	Reference string          `json:"reference" example:"R2"`
	Date      string          `json:"date" example:"2025-05-01"`
	Status    string          `json:"status" enums:"VALIDATED,FAILED" example:"VALIDATED"`
	Snapshot  json.RawMessage `json:"snapshot" swaggertype:"array,object"`
	Error     string          `json:"error,omitempty" example:""`
}

// RegisterWebhookRequest là body của POST /v1/admin/webhooks.
type RegisterWebhookRequest struct {
	Namespace string `json:"namespace" binding:"required" example:"ms-pp-ibft2"`
	URL       string `json:"url" binding:"required,url" example:"https://client.example.com/coldboy/callback"`
	// Active: false để tắt webhook đã đăng ký (mặc định true).
	Active *bool `json:"active,omitempty" example:"true"`
}

// Webhook là webhook đã đăng ký.
type Webhook struct {
	ID        string `json:"id" example:"019a8f6e-1d3b-7e6a-9f7c-8b0d2e4a6c13"`
	Namespace string `json:"namespace" example:"ms-pp-ibft2"`
	URL       string `json:"url" example:"https://client.example.com/coldboy/callback"`
	Active    bool   `json:"active" example:"true"`
}

// HealthResponse là response của GET /health.
type HealthResponse struct {
	Status string            `json:"status" enums:"ok,degraded" example:"ok"`
	Checks map[string]string `json:"checks,omitempty"`
}

// ErrorResponse là body chung khi lỗi.
type ErrorResponse struct {
	Code    string `json:"code" example:"INVALID_REQUEST"`
	Message string `json:"message" example:"invalid request: references must have 1-1000 keys"`
}
