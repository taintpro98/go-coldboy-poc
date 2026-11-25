// Package httpapi chứa handler HTTP, middleware và DTO của ColdBoy. Đăng ký route ở routes/.
//
// Chú thích @Summary/@Router trên mỗi handler là nguồn sinh Swagger (go generate ./cmd/coldboy).
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	"coldboy/configs"
	"coldboy/internal/lookup"
	"coldboy/internal/source"
	"coldboy/internal/storage"
)

// Pinger kiểm một kết nối (Oracle nguồn).
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler cài đặt các endpoint.
type Handler struct {
	svc     *lookup.Service
	store   storage.Store
	source  Pinger // nil khi luồng dump tắt (không cần Oracle nguồn)
	nasRoot string
	log     *slog.Logger
}

// NewHandler tạo Handler.
func NewHandler(svc *lookup.Service, store storage.Store, src *source.Source, cfg configs.Config, log *slog.Logger) *Handler {
	h := &Handler{svc: svc, store: store, nasRoot: cfg.Archive.Root, log: log.With("component", "httpapi")}
	if cfg.Dump.Enabled {
		h.source = src
	}
	return h
}

// fail ghi lỗi theo loại: sai yêu cầu 400, không thấy 404, vượt hạn mức 429, còn lại 500 (ghi log, không lộ chi tiết).
func (h *Handler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, lookup.ErrInvalid):
		c.JSON(http.StatusBadRequest, ErrorResponse{Code: "INVALID_REQUEST", Message: err.Error()})
	case errors.Is(err, storage.ErrNotFound):
		c.JSON(http.StatusNotFound, ErrorResponse{Code: "NOT_FOUND", Message: err.Error()})
	case errors.Is(err, storage.ErrQuotaExceeded):
		c.JSON(http.StatusTooManyRequests, ErrorResponse{Code: "QUOTA_EXCEEDED", Message: err.Error()})
	default:
		h.log.ErrorContext(c.Request.Context(), "lỗi xử lý request", "path", c.FullPath(), "err", err)
		c.JSON(http.StatusInternalServerError, ErrorResponse{Code: "INTERNAL", Message: "lỗi hệ thống"})
	}
}

func badRequest(c *gin.Context, err error) {
	c.JSON(http.StatusBadRequest, ErrorResponse{Code: "INVALID_REQUEST", Message: err.Error()})
}

func snapshotOrNull(v json.RawMessage) json.RawMessage {
	if v == nil {
		return json.RawMessage("null")
	}
	return v
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// Health godoc
//
//	@Summary	Tình trạng service
//	@Description	Kiểm DB của ColdBoy, Oracle nguồn (khi luồng dump bật) và thư mục archive trên NAS.
//	@Description	Lỗi bất kỳ trả 503.
//	@Tags		system
//	@Produce	json
//	@Success	200	{object}	HealthResponse
//	@Failure	503	{object}	HealthResponse
//	@Router		/health [get]
func (h *Handler) Health(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	checks := map[string]string{"database": "ok", "nas": "ok"}
	status, code := "ok", http.StatusOK
	if err := h.store.Ping(ctx); err != nil {
		checks["database"] = err.Error()
		status, code = "degraded", http.StatusServiceUnavailable
	}
	if h.source != nil {
		checks["source"] = "ok"
		if err := h.source.Ping(ctx); err != nil {
			checks["source"] = err.Error()
			status, code = "degraded", http.StatusServiceUnavailable
		}
	}
	if info, err := os.Stat(h.nasRoot); err != nil || !info.IsDir() {
		checks["nas"] = "thư mục archive.root không truy cập được"
		status, code = "degraded", http.StatusServiceUnavailable
	}
	c.JSON(code, HealthResponse{Status: status, Checks: checks})
}

// Lookup godoc
//
//	@Summary	Tra cứu batch (async)
//	@Description	Tối đa 1000 key của một ngày. Key đã có kết quả trả async=false kèm snapshot (hoặc error); key mới
//	@Description	ghi PENDING, trả async=true, kết quả gửi sau qua webhook của namespace (hoặc GET /v1/requests/{id}).
//	@Description	Gửi lại cùng key + ngày không tạo yêu cầu mới, không tính hạn mức. Vượt hạn mức tháng trả 429,
//	@Description	không ghi yêu cầu nào.
//	@Tags		records
//	@Accept		json
//	@Produce	json
//	@Param		body	body		LookupRequest	true	"Namespace, ngày và danh sách key"
//	@Success	200		{object}	LookupResponse
//	@Failure	400		{object}	ErrorResponse
//	@Failure	404		{object}	ErrorResponse	"namespace không tồn tại"
//	@Failure	429		{object}	ErrorResponse	"vượt hạn mức tháng"
//	@Router		/v1/records:lookup [post]
func (h *Handler) Lookup(c *gin.Context) {
	var req LookupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, err)
		return
	}
	results, err := h.svc.Submit(c.Request.Context(), req.Namespace, req.Date, req.References)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := LookupResponse{Results: make([]LookupResult, len(results))}
	for i, r := range results {
		out.Results[i] = LookupResult{Reference: r.Reference, Async: r.Async, RequestID: r.RequestID, Status: r.Status,
			Snapshot: snapshotOrNull(r.Snapshot), Error: r.Error}
	}
	c.JSON(http.StatusOK, out)
}

// GetRequest godoc
//
//	@Summary	Lấy kết quả một yêu cầu
//	@Description	Dự phòng khi webhook không tới: trạng thái PENDING / VALIDATED / FAILED và snapshot khi có.
//	@Tags		records
//	@Produce	json
//	@Param		requestId	path		string	true	"ID yêu cầu"
//	@Success	200			{object}	RequestStatus
//	@Failure	404			{object}	ErrorResponse
//	@Router		/v1/requests/{requestId} [get]
func (h *Handler) GetRequest(c *gin.Context) {
	r, err := h.svc.Get(c.Request.Context(), c.Param("requestId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, RequestStatus{RequestID: r.ID, Namespace: r.Namespace, Reference: r.Key,
		Date: r.Date.Format(time.DateOnly), Status: r.Status, Snapshot: snapshotOrNull(r.Snapshot), Error: r.Error,
		RetryCount: r.RetryCount, CreatedAt: fmtTime(r.CreatedAt), UpdatedAt: fmtTime(r.UpdatedAt)})
}

// RegisterWebhook godoc
//
//	@Summary	Đăng ký webhook (admin)
//	@Description	Đăng ký URL nhận kết quả của namespace; đăng ký lại cùng URL thì cập nhật (active=false để tắt).
//	@Description	Một namespace có thể có nhiều webhook; mỗi kết quả được gửi tới mọi webhook đang bật.
//	@Tags		admin
//	@Accept		json
//	@Produce	json
//	@Param		body	body		RegisterWebhookRequest	true	"Namespace và URL"
//	@Success	200		{object}	Webhook
//	@Failure	400		{object}	ErrorResponse
//	@Failure	404		{object}	ErrorResponse	"namespace không tồn tại"
//	@Router		/v1/admin/webhooks [post]
func (h *Handler) RegisterWebhook(c *gin.Context) {
	var req RegisterWebhookRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, err)
		return
	}
	active := req.Active == nil || *req.Active
	w, err := h.svc.RegisterWebhook(c.Request.Context(), req.Namespace, req.URL, active)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, Webhook{ID: w.ID, Namespace: w.Namespace, URL: w.URL, Active: w.Active})
}
