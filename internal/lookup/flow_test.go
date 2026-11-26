package lookup_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"coldboy/configs"
	"coldboy/internal/archive"
	"coldboy/internal/database"
	"coldboy/internal/dump"
	"coldboy/internal/lookup"
	"coldboy/internal/source"
	"coldboy/internal/storage"
	storagesqlite "coldboy/internal/storage/sqlite"
	pkgsqlite "coldboy/pkg/sqlite"
)

// fakeSource trả các dòng đã sắp theo key, có key trùng và key NULL như bảng thật.
type fakeSource struct{ rows map[string][]row }

type row struct {
	key    *string
	record string
}

func (f fakeSource) Stream(ctx context.Context, ns configs.Namespace, day time.Time, fn source.RowFunc) (source.Stats, error) {
	var st source.Stats
	for _, r := range f.rows[day.Format(time.DateOnly)] {
		if r.key == nil {
			st.SkippedNullKey++
			continue
		}
		if err := fn([]byte(*r.key), []byte(r.record)); err != nil {
			return st, err
		}
		st.Rows++
	}
	return st, nil
}

func ptr(s string) *string { return &s }

type env struct {
	cfg    configs.Config
	store  storage.Store
	svc    *lookup.Service
	worker *lookup.Worker
	dump   *dump.Service
	arc    archive.Store
}

func setup(t *testing.T, src dump.RowSource) env {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := pkgsqlite.Open(ctx, pkgsqlite.Config{Path: filepath.Join(tmp, "cb.db"), BusyTimeout: 5 * time.Second,
		Synchronous: "FULL", MaxOpenConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := (database.Migrator{DB: db, Driver: "sqlite", Dir: "../../migrations"}).Up(ctx); err != nil {
		t.Fatal(err)
	}
	store := storagesqlite.New(db)

	cfg := configs.Default()
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	cfg.Dump.Location, cfg.Lookup.Location = loc, loc
	cfg.Lookup.MaxRetries, cfg.Lookup.RetryBackoff, cfg.Lookup.WaitBackoff = 2, time.Millisecond, time.Millisecond
	cfg.Webhook.Backoff, cfg.Webhook.MaxAttempts, cfg.Webhook.Timeout = time.Millisecond, 3, 2*time.Second
	cfg.Archive.Root, cfg.Archive.WorkDir = filepath.Join(tmp, "nas"), filepath.Join(tmp, "work")
	os.MkdirAll(cfg.Archive.Root, 0o755)
	// Archive trên NAS được đặt chỉ đọc; mở quyền để TempDir dọn được.
	t.Cleanup(func() {
		filepath.WalkDir(cfg.Archive.Root, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	limit := 3
	cfg.Namespaces = []configs.Namespace{{Name: "ns", Prefix: "p", Table: "T", KeyColumn: "K", DateColumn: "D",
		IDColumn: "ID", Start: time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC), MinAgeDays: 1, QueryLimitPerMonth: limit}}
	if err := store.UpsertNamespace(ctx, storage.Namespace{Name: "ns", QueryLimitPerMonth: limit}, time.Now()); err != nil {
		t.Fatal(err)
	}

	o := archive.DefaultOptions()
	o.BlockCacheBytes, o.ZstdDictBytes, o.ZstdTrainBytes, o.ZstdDictBufferBytes = 8<<20, 0, 0, 0
	arc := archive.Store{Root: cfg.Archive.Root, WorkDir: cfg.Archive.WorkDir, Options: o}
	reader, err := archive.NewReader(o, arc.ReaderLogDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)
	log := slog.New(slog.DiscardHandler)
	return env{cfg: cfg, store: store, arc: arc, svc: lookup.NewService(cfg, store, log),
		worker: lookup.NewWorker(cfg, store, reader, log), dump: dump.New(cfg, store, src, arc, log)}
}

// webhookServer ghi lại các callback; failFirst: lần đầu mỗi request trả 500 để thử gửi lại.
type webhookServer struct {
	mu       sync.Mutex
	got      []lookup.Callback
	seen     map[string]int
	failOnce bool
}

func (s *webhookServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var cb lookup.Callback
	json.Unmarshal(body, &cb)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen[cb.RequestID]++
	if s.failOnce && s.seen[cb.RequestID] == 1 {
		w.WriteHeader(500)
		return
	}
	s.got = append(s.got, cb)
}

func TestDumpLookupWebhookFlow(t *testing.T) {
	ctx := context.Background()
	src := fakeSource{rows: map[string][]row{
		"2025-05-01": {
			{ptr("A1"), `{"ID":1,"K":"A1","AMOUNT":10.5}`},
			{ptr("A2"), `{"ID":2,"K":"A2","AMOUNT":20}`},
			{ptr("A2"), `{"ID":3,"K":"A2","AMOUNT":30}`}, // key trùng: cả hai bản ghi phải còn
			{nil, `{"ID":4,"K":null}`},                   // key NULL: bỏ qua
		},
		"2025-05-02": {}, // ngày rỗng vẫn archive
	}}
	e := setup(t, src)

	// Dump ngày 2025-05-01 và 05-02 (hôm nay giả lập là 05-03, min_age_days 1).
	e.dump.SetNow(func() time.Time { return time.Date(2025, 5, 3, 10, 0, 0, 0, e.cfg.Dump.Location) })
	if err := e.dump.Run(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := e.store.GetArchive(ctx, "ns", time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || a.Records != 3 || a.Checksum == "" {
		t.Fatalf("catalog: %+v %v", a, err)
	}
	if err := archive.VerifyDir(a.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.GetArchive(ctx, "ns", time.Date(2025, 5, 2, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("empty day must be in catalog: %v", err)
	}
	// Chạy lại không dump lại ngày đã có.
	if err := e.dump.Run(ctx); err != nil {
		t.Fatal(err)
	}

	hooks := &webhookServer{seen: map[string]int{}, failOnce: true}
	srv := httptest.NewServer(hooks)
	defer srv.Close()
	if _, err := e.svc.RegisterWebhook(ctx, "ns", srv.URL, true); err != nil {
		t.Fatal(err)
	}

	// Tra: A1, A2 (trùng key), X (không có); A1 lặp trong request gộp lại.
	res, err := e.svc.Submit(ctx, "ns", "2025-05-01", []string{"A1", "A2", "X", "A1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || !res[0].Async || res[0].Status != storage.StatusPending {
		t.Fatalf("submit: %+v", res)
	}
	// Hạn mức 3: thêm 1 key mới là vượt.
	if _, err := e.svc.Submit(ctx, "ns", "2025-05-01", []string{"Y"}); !errors.Is(err, storage.ErrQuotaExceeded) {
		t.Fatalf("want ErrQuotaExceeded, err=%v", err)
	}
	// Ngày ngoài phạm vi, ngày sai định dạng, namespace lạ.
	for _, c := range []struct{ ns, date string }{{"ns", "2024-12-31"}, {"ns", "2099-01-01"}, {"ns", "01/05/2025"}} {
		if _, err := e.svc.Submit(ctx, c.ns, c.date, []string{"A1"}); !errors.Is(err, lookup.ErrInvalid) {
			t.Errorf("date %s: want ErrInvalid, err=%v", c.date, err)
		}
	}
	for _, u := range []string{"ftp://x/y", "khong-phai-url", "http://"} {
		if _, err := e.svc.RegisterWebhook(ctx, "ns", u, true); !errors.Is(err, lookup.ErrInvalid) {
			t.Errorf("url %q: want ErrInvalid, err=%v", u, err)
		}
	}
	if _, err := e.svc.Submit(ctx, "khac", "2025-05-01", []string{"A1"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("unknown namespace: err=%v", err)
	}

	// Worker: chốt cả 3, gửi webhook (lần đầu lỗi 500), lượt sau gửi lại thành công.
	for range 3 {
		if err := e.worker.Run(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	hooks.mu.Lock()
	got := append([]lookup.Callback(nil), hooks.got...)
	hooks.mu.Unlock()
	sort.Slice(got, func(i, j int) bool { return got[i].Reference < got[j].Reference })
	if len(got) != 3 {
		t.Fatalf("want 3 callbacks, got %d: %+v", len(got), got)
	}
	var a2 []map[string]any
	json.Unmarshal(got[1].Snapshot, &a2)
	if got[0].Status != storage.StatusValidated || got[1].Status != storage.StatusValidated || len(a2) != 2 ||
		got[2].Status != storage.StatusFailed || got[2].Error != lookup.ErrCodeNotFound || string(got[2].Snapshot) != "null" {
		t.Fatalf("callback: %+v", got)
	}

	// Tra lại sau khi có kết quả: trả ngay async=false, không tạo yêu cầu mới (không tính hạn mức).
	again, err := e.svc.Submit(ctx, "ns", "2025-05-01T10:00:00+07:00", []string{"A1"})
	if err != nil || again[0].Async || again[0].RequestID != res[0].RequestID || !jsonHas(again[0].Snapshot, "AMOUNT") {
		t.Fatalf("lookup again: %+v %v", again, err)
	}
	r, err := e.svc.Get(ctx, res[2].RequestID)
	if err != nil || r.Status != storage.StatusFailed || r.Error != lookup.ErrCodeNotFound {
		t.Fatalf("GET: %+v %v", r, err)
	}
}

// Ngày chưa dump: yêu cầu chờ (không tính retry); archive hỏng/mất: thử lại rồi FAILED.
func TestWorkerWaitAndRetry(t *testing.T) {
	ctx := context.Background()
	e := setup(t, fakeSource{rows: map[string][]row{"2025-05-01": {{ptr("A1"), `{"K":"A1"}`}}}})
	res, err := e.svc.Submit(ctx, "ns", "2025-05-01", []string{"A1"})
	if err != nil {
		t.Fatal(err)
	}
	id := res[0].RequestID
	if err := e.worker.Run(ctx); err != nil {
		t.Fatal(err)
	}
	r, _ := e.svc.Get(ctx, id)
	if r.Status != storage.StatusPending || r.RetryCount != 0 || r.Error != lookup.ErrCodeArchiveWait {
		t.Fatalf("not dumped yet: %+v", r)
	}

	// Catalog trỏ tới thư mục không tồn tại: lỗi đọc, thử lại max_retries (2) lần rồi FAILED.
	if err := e.store.InsertArchive(ctx, storage.Archive{Namespace: "ns", Date: time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC),
		Path: filepath.Join(e.cfg.Archive.Root, "mat"), Checksum: "x", Status: "ARCHIVED"}); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		time.Sleep(5 * time.Millisecond)
		if err := e.worker.Run(ctx); err != nil {
			t.Fatal(err)
		}
		r, _ = e.svc.Get(ctx, id)
		t.Logf("run %d: %s retry=%d %s", i, r.Status, r.RetryCount, r.Error)
	}
	if r.Status != storage.StatusFailed || r.RetryCount != 1 || len(r.Error) < len(lookup.ErrCodeArchive) ||
		r.Error[:len(lookup.ErrCodeArchive)] != lookup.ErrCodeArchive {
		t.Fatalf("sau retry: %+v", r)
	}
}

func jsonHas(raw json.RawMessage, field string) bool {
	var v []map[string]any
	if json.Unmarshal(raw, &v) != nil || len(v) == 0 {
		return false
	}
	_, ok := v[0][field]
	return ok
}
