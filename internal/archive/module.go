package archive

import (
	"path/filepath"
	"time"

	"go.uber.org/fx"

	"coldboy/configs"
)

// Module cung cấp Store (đường dẫn + tham số) và *Reader dùng chung cho fx. Reader chỉ được tạo khi có thành
// phần cần nó (worker tra cứu), đóng khi tắt service.
var Module = fx.Module("archive", fx.Provide(NewStore, newReader))

// Store gom đường dẫn và tham số archive lấy từ cấu hình.
type Store struct {
	Root    string // thư mục gốc trên NAS
	WorkDir string // thư mục cục bộ
	Options Options
}

// NewStore đọc phần archive của cấu hình.
func NewStore(cfg configs.Config) (Store, error) {
	s := Store{Root: cfg.Archive.Root, WorkDir: cfg.Archive.WorkDir, Options: OptionsFrom(cfg.Archive.RocksDB)}
	return s, s.Options.Validate()
}

// OptionsFrom đổi tham số RocksDB trong cấu hình sang Options.
func OptionsFrom(r configs.RocksDB) Options {
	return Options{
		BlockSize:           r.BlockSize,
		BloomBitsPerKey:     r.BloomBitsPerKey,
		BlockCacheBytes:     r.BlockCacheBytes,
		PartitionedIndex:    r.PartitionedIndex,
		MetadataBlockSize:   r.MetadataBlockSize,
		ZstdLevel:           r.ZstdLevel,
		ZstdDictBytes:       r.ZstdDictBytes,
		ZstdTrainBytes:      r.ZstdTrainBytes,
		ZstdDictBufferBytes: r.ZstdDictBufferBytes,
	}
}

// DayPath trả thư mục archive trên NAS của một ngày.
func (s Store) DayPath(namespace, prefix string, day time.Time) (string, error) {
	return DayPath(s.Root, namespace, prefix, day)
}

// LocalPath trả thư mục ghi tạm cục bộ của một ngày (cùng cấu trúc với NAS, dưới <work_dir>/staging).
func (s Store) LocalPath(namespace, prefix string, day time.Time) (string, error) {
	return DayPath(filepath.Join(s.WorkDir, "staging"), namespace, prefix, day)
}

// WriterLogDir là thư mục LOG của RocksDB khi ghi.
func (s Store) WriterLogDir() string { return filepath.Join(s.WorkDir, "log", "writer") }

// ReaderLogDir là thư mục LOG của RocksDB khi đọc.
func (s Store) ReaderLogDir() string { return filepath.Join(s.WorkDir, "log", "reader") }

func newReader(lc fx.Lifecycle, s Store) (*Reader, error) {
	r, err := NewReader(s.Options, s.ReaderLogDir())
	if err != nil {
		return nil, err
	}
	lc.Append(fx.StopHook(r.Close))
	return r, nil
}
