// Package archive lưu và đọc archive ngày của ColdBoy bằng RocksDB: mỗi ngày của một namespace là một DB
// (một thư mục), ghi một lần rồi chỉ đọc.
//
//   - Writer: ghi các cặp key/value đã sắp tăng dần ra một file SST (SstFileWriter) rồi ingest vào DB mới ở
//     ổ cục bộ; không qua WAL, memtable hay compaction. Xong thì fsync và ghi SHA256SUMS.
//   - Publish: chép DB lên NAS dưới tên tạm, kiểm sha256, đổi sang tên thật (archive dở không bao giờ mang
//     tên thật).
//   - Reader: mở DB read-only, MultiGet; RocksDB kiểm checksum từng block đọc ra. Không ghi gì vào thư mục
//     archive (LOG để ở thư mục cục bộ).
//
// Package không biết định dạng value: key và value là []byte, mã hoá bản ghi là việc của nơi gọi. Cấu hình
// mặc định là cấu hình đã đo ở POC parquet-profile (report.md): ZSTD mức 3 + dictionary 64 KB, block 64 KB,
// bloom 10 bit/key, index và filter phân vùng, block cache 64 MiB.
//
// Build cần cgo + librocksdb và tag grocksdb_clean_link, link thêm zstd (xem Makefile, docker/Dockerfile).
package archive

import (
	"errors"
	"fmt"

	"github.com/linxGnu/grocksdb"
)

// Options là tham số RocksDB của archive. Đổi tham số nén chỉ ảnh hưởng archive ghi sau; archive cũ vẫn
// đọc được vì tham số nén nằm trong chính file SST.
type Options struct {
	BlockSize         int  // kích thước block dữ liệu (byte) trước khi nén
	BloomBitsPerKey   int  // 0 = tắt bloom filter
	BlockCacheBytes   int  // block cache LRU, dùng chung cho mọi DB mà một Reader mở
	PartitionedIndex  bool // index + filter chia mảnh: mỗi lần tra chỉ nạp mảnh cần, không tăng theo cỡ file
	MetadataBlockSize int  // cỡ một mảnh index/filter khi PartitionedIndex
	ZstdLevel         int
	// ZstdDictBytes > 0 bật ZSTD dictionary (lưu trong meta block của SST). TrainBytes: lượng mẫu để train;
	// DictBufferBytes: giới hạn dữ liệu giữ trong RAM để lấy mẫu (0 của RocksDB là giữ cả file — không dùng).
	ZstdDictBytes       int
	ZstdTrainBytes      int
	ZstdDictBufferBytes int
}

// DefaultOptions là cấu hình đã chọn ở POC.
func DefaultOptions() Options {
	return Options{
		BlockSize:           64 << 10,
		BloomBitsPerKey:     10,
		BlockCacheBytes:     64 << 20,
		PartitionedIndex:    true,
		MetadataBlockSize:   4 << 10,
		ZstdLevel:           3,
		ZstdDictBytes:       64 << 10,
		ZstdTrainBytes:      6400 << 10,
		ZstdDictBufferBytes: 64 << 20,
	}
}

// Validate kiểm tham số trước khi dùng.
func (o Options) Validate() error {
	var errs []error
	if o.BlockSize < 1<<10 {
		errs = append(errs, fmt.Errorf("archive: BlockSize must be >= 1024, got %d", o.BlockSize))
	}
	if o.BloomBitsPerKey < 0 {
		errs = append(errs, errors.New("archive: BloomBitsPerKey must not be negative"))
	}
	if o.BlockCacheBytes < 1<<20 {
		errs = append(errs, fmt.Errorf("archive: BlockCacheBytes must be >= 1 MiB, got %d", o.BlockCacheBytes))
	}
	if o.PartitionedIndex && o.MetadataBlockSize < 1<<10 {
		errs = append(errs, fmt.Errorf("archive: MetadataBlockSize must be >= 1024, got %d", o.MetadataBlockSize))
	}
	if o.ZstdLevel < 1 || o.ZstdLevel > 22 {
		errs = append(errs, fmt.Errorf("archive: ZstdLevel must be in [1, 22], got %d", o.ZstdLevel))
	}
	if o.ZstdDictBytes < 0 {
		errs = append(errs, errors.New("archive: ZstdDictBytes must not be negative"))
	}
	if o.ZstdDictBytes > 0 && (o.ZstdTrainBytes < o.ZstdDictBytes || o.ZstdDictBufferBytes < o.ZstdTrainBytes) {
		errs = append(errs, errors.New("archive: requires ZstdDictBytes <= ZstdTrainBytes <= ZstdDictBufferBytes"))
	}
	return errors.Join(errs...)
}

// dbOptions dựng options native. logDir: thư mục cục bộ chứa file LOG của RocksDB, để không ghi gì vào
// thư mục archive. Trả hàm giải phóng mọi đối tượng native (Go GC không dọn chúng).
func (o Options) dbOptions(logDir string) (*grocksdb.Options, func()) {
	cache := grocksdb.NewLRUCache(uint64(o.BlockCacheBytes))
	table := grocksdb.NewDefaultBlockBasedTableOptions()
	table.SetBlockSize(o.BlockSize)
	if o.BloomBitsPerKey > 0 {
		table.SetFilterPolicy(grocksdb.NewBloomFilter(float64(o.BloomBitsPerKey)))
	}
	table.SetBlockCache(cache)
	// Index và filter nằm trong block cache (RAM có giới hạn), ưu tiên cao để không bị block dữ liệu đẩy ra.
	table.SetCacheIndexAndFilterBlocks(true)
	table.SetCacheIndexAndFilterBlocksWithHighPriority(true)
	table.SetPinL0FilterAndIndexBlocksInCache(true)
	if o.PartitionedIndex {
		table.SetIndexType(grocksdb.KTwoLevelIndexSearchIndexType)
		table.SetPartitionFilters(true)
		table.SetMetadataBlockSize(uint64(o.MetadataBlockSize))
		table.SetPinTopLevelIndexAndFilter(true)
	}

	opts := grocksdb.NewDefaultOptions()
	opts.SetBlockBasedTableFactory(table)
	opts.SetDbLogDir(logDir)
	opts.SetParanoidChecks(true)
	// SstFileWriter dùng bottommost_compression khi có, nên đặt cả hai cho giống nhau.
	opts.SetCompression(grocksdb.ZSTDCompression)
	opts.SetBottommostCompression(grocksdb.ZSTDCompression)
	co := grocksdb.NewCompressionOptions(-14, o.ZstdLevel, 0, o.ZstdDictBytes)
	opts.SetCompressionOptions(co)
	opts.SetBottommostCompressionOptions(co, true)
	if o.ZstdDictBytes > 0 {
		opts.SetCompressionOptionsZstdMaxTrainBytes(o.ZstdTrainBytes)
		opts.SetBottommostCompressionOptionsZstdMaxTrainBytes(o.ZstdTrainBytes, true)
		opts.SetCompressionOptionsMaxDictBufferBytes(uint64(o.ZstdDictBufferBytes))
		opts.SetBottommostCompressionOptionsMaxDictBufferBytes(uint64(o.ZstdDictBufferBytes), true)
	}
	return opts, func() {
		opts.Destroy()
		table.Destroy()
		cache.Destroy()
	}
}
