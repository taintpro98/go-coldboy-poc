package dtos

import "encoding/json"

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
