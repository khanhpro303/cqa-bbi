# Biến môi trường

File `.env.example` trong repository là danh sách triển khai đầy đủ nhất. Trang này giải thích các nhóm quan trọng, giá trị bắt buộc và cách giữ bí mật. Khi nâng cấp, luôn so sánh `.env` đang dùng với `.env.example` của đúng commit hoặc image mới.

## Quy tắc an toàn

- Không commit `.env`, token, DSN hoặc file credential.
- Dùng secret khác nhau giữa production, staging và máy phát triển.
- Sau khi đổi biến, tạo lại container liên quan. `docker compose restart` không nạp lại môi trường.
- Không in `docker compose config` vào log công khai vì kết quả có thể chứa secret đã nội suy.
- Khi xoay `ENCRYPTION_KEY`, cần kế hoạch cho dữ liệu đã mã hóa. Không thay khóa tùy ý trên hệ thống đang có dữ liệu.

## Bắt buộc để app khởi động

| Biến | Ý nghĩa | Yêu cầu |
|---|---|---|
| `DB_PASSWORD` | Mật khẩu user MySQL của CQA | Không được trống |
| `JWT_SECRET` | Ký access và refresh token | Tối thiểu 32 ký tự |
| `ENCRYPTION_KEY` | Mã hóa credential lưu trong database | Đúng 32 byte |

`MYSQL_ROOT_PASSWORD` do service MySQL trong Compose sử dụng khi khởi tạo database. App không đọc biến này trực tiếp, nhưng bản cài Compose cần nó.

Tạo giá trị ngẫu nhiên:

```bash
openssl rand -hex 16  # 32 ký tự, dùng cho DB_PASSWORD hoặc ENCRYPTION_KEY
openssl rand -hex 32  # 64 ký tự, dùng cho JWT_SECRET
```

## Server và URL công khai

| Biến | Mặc định trong app | Ghi chú |
|---|---|---|
| `SERVER_HOST` | `127.0.0.1` | Compose production đặt `0.0.0.0` |
| `SERVER_PORT` | `8080` | Port HTTP của app phía sau nginx |
| `APP_ENV` | `development` | Compose production ghi đè thành `production` |
| `APP_URL` | Trống | URL dự phòng cho link trong thông báo |
| `CQA_PUBLIC_URL` | Trống | Origin công khai dùng cho một số file đính kèm |
| `CQA_DROPSHIP_PUBLIC_URL` | Trống | URL webhook Dropship, fallback về `APP_URL` |
| `APP_INTERNAL_BASE_URL` | Trống | URL nội bộ để sidecar gọi app |

Dùng URL HTTPS đầy đủ, không thêm đường dẫn cuối, ví dụ `https://cqa.example.com`.

## Database và hàng đợi

| Biến | Mặc định | Ghi chú |
|---|---|---|
| `DB_HOST` | `localhost` | Compose app đặt `db` |
| `DB_PORT` | `3306` | MySQL |
| `DB_USER` | `cqa` | User ứng dụng |
| `DB_NAME` | `cqa` | Database chính |
| `POSTGRES_URL` | Trống | Kho bán hàng chỉ đọc; thiếu thì một số tra cứu không dùng được |
| `REDIS_URL` | `redis://localhost:6379/0` | Hàng đợi và khóa xử lý; phải truy cập được từ container app |

`POSTGRES_URL` chứa mật khẩu nên chỉ đặt trong secret store hoặc `.env` được bảo vệ. Dùng một tài khoản chỉ đọc nếu chức năng chỉ cần đọc kho bán hàng.

## Bảo mật và giới hạn

| Biến | Mặc định | Ghi chú |
|---|---|---|
| `INTERNAL_IMPORT_SECRET` | Fallback về `JWT_SECRET` | Nên đặt secret riêng cho import nội bộ |
| `RATE_LIMIT_PER_IP` | `500` | Request/phút theo IP, cho request chưa đăng nhập (đăng nhập, webhook, token hết hạn) |
| `RATE_LIMIT_PER_USER` | `1000` | Request/phút cho mỗi người đã đăng nhập. Nhiều người dùng chung một mạng văn phòng không tính chung hạn mức. |
| `AI_MAX_TOKENS` | `16384` | Trần token phản hồi AI |

Các secret relay như `CQA_MESSENGER_RELAY_SECRET`, `CQA_ABZ_EXPORT_SECRET`, `PERSONAL_ZALO_CHATBOT_SECRET` và `PERSONAL_ZALO_GATEWAY_ADMIN_SECRET` phục vụ các trust boundary khác nhau. Không tái sử dụng cùng một giá trị giữa các boundary.

## HTTPS

| Biến | Mặc định | Ghi chú |
|---|---|---|
| `LEGO_DOMAIN` | Trống | Trống thì nginx chạy HTTP |
| `LEGO_EMAIL` | `admin@example.com` trong entrypoint | Nên luôn đặt email thật khi bật SSL |

Xem [Tên miền và SSL](/guide/domain-ssl).

## Đăng nhập Facebook và Google

| Biến | Mặc định | Ghi chú |
|---|---|---|
| `FACEBOOK_APP_ID` | Trống | Public app ID |
| `FACEBOOK_APP_SECRET` | Trống | Chỉ dùng ở backend |
| `FACEBOOK_API_VERSION` | `v26.0` | Phiên bản Graph API |
| `FACEBOOK_PAGE_LOGIN_CONFIG_ID` | Trống | Cấu hình Login for Business cho luồng Page |
| `GOOGLE_OAUTH_CLIENT_ID` | Trống | OAuth Web client |
| `GOOGLE_OAUTH_CLIENT_SECRET` | Trống | Chỉ dùng ở backend |

Client này cũng dùng để nối tài khoản Google đứng tên ghi chú mới của [second brain](/admin/drive-knowledge#train-chuan-bi). Khi dùng việc đó, bật thêm Google Drive API trong dự án Google Cloud của client.

Callback Google:

```text
https://<domain>/api/v1/auth/google/callback
```

Callback Facebook dùng dispatcher chung:

```text
https://<domain>/api/v1/channels/facebook/callback
```

Để trống cặp client ID/secret sẽ tắt hoặc ẩn luồng tương ứng. Không đặt client secret vào frontend.

## Zalo OA và Personal Zalo

| Biến | Mặc định | Ghi chú |
|---|---|---|
| `ZALO_OA_SECRET_KEY` | Trống | Secret xác minh chữ ký webhook OA |
| `ZALO_WEBHOOK_SIGNATURE` | Chế độ enforce khi không phải `log` hoặc `off` | Nên thử `log` trước khi enforce secret mới |
| `PERSONAL_ZALO_GATEWAY_BASE_URL` | Trống | URL nội bộ tới gateway |
| `PERSONAL_ZALO_GATEWAY_SYNC_INTERVAL_SEC` | `900` trong Compose | Chu kỳ flush batch |
| `PERSONAL_ZALO_GATEWAY_MAX_BATCH_CONVERSATIONS` | `20` trong Compose | Số hội thoại tối đa mỗi batch |
| `PERSONAL_ZALO_GATEWAY_MAX_MESSAGES_PER_CONVERSATION` | `200` trong Compose | Số tin tối đa mỗi hội thoại |
| `PERSONAL_ZALO_GATEWAY_REQUEST_TIMEOUT_MS` | `20000` trong Compose | Timeout request của gateway |

Gateway và app phải dùng đúng các shared secret theo vai trò. Cổng quản trị gateway không nên mở công khai.

## AI và embedding

Các nhóm chính:

- `LANGFLOW_EMBEDDING_API_KEY`, `LANGFLOW_EMBEDDING_MODEL`, `LANGFLOW_EMBEDDING_BASE_URL` cho embedding tương thích OpenAI. Tên còn chữ Langflow nhưng app gọi thẳng nhà cung cấp, nên **giữ lại** cả sau khi gỡ Langflow.
- `LANGFLOW_API_URL`, `LANGFLOW_API_KEY`, `LANGFLOW_FLOW_ID`, `LANGFLOW_PUBLIC_FLOW_ID` chỉ dành cho agent còn chạy Langflow. Để trống khi cài mới, bỏ theo [hướng dẫn gỡ Langflow](/admin/langflow-to-native).
- `ASTRA_DB_*` cho Astra DB.
- `CHAT_MEMORY_VECTOR_STORE`, `CHAT_MEMORY_ASTRA_COLLECTION`, `CHAT_MEMORY_VECTORIZE_*` cho chỉ mục bộ nhớ chat.
- `CHAT_MEMORY_EMBEDDING_*` cho model embedding của bộ nhớ và kho kiến thức.
- `UNSTRUCTURED_API_URL`, `UNSTRUCTURED_API_KEY` cho phân tích tài liệu tải lên.

Model, kích thước vector và collection phải tương thích. Đổi model embedding mà giữ index cũ có thể làm kết quả tìm kiếm sai hoặc ghi vector không đúng kích thước.

## Lưu trữ chat và bộ nhớ

| Biến | Mặc định | Ghi chú |
|---|---|---|
| `CHAT_MEMORY_ENABLED` | `true` | Ghi và tổng hợp bộ nhớ chat |
| `CHAT_MEMORY_SUMMARIZE_IDLE_MINUTES` | `0` | `0` dùng timeout phiên cộng khoảng đệm |
| `CHAT_MEMORY_VECTOR_RETENTION_DAYS` | `365` | Thời gian giữ chỉ mục vector |
| `CHAT_MESSAGE_RETENTION_DAYS` | `730` | `0` là giữ không giới hạn |
| `CHAT_PERSONAL_ZALO_MESSAGE_RETENTION_DAYS` | `0` | Mặc định giữ tin Personal Zalo |

Thời hạn phiên agent có thể được cấu hình ở giao diện. Các biến `AGENT_SESSION_RETENTION_DAYS` và `AGENT_SESSION_RUN_RETENTION_DAYS` là mặc định cấp triển khai.

## Cờ tính năng triển khai

| Biến | Mặc định | Tác dụng |
|---|---|---|
| `CQA_MESSENGER_JOURNEY_ENABLED` | `false` | Bật Messenger Journey V2 |
| `CQA_PANCAKE_SOCKET_ENABLED` | `false` | Bật listener nhãn Pancake realtime |
| `CQA_CLOUDIFY_ORDER_WATCH_ENABLED` | `true` | Cho phép watcher Cloudify chạy; tenant vẫn phải bật trong app |
| `ERP_EMBEDDING_FUZZY_ENABLED` | `true` | Tìm sản phẩm gần đúng bằng embedding |
| `ASTRA_RAW_CHAT_HISTORY_WRITE` | `false` | Chỉ bật khi flow không tự lưu raw history |

Một cờ cấp deployment không tự cấp quyền trong workspace. Tính năng vẫn chịu cấu hình tenant, role và permission của route.

## Nguồn Drive cho đối soát {#drive-doi-soat}

[Gửi đối soát](/usage/reconciliation) dùng một nguồn tệp riêng trên máy chủ. Liên kết thư mục ở [Tài liệu chatbot → Google Drive](/admin/drive-knowledge) không thiết lập nguồn này.

| Biến | Ý nghĩa |
| --- | --- |
| `ZALO_RECONCILIATION_TENANT_ID` | Mã công ty được phép dùng nguồn |
| `ZALO_RECONCILIATION_DRIVE_ROOT_ID` | Mã thư mục gốc chứa tệp đối soát |
| `ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_FILE` | Đường dẫn tới tệp thông tin tài khoản dịch vụ mà tiến trình đọc được |
| `ZALO_RECONCILIATION_PERIOD_CELL`, `ZALO_RECONCILIATION_CUSTOMER_CELL` | Ô chứa kỳ và ô định danh khách trong mẫu bảng tính |
| `ZALO_RECONCILIATION_PERIOD_REGEXP`, `ZALO_RECONCILIATION_SUMMARY_FIELDS` | Quy tắc đọc kỳ và các trường cần trích cho phần tóm tắt |
| `ZALO_RECONCILIATION_MODES` | Danh sách chế độ được phép trong hội thoại, phân cách bằng dấu phẩy. Các giá trị là `zalo_oa`, `personal_zalo`, `internbot`. |

Kiểm tra mã khách và kỳ nhận diện được trên tệp mẫu trước khi sử dụng lịch gửi. Không đặt nội dung tệp khóa vào phần mô tả tác vụ.

## Tích hợp chuyên biệt

`.env.example` còn có các nhóm cho Browser MCP runner, nguồn khuyến mãi chỉ đọc, Dropship, ảnh xác nhận đơn, giới hạn Cloudify và gửi đối soát. Chỉ bật khi đã đọc tài liệu của tính năng và có tài khoản dịch vụ với quyền tối thiểu.

**Browser MCP** chạy qua Steel hoặc Kitesurf (Cloudflare) không cần biến nào: image của app đặt sẵn `BROWSER_MCP_EMBEDDED_DIR`, còn key của nhà cung cấp lưu theo từng công ty trong app. Chỉ đặt `BROWSER_TASK_RUNNER_URL` khi dùng runner riêng có Chromium. Xem [Tác vụ trình duyệt](/admin/browser-tasks#configure-the-runner).

**[Nói với trợ lý](/admin/app-chat#noi-voi-tro-ly)** không cần đặt biến nào: image của app đặt sẵn `VOICE_DIR=/opt/voice`. Muốn tắt thì ghi `VOICE_DIR=` (trống) trong `.env` rồi chạy `docker compose up -d app`: nút micro ẩn đi và bot Telegram không nhận tin thoại.

Không sao chép endpoint, tenant ID hoặc credential từ một môi trường khác chỉ vì chúng xuất hiện trong file ví dụ cũ. Mỗi môi trường phải có giá trị riêng được chủ hệ thống xác nhận.
