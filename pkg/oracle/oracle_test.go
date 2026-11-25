package oracle

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestPasswordNeverPrinted(t *testing.T) {
	c := DefaultConfig()
	c.Username, c.Password, c.ConnectString = "u", "s3cret", "db:1521/svc"

	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "cfg", c, "pw", c.Password)
	for _, s := range []string{buf.String(), fmt.Sprintf("%v %+v %#v %s", c, c, c, c.Password)} {
		if strings.Contains(s, "s3cret") {
			t.Fatalf("lộ mật khẩu: %s", s)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err == nil {
		t.Fatal("thiếu Username/Password/ConnectString phải lỗi")
	}
	c := DefaultConfig()
	c.Username, c.Password, c.ConnectString = "u", "p", "db:1521/svc"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.PoolMinSessions = c.PoolMaxSessions + 1
	if err := c.Validate(); err == nil {
		t.Fatal("PoolMinSessions > PoolMaxSessions phải lỗi")
	}
}
