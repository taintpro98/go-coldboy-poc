.PHONY: build test vet swagger migrate migrate-status run docker dev-up

BIN := bin

# RocksDB qua grocksdb (cgo). Tag grocksdb_clean_link: chỉ link librocksdb + zstd (codec duy nhất dùng), không
# kéo lz4/snappy/zlib. macOS: librocksdb từ Homebrew (brew install rocksdb), bản .dylib tự kéo zstd.
# Linux: đặt ROCKSDB_PREFIX tới nơi cài librocksdb (Dockerfile build sẵn bản tĩnh).
BREW           := $(shell brew --prefix 2>/dev/null)
ROCKSDB_PREFIX ?= $(if $(BREW),$(BREW),/usr/local)
export GOFLAGS    ?= -tags=grocksdb_clean_link
export CGO_CFLAGS ?= -I$(ROCKSDB_PREFIX)/include
ifeq ($(shell uname),Darwin)
export CGO_LDFLAGS ?= -L$(ROCKSDB_PREFIX)/lib
else
export CGO_LDFLAGS ?= -L$(ROCKSDB_PREFIX)/lib -L$(ROCKSDB_PREFIX)/lib64 -lzstd -lm
endif

build: swagger
	go build -o $(BIN)/coldboy ./cmd/coldboy
	go build -o $(BIN)/migrate ./cmd/migrate

test:
	go test ./...

vet:
	go vet ./...

# Sinh lại swagger/ từ chú thích @Router trong internal/httpapi (swag pin trong go.mod, chạy bằng go tool).
swagger:
	go generate ./cmd/coldboy

# Cấu hình DB lấy từ configs/config.yml (đổi file bằng COLDBOY_CONFIG).
migrate:
	go run ./cmd/migrate up

migrate-status:
	go run ./cmd/migrate status

run:
	go run ./cmd/coldboy

# Image chứa coldboy + migrate; context là thư mục gốc, ignore ở docker/Dockerfile.dockerignore.
IMAGE ?= coldboy:dev
docker:
	docker build -f docker/Dockerfile -t $(IMAGE) .

# Docker dev local: build image rồi chạy nền Oracle + migrate + coldboy (configs/config.local.yml).
dev-up:
	docker compose -f docker-compose.dev.yml up -d --build
