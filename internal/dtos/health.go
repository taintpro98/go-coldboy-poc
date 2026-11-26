package dtos

// HealthResponse là response của GET /health.
type HealthResponse struct {
	Status string            `json:"status" enums:"ok,degraded" example:"ok"`
	Checks map[string]string `json:"checks,omitempty"`
}
