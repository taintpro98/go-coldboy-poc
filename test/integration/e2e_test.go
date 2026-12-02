//go:build integration

// Package integration chứa test end-to-end: dựng docker-compose.test.yml (Oracle nguồn và Oracle của ColdBoy tách
// riêng), nạp dữ liệu vào DB nguồn, để ColdBoy dump, tra cứu qua HTTP API, nhận kết quả qua webhook và kiểm từng
// cột khớp dữ liệu đã nạp. Test chỉ đóng vai client bên ngoài (API + webhook), không import code trong internal/.
//
//	make integration-test          (NO_COLOR=1 để tắt màu)
//
// Mỗi lần chạy dùng một namespace mới (e2e-YYYYMMDD-HHMMSS). Container, network, Oracle bị xoá khi xong; thư mục
// NAS giữ lại ở data/integration/nas/<namespace>/ để xem archive RocksDB.
package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	root        = "../.."
	composeFile = "docker-compose.test.yml"
	apiURL      = "http://127.0.0.1:18080"
	adminKey    = "e2e-admin-key"        // api.admin_api_key trong test/integration/config.yml
	sourcePort  = 1523                   // oracle-source trên máy host
	nasDir      = "data/integration/nas" // so với thư mục gốc repo, khớp volume trong docker-compose.test.yml
	prefix      = "ibft2"
	table       = "IBFT2_TRANSACTION_LOG"
	keyColumn   = "TRANSACTION_REFERENCE_NUMBER"
	rows        = 1000
	batchSize   = 100
	missingKey  = "E2E-KHONG-CO"
)

func TestE2E(t *testing.T) {
	requireDocker(t)
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	now := time.Now().In(loc)
	// Ngày dữ liệu: hôm kia, chắc chắn đủ điều kiện dump (min_age_days 1).
	day := now.AddDate(0, 0, -2).Format(time.DateOnly)
	ns := "e2e-" + now.Format("20060102-150405")
	nas := prepareNAS(t)
	env := append(os.Environ(), "E2E_START_DATE="+day, "E2E_NAMESPACE="+ns)
	t.Cleanup(func() {
		if t.Failed() {
			dumpLogs(t, env, "", "migrate", "coldboy")
		} else {
			dumpLogs(t, env, `"component":"dump"`, "coldboy")
		}
		compose(t, env, "down", "-v", "--remove-orphans")
		note(t, "containers removed; archive kept at %s", filepath.Join(nas, ns))
	})

	top := t // vòng đời cả bài test (server webhook phải sống qua mọi bước, không gắn vào subtest)
	s := newSteps(t, 10)
	defer s.summary()
	info(t, "namespace %s, data day %s", ns, day)

	// Dữ liệu dùng chung giữa các bước.
	var (
		data       []map[string]string
		types      map[string]string
		byKey      map[string][]map[string]string
		queried    []string
		hooks      *receiver
		reqKey     = map[string]string{} // requestId → key
		firstBatch []result
		callbacks  map[string]callback
	)

	s.run("Start Oracle containers: oracle-source (SRC) + oracle-coldboy (COLDBOY)", func(t *testing.T) {
		must(t, compose(t, env, "up", "-d", "--wait", "oracle-source", "oracle-coldboy"))
		info(t, "oracle-source on 127.0.0.1:%d, oracle-coldboy on 127.0.0.1:1524 — both healthy", sourcePort)
	})

	s.run("Generate source data and INSERT into oracle-source", func(t *testing.T) {
		var header []string
		header, data = generate(t, day)
		types = insert(t, header, data)
		var keys []string
		byKey, keys = groupByKey(data)
		queried = append(append([]string{}, keys...), missingKey)
		info(t, "generated %d rows + 1 duplicate-key row + 1 NULL-key row = %d rows, %d distinct keys", rows, len(data), len(keys))
		info(t, "inserted %d rows into SRC.%s (%d columns)", len(data), table, len(types))
	})

	s.run("Start ColdBoy (migrate -> coldboy) and wait for /health", func(t *testing.T) {
		must(t, compose(t, env, "up", "-d", "--build", "coldboy"))
		waitHealthy(t, 5*time.Minute)
		info(t, "ColdBoy healthy at %s (database, source, nas OK)", apiURL)
	})

	s.run("Start webhook receiver and register it for the namespace", func(t *testing.T) {
		hooks = startWebhookReceiver(top)
		post(t, "/v1/admin/webhooks", map[string]any{"namespace": ns, "url": hooks.url}, nil)
		info(t, "receiver %s registered for %s", hooks.url, ns)
	})

	s.run("Submit lookups in batches of 100", func(t *testing.T) {
		for start := 0; start < len(queried); start += batchSize {
			batch := queried[start:min(start+batchSize, len(queried))]
			var resp lookupResponse
			post(t, "/v1/records:lookup", map[string]any{"namespace": ns, "date": day, "references": batch}, &resp)
			if len(resp.Results) != len(batch) {
				fatalf(t, "batch %d: %d results, want %d", start/batchSize+1, len(resp.Results), len(batch))
			}
			for _, r := range resp.Results {
				if !r.Async || r.Status != "PENDING" {
					errorf(t, "new key %s must be PENDING/async, got %+v", r.Reference, r)
				}
				reqKey[r.RequestID] = r.Reference
			}
			if start == 0 {
				firstBatch = resp.Results
			}
			info(t, "batch %2d: %d keys accepted as PENDING", start/batchSize+1, len(batch))
		}
	})

	s.run("Wait for one webhook per request (dump -> worker -> webhook)", func(t *testing.T) {
		start := time.Now()
		callbacks = hooks.wait(t, reqKey, 3*time.Minute)
		info(t, "%d/%d callbacks received in %s (%d deliveries in total)", len(reqKey), len(reqKey),
			time.Since(start).Round(time.Millisecond), hooks.deliveries())
	})

	s.run("Verify integrity of every record received via webhook", func(t *testing.T) {
		total, validated := 0, 0
		for id, key := range reqKey {
			cb := callbacks[id]
			if cb.Namespace != ns || cb.Date != day || cb.Reference != key {
				errorf(t, "callback %s: namespace/date/reference mismatch: %+v", id, cb)
			}
			if key == missingKey {
				if cb.Status != "FAILED" || cb.Error != "NOT_FOUND" || string(cb.Snapshot) != "null" {
					errorf(t, "missing key: %+v", cb)
				}
				continue
			}
			if cb.Status != "VALIDATED" {
				errorf(t, "key %s: %s %s", key, cb.Status, cb.Error)
				continue
			}
			validated++
			total += compareSnapshot(t, key, cb.Snapshot, byKey[key], types)
		}
		// scripts/gen cũng sinh dòng key NULL (~0,05%), nên đếm số dòng có key thay vì trừ cứng 1.
		want := 0
		for _, recs := range byKey {
			want += len(recs)
		}
		if total != want {
			errorf(t, "records received via webhook %d, want %d (all rows with a non-NULL key)", total, want)
		}
		if n := len(byKey[data[0][keyColumn]]); n < 2 {
			errorf(t, "duplicate key must have >= 2 records, got %d", n)
		}
		info(t, "%d keys VALIDATED, missing key %s -> FAILED/NOT_FOUND", validated, missingKey)
		info(t, "%d records x %d columns compared against the source data", total, len(types))
	})

	s.run("Look up the first batch again (cached result)", func(t *testing.T) {
		var again lookupResponse
		post(t, "/v1/records:lookup", map[string]any{"namespace": ns, "date": day, "references": queried[:batchSize]}, &again)
		for i, r := range again.Results {
			if r.Async || r.RequestID != firstBatch[i].RequestID || !jsonEqual(r.Snapshot, callbacks[r.RequestID].Snapshot) {
				errorf(t, "lookup again %s: %+v", r.Reference, r)
			}
		}
		info(t, "%d keys returned immediately (async=false), same requestId, snapshot equals webhook", len(again.Results))
	})

	s.run("Verify the RocksDB archive on NAS (SHA256SUMS)", func(t *testing.T) {
		d, _ := time.Parse(time.DateOnly, day)
		verifyArchive(t, filepath.Join(nas, ns, d.Format("2006"), d.Format("01"), prefix+"-"+d.Format("20060102")))
	})

	s.run("Verify API error responses", func(t *testing.T) {
		expectStatus(t, "POST", "/v1/records:lookup", `{"namespace":"khong-co","date":"`+day+`","references":["a"]}`, 404)
		expectStatus(t, "POST", "/v1/records:lookup", `{"namespace":"`+ns+`","date":"2099-01-01","references":["a"]}`, 400)
		expectStatus(t, "GET", "/v1/requests/khong-co", "", 404)
		info(t, "unknown namespace -> 404, date out of range -> 400, unknown request -> 404")
	})
}

// prepareNAS tạo thư mục NAS trên máy host (giữ qua các lần chạy). Mở quyền ghi cho mọi user vì ColdBoy trong
// container chạy uid 10001 (trên Linux bind mount giữ nguyên quyền của host).
func prepareNAS(t *testing.T) string {
	nas, err := filepath.Abs(filepath.Join(root, nasDir))
	must(t, err)
	must(t, os.MkdirAll(nas, 0o777))
	must(t, os.Chmod(nas, 0o777))
	return nas
}

func requireDocker(t *testing.T) {
	if err := runQuiet("docker", "info"); err != nil {
		t.Skip("requires a running Docker")
	}
}
