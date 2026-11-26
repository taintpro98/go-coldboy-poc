package archive

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ManifestFile là file sha256 trong thư mục archive, cùng định dạng sha256sum: chạy
// `sha256sum -c SHA256SUMS` trong thư mục để kiểm bằng công cụ chuẩn.
const ManifestFile = "SHA256SUMS"

// lockFile là file khoá RocksDB tạo khi mở ghi; rỗng, không thuộc dữ liệu, không chép lên NAS.
const lockFile = "LOCK"

// Entry là sha256 và kích thước của một file.
type Entry struct {
	Name string
	Sum  string // hex
	Size int64
}

// Manifest là danh sách file của archive, sắp theo tên.
type Manifest []Entry

// BuildManifest tính sha256 mọi file dữ liệu trong dir (bỏ SHA256SUMS và LOCK). Thư mục con hay symlink là lỗi.
func BuildManifest(dir string) (Manifest, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var m Manifest
	for _, e := range entries {
		name := e.Name()
		if name == ManifestFile || name == lockFile {
			continue
		}
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("archive: %s: %s is not a regular file", dir, name)
		}
		sum, size, err := hashFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		m = append(m, Entry{Name: name, Sum: sum, Size: size})
	}
	sort.Slice(m, func(i, j int) bool { return m[i].Name < m[j].Name })
	return m, nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, fmt.Errorf("archive: read %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// String trả manifest theo định dạng sha256sum ("<hex>  <tên>" mỗi dòng). Đây cũng là giá trị cột CHECKSUM.
func (m Manifest) String() string {
	var b strings.Builder
	for _, e := range m {
		fmt.Fprintf(&b, "%s  %s\n", e.Sum, e.Name)
	}
	return b.String()
}

// Names trả tên các file.
func (m Manifest) Names() []string {
	out := make([]string, len(m))
	for i, e := range m {
		out[i] = e.Name
	}
	return out
}

// Bytes trả tổng dung lượng các file.
func (m Manifest) Bytes() int64 {
	var n int64
	for _, e := range m {
		n += e.Size
	}
	return n
}

// Write ghi manifest ra <dir>/SHA256SUMS.
func (m Manifest) Write(dir string) error {
	return os.WriteFile(filepath.Join(dir, ManifestFile), []byte(m.String()), 0o444)
}

// ParseManifest đọc nội dung định dạng sha256sum (không có kích thước).
func ParseManifest(s string) (Manifest, error) {
	var m Manifest
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, "  ")
		if !ok || len(sum) != sha256.Size*2 || name == "" || strings.ContainsAny(name, "/\\") {
			return nil, fmt.Errorf("archive: malformed manifest line: %q", line)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("archive: malformed manifest line: %q", line)
		}
		m = append(m, Entry{Name: name, Sum: sum})
	}
	sort.Slice(m, func(i, j int) bool { return m[i].Name < m[j].Name })
	return m, sc.Err()
}

// ReadManifest đọc <dir>/SHA256SUMS.
func ReadManifest(dir string) (Manifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, err
	}
	return ParseManifest(string(b))
}

// Verify tính lại sha256 trong dir và so với want: thiếu file, thừa file hay lệch hash đều là lỗi.
func Verify(dir string, want Manifest) error {
	got, err := BuildManifest(dir)
	if err != nil {
		return err
	}
	have := map[string]string{}
	for _, e := range got {
		have[e.Name] = e.Sum
	}
	for _, e := range want {
		sum, ok := have[e.Name]
		switch {
		case !ok:
			return fmt.Errorf("archive: %s: missing file %s", dir, e.Name)
		case sum != e.Sum:
			return fmt.Errorf("archive: %s: sha256 mismatch for %s (archive corrupted)", dir, e.Name)
		}
		delete(have, e.Name)
	}
	for name := range have {
		return fmt.Errorf("archive: %s: unexpected file %s not in manifest", dir, name)
	}
	return nil
}

// VerifyDir kiểm thư mục archive theo chính SHA256SUMS của nó.
func VerifyDir(dir string) error {
	m, err := ReadManifest(dir)
	if err != nil {
		return err
	}
	return Verify(dir, m)
}
