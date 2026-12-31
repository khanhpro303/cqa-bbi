# CRM Campaigns API

API chiến dịch CRM đã được triển khai và đang được giao diện **CRM → Chiến dịch CRM** sử dụng.

## Xác thực và quyền

Base URL:

```text
/api/v1/tenants/:tenantId/crm/campaigns
```

Mọi endpoint dùng access token và tenant hiện tại.

- Các lệnh `GET` danh sách, thống kê, tùy chọn giao nội bộ và mẫu công nợ cần `crm:r`.
- Tạo, sửa, xóa, đổi trạng thái, gửi ngay, upload và các endpoint nguồn ưu đãi cần `crm:w`.

Payload chính dùng `camelCase` để khớp trực tiếp với frontend.

## Endpoints

| Method | Path | Mục đích |
|---|---|---|
| GET | `/` | Liệt kê chiến dịch |
| POST | `/` | Tạo chiến dịch ở trạng thái `draft` |
| PUT | `/:id` | Thay thông tin và toàn bộ segment |
| DELETE | `/:id` | Xóa chiến dịch và dữ liệu liên quan |
| POST | `/:id/status` | Đổi trạng thái |
| POST | `/:id/send-now` | Gửi ngay, không áp dụng cho follow-up |
| GET | `/stats` | Thống kê theo khoảng ngày |
| POST | `/upload` | Upload tối đa 5 ảnh, mỗi ảnh tối đa 2 MB |
| GET | `/internal-delivery-options` | Kênh và nhóm nội bộ hợp lệ cho follow-up |
| GET | `/debt/defaults` | Mẫu mặc định và biến công nợ |
| GET | `/offer/documents` | Tìm tài liệu làm nguồn ưu đãi |
| POST | `/offer/scrape` | Trích nội dung từ URL công khai |
| POST | `/offer/extract` | Trích nội dung từ tệp upload |
| POST | `/offer/preview` | Xem trước đối tượng và bản nháp ưu đãi |

## Đối tượng chiến dịch

```json
{
  "id": "uuid",
  "name": "Chương trình demo",
  "description": "Mô tả nội bộ",
  "channelId": "channel-uuid",
  "status": "draft",
  "message": {
    "text": "Nội dung gửi",
    "link": "https://example.com",
    "images": ["tenant-id/campaigns/image-id.jpg"],
    "reminderText": "Nội dung cho lượt lặp sau",
    "mentionPlacement": "prefix",
    "mentionGreeting": "Xin chào"
  },
  "segments": [
    {
      "id": "segment-uuid",
      "groupId": "crm-group-uuid",
      "groupName": "Nhóm demo",
      "scheduleKind": "recurring",
      "cron": "0 9 * * *",
      "nextRunAt": "2026-12-27T02:00:00Z",
      "mentionMode": "none"
    }
  ],
  "sentThisMonth": 0,
  "createdAt": "2026-12-26T02:00:00Z"
}
```

`status` nhận `draft`, `active`, `paused` hoặc `done`. `scheduleKind` nhận `recurring`, `once` hoặc `event`. Với lịch một lần, gửi `runAt` theo ISO 8601 thay cho `cron`.

`mentionMode` nhận `none`, `all` hoặc `selected`. Khi là `selected`, gửi thêm `mentionUserIds`. `mentionPlacement` nhận `prefix` hoặc `inline`. Kiểu `inline` thay token `{tag}` trong nội dung.

## Tạo và cập nhật

Ví dụ tạo tin nhắn chung:

```json
{
  "name": "Thông báo demo",
  "description": "Kiểm tra trên nhóm thử nghiệm",
  "channelId": "channel-uuid",
  "message": {
    "text": "Nội dung thử nghiệm",
    "link": "https://example.com",
    "images": [],
    "mentionPlacement": "prefix"
  },
  "segments": [
    {
      "id": "client-temp-id",
      "groupId": "crm-group-uuid",
      "groupName": "Nhóm demo",
      "scheduleKind": "once",
      "runAt": "2026-12-27T02:00:00Z",
      "mentionMode": "none",
      "mentionUserIds": []
    }
  ]
}
```

`POST /` trả `201`. `PUT /:id` trả đối tượng đã cập nhật. Loại chiến dịch bị khóa sau khi tạo. Backend trả `409 offer_campaign_type_locked` hoặc `follow_up_campaign_type_locked` nếu client cố đổi loại.

### Cấu hình ưu đãi

Thêm trường `offer`:

```json
{
  "sku": "SKU-DEMO",
  "historyMonths": 12,
  "greetingTemplate": "Xin chào {name}",
  "prompt": "Soạn lời giới thiệu ngắn gọn",
  "sourceType": "manual",
  "productMarkdown": "Thông tin sản phẩm",
  "maxReminders": 0
}
```

`sourceType` nhận `manual`, `document` hoặc `website`. Có thể dùng `documentId`, `websiteUrl`, `sourceFilename`, `reminderPrompt` tùy nguồn và quy trình.

### Cấu hình công nợ

Thêm trường `debt`:

```json
{
  "upcomingEnabled": true,
  "upcomingDays": 3,
  "dueEnabled": true,
  "overdueEnabled": true,
  "overdueMaxReminders": 3,
  "overdueWindowDays": 7,
  "upcomingTemplate": "",
  "dueTemplate": "",
  "overdueTemplate": ""
}
```

Mẫu trống dùng nội dung mặc định của hệ thống.

### Cấu hình follow-up Cloudify

Thêm trường `followUp`:

```json
{
  "trigger": "delivery_completed",
  "days": 2,
  "time": "09:00"
}
```

Trigger hỗ trợ `created`, `order_approved`, `order_packed`, `status_changed`, `updated`, `delivery_started`, `delivery_completed`, `delivery_status` và `delivery_created`. `status_changed` và `delivery_status` có thể dùng `fromStatus`, `toStatus`. `delivery_created` dùng thêm `internalGroupId` và, với nhóm Zalo cá nhân, `internalGroupConfirmed`.

Segment của follow-up được backend lưu dưới dạng `event`. Nếu mảng segment rỗng, follow-up áp dụng cho mọi nhóm phù hợp của kênh.

## Upload ảnh

`POST /upload` dùng `multipart/form-data`, field `images`. Chỉ nhận JPEG, PNG, GIF hoặc WebP. Response:

```json
{ "images": ["tenant-id/campaigns/image-id.jpg"] }
```

Đường dẫn trả về được đưa vào `message.images` khi tạo hoặc cập nhật. Backend chỉ chấp nhận đường dẫn ảnh thuộc đúng tenant.

## Đổi trạng thái và gửi ngay

```http
POST /:id/status
Content-Type: application/json

{ "status": "active" }
```

Khi kích hoạt, backend kiểm tra kênh đang hoạt động, lịch hợp lệ và các điều kiện riêng của follow-up. Cập nhật một chiến dịch đang chạy sang kênh đã tắt sẽ tự chuyển chiến dịch về `paused`.

`POST /:id/send-now` trả:

```json
{ "sent": 10, "fail": 1, "held": 2 }
```

`held` là số tin [AI giữ lại theo Trí nhớ AI](/usage/campaigns#ai-dang-giu). `segments[].heldCount` của chiến dịch cho biết lịch một lần đang giữ bao nhiêu. `POST /:id/send-now?held=true` chỉ gửi cho các khách đó và không hỏi AI nữa.

Follow-up trả `409 follow_up_send_now_disabled`. Gửi ngay vẫn ghi lịch sử chạy và có cơ chế chống gửi trùng của từng loại chiến dịch.

## Thống kê

```http
GET /stats?from=2026-12-01&to=2026-12-31&campaignId=optional-uuid
```

Khoảng ngày tối đa 366 ngày. Bỏ `campaignId` để xem tổng quan. Response chính:

```json
{
  "campaignsThisMonth": 4,
  "messagesSentThisMonth": 120,
  "successRate": 98.36,
  "upcomingRuns": 3,
  "byDay": [{ "date": "2026-12-26", "sent": 25 }],
  "recent": [
    {
      "id": "uuid",
      "name": "Chương trình demo",
      "status": "active",
      "sent": 25,
      "fail": 0,
      "lastRunAt": "2026-12-26T02:00:00Z"
    }
  ]
}
```

Khi lọc một campaign, response có thể có thêm `pendingFollowUps`, `nextFollowUpAt`, `followUpDeliveries`, `lastRunStatus`, `lastRunError` hoặc `lastDebtCustomerCodeError`.

## Mã lỗi cần xử lý

| HTTP | `error` | Ý nghĩa |
|---|---|---|
| 400 | `invalid_request`, `invalid_status` | Payload hoặc trạng thái không hợp lệ |
| 404 | `campaign_not_found` | Không có chiến dịch trong tenant |
| 409 | `channel_not_found`, `channel_inactive` | Kênh không tồn tại hoặc đã tắt |
| 409 | `offer_invalid_schedule` | Lịch ưu đãi/công nợ không thể kích hoạt |
| 409 | `follow_up_watch_disabled` | Chưa bật theo dõi mốc Cloudify |
| 409 | `follow_up_internal_target_unavailable` | Nhóm nội bộ không còn hợp lệ |
| 409 | `follow_up_internal_group_confirmation_required` | Chưa xác nhận nhóm Zalo cá nhân chỉ có nhân viên |
| 409 | `follow_up_send_now_disabled` | Follow-up không hỗ trợ gửi ngay |

Frontend chuẩn hóa các lời gọi trong `frontend/src/components/crm-campaigns/campaignsApi.ts`; DTO backend nằm tại `backend/api/handlers/crm_campaigns.go`.
