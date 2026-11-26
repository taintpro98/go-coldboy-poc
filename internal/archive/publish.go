package archive

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// PublishResult là kết quả Publish.
type PublishResult struct {
	Path string // đường dẫn archive trên NAS
	// Orphan: archive cùng tên đã có sẵn (job trước chết sau khi đổi tên, trước khi ghi catalog) được đổi tên
	// sang đây thay vì xoá. Trống nếu không có. Vận hành tự dọn sau khi kiểm.
	Orphan string
}

// Publish chép archive cục bộ src (đã có SHA256SUMS) lên NAS tại dst:
//
//  1. chép từng file vào <dst>.tmp-<ngẫu nhiên>, fsync từng file và thư mục;
//  2. đọc lại trên NAS, so sha256 với manifest;
//  3. đặt quyền chỉ đọc, đổi tên sang dst, fsync thư mục cha.
//
// Chưa đổi tên thì dst không tồn tại: lỗi giữa chừng chỉ để lại thư mục .tmp-* (lần chạy sau tự dọn).
// Chỉ một tiến trình được publish vào cùng dst tại một thời điểm (single writer).
func Publish(ctx context.Context, src, dst string) (PublishResult, error) {
	res := PublishResult{Path: dst}
	m, err := ReadManifest(src)
	if err != nil {
		return res, fmt.Errorf("archive: read manifest of %s: %w", src, err)
	}
	if err := Verify(src, m); err != nil {
		return res, err
	}
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return res, err
	}
	// Dọn thư mục tạm của lần chạy trước cùng dst.
	if stale, err := filepath.Glob(dst + ".tmp-*"); err == nil {
		for _, s := range stale {
			removeAll(s)
		}
	}

	tmp := dst + ".tmp-" + randomSuffix()
	if err := os.Mkdir(tmp, 0o755); err != nil {
		return res, err
	}
	ok := false
	defer func() {
		if !ok {
			removeAll(tmp)
		}
	}()
	for _, name := range append(m.Names(), ManifestFile) {
		if err := copyFile(ctx, filepath.Join(src, name), filepath.Join(tmp, name)); err != nil {
			return res, err
		}
	}
	if err := syncPath(tmp); err != nil {
		return res, err
	}
	if err := Verify(tmp, m); err != nil {
		return res, fmt.Errorf("archive: verify after copy to NAS: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}

	// Đổi tên thư mục cần quyền ghi trên chính nó (macOS, và Linux khi khác thư mục cha), nên đặt chỉ đọc
	// sau khi đổi tên.
	if _, err := os.Lstat(dst); err == nil {
		res.Orphan = fmt.Sprintf("%s.orphan-%s", dst, time.Now().UTC().Format("20060102T150405Z"))
		os.Chmod(dst, 0o755)
		if err := os.Rename(dst, res.Orphan); err != nil {
			os.Chmod(dst, 0o555)
			return res, fmt.Errorf("archive: move old archive %s aside: %w", dst, err)
		}
		os.Chmod(res.Orphan, 0o555)
	} else if !errors.Is(err, os.ErrNotExist) {
		return res, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return res, fmt.Errorf("archive: rename %s -> %s: %w", tmp, dst, err)
	}
	ok = true
	if err := os.Chmod(dst, 0o555); err != nil {
		return res, err
	}
	if err := syncPath(parent); err != nil {
		return res, err
	}
	return res, nil
}

// copyFile chép một file (chỉ đọc ở đích), fsync, dừng khi ctx bị huỷ.
func copyFile(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o444)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, ctxReader{ctx, in}); err != nil {
		out.Close()
		return fmt.Errorf("archive: copy %s: %w", src, err)
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return fmt.Errorf("archive: fsync %s: %w", dst, err)
	}
	return out.Close()
}

// ctxReader dừng đọc khi ctx bị huỷ (chép file nhiều GB lên NAS có thể lâu).
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// removeAll xoá cả thư mục đã đặt chỉ đọc.
func removeAll(dir string) {
	os.Chmod(dir, 0o755)
	os.RemoveAll(dir)
}

func randomSuffix() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}
