//go:build integration

package integration

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	goora "github.com/sijms/go-ora/v2"
)

// ---- docker compose ----

func compose(t *testing.T, env []string, args ...string) error {
	t.Helper()
	cmd := exec.Command("docker", append([]string{"compose", "-f", composeFile}, args...)...)
	cmd.Dir, cmd.Env = root, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		if len(out) > 3000 {
			out = out[len(out)-3000:]
		}
		return fmt.Errorf("docker compose %s: %w\n%s", strings.Join(args, " "), err, out)
	}
	return nil
}

// dumpLogs in log của từng service khi test lỗi, trước khi xoá container. Bỏ các dòng lặp của lịch chạy
// ("run started"/"run done") để thấy log nghiệp vụ. filter khác rỗng: chỉ giữ dòng chứa nó.
func dumpLogs(t *testing.T, env []string, filter string, services ...string) {
	for _, svc := range services {
		cmd := exec.Command("docker", "compose", "-f", composeFile, "logs", "--no-color", "--tail", "400", svc)
		cmd.Dir, cmd.Env = root, env
		out, _ := cmd.CombinedOutput()
		var keep []string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, `"msg":"run started"`) || strings.Contains(line, `"msg":"run done"`) ||
				strings.Contains(line, `"component":"fx"`) {
				continue
			}
			if filter != "" && !strings.Contains(line, filter) {
				continue
			}
			keep = append(keep, line)
		}
		note(t, "log of %s (scheduler/fx noise removed):\n%s", svc, strings.Join(keep, "\n"))
	}
}

func runQuiet(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

// ---- dữ liệu nguồn ----

// generate chạy scripts/gen, đọc CSV, thêm 1 dòng trùng key của dòng đầu và 1 dòng key NULL.
func generate(t *testing.T, day string) ([]string, []map[string]string) {
	out := filepath.Join(t.TempDir(), "seed.csv")
	cmd := exec.Command("go", "run", "./scripts/gen", "-n", fmt.Sprint(rows), "-start", day, "-o", out, "-seed", "42")
	cmd.Dir = root
	if b, err := cmd.CombinedOutput(); err != nil {
		fatalf(t, "gen: %v\n%s", err, b)
	}
	f, err := os.Open(out)
	must(t, err)
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	must(t, err)
	header := recs[0]
	var data []map[string]string
	for _, r := range recs[1:] {
		m := map[string]string{}
		for i, h := range header {
			m[h] = r[i]
		}
		data = append(data, m)
	}
	dup := clone(data[0])
	dup["ID"] = "E2E-DUP"
	nullKey := clone(data[1])
	nullKey["ID"], nullKey[keyColumn] = "E2E-NULL-KEY", ""
	return header, append(data, dup, nullKey)
}

func clone(m map[string]string) map[string]string {
	c := make(map[string]string, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

// groupByKey gom dòng theo key (bỏ key NULL), giữ thứ tự xuất hiện đầu của key.
func groupByKey(data []map[string]string) (map[string][]map[string]string, []string) {
	byKey := map[string][]map[string]string{}
	var keys []string
	for _, r := range data {
		k := r[keyColumn]
		if k == "" {
			continue
		}
		if byKey[k] == nil {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], r)
	}
	return byKey, keys
}

// insert nạp dữ liệu vào DB nguồn (schema SRC) qua go-ora (Go thuần, không cần Oracle client trên máy chạy test).
// Trả kiểu từng cột để so kết quả.
func insert(t *testing.T, header []string, data []map[string]string) map[string]string {
	db, err := sql.Open("oracle", goora.BuildUrl("127.0.0.1", sourcePort, "FREEPDB1", "src", "src", nil))
	must(t, err)
	defer db.Close()
	ctx := context.Background()

	types := map[string]string{}
	rs, err := db.QueryContext(ctx, `SELECT COLUMN_NAME, DATA_TYPE FROM USER_TAB_COLUMNS WHERE TABLE_NAME = :1`, table)
	must(t, err)
	for rs.Next() {
		var name, typ string
		must(t, rs.Scan(&name, &typ))
		types[name] = typ
	}
	rs.Close()
	if len(types) != len(header) {
		fatalf(t, "source table has %d columns, CSV has %d", len(types), len(header))
	}

	// Mọi giá trị truyền dạng chuỗi, đổi kiểu trong SQL: không phụ thuộc múi giờ/NLS của driver.
	exprs := make([]string, len(header))
	for i, h := range header {
		p := fmt.Sprintf(":%d", i+1)
		switch typ := types[h]; {
		case typ == "DATE":
			exprs[i] = "TO_DATE(" + p + ", 'YYYY-MM-DD HH24:MI:SS')"
		case strings.HasPrefix(typ, "TIMESTAMP"):
			exprs[i] = "TO_TIMESTAMP(" + p + ", 'YYYY-MM-DD HH24:MI:SS.FF6')"
		case typ == "NUMBER":
			exprs[i] = "TO_NUMBER(" + p + ", '99999999999999999999.999')"
		default:
			exprs[i] = p
		}
	}
	stmt := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(header, ", "), strings.Join(exprs, ", "))
	tx, err := db.BeginTx(ctx, nil)
	must(t, err)
	for _, r := range data {
		args := make([]any, len(header))
		for i, h := range header {
			if v := r[h]; v != "" {
				args[i] = v
			}
		}
		if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
			fatalf(t, "INSERT %s: %v", r["ID"], err)
		}
	}
	must(t, tx.Commit())
	var n int
	must(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n))
	if n != len(data) {
		fatalf(t, "source DB has %d rows, want %d", n, len(data))
	}
	return types
}

// ---- HTTP API ----

type result struct {
	Reference string          `json:"reference"`
	Async     bool            `json:"async"`
	RequestID string          `json:"requestId"`
	Status    string          `json:"status"`
	Snapshot  json.RawMessage `json:"snapshot"`
	Error     string          `json:"error"`
}

type lookupResponse struct {
	Results []result `json:"results"`
}

var client = &http.Client{Timeout: 10 * time.Second}

func post(t *testing.T, path string, body, out any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, apiURL+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	setAdminAuth(req, path)
	resp, err := client.Do(req)
	must(t, err)
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		fatalf(t, "POST %s: HTTP %d %s", path, resp.StatusCode, data)
	}
	if out != nil {
		must(t, json.Unmarshal(data, out))
	}
}

// setAdminAuth gắn Basic auth admin cho route /v1/admin.
func setAdminAuth(req *http.Request, path string) {
	if strings.HasPrefix(path, "/v1/admin") {
		req.SetBasicAuth("admin", adminKey)
	}
}

func expectStatus(t *testing.T, method, path, body string, want int) {
	t.Helper()
	req, _ := http.NewRequest(method, apiURL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	setAdminAuth(req, path)
	resp, err := client.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != want {
		errorf(t, "%s %s: HTTP %d, want %d", method, path, resp.StatusCode, want)
	}
}

func waitHealthy(t *testing.T, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if resp, err := client.Get(apiURL + "/health"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(2 * time.Second)
	}
	fatalf(t, "ColdBoy is not healthy (see: docker compose -f docker-compose.test.yml logs coldboy)")
}

// ---- webhook receiver ----

type callback struct {
	RequestID string          `json:"requestId"`
	Namespace string          `json:"namespace"`
	Reference string          `json:"reference"`
	Date      string          `json:"date"`
	Status    string          `json:"status"`
	Snapshot  json.RawMessage `json:"snapshot"`
	Error     string          `json:"error"`
}

type receiver struct {
	url   string
	mu    sync.Mutex
	got   map[string]callback
	count int
}

// startWebhookReceiver mở HTTP server trên máy host; container gọi về qua host.docker.internal.
func startWebhookReceiver(t *testing.T) *receiver {
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	must(t, err)
	r := &receiver{got: map[string]callback{},
		url: fmt.Sprintf("http://host.docker.internal:%d/callback", ln.Addr().(*net.TCPAddr).Port)}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var cb callback
		if err := json.NewDecoder(req.Body).Decode(&cb); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.mu.Lock()
		r.got[cb.RequestID] = cb
		r.count++
		r.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return r
}

// wait chờ tới khi nhận callback cho mọi requestId trong want.
func (r *receiver) wait(t *testing.T, want map[string]string, timeout time.Duration) map[string]callback {
	deadline := time.Now().Add(timeout)
	for {
		r.mu.Lock()
		missing := 0
		for id := range want {
			if _, ok := r.got[id]; !ok {
				missing++
			}
		}
		r.mu.Unlock()
		if missing == 0 {
			break
		}
		if time.Now().After(deadline) {
			fatalf(t, "webhook: %d/%d callbacks still missing", missing, len(want))
		}
		time.Sleep(time.Second)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]callback, len(r.got))
	for k, v := range r.got {
		out[k] = v
	}
	return out
}

func (r *receiver) deliveries() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// ---- so dữ liệu ----

// compareSnapshot so từng bản ghi của snapshot với dòng đã INSERT (ghép theo ID), từng cột theo kiểu.
func compareSnapshot(t *testing.T, key string, snap json.RawMessage, want []map[string]string, types map[string]string) int {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(snap))
	dec.UseNumber()
	var got []map[string]any
	if err := dec.Decode(&got); err != nil {
		errorf(t, "key %s: snapshot is not a JSON array: %v", key, err)
		return 0
	}
	if len(got) != len(want) {
		errorf(t, "key %s: %d records, want %d", key, len(got), len(want))
	}
	byID := map[string]map[string]string{}
	for _, w := range want {
		byID[w["ID"]] = w
	}
	for _, g := range got {
		id, _ := g["ID"].(string)
		w, ok := byID[id]
		if !ok {
			errorf(t, "key %s: record ID %s is not in the source data", key, id)
			continue
		}
		if len(g) != len(types) {
			errorf(t, "key %s ID %s: %d columns, want %d", key, id, len(g), len(types))
		}
		for col, typ := range types {
			if msg := compareValue(typ, w[col], g[col]); msg != "" {
				errorf(t, "key %s ID %s column %s (%s): %s", key, id, col, typ, msg)
			}
		}
	}
	return len(got)
}

func compareValue(typ, want string, got any) string {
	if want == "" {
		if got != nil {
			return fmt.Sprintf("want null, got %v", got)
		}
		return ""
	}
	switch {
	case typ == "NUMBER":
		n, ok := got.(json.Number)
		if !ok {
			return fmt.Sprintf("want number %s, got %T %v", want, got, got)
		}
		a, okA := new(big.Rat).SetString(want)
		b, okB := new(big.Rat).SetString(n.String())
		if !okA || !okB || a.Cmp(b) != 0 {
			return fmt.Sprintf("want %s, got %s", want, n)
		}
	case typ == "DATE" || strings.HasPrefix(typ, "TIMESTAMP"):
		// CSV "YYYY-MM-DD HH:MM:SS[.ffffff]" ↔ JSON "YYYY-MM-DDTHH:MM:SS[.ffffff]".
		if s, _ := got.(string); s != strings.Replace(want, " ", "T", 1) {
			return fmt.Sprintf("want %s, got %v", want, got)
		}
	default:
		if s, _ := got.(string); s != want {
			return fmt.Sprintf("want %q, got %v", want, got)
		}
	}
	return ""
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}

// ---- archive trên NAS ----

// verifyArchive kiểm thư mục archive: có file SST, mọi file trong SHA256SUMS khớp hash, không có file lạ.
func verifyArchive(t *testing.T, dir string) {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		errorf(t, "archive %s: %v", dir, err)
		return
	}
	defer f.Close()
	listed := map[string]bool{"SHA256SUMS": true}
	sst := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		sum, name, ok := strings.Cut(sc.Text(), "  ")
		if !ok {
			errorf(t, "SHA256SUMS malformed line: %q", sc.Text())
			continue
		}
		listed[name] = true
		sst = sst || strings.HasSuffix(name, ".sst")
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			errorf(t, "archive: %v", err)
			continue
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != sum {
			errorf(t, "archive: sha256 mismatch for %s", name)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !listed[e.Name()] && e.Name() != "LOCK" {
			errorf(t, "archive: unexpected file %s", e.Name())
		}
	}
	if !sst {
		errorf(t, "archive %s: no .sst file", dir)
	}
	info(t, "archive %s: %d files, sha256 OK", dir, len(listed)-1)
}
