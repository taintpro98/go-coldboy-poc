package dtos

// ErrorResponse là body chung khi lỗi.
type ErrorResponse struct {
	Code    string `json:"code" example:"INVALID_REQUEST"`
	Message string `json:"message" example:"invalid request: references must have 1-1000 keys"`
}
