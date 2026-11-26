package middlewares

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"

	"coldboy/internal/dtos"
)

// AdminUser là username cố định của Basic auth admin; mật khẩu là API key (api.admin_api_key).
const AdminUser = "admin"

// AdminBasicAuth xác thực route admin bằng HTTP Basic: username "admin", password là API key.
// Fail-closed: apiKey rỗng thì mọi request admin bị từ chối (403), không bao giờ mở.
func AdminBasicAuth(apiKey string) gin.HandlerFunc {
	wantUser, wantKey := sha256.Sum256([]byte(AdminUser)), sha256.Sum256([]byte(apiKey))
	return func(c *gin.Context) {
		if apiKey == "" {
			c.AbortWithStatusJSON(http.StatusForbidden, dtos.ErrorResponse{Code: "ADMIN_DISABLED", Message: "admin API is disabled: api.admin_api_key is not configured"})
			return
		}
		user, pass, ok := c.Request.BasicAuth()
		// So sánh hằng thời gian trên hash để không lộ độ dài hay vị trí sai.
		gotUser, gotKey := sha256.Sum256([]byte(user)), sha256.Sum256([]byte(pass))
		if !ok || subtle.ConstantTimeCompare(gotUser[:], wantUser[:])&subtle.ConstantTimeCompare(gotKey[:], wantKey[:]) != 1 {
			c.Header("WWW-Authenticate", `Basic realm="coldboy-admin", charset="UTF-8"`)
			c.AbortWithStatusJSON(http.StatusUnauthorized, dtos.ErrorResponse{Code: "UNAUTHORIZED", Message: "invalid admin credentials"})
			return
		}
		c.Next()
	}
}
