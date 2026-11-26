# ColdBoy. Chạy service bằng Docker (make up); máy host chỉ để build, test, sinh swagger.
# make help: liệt kê lệnh.

.DEFAULT_GOAL := help
.PHONY: help build test integration-test vet swagger gen up down clean migrate migrate-status

# make gen 1000000: số ngay sau "gen" là số dòng (biến thành target rỗng để make không báo lỗi).
ifeq (gen,$(firstword $(MAKECMDGOALS)))
  GEN_ARG := $(word 2,$(MAKECMDGOALS))
  ifneq ($(GEN_ARG),)
    N := $(GEN_ARG)
    $(eval $(GEN_ARG):;@:)
  endif
endif
N     ?= 1000
DAYS  ?= 1
START ?=
OUT   ?= data/seed.csv

# RocksDB qua grocksdb (cgo). Tag grocksdb_clean_link: chỉ link librocksdb + zstd (codec duy nhất dùng), không
# kéo lz4/snappy/zlib. macOS: librocksdb từ Homebrew (brew install rocksdb), bản .dylib tự kéo zstd.
# Linux: đặt ROCKSDB_PREFIX tới nơi cài librocksdb (Dockerfile dùng gói rocksdb của Alpine).
BREW           := $(shell brew --prefix 2>/dev/null)
ROCKSDB_PREFIX ?= $(if $(BREW),$(BREW),/usr/local)
export GOFLAGS    ?= -tags=grocksdb_clean_link
export CGO_CFLAGS ?= -I$(ROCKSDB_PREFIX)/include
ifeq ($(shell uname),Darwin)
export CGO_LDFLAGS ?= -L$(ROCKSDB_PREFIX)/lib
else
export CGO_LDFLAGS ?= -L$(ROCKSDB_PREFIX)/lib -L$(ROCKSDB_PREFIX)/lib64 -lzstd -lm
endif

BIN     := bin
COMPOSE := docker compose -f docker-compose.dev.yml

help: ## Liệt kê lệnh
	@awk 'BEGIN {FS = ":.*## "} /^##@/ {printf "\n%s\n", substr($$0, 5)} /^[a-z-]+:.*## / {printf "  make %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

##@ Code (máy host)

build: ## Build bin/coldboy, bin/migrate
	go build -o $(BIN)/coldboy ./cmd/coldboy
	go build -o $(BIN)/migrate ./cmd/migrate

test: ## Unit test (SQLite, RocksDB; test cần Oracle tự bỏ qua)
	go test ./...

integration-test: ## E2E (Docker): namespace mới, 1000 dòng → dump → tra lô 100 → kiểm qua webhook; giữ NAS ở data/integration/nas
	go test -tags integration -count=1 -timeout 30m -v ./test/integration/ ; \
	status=$$?; docker compose -f docker-compose.test.yml down -v --remove-orphans >/dev/null 2>&1; exit $$status

vet: ## go vet
	go vet ./...

swagger: ## Sinh lại swagger/ sau khi sửa handler hoặc DTO
	go generate ./cmd/coldboy

gen: ## Sinh N dòng IBFT2 giả ra data/seed.csv: make gen 1000000 [DAYS=1 START=YYYY-MM-DD OUT=...]
	go run ./scripts/gen -n $(N) -days $(DAYS) $(if $(START),-start $(START)) -o $(OUT)

##@ Docker dev local (docker-compose.dev.yml, configs/config.local.yml)

up: ## Build image rồi chạy nền Oracle → migrate → coldboy
	$(COMPOSE) up -d --build

down: ## Dừng, giữ dữ liệu
	$(COMPOSE) down

clean: ## Dừng và xoá dữ liệu (Oracle, NAS giả lập); lần up sau tạo lại bảng + dữ liệu mẫu
	$(COMPOSE) down -v

migrate: ## Chạy migration (up) trên Oracle của stack
	$(COMPOSE) run --rm migrate -dir /migrations up

migrate-status: ## Trạng thái migration
	$(COMPOSE) run --rm migrate -dir /migrations status
