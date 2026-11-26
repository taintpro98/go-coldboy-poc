# ColdBoy: yêu cầu
 
ColdBoy là archive service cho dữ liệu giao dịch lạnh: tự dump từ Oracle theo ngày lên NAS, client chỉ đọc qua API.
 
## Bảng nguồn (thí điểm đầu tiên)
 
`IBFT2_TRANSACTION_LOG` là **một trong các bảng nguồn**, thí điểm đầu tiên. ColdBoy dump từ đây theo `CREATED_AT` (partition range 1 ngày). Schema thực (82 cột):
 
```sql
CREATE TABLE "IBFT2_TRANSACTION_LOG" (
  "ID"                                          VARCHAR2(50 CHAR) NOT NULL,
  "TRANSACTION_ID"                              VARCHAR2(50 CHAR),
  "PRIMARY_ACCOUNT_NUMBER"                      VARCHAR2(40 CHAR),
  "PROCESSING_CODE"                             VARCHAR2(10 CHAR),
  "TRANSACTION_AMOUNT"                          VARCHAR2(20 CHAR),
  "SETTLEMENT_AMOUNT"                           NUMBER(20, 3),
  "CARDHOLDER_BILLING_AMOUNT"                   VARCHAR2(40 CHAR),
  "TRANSMISSION_DATE_AND_TIME"                  VARCHAR2(20 CHAR),
  "SETTLEMENT_CONVERSION_RATE"                  VARCHAR2(20 CHAR),
  "CARDHOLDER_BILLING_CONVERSION_RATE"          VARCHAR2(20 CHAR),
  "SYSTEM_TRACE_AUDIT_NUMBER"                   VARCHAR2(20 CHAR),
  "TIME_LOCAL_TRANSACTION"                      VARCHAR2(20 CHAR),
  "DATE_LOCAL_TRANSACTION"                      VARCHAR2(20 CHAR),
  "DATE_SETTLEMENT"                             VARCHAR2(20 CHAR),
  "MERCHANT_CATEGORY_CODE"                      VARCHAR2(20 CHAR),
  "ACCEPTING_INSTITUTION_COUNTRY_CODE"          VARCHAR2(20 CHAR),
  "POINT_OF_SERVICE_ENTRY_MODE_CODE"            VARCHAR2(20 CHAR),
  "POINT_OF_SERVICE_CONDITION_CODE"             VARCHAR2(20 CHAR),
  "ACCEPTING_INSTITUTION_IDENTIFICATION_CODE"   VARCHAR2(20 CHAR),
  "FORWARD_ID"                                  VARCHAR2(20 CHAR),
  "RETRIEVAL_REFERENCE_NUMBER"                  VARCHAR2(20 CHAR),
  "AUTHORIZATION_IDENTIFICATION_RESPONSE"       VARCHAR2(20 CHAR),
  "RESPONSE_CODE"                               VARCHAR2(20 CHAR),
  "CARD_ACCEPTOR_TERMINAL_IDENTIFICATION"       VARCHAR2(20 CHAR),
  "CARD_ACCEPTOR_IDENTIFICATION_CODE"           VARCHAR2(20 CHAR),
  "CARD_ACCEPTOR_NAME_AND_LOCATION"             VARCHAR2(50 CHAR),
  "ADDITIONAL_DATA_PRIVATE"                     VARCHAR2(1000 CHAR),
  "CUSTOMER_INFO"                               VARCHAR2(150 CHAR),
  "CUSTOMER_ADD_INFO"                           VARCHAR2(250 CHAR),
  "TRANSACTION_CURRENCY_CODE"                   NUMBER,
  "SETTLEMENT_CURRENCY_CODE"                    NUMBER,
  "CURRENCY_CODE_CARDHOLDER_BILLING"            NUMBER,
  "USER_DEFINED_FIELD"                          VARCHAR2(100 CHAR),
  "SERVICE_CODE"                                VARCHAR2(20 CHAR),
  "TRANSACTION_REFERENCE_NUMBER"                VARCHAR2(50 CHAR),
  "SETTLEMENT_CODE"                             NUMBER,
  "PAYMENT_CODE"                                VARCHAR2(20 CHAR),
  "RECEIVING_INSTITUTION_IDENTIFICATION_CODE"   VARCHAR2(20 CHAR),
  "FROM_ACCOUNT_IDENTIFICATION"                 VARCHAR2(35 CHAR),
  "TO_ACCOUNT_IDENTIFICATION"                   VARCHAR2(35 CHAR),
  "CONTENT_TRANSFERS"                           VARCHAR2(220 CHAR),
  "INFOR_CARDHOLDER_OR_ACCT_HOLDER_BENECIARY"   VARCHAR2(120 CHAR),
  "MESSAGE_AUTH_CODE"                           VARCHAR2(20 CHAR),
  "T24_STATUS"                                  VARCHAR2(20 CHAR),
  "FT"                                          VARCHAR2(20 CHAR),
  "W4_STATUS"                                   VARCHAR2(20 CHAR),
  "W4_REFERENCE_NUMBER"                         VARCHAR2(20 CHAR),
  "PARTNER_STATUS"                              VARCHAR2(20 CHAR),
  "TRANSACTION_STATUS"                          VARCHAR2(20 CHAR),
  "MAX_RETRY"                                   VARCHAR2(20 CHAR),
  "NAPAS_STATUS"                                VARCHAR2(20 CHAR),
  "REVERT_STATUS"                               VARCHAR2(20 CHAR),
  "RECONCILE_MB"                                VARCHAR2(20 CHAR),
  "RETRY_STATUS"                                VARCHAR2(20 CHAR),
  "RETRY_TIME"                                  TIMESTAMP(6),
  "RETRY_NUMBER"                                NUMBER,
  "CREATE_TIME"                                 DATE,
  "ERROR_CODE"                                  VARCHAR2(20 CHAR),
  "ERROR_DESC"                                  VARCHAR2(2000 CHAR),
  "WAY4_WALLET_REFERENCE_NUMBER"                VARCHAR2(100 CHAR),
  "WALLET_STATUS"                               VARCHAR2(20 CHAR),
  "NUMBER_TRANSACTION_QUERY"                    NUMBER,
  "ACTION_REVERT"                               VARCHAR2(20 CHAR),
  "CHANNEL"                                     VARCHAR2(50 CHAR),
  "SOURCE_CHANNEL"                              VARCHAR2(50 CHAR),
  "MSG_ID"                                      VARCHAR2(50 CHAR),
  "DIRECTION"                                   VARCHAR2(50 CHAR),
  "SOURCE_TYPE"                                 VARCHAR2(50 CHAR),
  "AMOUNT_BEFORE_CHARGE"                        VARCHAR2(50 CHAR),
  "CREATED_AT"                                  DATE NOT NULL,
  "MID_ACCOUNT"                                 VARCHAR2(100 CHAR),
  "RECONCILE_DATE"                              DATE,
  "TRANSACTION_TYPE"                            VARCHAR2(30 CHAR) DEFAULT 'REAL_TIME',
  "ASYNC_STATUS"                                VARCHAR2(50 CHAR),
  "BRANCH_CODE"                                 VARCHAR2(30 CHAR),
  "CREDIT_HIDDEN_ACCOUNT"                       VARCHAR2(100 CHAR),
  "TXN_REFERENCE"                               VARCHAR2(100),
  "ORIG_TRANSACTION_REFERENCE_NUMBER"           VARCHAR2(100),
  "HMAC_VALIDATE_RESULT"                        VARCHAR2(20),
  "SCANNED_DATE"                                DATE,
  "T24_APPROVED_TIME"                           DATE,
  "MARKUP_EXCHANGE_RATE"                        VARCHAR2(20),
  "FEE_AMOUNT"                                  VARCHAR2(20),
  "MARKUP_PROFIT_AMOUNT"                        VARCHAR2(20),
  "CHANNEL_SETTLEMENT_AMOUNT"                   NUMBER(20, 3),
  "META_DATA"                                   VARCHAR2(2000),
  CONSTRAINT "IBFT2_TRANSACTION_ONLINE_PK_NEW" PRIMARY KEY ("ID", "CREATED_AT")
) PARTITION BY RANGE ("CREATED_AT") INTERVAL (NUMTODSINTERVAL(1, 'DAY'))
  (PARTITION "PART_BASE" VALUES LESS THAN (TO_DATE('2024-01-01','YYYY-MM-DD')) NOCOMPRESS);
-- 6 index local: (TRANSACTION_STATUS,CREATED_AT), FT, SYSTEM_TRACE_AUDIT_NUMBER,
-- (TRANSACTION_ID,CREATED_AT), TRANSACTION_REFERENCE_NUMBER, (RECONCILE_DATE,...)
```
 
**Phân tích:** **82 cột**, đa phần là `VARCHAR2` chuẩn ISO 8583 (~20 CHAR) + cột ref/status (~20–100), vài cột meta dài (`ADDITIONAL_DATA_PRIVATE` 1000, `ERROR_DESC` 2000, `META_DATA` 2000) thường NULL hoặc lấp nhẹ. Khác biệt lớn so với giả định ban đầu: bảng thực **nhỏ hơn rất nhiều** so với "70 cột × 21 KB" — `VARCHAR2` chỉ lưu độ dài thực, không lấp đầy định nghĩa. Xem đánh giá lại trong phần [Ước lượng](#ước-lượng).
 
 
## Functional (API, HTTP/JSON)
 
ColdBoy là archive service **tra cứu theo nhu cầu** với cơ chế **async + webhook**: client gửi key cần tra, ColdBoy đọc archive và báo kết quả lại. Key đã có kết quả thì trả ngay, chưa có thì báo sau qua webhook.
 
### `POST /v1/admin/webhooks` — đăng ký webhook (admin)
 
**Chỉ admin** mới được dùng (prefix `/admin`). Đăng ký (hoặc cập nhật) URL nhận kết quả cho một namespace. Webhook gắn theo **namespace** — đăng ký 1 lần, ColdBoy tự tìm URL khi gửi kết quả, không cần truyền lại mỗi request. Một namespace có thể đăng ký nhiều webhook.
 
```json
{ "namespace": "ms-pp-ibft2", "url": "https://client.example.com/coldboy/callback" }
```
 
### `POST /v1/admin/dump` — chạy luồng dump ngay (admin)

**Chỉ admin.** Kích hoạt một lượt dump như lịch (mọi namespace, mọi ngày còn thiếu, tối đa `max_days_per_run`), chạy ở nền. Không có body.

- **202** `{"status":"started"}`: đã nhận, kết quả xem log (`manual run done/failed`).
- **409 `DUMP_RUNNING`**: đang có lượt dump chạy (kể cả do lịch), single writer nên không chạy chồng.
- **409 `DUMP_DISABLED`**: instance này tắt luồng dump (`dump.enabled=false`).

### `DELETE /v1/admin/dump` — dừng luồng dump (admin)

**Chỉ admin.** Yêu cầu lượt dump đang chạy (do lịch hay API) dừng **êm**: không bắt đầu ngày mới, ngày đang dump được chạy nốt (tối đa `dump.grace`) rồi lượt kết thúc. Hết `dump.timeout` cũng dừng theo cách này.

- **202** `{"status":"stopping"}`: đã nhận lệnh, không chờ dừng xong (xem log).
- **409 `DUMP_NOT_RUNNING`**: không có lượt nào đang chạy.
- **409 `DUMP_DISABLED`**: instance này tắt luồng dump.

### `POST /v1/records:lookup` — tra cứu batch (async)
 
Body:
 
```json
{
  "namespace": "ms-pp-ibft2",
  "date": "2025-05-01",
  "references": ["R1", "R2", "..."]
}
```
 
- `references` tối đa **1000 key**/lần.
- `date` là ngày archive của namespace (ColdBoy nhận từ client; nếu client gửi **timestamp**, ColdBoy tự convert về ngày).
- **Hạn mức:** ColdBoy kiểm tra hạn mức tháng của namespace (`QUERY_LIMIT_PER_MONTH`). Nếu `số key đã dùng trong tháng + số key của request > QUERY_LIMIT_PER_MONTH` → trả **HTTP 429**, không ghi vào bảng REQUEST.
- Với **từng key** (mỗi key độc lập, không quản lý lô):
  - **Đã có** kết quả trong bảng REQUEST → trả **`async=false`** + kết quả luôn.
  - **Chưa có** → INSERT dòng `PENDING`, trả **`async=true`** + `requestId`; khi xong ColdBoy gửi webhook riêng cho bản ghi này.
 
Response (1 phần tử/key):
 
```json
{
  "results": [
    { "reference": "R1", "async": false, "requestId": "...", "snapshot": { "..." } },
    { "reference": "R2", "async": true,  "requestId": "...", "snapshot": null }
  ]
}
```
 
### `GET /v1/requests/{requestId}` — query lại kết quả
 
Client chủ động lấy kết quả 1 yêu cầu (dự phòng khi webhook miss / muốn poll). Trả trạng thái (`PENDING` / `VALIDATED` / `FAILED`) + `SNAPSHOT` khi có.
 
### Webhook callback — ColdBoy → client
 
Khi job đọc xong một bản ghi, ColdBoy POST kết quả về các webhook `ACTIVE='Y'` của namespace. **Mỗi webhook = 1 bản ghi** (không gộp lô):
 
```json
{
  "requestId": "...",
  "namespace": "ms-pp-ibft2",
  "reference": "R2",
  "date": "2025-05-01",
  "status": "VALIDATED",
  "snapshot": { "..." }
}
```
 
### `GET /health`
 
Tình trạng service, kết nối Oracle, NAS.
 
## Non-functional
 
- Dump: ColdBoy tự đọc Oracle (JDBC) theo lịch hằng ngày, không nhận dữ liệu đẩy vào.
- Mỗi ngày (`CREATED_AT`) là một archive, ghi một lần, đủ 82 cột của bảng nguồn, giữ nguyên giá trị (số, thời gian, `NULL`).
- Single writer: một tiến trình ghi một archive; không ghi đồng thời, không cập nhật, không xoá bản ghi.
- Ghi ra ổ cục bộ, `fsync`, rồi chuyển lên NAS dưới tên tạm và đổi tên khi xong; lỗi giữa chừng thì không để lại archive dở.
- Toàn vẹn: từng file có SHA-256 (định dạng `sha256sum`, lưu cạnh archive và trong catalog), kiểm lại sau khi copy lên NAS.
- Mỗi lần đọc kiểm checksum phần dữ liệu đã đọc; hỏng thì báo lỗi, không trả dữ liệu sai.
- Không tự xoá dữ liệu ở Oracle; chủ nguồn xoá sau khi ngày ở trạng thái `archived` và đã verify.
- Chỉ một truy vấn: `REFERENCE` + `CREATED_AT` → bản ghi; không lọc cột khác, không đếm, không thống kê.
- Tài nguyên: pod tối đa 4 CPU / 4 GiB cho cả dump lẫn tra cứu; ưu tiên RAM thấp > dung lượng thấp > thời gian thấp.
- Quy mô: ~10 triệu dòng/ngày.
- Hiệu năng: tra 1 key dưới 1 giây; thời gian tra không tăng đáng kể theo kích thước file ngày; dump xong trong cửa sổ đêm.
- Định dạng và thư viện chuẩn, đọc được bằng công cụ chuẩn; cấm tự chế định dạng hoặc index/trailer riêng; pin phiên bản.
- NAS: sau khi hoàn tất, archive không bị ghi thêm (log, lock để ở ổ cục bộ).
- Nhiều bản ColdBoy đọc đồng thời; chỉ một job dump.
- Bảo mật: TLS, xác thực client, API admin tách quyền, log truy vấn; kết nối Oracle mã hoá.
- Ổn định, prod ready, thân thiện với dev; ngôn ngữ không bắt buộc.
 
## Ước lượng
 
Đánh giá lại theo bảng nguồn thực `IBFT2_TRANSACTION_LOG` (82 cột, đa phần VARCHAR2 ISO 8583 ngắn). Giả định ban đầu "70 cột × 21 KB/hàng" quá cao — `VARCHAR2` chỉ lưu độ dài thực, và đa số cột là chuẩn 20–50 CHAR, chỉ vài cột meta dài (1000/2000) thường NULL/lấp nhẹ.
 
### Giả định
 
- 10M dòng/ngày.
- **82 cột** (đếm từ schema thực). `avg_row_len` **ước lượng từ schema: ~1,5–2,5 KB/hàng** (chưa đo thực — cần `SELECT avg_row_len FROM dba_tables WHERE table_name='IBFT2_TRANSACTION_LOG'` để chốt). So với giả định cũ 21 KB → nhỏ hơn ~10×.
- Hệ số nén ZSTD lossless trên Parquet giữ như đã đo: dữ liệu lặp ~6.0 KB→ (tỷ lệ ~0,29 của bản gốc), ngẫu nhiên ~7.4 KB (tỷ lệ ~0,35). Nén ước lượng **~3×** so với dữ liệu thô Oracle.
- Số liệu phạm vi theo kịch bản trung bình `avg_row_len`:
 
| Kịch bản | avg_row_len | Sau nén ~3× | 1 ngày (10M) | 1 tháng (30 ngày) | 1 năm (365 ngày) |
|---|---|---|---|---|---|
| Thấp (lặp nhiều, meta NULL) | 1,5 KB | ~0,5 KB/dòng | **5 GB** | 150 GB | **1,8 TB** |
| **Trung bình (ước lượng)** | **2,0 KB** | **~0,7 KB/dòng** | **7 GB** | **210 GB** | **2,6 TB** |
| Cao (lấp nhiều meta) | 2,5 KB | ~0,85 KB/dòng | 8,5 GB | 255 GB | 3,1 TB |
 
### 1 ngày
 
- Kịch bản trung bình: 10M × ~0,7 KB ≈ **7 GB** (thay vì 60–74 GB theo giả định cũ).
- Biên độ: **5–8,5 GB**.
 
### 1 tháng (30 ngày)
 
- Kịch bản trung bình: 30 × 7 GB ≈ **210 GB** (thay vì 1,8–2,2 TB).
 
### 1 năm (365 ngày)
 
- Kịch bản trung bình: 365 × 7 GB ≈ **2,6 TB** (thay vì 22–27 TB).
 
> ⚠️ **Đây là ước lượng sơ bộ từ schema, chưa phải số đo.** `avg_row_len` thực và mức lặp của dữ liệu (đặc biệt độ lấp đầy của `ADDITIONAL_DATA_PRIVATE` / `META_DATA` / `ERROR_DESC`) quyết định con số. **Bắt buộc đo** `avg_row_len` + chạy dump thử 1 ngày trước khi chốt dung lượng NAS.
 
## Database design
 
Bốn bảng bổ trợ trong DB (Oracle) cho ColdBoy: **namespace** định nghĩa phạm vi dữ liệu, **catalog** theo dõi ngày đã archive (phần ghi), **yêu cầu** làm trung gian để ColdBoy nhận truy vấn, đọc file rồi phản hồi sau (phần đọc), và **webhook** nơi gửi kết quả. Không drop/delete dữ liệu Oracle — ColdBoy chỉ ghi các bảng bổ trợ, chủ nguồn quyết định xoá.
 
**Phân phạm vi:** mỗi transaction thuộc **đúng 1 namespace**. Mỗi namespace có **archive riêng theo ngày** — bảng catalog 1 dòng/ngày/namespace, read path luôn truy vấn theo `NAMESPACE + ARCHIVE_DATE`.
 
### ① COLD_NAMESPACE — namespace ColdBoy phục vụ
 
| Cột | Kiểu | Ghi chú |
|---|---|---|
| `NAMESPACE` | VARCHAR | **PK** — định danh namespace (vd `ms-pp-ibft2`) |
| `DESCRIPTION` | VARCHAR | Mô tả / chủ sở hữu namespace |
| `QUERY_LIMIT_PER_MONTH` | NUMBER | Hạn mức số **key** được tra trong 1 tháng, mặc định **2000** |
| `CREATED_AT` | TIMESTAMP | Thời điểm INSERT |
 
Mỗi namespace một archive riêng theo ngày; không có namespace thì không tra được (read path luôn cần `NAMESPACE`).
 
**Giới hạn truy vấn:** mỗi namespace chỉ được tra tối đa `QUERY_LIMIT_PER_MONTH` key trong một tháng (tính theo số key/ref, không phải số request). Khi lookup, ColdBoy đếm số key namespace đã tra từ đầu tháng (qua `COLD_ARCHIVE_REQUEST`: `COUNT(*) WHERE NAMESPACE=? AND CREATED_AT >= start_of_month`); nếu `đã dùng + số key mới trong request > QUERY_LIMIT_PER_MONTH` → **từ chối request** (HTTP 429), không ghi vào bảng REQUEST.
 
### ② COLD_ARCHIVE — catalog, 1 dòng/ngày/namespace đã archive
 
Mỗi dòng đại diện **một archive của một ngày thuộc một namespace** — archive có thể là **1 file duy nhất** hoặc **1 thư mục chứa nhiều file con** (nén chia nhỏ theo row-group / phân đoạn). Tên quy ước theo ngày `ibft2-YYYYMMDD` trong thư mục namespace; khi là thư mục thì nó là thư mục gốc của archive, các file con nằm trong đó.
 
| Cột | Kiểu | Ghi chú |
|---|---|---|
| `NAMESPACE` | VARCHAR | **PK** (composite với `ARCHIVE_DATE`) — namespace sở hữu archive, FK → `COLD_NAMESPACE` |
| `ARCHIVE_DATE` | DATE | **PK** — 1 dòng/ngày/namespace. CHECK constraint `ARCHIVE_DATE = TRUNC(ARCHIVE_DATE)` ép **chỉ lưu phần ngày** ở tầng DB — nếu lưu kèm giờ thì cùng ngày tạo 2 dòng khác giờ, phá "1 dòng/ngày" |
| `ARCHIVE_PATH` | VARCHAR | Đường dẫn dữ liệu archive: 1 file `/nas/cold/<namespace>/2025/05/ibft2-20250501.parquet` **hoặc** 1 thư mục `/nas/cold/<namespace>/2025/05/ibft2-20250501/` (cách lưu file/thư mục quyết sau, một cách cố định) |
| `RECORD_COUNT` | NUMBER | Số dòng trong archive (tổng nếu là thư mục) |
| `CHECKSUM` | VARCHAR | sha256 (định dạng `sha256sum`): 1 dòng cho file đơn; nếu là thư mục thì lưu checksum từng file con theo cú pháp `path=hash` (mỗi dòng một file) — đối chiếu khi verify |
| `ARCHIVE_SIZE_BYTES` | NUMBER | Dung lượng dữ liệu archive (tổng nếu là thư mục) — vận hành theo dõi |
| `ARCHIVE_STATUS` | VARCHAR | `ARCHIVED` — chỉ ghi sau khi archive hoàn chỉnh trên NAS |
| `CREATED_AT` | TIMESTAMP | Thời điểm INSERT |
 
Chống ghi hỏng: archive ghi ổ cục bộ → `fsync` → copy lên NAS dưới tên tạm → đổi tên khi xong. Chỉ khi archive hoàn chỉnh mới INSERT dòng `ARCHIVED`. Job chết giữa chừng chỉ còn archive tạm — ngày chưa có dòng → lần sau chạy lại xử tiếp, không mất dữ liệu, không ghi trùng (PK `(NAMESPACE, ARCHIVE_DATE)` + query NOT IN).
 
### ③ COLD_ARCHIVE_REQUEST — yêu cầu tra cứu + kết quả
 
ColdBoy nhận yêu cầu qua bảng này: ghi bản ghi `PENDING`, job đọc file rồi lưu kết quả `SNAPSHOT`, client query lại sau.
 
| Cột | Kiểu | Ghi chú |
|---|---|---|
| `ID` | VARCHAR | **PK** (UUID) |
| `NAMESPACE` | VARCHAR | Phạm vi dữ liệu của yêu cầu, FK → `COLD_NAMESPACE` |
| `RECORD_KEY` | VARCHAR | Key bản ghi cần tra cứu (gọi chung — ColdBoy không ràng buộc ngữ nghĩa key, chỉ unique trong namespace) |
| `ARCHIVE_DATE` | DATE | Ngày → xác định archive `ibft2-YYYYMMDD` (file hoặc thư mục) của namespace. CHECK constraint `ARCHIVE_DATE = TRUNC(ARCHIVE_DATE)` ép **chỉ lưu phần ngày** ở tầng DB — là thành phần idempotent key cùng `NAMESPACE` + `RECORD_KEY` |
| `STATUS` | VARCHAR | `PENDING` → `VALIDATED` / `FAILED` |
| `RETRY_COUNT` | NUMBER | Đếm retry khi đọc file fail |
| `SNAPSHOT` | CLOB/JSON | Toàn bộ 82 cột bản ghi (sau khi job đọc file) |
| `CREATED_AT` / `UPDATED_AT` | TIMESTAMP | &nbsp; |
 
Không partition theo ngày (tránh bị DBA drop). **UNIQUE(NAMESPACE, RECORD_KEY, ARCHIVE_DATE)** — bộ ba này là idempotent key: cùng một bản ghi trong cùng một ngày (của namespace) chỉ tồn tại **một** yêu cầu duy nhất, gửi lại không tạo dòng trùng (kể cả khi đang ở `FAILED`). SNAPSHOT giúp client đọc kết quả **không cần đọc file lại**. Archive ngày không tồn tại / hỏng → `FAILED` / tăng `RETRY_COUNT` → retry sau, không mất yêu cầu.
 
### ④ COLD_WEBHOOK — nơi ColdBoy gửi kết quả
 
Tách riêng khỏi namespace vì webhook là **config callback** (đời sống riêng, có thể đổi URL) trong khi namespace là **phạm vi dữ liệu**. Mỗi namespace có thể có **nhiều webhook** (URL chính, dự phòng, theo loại sự kiện).
 
| Cột | Kiểu | Ghi chú |
|---|---|---|
| `ID` | VARCHAR | **PK** (UUID) |
| `NAMESPACE` | VARCHAR | Namespace sở hữu webhook, FK → `COLD_NAMESPACE` |
| `URL` | VARCHAR | Endpoint nhận kết quả khi job đọc xong bản ghi của namespace |
| `ACTIVE` | VARCHAR | `Y`/`N` — bật/tắt nhận webhook |
| `CREATED_AT` / `UPDATED_AT` | TIMESTAMP | &nbsp; |
 
Khi gửi kết quả, ColdBoy lấy danh sách webhook `ACTIVE='Y'` của namespace và POST kết quả đến từng URL.
 
### Xử lý lỗi (tóm tắt)
 
| Tình huống | Hành vi | Vì sao an toàn |
|---|---|---|
| Job chết giữa lúc ghi archive | Còn archive tạm dở, chưa INSERT | Ngày chưa có dòng → chạy lại từ đầu |
| Job chết sau rename, trước INSERT | Archive có nhưng chưa có dòng | Lần sau dump lại, ghi archive mới cùng tên |
| NAS đầy / SQL lỗi | Catch, log, KHÔNG đánh dấu ARCHIVED | Ngày chưa có dòng → retry lần sau |
| Nhiều pod đọc đồng thời | Chỉ một job dump (single writer) | Không ghi trùng; PK là lưới an toàn |
| Archive ngày không tồn tại / rỗng | `FAILED` / tăng RETRY_COUNT | Key/date đã lưu → retry sau, không mất |
| DuckDB lỗi / archive hỏng | Catch, log, retry sau | Còn PENDING → job chạy lại xử tiếp |
| Memory OOM | Stream JdbcCursor + row-group pruning | Chỉ giữ 1 dòng/batch, không load cả file |
 
## Thiết kế tổng quan
 
Một landscape gồm hai luồng tách biệt: **Dump** (phần ghi — ColdBoy tự đọc Oracle, archive lên NAS) và **Read** (phần đọc — client tra cứu, ColdBoy đọc archive và trả kết quả qua webhook). Hai luồng chỉ giao nhau ở **archive trên NAS** và **DB bổ trợ**.
 
```mermaid
flowchart TB
    subgraph Oracle["Oracle"]
        SRC["Bảng OFFLINE<br/>(~10M dòng/ngày)<br/>chủ nguồn, không xoá bởi ColdBoy"]
        DB["DB bổ trợ ColdBoy"]
    end
 
    subgraph NAS["NAS"]
        ARC["Archive Parquet<br/>/nas/cold/&lt;namespace&gt;/YYYY/MM/<br/>ibft2-YYYYMMDD<br/>(file hoặc thư mục)"]
    end
 
    subgraph ColdBoy["ColdBoy Service"]
        JOBDUMP["Job Dump<br/>(đêm, single writer)"]
        API["API:<br/>lookup · requests · webhook"]
        JOBREAD["Job Read<br/>(đọc archive, DuckDB)"]
        DBCAT["Catalog + Request + Webhook"]
    end
 
    subgraph Client["Client"]
        CLIENTAPP["Client app"]
        ADMIN["Admin"]
    end
 
    %% Dump path (ghi)
    SRC -->|"JDBC stream 10k<br/>mỗi ngày/namespace"| JOBDUMP
    JOBDUMP -->|"ghi + fsync + rename"| ARC
    JOBDUMP -->|"INSERT catalog ARCHIVED<br/>sau khi xong"| DB
 
    %% Read path (đọc)
    CLIENTAPP -->|"POST /v1/records:lookup<br/>namespace + date + references"| API
    API -->|"INSERT PENDING<br/>hạn mức 2000/tháng"| DBCAT
    API -->|"async=true + requestId<br/>(đã có thì async=false)"| CLIENTAPP
    DBCAT -->|"gom PENDING theo ngày"| JOBREAD
    JOBREAD -->|"DuckDB read_parquet<br/>key + archive"| ARC
    JOBREAD -->|"SNAPSHOT → VALIDATED"| DBCAT
    DBCAT -->|"webhook ACTIVE<br/>1 webhook = 1 bản ghi"| CLIENTAPP
    ADMIN -->|"POST /v1/admin/webhooks<br/>+ dump/verify"| API
    API --> DB
 
    %% liên kết các bảng bổ trợ
    DB --> DBCAT
```
 
Các bảng bổ trợ của ColdBoy (trong Oracle) làm cầu nối: **catalog** (`COLD_ARCHIVE`) theo dõi ngày đã dump, **request** (`COLD_ARCHIVE_REQUEST`) nhận yêu cầu tra cứu, **webhook** (`COLD_WEBHOOK`) nơi gửi kết quả, **namespace** (`COLD_NAMESPACE`) định nghĩa phạm vi + hạn mức. Chi tiết các bảng ở các phần trên.