package archive

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"coldboy/configs"
)

// testOptions: như mặc định nhưng cache nhỏ, dictionary nhỏ cho test nhanh.
func testOptions() Options {
	o := DefaultOptions()
	o.BlockCacheBytes = 8 << 20
	o.ZstdDictBytes, o.ZstdTrainBytes, o.ZstdDictBufferBytes = 16<<10, 1<<20, 4<<20
	return o
}

func key(i int) []byte { return []byte(fmt.Sprintf("REF%08d", i)) }

// value lặp nhiều như dữ liệu thật (trạng thái, kênh...) để nén có ý nghĩa.
func value(i int) []byte {
	return []byte(fmt.Sprintf(`{"id":%d,"status":"SUCCESS","channel":"MOBILE","amount":"%d000","desc":"chuyen tien %d"}`, i, i%97, i))
}

func writeArchive(t *testing.T, dir, logDir string, n int) Stats {
	t.Helper()
	w, err := CreateWriter(dir, logDir, testOptions())
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if err := w.Put(key(i), value(i)); err != nil {
			t.Fatal(err)
		}
	}
	st, err := w.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		info, _ := e.Info()
		names = append(names, fmt.Sprintf("%s:%d:%s", e.Name(), info.Size(), info.ModTime().Format(time.RFC3339Nano)))
	}
	return names
}

func TestWritePublishRead(t *testing.T) {
	tmp := t.TempDir()
	local, logDir, nas := filepath.Join(tmp, "work", "day"), filepath.Join(tmp, "log"), filepath.Join(tmp, "nas")
	const n = 20000

	st := writeArchive(t, local, logDir, n)
	if st.Records != n || st.Bytes <= 0 || len(st.Manifest) == 0 {
		t.Fatalf("stats: %+v", st)
	}
	if _, err := os.Stat(local + ".sst"); !os.IsNotExist(err) {
		t.Errorf("temporary SST file left behind: %v", err)
	}
	if err := VerifyDir(local); err != nil {
		t.Fatal(err)
	}

	dst, err := DayPath(nas, "ms-pp-ibft2", "ibft2", time.Date(2025, 5, 1, 13, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Publish(context.Background(), local, dst)
	if err != nil {
		t.Fatal(err)
	}
	if res.Orphan != "" || !strings.HasSuffix(dst, filepath.Join("ms-pp-ibft2", "2025", "05", "ibft2-20250501")) {
		t.Fatalf("publish: %+v", res)
	}
	if err := VerifyDir(dst); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(dst + ".tmp-*"); len(left) != 0 {
		t.Fatalf("temporary directory left behind: %v", left)
	}
	if info, _ := os.Stat(dst); info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("archive on NAS must be read-only, got %v", info.Mode())
	}
	t.Cleanup(func() { removeAll(dst) })

	before := listDir(t, dst)
	r, err := NewReader(testOptions(), logDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	db, err := r.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	keys := [][]byte{key(0), key(n - 1), []byte("KHONG-CO"), key(12345), []byte("REF")}
	got, err := db.MultiGet(keys)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]byte{value(0), value(n - 1), nil, value(12345), nil}
	for i := range keys {
		if !bytes.Equal(got[i], want[i]) || (want[i] == nil) != (got[i] == nil) {
			t.Errorf("key %s: got %q, want %q", keys[i], got[i], want[i])
		}
	}
	if after := listDir(t, dst); !slices.Equal(before, after) {
		t.Fatalf("reading wrote into the archive directory:\n before %v\n after  %v", before, after)
	}
	// LOG của lần ghi thành công đã được dọn; đọc read-only không tạo LOG.
	if logs, _ := os.ReadDir(logDir); len(logs) != 0 {
		t.Errorf("logDir has leftovers: %v", logs)
	}
}

func TestPutRejectsUnorderedAndDuplicate(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "day")
	w, err := CreateWriter(dir, filepath.Join(tmp, "log"), testOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Put([]byte("B"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	if err := w.Put([]byte("B"), []byte("2")); err == nil {
		t.Error("duplicate key must fail")
	}
	if err := w.Put([]byte("A"), []byte("3")); err == nil {
		t.Error("decreasing key must fail")
	}
	w.Abort()
	for _, p := range []string{dir, dir + ".sst"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("Abort must remove %s", p)
		}
	}
}

func TestEmptyArchive(t *testing.T) {
	tmp := t.TempDir()
	dir, logDir := filepath.Join(tmp, "day"), filepath.Join(tmp, "log")
	st := writeArchive(t, dir, logDir, 0)
	if st.Records != 0 {
		t.Fatalf("stats: %+v", st)
	}
	r, err := NewReader(testOptions(), logDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	db, err := r.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.MultiGet([][]byte{key(1)})
	if err != nil || got[0] != nil {
		t.Fatalf("empty archive: %q %v", got, err)
	}
}

// Archive hỏng: sha256 phát hiện, và đọc trả lỗi chứ không trả dữ liệu sai.
func TestCorruptionDetected(t *testing.T) {
	tmp := t.TempDir()
	dir, logDir := filepath.Join(tmp, "day"), filepath.Join(tmp, "log")
	const n = 20000
	writeArchive(t, dir, logDir, n)

	ssts, _ := filepath.Glob(filepath.Join(dir, "*.sst"))
	if len(ssts) != 1 {
		t.Fatalf("want 1 SST file, got %v", ssts)
	}
	data, err := os.ReadFile(ssts[0])
	if err != nil {
		t.Fatal(err)
	}
	// Hỏng một vùng giữa file (khối dữ liệu), giữ nguyên footer để DB vẫn mở được.
	for i := len(data) / 3; i < len(data)/3+4096; i++ {
		data[i] ^= 0xFF
	}
	os.Chmod(ssts[0], 0o644)
	if err := os.WriteFile(ssts[0], data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyDir(dir); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("sha256 must detect corruption, err=%v", err)
	}

	r, err := NewReader(testOptions(), logDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	db, err := r.Open(dir)
	if err != nil {
		t.Logf("detected on open: %v", err) // hỏng ngay lúc mở cũng là phát hiện được
		return
	}
	defer db.Close()
	keys := make([][]byte, 0, n)
	for i := range n {
		keys = append(keys, key(i))
	}
	got, err := db.MultiGet(keys)
	if err == nil {
		for i := range got {
			if got[i] != nil && !bytes.Equal(got[i], value(i)) {
				t.Fatalf("returned wrong data for %s", keys[i])
			}
		}
		t.Fatal("reading a corrupted block must fail the checksum")
	}
	t.Logf("detected on read: %v", err)
	if !strings.Contains(strings.ToLower(err.Error()), "corrupt") && !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("error is not a corruption: %v", err)
	}
}

func TestPublishMovesExistingAsideAsOrphan(t *testing.T) {
	tmp := t.TempDir()
	logDir, dst := filepath.Join(tmp, "log"), filepath.Join(tmp, "nas", "ns", "2025", "05", "p-20250501")
	for i, n := range []int{10, 20} {
		local := filepath.Join(tmp, fmt.Sprintf("work%d", i))
		writeArchive(t, local, logDir, n)
		res, err := Publish(context.Background(), local, dst)
		if err != nil {
			t.Fatal(err)
		}
		if (i == 1) != (res.Orphan != "") {
			t.Fatalf("run %d: orphan=%q", i, res.Orphan)
		}
		if res.Orphan != "" {
			if err := VerifyDir(res.Orphan); err != nil {
				t.Fatalf("old archive must be intact: %v", err)
			}
			t.Cleanup(func() { removeAll(res.Orphan) })
		}
	}
	t.Cleanup(func() { removeAll(dst) })
	r, _ := NewReader(testOptions(), logDir)
	defer r.Close()
	db, err := r.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, _ := db.MultiGet([][]byte{key(15)})
	if !bytes.Equal(got[0], value(15)) {
		t.Fatal("dst must be the new archive (20 rows)")
	}
}

func TestPublishCancelledLeavesNothing(t *testing.T) {
	tmp := t.TempDir()
	local, dst := filepath.Join(tmp, "work"), filepath.Join(tmp, "nas", "x")
	writeArchive(t, local, filepath.Join(tmp, "log"), 100)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Publish(ctx, local, dst); err == nil {
		t.Fatal("cancelled ctx must fail")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("dst must not be left behind")
	}
	if left, _ := filepath.Glob(dst + ".tmp-*"); len(left) != 0 {
		t.Fatalf("temporary directory must not be left behind: %v", left)
	}
}

func TestDayPathRejectsUnsafeNames(t *testing.T) {
	day := time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC)
	for _, ns := range []string{"", "..", "a/b", "../x", "-x"} {
		if _, err := DayPath("/nas", ns, "p", day); err == nil {
			t.Errorf("namespace %q must be rejected", ns)
		}
	}
	if _, err := DayPath("/nas", "ns", "a/b", day); err == nil {
		t.Error("prefix with '/' must be rejected")
	}
}

// Mặc định trong configs (lặp lại để configs không cần cgo) phải khớp DefaultOptions.
func TestConfigDefaultsMatch(t *testing.T) {
	if got := OptionsFrom(configs.Default().Archive.RocksDB); got != DefaultOptions() {
		t.Fatalf("configs.Default().Archive.RocksDB differs from DefaultOptions:\n %+v\n %+v", got, DefaultOptions())
	}
}

func TestManifestRoundTrip(t *testing.T) {
	m := Manifest{{Name: "b.sst", Sum: strings.Repeat("ab", 32)}, {Name: "CURRENT", Sum: strings.Repeat("01", 32)}}
	got, err := ParseManifest(m.String())
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != (Manifest{m[1], m[0]}).String() {
		t.Fatalf("round trip: %q", got.String())
	}
	if _, err := ParseManifest("xyz  ../etc/passwd\n"); err == nil {
		t.Fatal("malformed line must fail")
	}
}
