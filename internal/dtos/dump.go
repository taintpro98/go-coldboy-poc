package dtos

// TriggerDumpResponse là response của POST /v1/admin/dump.
type TriggerDumpResponse struct {
	Status string `json:"status" enums:"started" example:"started"`
}

// StopDumpResponse là response của DELETE /v1/admin/dump.
type StopDumpResponse struct {
	Status string `json:"status" enums:"stopping" example:"stopping"`
}
