# Image ColdBoy: /usr/local/bin/coldboy (API + lịch dump + lịch lookup) và /usr/local/bin/migrate.
# Build từ thư mục gốc repo: docker build -f docker/Dockerfile -t coldboy .
# Image không chứa cấu hình hay file migration: mount /etc/coldboy/config.yml và thư mục migrations khi chạy.

FROM golang:1.27.4-alpine AS builder

# RocksDB (cgo, grocksdb) lấy từ gói Alpine; Oracle dùng go-ora (Go thuần), không cần Instant Client.
RUN apk add --no-cache build-base rocksdb-dev

WORKDIR /app
COPY go.* ./
RUN go mod download

COPY . ./
ENV CGO_ENABLED=1 GOFLAGS=-tags=grocksdb_clean_link
RUN go build -trimpath -ldflags="-s -w" -o /app/coldboy ./cmd/coldboy
RUN go build -trimpath -ldflags="-s -w" -o /app/migrate ./cmd/migrate

FROM alpine:3.24

RUN apk add --no-cache rocksdb ca-certificates \
 && adduser -D -u 10001 coldboy \
 && mkdir -p /var/lib/coldboy/data/work /var/lib/coldboy/data/nas \
 && chown -R coldboy:coldboy /var/lib/coldboy

COPY --from=builder /app/coldboy /app/migrate /usr/local/bin/

USER coldboy
WORKDIR /var/lib/coldboy
ENV GIN_MODE=release COLDBOY_CONFIG=/etc/coldboy/config.yml GOMEMLIMIT=2GiB
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/coldboy"]
