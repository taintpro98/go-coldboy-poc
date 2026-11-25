package routes_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"coldboy/routes"
	_ "coldboy/swagger"
)

// fakeHandlers ghi tên handler được gọi; test này chỉ kiểm định tuyến, nghiệp vụ test ở internal/.
type fakeHandlers struct{ called string }

func (f *fakeHandlers) Health(c *gin.Context)          { f.called = "Health"; c.Status(200) }
func (f *fakeHandlers) Lookup(c *gin.Context)          { f.called = "Lookup"; c.Status(200) }
func (f *fakeHandlers) GetRequest(c *gin.Context)      { f.called = "GetRequest:" + c.Param("requestId"); c.Status(200) }
func (f *fakeHandlers) RegisterWebhook(c *gin.Context) { f.called = "RegisterWebhook"; c.Status(200) }

func TestRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var adminCalls, clientCalls int
	h := &fakeHandlers{}
	r := gin.New()
	routes.Register(r, h, routes.Options{
		ClientAuth: []gin.HandlerFunc{func(c *gin.Context) { clientCalls++ }},
		AdminAuth:  []gin.HandlerFunc{func(c *gin.Context) { adminCalls++ }},
		Swagger:    true,
	})

	cases := []struct {
		method, path string
		want         int
		handler      string
	}{
		{"GET", "/health", 200, "Health"},
		{"POST", "/v1/records:lookup", 200, "Lookup"},
		{"POST", "/v1/recordsXlookup", 404, ""},
		{"GET", "/v1/requests/abc", 200, "GetRequest:abc"},
		{"POST", "/v1/admin/webhooks", 200, "RegisterWebhook"},
		{"GET", "/docs/doc.json", 200, ""},
		{"GET", "/docs/index.html", 200, ""},
		{"GET", "/docs", 301, ""},
		{"GET", "/docs/", 301, ""},
	}
	for _, c := range cases {
		h.called = ""
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(c.method, c.path, strings.NewReader("{}")))
		if w.Code != c.want || h.called != c.handler {
			t.Errorf("%s %s: status %d handler %q, muốn %d %q", c.method, c.path, w.Code, h.called, c.want, c.handler)
		}
	}
	if clientCalls != 3 || adminCalls != 1 {
		t.Errorf("ClientAuth chạy %d lần (muốn 3: mọi /v1), AdminAuth %d lần (muốn 1: /v1/admin)", clientCalls, adminCalls)
	}
}
