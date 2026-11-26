# Chạy ColdBoy bằng Docker local

Cần Docker Desktop (Compose v2). Mọi lệnh chạy từ thư mục gốc repo.

## 1. Khởi động

```bash
make up
```

Lần đầu build image (vài phút) và Oracle khởi tạo ~1-2 phút. Thứ tự tự động:
`oracle` (healthy) → `migrate` (chạy migration rồi thoát) → `coldboy`.

- API: http://localhost:8080 · Swagger: http://localhost:8080/docs · Health: http://localhost:8080/health
- Oracle từ máy host: `localhost:1522/FREEPDB1`, user/mật khẩu `coldboy` / `coldboy`
- Cấu hình dùng: `configs/config.local.yml` (dump mỗi 1 phút, worker tra cứu mỗi 5 giây)

`migrate` hiện `Exited` (stack màu cam trong Docker Desktop) là bình thường: nó chạy xong là thoát.

## 2. Dữ liệu mẫu

Khi Oracle khởi tạo volume mới, `scripts/dev/oracle-init/01_ibft2.sql` tạo bảng `IBFT2_TRANSACTION_LOG` với 5 ngày
gần nhất (500 dòng/ngày). Key dạng `FT<YYYYMMDD><5 số>`, ví dụ `FT2026112300001`. Sau khoảng 1 phút, lượt dump đầu
archive các ngày này (xem log `dump ngày xong`).

Xem các ngày có dữ liệu:

```bash
docker compose -f docker-compose.dev.yml exec oracle bash -c \
  "echo \"select trunc(created_at), count(*) from ibft2_transaction_log group by trunc(created_at) order by 1;\" \
  | sqlplus -s coldboy/coldboy@localhost/FREEPDB1"
```

## 3. Thử API

```bash
# Đăng ký webhook (tuỳ chọn; URL phải tới được từ container, máy host là host.docker.internal)
# API admin dùng Basic auth: user admin, password là COLDBOY_ADMIN_API_KEY (dev mặc định dev-admin-key)
curl -u admin:dev-admin-key -X POST localhost:8080/v1/admin/webhooks -H 'Content-Type: application/json' \
  -d '{"namespace":"ms-pp-ibft2","url":"http://host.docker.internal:18999/cb"}'

# Tra cứu: key mới trả async=true + requestId
curl -X POST 'localhost:8080/v1/records:lookup' -H 'Content-Type: application/json' \
  -d '{"namespace":"ms-pp-ibft2","date":"2026-11-23","references":["FT2026112300001","FT2026112300099"]}'

# Vài giây sau: gọi lại cùng body (trả async=false + snapshot), hoặc lấy theo requestId
curl localhost:8080/v1/requests/<requestId>
```

## 4. Lệnh hay dùng

```bash
make up                                                  # build lại và chạy lại sau khi sửa code
make down                                                # dừng, giữ dữ liệu
make clean                                               # dừng và xoá sạch (Oracle, NAS giả lập);
                                                         # lần up sau tạo lại bảng + dữ liệu mẫu
make migrate-status                                      # trạng thái migration
docker compose -f docker-compose.dev.yml logs -f coldboy # log service (oracle / migrate tương tự)
```

## 5. Lỗi thường gặp

| Hiện tượng | Cách xử lý |
|---|---|
| Cổng 8080 hoặc 1522 bị chiếm | Tắt tiến trình đang dùng cổng, hoặc đổi `ports` trong `docker-compose.dev.yml` |
| `coldboy` không lên | `logs migrate` / `logs oracle`: coldboy chỉ chạy khi migrate thành công |
| Không có bảng `IBFT2_TRANSACTION_LOG` | Script mẫu chỉ chạy với volume Oracle mới: `make clean` rồi `make up` |
| Tra cứu trả `ARCHIVE_NOT_READY` lâu | Ngày đó chưa được dump; chờ lượt dump (1 phút) hoặc xem log `dump ngày lỗi` |
| Ngày tra ngoài phạm vi (400) | Ngày phải trong `[start_date, hôm nay]` của namespace (`configs/config.local.yml`) |
