package archive

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/linxGnu/grocksdb"
)

// Writer ghi một archive (một DB RocksDB) vào thư mục cục bộ. Dùng: CreateWriter → Put nhiều lần (key tăng
// dần nghiêm ngặt) → Finish; lỗi giữa chừng thì Abort. Không dùng đồng thời từ nhiều goroutine.
type Writer struct {
	dir, sstPath, logDir string
	opts                 *grocksdb.Options
	release              func()
	env                  *grocksdb.EnvOptions
	sst                  *grocksdb.SSTFileWriter
	lastKey              []byte
	records              int64
	closed               bool
}

// Stats là kết quả một archive đã ghi xong.
type Stats struct {
	Records  int64    // số cặp key/value
	Bytes    int64    // tổng dung lượng file dữ liệu (không tính SHA256SUMS)
	Manifest Manifest // sha256 từng file, cũng đã ghi ra <dir>/SHA256SUMS
}

// CreateWriter chuẩn bị ghi archive vào dir (chưa được tồn tại). logDir: thư mục cục bộ chứa file LOG của
// RocksDB; mỗi archive một thư mục con write-*, xoá khi Finish thành công, giữ lại khi lỗi để xem nguyên nhân.
func CreateWriter(dir, logDir string, o Options) (*Writer, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if _, err := os.Stat(dir); err == nil {
		return nil, fmt.Errorf("archive: %s already exists", dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	runLog, err := os.MkdirTemp(logDir, "write-")
	if err != nil {
		return nil, err
	}
	w := &Writer{dir: dir, sstPath: dir + ".sst", logDir: runLog}
	w.opts, w.release = o.dbOptions(runLog)
	w.env = grocksdb.NewDefaultEnvOptions()
	w.sst = grocksdb.NewSSTFileWriter(w.env, w.opts)
	if err := w.sst.Open(w.sstPath); err != nil {
		w.Abort()
		return nil, fmt.Errorf("archive: open SST %s: %w", w.sstPath, err)
	}
	return w, nil
}

// Put thêm một cặp. Key phải lớn hơn key trước theo thứ tự byte (nguồn phải sắp theo NLS_SORT=BINARY).
func (w *Writer) Put(key, value []byte) error {
	if w.closed {
		return errors.New("archive: Writer is closed")
	}
	if len(key) == 0 {
		return errors.New("archive: empty key")
	}
	if w.records > 0 && bytes.Compare(key, w.lastKey) <= 0 {
		return fmt.Errorf("archive: key not increasing: %q after %q (duplicate key, or source not sorted by bytes)", key, w.lastKey)
	}
	if err := w.sst.Put(key, value); err != nil {
		return fmt.Errorf("archive: ghi key %q: %w", key, err)
	}
	w.lastKey = append(w.lastKey[:0], key...)
	w.records++
	return nil
}

// Finish đóng SST, ingest vào DB mới, fsync mọi file và ghi SHA256SUMS. Lỗi thì dọn sạch như Abort.
func (w *Writer) Finish() (Stats, error) {
	if w.closed {
		return Stats{}, errors.New("archive: Writer is closed")
	}
	stats, err := w.finish()
	if err != nil {
		w.Abort()
		return Stats{}, err
	}
	w.closeNative()
	os.RemoveAll(w.logDir)
	return stats, nil
}

func (w *Writer) finish() (Stats, error) {
	// SstFileWriter không tạo được file rỗng: ngày không có dòng nào thì chỉ tạo DB rỗng.
	if w.records > 0 {
		if err := w.sst.Finish(); err != nil {
			return Stats{}, fmt.Errorf("archive: finish SST: %w", err)
		}
	}
	w.opts.SetCreateIfMissing(true)
	w.opts.SetErrorIfExists(true)
	db, err := grocksdb.OpenDb(w.opts, w.dir)
	if err != nil {
		return Stats{}, fmt.Errorf("archive: create DB %s: %w", w.dir, err)
	}
	if w.records > 0 {
		ingest := grocksdb.NewDefaultIngestExternalFileOptions()
		ingest.SetMoveFiles(true)
		err = db.IngestExternalFile([]string{w.sstPath}, ingest)
		ingest.Destroy()
	}
	db.Close()
	if err != nil {
		return Stats{}, fmt.Errorf("archive: ingest SST: %w", err)
	}
	os.Remove(w.sstPath) // MoveFiles đã chuyển file vào DB; còn sót (copy thay vì link) thì xoá

	m, err := BuildManifest(w.dir)
	if err != nil {
		return Stats{}, err
	}
	if err := m.Write(w.dir); err != nil {
		return Stats{}, err
	}
	if err := syncDir(w.dir, m); err != nil {
		return Stats{}, err
	}
	return Stats{Records: w.records, Bytes: m.Bytes(), Manifest: m}, nil
}

// Abort huỷ archive dở: giải phóng native và xoá thư mục, file SST tạm. Gọi nhiều lần không sao.
func (w *Writer) Abort() {
	w.closeNative()
	os.Remove(w.sstPath)
	os.RemoveAll(w.dir)
}

func (w *Writer) closeNative() {
	if w.closed {
		return
	}
	w.closed = true
	if w.sst != nil {
		w.sst.Destroy()
	}
	if w.env != nil {
		w.env.Destroy()
	}
	if w.release != nil {
		w.release()
	}
}

// syncDir fsync từng file trong manifest, SHA256SUMS và chính thư mục.
func syncDir(dir string, m Manifest) error {
	names := append(m.Names(), ManifestFile)
	for _, name := range names {
		if err := syncPath(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return syncPath(dir)
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("archive: fsync %s: %w", path, err)
	}
	return nil
}
