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
			t.Fatalf("password leaked: %s", s)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err == nil {
		t.Fatal("missing Username/Password/ConnectString must fail")
	}
	c := DefaultConfig()
	c.Username, c.Password, c.ConnectString = "u", "p", "db:1521/svc"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.MaxIdleConns = c.MaxOpenConns + 1
	if err := c.Validate(); err == nil {
		t.Fatal("MaxIdleConns > MaxOpenConns must fail")
	}
}

func TestBuildURL(t *testing.T) {
	c := DefaultConfig()
	c.Username, c.Password = "u", "p@ss/word"
	for cs, want := range map[string]string{
		"db:1522/FREEPDB1":    "db:1522/FREEPDB1",
		"//db/FREEPDB1":       "db:1521/FREEPDB1",
		"db.example:1521/svc": "db.example:1521/svc",
	} {
		c.ConnectString = cs
		u, err := buildURL(c, nil)
		if err != nil || !strings.Contains(u, want) {
			t.Errorf("%s -> %q, %v; want host:port/service %s", cs, u, err, want)
		}
	}
	for _, bad := range []string{"db:1522", "db:abc/svc", "/svc"} {
		c.ConnectString = bad
		if _, err := buildURL(c, nil); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
	c.ConnectString = "(DESCRIPTION=(ADDRESS=(PROTOCOL=TCP)(HOST=db)(PORT=1521))(CONNECT_DATA=(SERVICE_NAME=svc)))"
	if _, err := buildURL(c, nil); err != nil {
		t.Errorf("DESCRIPTION must be accepted: %v", err)
	}
}
