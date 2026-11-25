# syntax=docker/dockerfile:1
#
# Image ColdBoy: /usr/local/bin/coldboy (API + lịch dump + lịch lookup trong một tiến trình) và /usr/local/bin/migrate.
# Build từ thư mục gốc repo:
#
#   docker build -f docker/Dockerfile -t coldboy .
#   docker run --rm -p 8080:8080 coldboy
#   docker run --rm -v ./my.yml:/etc/coldboy/config.yml --entrypoint migrate coldboy up
#
# Cấu hình: /etc/coldboy/config.yml (bản mẫu configs/config.yml), mount file khác đè lên khi chạy thật.
#
# Mọi stage cùng Oracle Linux 9: godror và grocksdb (cgo) liên kết glibc/libstdc++ của bản build, và Oracle
# Instant Client cài chuẩn nhất qua yum repo của Oracle trên chính Oracle Linux.

# Pin theo digest (multi-arch) để build lặp lại được; cập nhật có chủ đích khi vá bảo mật.
ARG OL_IMAGE=oraclelinux:9-slim@sha256:2aec3940ecce6e008c59040c9e62945ad6ecb810ce893253e216b49732546132

# ---- rocksdb: librocksdb tĩnh, chỉ bật ZSTD ----
FROM ${OL_IMAGE} AS rocksdb

# Cùng bản đã đo ở POC (parquet-profile/report.md). Mã nguồn kiểm sha256.
ARG ROCKSDB_VERSION=11.13.2
ARG ROCKSDB_SHA256=6f12f408c4876175b1de73cfefcdd1baf0001ad8d799c1a09320d96e4fd213b5

RUN microdnf -y install gcc-c++ cmake make tar gzip libzstd-devel && microdnf clean all

# PORTABLE=1: không tối ưu theo CPU máy build (-march=native), chạy được trên mọi máy cùng kiến trúc.
# Tắt test, tool, gflags và mọi codec trừ ZSTD; chỉ build thư viện tĩnh.
RUN set -eux; \
    curl -fsSLo /tmp/rocksdb.tgz "https://github.com/facebook/rocksdb/archive/refs/tags/v${ROCKSDB_VERSION}.tar.gz"; \
    echo "${ROCKSDB_SHA256}  /tmp/rocksdb.tgz" | sha256sum -c -; \
    mkdir /tmp/rocksdb; \
    tar -C /tmp/rocksdb --strip-components=1 -xzf /tmp/rocksdb.tgz; \
    cmake -S /tmp/rocksdb -B /tmp/rocksdb/build \
      -DCMAKE_BUILD_TYPE=Release \
      -DPORTABLE=1 \
      -DFAIL_ON_WARNINGS=OFF \
      -DROCKSDB_BUILD_SHARED=OFF \
      -DWITH_ZSTD=ON -DWITH_LZ4=OFF -DWITH_SNAPPY=OFF -DWITH_ZLIB=OFF -DWITH_BZ2=OFF \
      -DWITH_GFLAGS=OFF -DWITH_TESTS=OFF -DWITH_ALL_TESTS=OFF \
      -DWITH_BENCHMARK_TOOLS=OFF -DWITH_TOOLS=OFF -DWITH_CORE_TOOLS=OFF; \
    cmake --build /tmp/rocksdb/build --target rocksdb -j"$(nproc)"; \
    mkdir -p /opt/rocksdb/lib; \
    cp /tmp/rocksdb/build/librocksdb.a /opt/rocksdb/lib/; \
    cp -r /tmp/rocksdb/include /opt/rocksdb/include; \
    rm -rf /tmp/rocksdb /tmp/rocksdb.tgz

# ---- build ----
FROM ${OL_IMAGE} AS build

ARG GO_VERSION=1.27.4
ARG GO_SHA256_AMD64=7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840
ARG GO_SHA256_ARM64=3392582988a273a87ab5043ee1b2c9c17a2c3c00580bf9326c47a2e0aaaeac92
ARG TARGETARCH

RUN microdnf -y install gcc gcc-c++ tar gzip libzstd-devel && microdnf clean all

# Go tải từ go.dev và kiểm sha256 đã pin (không dùng image golang: glibc khác Oracle Linux 9).
RUN set -eux; \
    case "${TARGETARCH}" in \
      amd64) sha="${GO_SHA256_AMD64}" ;; \
      arm64) sha="${GO_SHA256_ARM64}" ;; \
      *) echo "kiến trúc không hỗ trợ: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSLo /tmp/go.tgz "https://go.dev/dl/go${GO_VERSION}.linux-${TARGETARCH}.tar.gz"; \
    echo "${sha}  /tmp/go.tgz" | sha256sum -c -; \
    tar -C /usr/local -xzf /tmp/go.tgz; \
    rm /tmp/go.tgz

COPY --from=rocksdb /opt/rocksdb /opt/rocksdb

# grocksdb_clean_link: chỉ link librocksdb (tĩnh, nằm trong binary) + zstd/libstdc++ của hệ thống.
ENV PATH=/usr/local/go/bin:${PATH} \
    GOTOOLCHAIN=local \
    CGO_ENABLED=1 \
    GOFLAGS=-tags=grocksdb_clean_link \
    CGO_CFLAGS=-I/opt/rocksdb/include \
    CGO_LDFLAGS="-L/opt/rocksdb/lib -lzstd -lm"

WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/root/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/root/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    set -eux; \
    go build -trimpath -ldflags="-s -w" -o /out/coldboy ./cmd/coldboy; \
    go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate

# ---- runtime ----
FROM ${OL_IMAGE}

# Oracle Instant Client (godror nạp libclntsh lúc chạy). basiclite: bản gọn, thông báo lỗi tiếng Anh.
# libstdc++, libzstd: thư viện động mà RocksDB trong binary cần.
ARG INSTANT_CLIENT_VERSION=23.26.4.0.0
RUN microdnf -y install oracle-instantclient-release-23ai-el9 \
 && microdnf -y install oracle-instantclient-basiclite-${INSTANT_CLIENT_VERSION} libstdc++ libzstd \
 && microdnf clean all

COPY --from=build /out/coldboy /out/migrate /usr/local/bin/
COPY configs/config.yml /etc/coldboy/config.yml

# Chạy không phải root. /var/lib/coldboy: chỗ ghi cục bộ (SQLite, archive đang ghi, LOG RocksDB) — mount
# volume khi chạy thật; NAS mount riêng và trỏ archive.root tới đó.
RUN mkdir -p /var/lib/coldboy/data/work /var/lib/coldboy/data/nas && chown -R 10001:10001 /var/lib/coldboy
USER 10001:10001
WORKDIR /var/lib/coldboy

# GOMEMLIMIT: giới hạn mềm heap Go như POC (pod 4 GiB, chừa phần còn lại cho RocksDB/Oracle client native).
ENV GIN_MODE=release \
    COLDBOY_CONFIG=/etc/coldboy/config.yml \
    GOMEMLIMIT=2GiB
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/coldboy"]
