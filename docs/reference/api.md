# REST API

CQA dùng REST API dưới tiền tố `/api/v1`. Phần lớn endpoint được thiết kế cho giao diện CQA và có thể thay đổi cùng phiên bản ứng dụng. Khi tích hợp, hãy ghim phiên bản triển khai, kiểm tra quyền của tài khoản dịch vụ và chỉ dùng các route cần thiết.

## URL và xác thực

```text
https://cqa.example.com/api/v1
```

Sau khi đăng nhập, gửi access token trong header:

```http
Authorization: Bearer <access_token>
Content-Type: application/json
```

Access token có thời hạn 15 phút. Refresh token nằm trong cookie HttpOnly `cqa_refresh_token`, có đường dẫn `/api/v1/auth` và thời hạn 7 ngày. Client trình duyệt cần gửi cookie khi gọi refresh.

```bash
curl --request POST \
  --cookie-jar cookies.txt \
  --header 'Content-Type: application/json' \
  --data '{"email":"user@example.com","password":"<password>"}' \
  https://cqa.example.com/api/v1/auth/login
```

Không ghi token, cookie hoặc body đăng nhập vào log ứng dụng tích hợp.

## Setup và đăng nhập

| Method | Path | Xác thực | Mô tả |
|---|---|---|---|
| `GET` | `/setup/status` | Không | Trả `needs_setup` |
| `POST` | `/setup` | Không | Tạo user quản trị đầu tiên, chỉ khi chưa có user |
| `POST` | `/auth/login` | Không | Đăng nhập, trả access token và đặt refresh cookie |
| `POST` | `/auth/refresh` | Refresh cookie | Cấp access token mới |
| `POST` | `/auth/logout` | Không bắt buộc bearer | Xóa refresh cookie |
| `GET` | `/profile` | Bearer | Hồ sơ user hiện tại |

Mật khẩu setup phải có ít nhất 8 ký tự, gồm một chữ hoa và một chữ số. Sau khi đã có user, `POST /setup` trả `403 setup_already_completed`.

## Workspace và phân quyền

Các tài nguyên nghiệp vụ dùng đường dẫn:

```text
/api/v1/tenants/:tenantId/...
```

Middleware kiểm tra ba lớp theo route:

1. Bearer token hợp lệ.
2. User là thành viên của `tenantId`.
3. Role hoặc quyền tài nguyên cho hành động `r`, `w`, `d`.

Một số route cần đồng thời nhiều quyền. Ví dụ dữ liệu nhắc nợ có thể cần cả `jobs` và `crm`. Việc có quyền mở một trang không tự động cấp quyền ghi hoặc xóa.

Các lỗi quyền thường gặp:

| HTTP | `error` | Ý nghĩa |
|---|---|---|
| `401` | `authorization_required` | Thiếu bearer token |
| `401` | `invalid_token` | Token sai hoặc hết hạn |
| `403` | `tenant_access_denied` | User không thuộc workspace |
| `403` | `insufficient_role` | Route yêu cầu role cao hơn |
| `403` | `permission_denied` | Thiếu quyền tài nguyên/hành động |

## Bản đồ endpoint chính

Đây là nhóm route tiêu biểu để định hướng. Handler trong `backend/api/router.go` là nguồn chính xác cho phiên bản đang chạy.

### Workspace và thành viên

| Method | Path | Điều kiện chính |
|---|---|---|
| `GET` | `/tenants` | Đã đăng nhập |
| `POST` | `/tenants` | Đã đăng nhập |
| `GET` | `/tenants/:tenantId` | Thành viên workspace |
| `PUT` | `/tenants/:tenantId` | Owner hoặc Admin |
| `GET` | `/tenants/:tenantId/users` | Thành viên workspace |
| `POST` | `/tenants/:tenantId/users/invite` | Owner mời Admin hoặc Member. Admin chỉ mời Member. |
| `PUT` | `/tenants/:tenantId/users/:userId/role` | Owner quản lý vai trò. Admin chỉ chỉnh quyền của Member, không được nâng vai trò. |
| `DELETE` | `/tenants/:tenantId/users/:userId` | Owner |

### Kênh và tin nhắn

| Method | Path | Quyền chính |
|---|---|---|
| `GET` | `/tenants/:tenantId/channels` | `channels:r` |
| `POST` | `/tenants/:tenantId/channels` | `channels:w` |
| `GET` | `/tenants/:tenantId/channels/:channelId` | `channels:r` |
| `PUT` | `/tenants/:tenantId/channels/:channelId` | `channels:w`. Từ chối `account_owners` và `staff_account` trong `metadata`; dùng route `account-owners` |
| `DELETE` | `/tenants/:tenantId/channels/:channelId` | `channels:d` |
| `GET` | `/tenants/:tenantId/channels/:channelId/account-owners` | `channels:r` |
| `PUT` | `/tenants/:tenantId/channels/:channelId/account-owners` | Owner hoặc Admin |
| `POST` | `/tenants/:tenantId/channels/:channelId/sync` | `channels:w` |
| `POST` | `/tenants/:tenantId/channels/:channelId/test` | `channels:r` |
| `GET` | `/tenants/:tenantId/conversations` | `messages:r` |
| `GET` | `/tenants/:tenantId/conversations/:conversationId/messages` | `messages:r` |
| `GET` | `/tenants/:tenantId/conversations/:conversationId/sender-avatars` | `messages:r` |
| `POST` | `/tenants/:tenantId/conversations/:conversationId/messages` | `messages:w`, thêm `company_zalo:w` với Zalo công ty; Zalo riêng của nhân viên chỉ chủ gửi được. `send_at` (RFC 3339, trong 30 ngày tới, chỉ tin chữ) để hẹn giờ, `replaces` là `id` tin hẹn được thay |
| `GET` | `/tenants/:tenantId/conversations/:conversationId/accounts` | `messages:r` |
| `DELETE` | `/tenants/:tenantId/conversations/:conversationId/outgoing/:outgoingId` | `messages:w`, chỉ tin của chính mình. Tin hẹn đang gửi hoặc đã gửi: `409 too_late` |
| `GET` | `/tenants/:tenantId/scheduled-messages` | `messages:r`, chỉ tin mình đã hẹn và chưa gửi |
| `POST` | `/tenants/:tenantId/conversations/:conversationId/read` | `messages:r` |
| `GET` | `/tenants/:tenantId/conversations/:conversationId/threads` | `messages:r` |
| `GET` | `/tenants/:tenantId/conversations/:conversationId/evaluations` | `messages:r` |
| `GET` | `/tenants/:tenantId/conversations/export` | `messages:w` |

### Công việc và kết quả

| Method | Path | Quyền chính |
|---|---|---|
| `GET` | `/tenants/:tenantId/jobs` | `jobs:r` |
| `POST` | `/tenants/:tenantId/jobs` | `jobs:w` |
| `GET` | `/tenants/:tenantId/jobs/:jobId` | `jobs:r` |
| `PUT` | `/tenants/:tenantId/jobs/:jobId` | `jobs:w` |
| `DELETE` | `/tenants/:tenantId/jobs/:jobId` | `jobs:d` |
| `POST` | `/tenants/:tenantId/jobs/:jobId/trigger` | `jobs:w` |
| `POST` | `/tenants/:tenantId/jobs/:jobId/test-run` | `jobs:w` |
| `POST` | `/tenants/:tenantId/jobs/:jobId/cancel` | `jobs:w` |
| `GET` | `/tenants/:tenantId/jobs/:jobId/runs` | `jobs:r` |
| `GET` | `/tenants/:tenantId/jobs/:jobId/results` | `jobs:r` |

### Dashboard, log và cài đặt

| Method | Path | Quyền chính |
|---|---|---|
| `GET` | `/tenants/:tenantId/dashboard` | Thành viên workspace |
| `GET` | `/tenants/:tenantId/dashboard/services` | Thành viên workspace; số kênh lỗi cần **AI Engines · Xem** |
| `GET` | `/tenants/:tenantId/activity-logs` | `logs:r` |
| `GET` | `/tenants/:tenantId/cost-logs` | `logs:r` |
| `GET` | `/tenants/:tenantId/analytics/ai-cost` | `logs:r` |
| `GET` | `/tenants/:tenantId/settings` | Quyền đọc phù hợp theo handler |
| `PUT` | `/tenants/:tenantId/settings/general` | `settings:w` |
| `PUT` | `/tenants/:tenantId/settings/ai` | `ai_configuration:w` |
| `POST` | `/tenants/:tenantId/settings/ai/test` | Owner và `ai_configuration:w` |
| `PUT` | `/tenants/:tenantId/settings/erp` | `ai_engines:w` |

### CRM, đơn, báo cáo và trợ lý

Các URL dưới đây là yêu cầu `GET`. Ghép đường dẫn với `/api/v1/tenants/:tenantId`. Dùng ID công ty do `GET /api/v1/tenants` trả về. Tên ngắn trên thanh địa chỉ web không thay thế ID trong API.

| Đường dẫn | Điều kiện đọc chính |
| --- | --- |
| `/service-quality`, `/messenger-labels`, `/pancake-labels` | `service_quality:r` |
| `/chat-memory/profiles`, `/chat-memory/sessions` | `messages:r` |
| `/customer-cases` | `cases:r` |
| `/crm/groups` | Một trong `crm:r`, `channels:r`, `jobs:r` |
| `/crm/campaigns` | `crm:r`. Xem [API chiến dịch CRM](/api/crm-campaigns) |
| `/crm/order-tracking` | `orders:r` |
| `/dropship/shipments` | `dropship:r` |
| `/sales-missions` | `sales_missions:r` |
| `/ops-reports` | `reports:r` |
| `/knowledge` | `knowledge:r`. Riêng `/knowledge/drive` cần thêm Owner hoặc Admin; nối, gỡ tài khoản Google cho ghi chú mới (`/knowledge/drive/author`) cần `knowledge:w` |
| `/settings/ai/tasks` | `ai_configuration:r` |
| `/agent-sessions` | Owner hoặc Admin có `ai_agent_management:r`. Một số phiên có thêm giới hạn. |
| `/agent-tasks` | `ai_agent_management:r` hoặc `personal_assistants:r`, xét tiếp theo loại việc và người giao |
| `/my-assistants` | `personal_assistants:r`, trợ lý của người đang đăng nhập |
| `/app-chat/chats`, `/app-chat/files`, `/app-chat/agents`, `/app-chat/news`, `/agent-memories` | Thành viên, giới hạn theo tài khoản và phạm vi dữ liệu |
| `POST /app-chat/voice` | Thành viên. Thân là file WAV 16 bit, 16 kHz, một kênh, tối đa 2 phút, `Content-Type: audio/wav`; trả về `{"text": "…"}`. Tối đa 12 lần mỗi phút |
| `/app-chat/telegram` | Thành viên có quyền Sửa **Hỏi CQA qua Telegram**; ngắt kết nối thì ai có bot cũng làm được |
| `/agent-guard-decisions` | `crm:r` |

## Ví dụ đọc danh sách kênh

```bash
curl --fail-with-body \
  --header "Authorization: Bearer $CQA_ACCESS_TOKEN" \
  "https://cqa.example.com/api/v1/tenants/$CQA_TENANT_ID/channels"
```

Không đưa token trực tiếp vào lịch sử shell dùng chung. Ví dụ trên giả định biến môi trường được cấp theo cách an toàn của máy chạy tích hợp.

## Webhook, OAuth và API nội bộ

Một số route không dùng bearer token vì nền tảng bên ngoài phải gọi vào:

- `/api/v1/webhooks/zalo`
- `/api/v1/webhooks/facebook`
- `/api/v1/webhooks/cloudify/:tenantId`
- `/api/v1/webhooks/sepay/:tenantId`
- callback OAuth dưới `/api/v1/channels/.../callback`

Mỗi luồng có cơ chế xác minh riêng như chữ ký nền tảng, secret đã lưu hoặc OAuth state. Không dùng các route này như REST API cho client thông thường.

Các route dưới `/api/internal` và `/mcp` phục vụ sidecar, relay hoặc MCP transport. Chúng dùng HMAC, OAuth hoặc chính sách riêng và không được thay thế bằng bearer token người dùng. Chỉ công khai qua reverse proxy khi kiến trúc triển khai thực sự yêu cầu.

## Giới hạn request

Router có rate limit toàn cục, tính theo từng người đã đăng nhập (request chưa đăng nhập tính theo IP), và nhiều endpoint nhạy cảm có giới hạn riêng. Khi nhận `429`, client nên chờ rồi thử lại với backoff. Không dùng retry tức thời theo vòng lặp vì có thể kéo dài thời gian bị giới hạn.
