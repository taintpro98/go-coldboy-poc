# ColdBoy

Archive service cho dữ liệu giao dịch lạnh: dump Oracle theo ngày lên NAS (RocksDB, mỗi ngày một DB),
client tra cứu async qua API + webhook. Yêu cầu: `docs/SYSTEM_DESIGN.md`. Cấu hình RocksDB kế thừa kết luận
benchmark ở `../parquet-profile/report.md` (SstFileWriter + ingest, ZSTD + dictionary 64 KB, index/bloom phân vùng,
MultiGet trên DB mở read-only).

Go 1.27.4, cgo + librocksdb 11.13.2 qua grocksdb (tag `grocksdb_clean_link`, chỉ ZSTD). Máy dev macOS:
`brew install rocksdb`; Makefile tự đặt `CGO_CFLAGS` / `CGO_LDFLAGS` / `GOFLAGS`, nên chạy test và build qua `make`.
Docker build librocksdb tĩnh từ mã nguồn (pin version + sha256). IDE (gopls) cần cùng biến môi trường, ví dụ VS Code:
`"go.toolsEnvVars": {"GOFLAGS": "-tags=grocksdb_clean_link", "CGO_CFLAGS": "-I/opt/homebrew/include", "CGO_LDFLAGS": "-L/opt/homebrew/lib"}`. Oracle đi qua godror:
lúc chạy cần Oracle Instant Client. SQLite dùng modernc.org/sqlite (Go thuần).

## Lệnh

```bash
make test                 # go test ./... (kèm cờ cgo cho RocksDB)
make vet
make swagger              # sinh lại swagger/ từ chú thích handler
make build                # bin/coldboy, bin/migrate
make docker               # image coldboy:dev (docker build -f docker/Dockerfile .)
make run                  # API + lịch dump + lịch lookup, Swagger UI tại http://localhost:8080/docs

make migrate              # migrate up theo database trong configs/config.yml (mặc định SQLite ./data/coldboy.db)
make migrate-status

# Cấu hình: configs/config.yml (mẫu, đủ key), configs/config.local.yml (docker dev local); file cấu hình
# khác trong configs/ bị gitignore. Chọn file: COLDBOY_CONFIG=/path/config.yml. Mật khẩu Oracle không ghi vào file:
# dùng password: ${COLDBOY_ORACLE_PASSWORD} hoặc password_file trỏ tới file secret.
```

## Cấu trúc

```
cmd/
  coldboy/                   main duy nhất (fx): chạy 3 luồng độc lập API + lịch dump + lịch lookup; chú thích Swagger
  migrate/                   up | status, chạy migration cho Oracle hoặc SQLite
internal/
  database/                  fx: mở *sql.DB theo database.driver trong cấu hình, đóng khi tắt
  trigger/                   phần kích hoạt của từng luồng, tách khỏi nghiệp vụ
    apiserver/               luồng API: HTTP server gin (route ở routes/), tắt êm
    scheduler/               luồng theo lịch (cron trong tiến trình, mỗi luồng cron riêng, không chạy chồng,
                             huỷ lượt đang chạy khi tắt): DumpModule → dump, LookupModule → lookup.Worker
  storage/                   interface Store + kiểu dữ liệu + cài đặt SQL dùng chung (SQLStore + Dialect)
    oracle/                  Dialect Oracle (TO_DATE/TO_TIMESTAMP, FOR UPDATE, FETCH FIRST, CLOB)
    sqlite/                  Dialect SQLite
    storagetest/             bộ test hợp đồng chung; Oracle: COLDBOY_TEST_ORACLE=host:port/service
  source/                    SELECT * bảng nguồn theo ngày, sắp theo key (byte) + ID; mỗi dòng → JSON giữ kiểu
                             (NUMBER → số, DATE/TIMESTAMP → chuỗi giờ trong DB, NULL/'' → null)
  archive/                   RocksDB, value là []byte (không biết định dạng bản ghi):
                             Writer: SstFileWriter → ingest vào DB cục bộ, fsync, SHA256SUMS
                             Publish: chép NAS tên tạm → kiểm sha256 → đổi tên, chỉ đọc; archive cũ cùng tên → .orphan-*
                             Reader: mở read-only, MultiGet, kiểm checksum block; block cache dùng chung; không ghi NAS
                             DayPath: <root>/<namespace>/YYYY/MM/<prefix>-YYYYMMDD
  dump/                      Service.Run: ngày chưa archive (start_date → hôm nay - min_age_days) → source →
                             gộp dòng trùng key thành mảng JSON → RocksDB → NAS → catalog
  lookup/                    Service: nhận tra cứu (hạn mức tháng, idempotent); Worker.Run: PENDING → MultiGet →
                             VALIDATED/FAILED (NOT_FOUND) + outbox webhook; ngày chưa dump thì chờ; lỗi đọc thì
                             retry có backoff; gửi webhook song song, gửi lại có backoff
  httpapi/                   handler (kèm chú thích Swagger), middleware (access log; TLS, xác thực sau), DTO
routes/                      khai báo route gin: /health, /v1/records:lookup, /v1/requests/:id, /v1/admin/webhooks,
                             /swagger; middleware xác thực client/admin gắn theo nhóm route
pkg/                         thư viện dùng chung, không phụ thuộc internal/
  oracle/                    cấu hình + mở kết nối Oracle (pool, timeout, TLS)
  sqlite/                    cấu hình + mở kết nối SQLite
swagger/                     spec Swagger sinh bởi swag (docs.go, swagger.json, swagger.yaml), không sửa tay
migrations/                  migrations.go: nhúng file SQL, runner (bảng COLD_SCHEMA_MIGRATION, checksum từng file)
  oracle/NNNN_*.sql          DDL các bảng COLD_* cho Oracle, chạy theo thứ tự tên; đã chạy thì không sửa
  sqlite/NNNN_*.sql          DDL tương ứng cho SQLite, cùng danh sách version với oracle/
configs/                     config.yml (mẫu), config.local.yml (docker dev local; file khác bị gitignore) + config.go: struct Config gồm mọi phần (api, dump, lookup,
                             archive, database), đọc YAML đè lên mặc định, ${BIEN} từ env, key lạ là lỗi
docker/                      Dockerfile (Oracle Linux 9 + Instant Client, build từ thư mục gốc: make docker)
scripts/dev/oracle-init/     tạo bảng IBFT2 + dữ liệu mẫu 5 ngày cho Oracle của docker-compose.dev.yml
test/integration/            test với Oracle (testcontainers) và RocksDB thật
test/testdata/               dữ liệu mẫu nhỏ
docs/                        SYSTEM_DESIGN.md, adr/ (quyết định kiến trúc)
```

Test đơn vị nằm cạnh code (`*_test.go`) theo chuẩn Go.
