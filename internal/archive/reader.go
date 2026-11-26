package archive

import (
	"fmt"
	"os"

	"github.com/linxGnu/grocksdb"
)

// Reader mở archive để tra. Mọi DB mở qua cùng một Reader dùng chung một block cache, nên RAM có giới hạn
// dù tra nhiều ngày. An toàn khi dùng từ nhiều goroutine.
type Reader struct {
	opts    *grocksdb.Options
	release func()
	ro      *grocksdb.ReadOptions
}

// NewReader tạo Reader. logDir: thư mục cục bộ cho file LOG (không ghi vào thư mục archive trên NAS).
func NewReader(o Options, logDir string) (*Reader, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	r := &Reader{}
	r.opts, r.release = o.dbOptions(logDir)
	r.ro = grocksdb.NewDefaultReadOptions()
	r.ro.SetVerifyChecksums(true) // kiểm checksum mỗi block đọc ra: hỏng thì lỗi, không trả dữ liệu sai
	return r, nil
}

// Close giải phóng Reader. Đóng mọi DB đã mở trước.
func (r *Reader) Close() {
	r.ro.Destroy()
	r.release()
}

// DB là một archive đang mở chỉ đọc.
type DB struct {
	db *grocksdb.DB
	ro *grocksdb.ReadOptions
}

// Open mở archive tại dir chỉ đọc. Không ghi gì vào dir.
func (r *Reader) Open(dir string) (*DB, error) {
	db, err := grocksdb.OpenDbForReadOnly(r.opts, dir, false)
	if err != nil {
		return nil, fmt.Errorf("archive: open %s: %w", dir, err)
	}
	return &DB{db: db, ro: r.ro}, nil
}

// MultiGet tra nhiều key một lần. Kết quả cùng thứ tự với keys; key không có thì phần tử là nil.
// Giá trị đã được chép sang bộ nhớ Go, dùng được sau khi Close.
func (d *DB) MultiGet(keys [][]byte) ([][]byte, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	values, err := d.db.MultiGet(d.ro, keys...)
	if err != nil {
		return nil, fmt.Errorf("archive: MultiGet: %w", err)
	}
	defer values.Destroy()
	out := make([][]byte, len(values))
	for i, v := range values {
		if v.Exists() {
			out[i] = append([]byte(nil), v.Data()...)
		}
	}
	return out, nil
}

// Close đóng DB.
func (d *DB) Close() { d.db.Close() }
