// Package routes khai báo toàn bộ route HTTP của ColdBoy trên gin, tách khỏi phần cài đặt handler.
package routes

import (
	"net/http"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// Handlers là các endpoint mà routes cần; internal/httpapi.Handler cài đặt.
type Handlers interface {
	Health(*gin.Context)
	Lookup(*gin.Context)
	GetRequest(*gin.Context)
	RegisterWebhook(*gin.Context)
	TriggerDump(*gin.Context)
	StopDump(*gin.Context)
}

// Options cấu hình middleware theo nhóm route.
type Options struct {
	// ClientAuth chạy trước mọi route /v1 (xác thực client). Trống = không kiểm (chỉ dùng khi dev).
	ClientAuth []gin.HandlerFunc
	// AdminAuth chạy thêm trước route /v1/admin (tách quyền admin).
	AdminAuth []gin.HandlerFunc
	// Swagger bật UI tại /docs (spec JSON: /docs/doc.json). Spec phải được đăng ký bằng import blank coldboy/swagger.
	Swagger bool
}

// Register gắn route vào engine.
//
//	GET  /health
//	POST /v1/records:lookup
//	GET  /v1/requests/:requestId
//	POST /v1/admin/webhooks
//	POST /v1/admin/dump
//	DELETE /v1/admin/dump
//	GET  /docs, /docs/*any        Swagger UI (khi Options.Swagger)
func Register(r *gin.Engine, h Handlers, opt Options) {
	r.GET("/health", h.Health)

	v1 := r.Group("/v1", opt.ClientAuth...)
	// "\\:" là dấu ':' thường trong path (kiểu Google API "resource:action"), không phải tham số.
	v1.POST("/records\\:lookup", h.Lookup)
	v1.GET("/requests/:requestId", h.GetRequest)

	admin := v1.Group("/admin", opt.AdminAuth...)
	admin.POST("/webhooks", h.RegisterWebhook)
	admin.POST("/dump", h.TriggerDump)
	admin.DELETE("/dump", h.StopDump)

	if opt.Swagger {
		// /docs và /docs/ chuyển về trang UI; các file khác (index.html, doc.json, js, css) do gin-swagger phục vụ.
		toUI := func(c *gin.Context) { c.Redirect(http.StatusMovedPermanently, "/docs/index.html") }
		ui := ginSwagger.WrapHandler(swaggerFiles.Handler)
		r.GET("/docs", toUI)
		r.GET("/docs/*any", func(c *gin.Context) {
			if c.Param("any") == "/" {
				toUI(c)
				return
			}
			ui(c)
		})
	}
}
