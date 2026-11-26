package middlewares_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"coldboy/middlewares"
)

func TestAdminBasicAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name, key, user, pass string
		noAuth                bool
		want                  int
	}{
		{"ok", "k1", "admin", "k1", false, 200},
		{"wrong key", "k1", "admin", "x", false, 401},
		{"wrong user", "k1", "root", "k1", false, 401},
		{"no header", "k1", "", "", true, 401},
		{"key not configured", "", "admin", "", false, 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := gin.New()
			r.GET("/x", middlewares.AdminBasicAuth(c.key), func(g *gin.Context) { g.Status(200) })
			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			if !c.noAuth {
				req.SetBasicAuth(c.user, c.pass)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != c.want {
				t.Fatalf("status %d, want %d", w.Code, c.want)
			}
			if c.want == 401 && w.Header().Get("WWW-Authenticate") == "" {
				t.Error("missing WWW-Authenticate")
			}
		})
	}
}
