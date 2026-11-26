// Package httpapi chứa handler HTTP, middleware của ColdBoy. Đăng ký route ở routes/.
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
	"coldboy/internal/dtos"
	"coldboy/internal/dump"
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

	dump        *dump.Service
	dumpEnabled bool
	dumpTimeout time.Duration
}

// NewHandler tạo Handler.
func NewHandler(svc *lookup.Service, store storage.Store, src *source.Source, dumpSvc *dump.Service, cfg configs.Config, log *slog.Logger) *Handler {
	h := &Handler{svc: svc, store: store, nasRoot: cfg.Archive.Root, log: log.With("component", "httpapi"),
		dump: dumpSvc, dumpEnabled: cfg.Dump.Enabled, dumpTimeout: cfg.Dump.Timeout}
	if cfg.Dump.Enabled {
		h.source = src
	}
	return h
}

// fail ghi lỗi theo loại: sai yêu cầu 400, không thấy 404, vượt hạn mức 429, còn lại 500 (ghi log, không lộ chi tiết).
func (h *Handler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, lookup.ErrInvalid):
		c.JSON(http.StatusBadRequest, dtos.ErrorResponse{Code: "INVALID_REQUEST", Message: err.Error()})
	case errors.Is(err, storage.ErrNotFound):
		c.JSON(http.StatusNotFound, dtos.ErrorResponse{Code: "NOT_FOUND", Message: err.Error()})
	case errors.Is(err, storage.ErrQuotaExceeded):
		c.JSON(http.StatusTooManyRequests, dtos.ErrorResponse{Code: "QUOTA_EXCEEDED", Message: err.Error()})
	default:
		h.log.ErrorContext(c.Request.Context(), "request failed", "path", c.FullPath(), "err", err)
		c.JSON(http.StatusInternalServerError, dtos.ErrorResponse{Code: "INTERNAL", Message: "internal error"})
	}
}

func badRequest(c *gin.Context, err error) {
	c.JSON(http.StatusBadRequest, dtos.ErrorResponse{Code: "INVALID_REQUEST", Message: err.Error()})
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
//	@Success	200	{object}	dtos.HealthResponse
//	@Failure	503	{object}	dtos.HealthResponse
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
		checks["nas"] = "archive.root directory is not accessible"
		status, code = "degraded", http.StatusServiceUnavailable
	}
	c.JSON(code, dtos.HealthResponse{Status: status, Checks: checks})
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
//	@Param		body	body		dtos.LookupRequest	true	"Namespace, ngày và danh sách key"
//	@Success	200		{object}	dtos.LookupResponse
//	@Failure	400		{object}	dtos.ErrorResponse
//	@Failure	404		{object}	dtos.ErrorResponse	"namespace không tồn tại"
//	@Failure	429		{object}	dtos.ErrorResponse	"vượt hạn mức tháng"
//	@Router		/v1/records:lookup [post]
func (h *Handler) Lookup(c *gin.Context) {
	var req dtos.LookupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, err)
		return
	}
	results, err := h.svc.Submit(c.Request.Context(), req.Namespace, req.Date, req.References)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := dtos.LookupResponse{Results: make([]dtos.LookupResult, len(results))}
	for i, r := range results {
		out.Results[i] = dtos.LookupResult{Reference: r.Reference, Async: r.Async, RequestID: r.RequestID, Status: r.Status,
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
//	@Success	200			{object}	dtos.RequestStatus
//	@Failure	404			{object}	dtos.ErrorResponse
//	@Router		/v1/requests/{requestId} [get]
func (h *Handler) GetRequest(c *gin.Context) {
	r, err := h.svc.Get(c.Request.Context(), c.Param("requestId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, dtos.RequestStatus{RequestID: r.ID, Namespace: r.Namespace, Reference: r.Key,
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
//	@Param		body	body		dtos.RegisterWebhookRequest	true	"Namespace và URL"
//	@Success	200		{object}	dtos.Webhook
//	@Failure	400		{object}	dtos.ErrorResponse
//	@Failure	404		{object}	dtos.ErrorResponse	"namespace không tồn tại"
//	@Security		AdminBasicAuth
//	@Router		/v1/admin/webhooks [post]
func (h *Handler) RegisterWebhook(c *gin.Context) {
	var req dtos.RegisterWebhookRequest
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
	c.JSON(http.StatusOK, dtos.Webhook{ID: w.ID, Namespace: w.Namespace, URL: w.URL, Active: w.Active})
}

// StopDump godoc
//
//	@Summary		Dừng luồng dump (admin)
//	@Description	Yêu cầu lượt dump đang chạy (do lịch hay API) dừng êm: không bắt đầu ngày mới, ngày đang dump được chạy nốt (tối đa dump.grace) rồi lượt kết thúc.
//	@Description	Trả 202 ngay, không chờ dừng xong; theo dõi qua log. Không có lượt nào đang chạy trả 409 DUMP_NOT_RUNNING.
//	@Tags			admin
//	@Produce		json
//	@Success		202	{object}	dtos.StopDumpResponse
//	@Failure		409	{object}	dtos.ErrorResponse
//	@Security		AdminBasicAuth
//	@Router			/v1/admin/dump [delete]
func (h *Handler) StopDump(c *gin.Context) {
	if !h.dumpEnabled {
		c.JSON(http.StatusConflict, dtos.ErrorResponse{Code: "DUMP_DISABLED", Message: "dump flow is disabled on this instance"})
		return
	}
	if err := h.dump.Stop(); err != nil {
		if errors.Is(err, dump.ErrNotRunning) {
			c.JSON(http.StatusConflict, dtos.ErrorResponse{Code: "DUMP_NOT_RUNNING", Message: err.Error()})
			return
		}
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, dtos.StopDumpResponse{Status: "stopping"})
}

// TriggerDump godoc
//
//	@Summary		Chạy luồng dump ngay (admin)
//	@Description	Kích hoạt một lượt dump như lịch: mọi namespace, mọi ngày còn thiếu (tối đa max_days_per_run). Chạy ở nền, trả 202 ngay; kết quả xem log.
//	@Description	Chỉ một lượt chạy tại một thời điểm (single writer): đang chạy (kể cả do lịch) thì trả 409 DUMP_RUNNING.
//	@Description	Instance không bật luồng dump (dump.enabled=false) trả 409 DUMP_DISABLED.
//	@Tags			admin
//	@Produce		json
//	@Success		202	{object}	dtos.TriggerDumpResponse
//	@Failure		409	{object}	dtos.ErrorResponse
//	@Security		AdminBasicAuth
//	@Router			/v1/admin/dump [post]
func (h *Handler) TriggerDump(c *gin.Context) {
	if !h.dumpEnabled {
		c.JSON(http.StatusConflict, dtos.ErrorResponse{Code: "DUMP_DISABLED", Message: "dump flow is disabled on this instance"})
		return
	}
	if err := h.dump.Trigger(h.dumpTimeout); err != nil {
		if errors.Is(err, dump.ErrBusy) {
			c.JSON(http.StatusConflict, dtos.ErrorResponse{Code: "DUMP_RUNNING", Message: err.Error()})
			return
		}
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, dtos.TriggerDumpResponse{Status: "started"})
}
