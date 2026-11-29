# Thông báo

CQA hỗ trợ gửi email tự động cho kết quả phân tích, tác vụ chạy lỗi và chiến dịch gửi lỗi.

## Cấu hình thông báo

Quản trị viên tạo đường gửi dùng chung tại **Cài đặt → Thông báo**. Mỗi đường có tên, người nhận hoặc nhóm nhận và trạng thái bật/tắt riêng. CQA lưu các khóa và mật khẩu dưới dạng mã hóa.

Chọn đường gửi trong bước 4 khi tạo tác vụ AI hoặc trong **Cảnh báo lỗi chiến dịch** của kênh Zalo OA. Mỗi tác vụ có thể chọn nhiều đường. Cấu hình cũ tiếp tục gửi theo thông tin đã lưu cho đến khi được thay bằng đường dùng chung. [Tạo tác vụ](/usage/jobs)

## Telegram

### Thiết lập

1. **Tạo Bot**:
   - Chat với [@BotFather](https://t.me/BotFather) trên Telegram
   - Gửi `/newbot`, đặt tên cho bot
   - BotFather trả về **Bot Token** (dạng `123456:ABC-DEF...`)

2. **Lấy Group ID**:
   - Tạo group Telegram (hoặc dùng group có sẵn)
   - Thêm bot vào group
   - Mở [Telegram Web](https://web.telegram.org) trên trình duyệt
   - Vào group cần lấy ID
   - Xem URL trên thanh địa chỉ, ví dụ: `https://web.telegram.org/k/#-1001234567890`
   - **Group ID** = số sau dấu `#` (bao gồm dấu `-`, ví dụ `-1001234567890`)

3. **Tạo đường Telegram trong Cài đặt → Thông báo**:
   - Bot Token: paste token từ BotFather
   - Group ID: paste Group ID (bao gồm dấu trừ)
   - Bấm **Gửi thử** để kiểm tra

### Nội dung thông báo Telegram

Bot sẽ gửi tin nhắn vào group gồm:
- Tên công việc
- Thời gian chạy
- Tổng kết (số cuộc chat, đạt/không đạt)
- Danh sách vấn đề phát hiện (nếu có)
- Link xem chi tiết trên CQA

::: info Cấu hình link
Link trong thông báo dùng URL từ **Cài đặt > Chung > [URL ứng dụng](/usage/general-settings#url-ung-dung)**. Nếu chưa cấu hình, link sẽ trỏ về localhost.
:::

## Email

### Resend trong Cài đặt → Thông báo

1. Xác minh tên miền gửi trên Resend và tạo API key có quyền **Sending access** cho tên miền đó. [Xác minh tên miền](https://resend.com/docs/dashboard/domains/introduction) · [Quản lý API key](https://resend.com/docs/dashboard/api-keys/introduction)
2. Thêm đường **Resend**, đặt tên rồi nhập API key, địa chỉ gửi và các địa chỉ nhận. Ví dụ địa chỉ gửi là `CQA <notifications@example.com>`.
3. Lưu rồi bấm **Gửi thử** để kiểm tra nhà cung cấp tiếp nhận email. Bật đường gửi và chọn đường đó trong tác vụ hoặc cấu hình cảnh báo chiến dịch.

### SMTP

Thêm đường **SMTP** trong **Cài đặt → Thông báo** để dùng SMTP cùng với hoặc thay cho Resend. Đường dùng chung hỗ trợ máy chủ SMTP công khai có TLS.

| Trường | Ví dụ | Ghi chú |
|--------|-------|---------|
| SMTP Host | `smtp.gmail.com` | Server gửi email |
| SMTP Port | `587` | STARTTLS trên 587 hoặc 2525, TLS trực tiếp trên 465 |
| Username | `bot@company.com` | Tài khoản email |
| Password | `app-password` | Với Gmail dùng App Password |
| Email gửi | `bot@company.com` | Địa chỉ hiển thị |
| Email nhận | `manager@company.com, admin@company.com` | Nhiều email cách nhau bằng dấu phẩy |

::: tip Gmail App Password
Nếu dùng Gmail, bạn cần tạo App Password thay vì dùng mật khẩu Gmail:
1. Vào [myaccount.google.com/apppasswords](https://myaccount.google.com/apppasswords)
2. Chọn "Other" > đặt tên "CQA"
3. Copy mật khẩu 16 ký tự
:::

### Nội dung email

Email gồm:
- **Tiêu đề**: Tên công việc + kết quả tổng quan
- **Nội dung**: Báo cáo chi tiết với bảng kết quả
- **Link**: Đường dẫn đến trang kết quả trên CQA

## Tùy chỉnh nội dung thông báo

Bạn có thể viết template riêng thay vì dùng mặc định:

### Biến có thể dùng

| Biến | Giá trị |
|------|---------|
| Biến | Giá trị |
|------|---------|
| `job_name` | Tên công việc |
| `total` | Tổng cuộc chat đã phân tích |
| `passed` | Số cuộc chat đạt |
| `failed` | Số cuộc chat không đạt |
| `issues` | Số vấn đề phát hiện |
| `content` | Nội dung đánh giá chi tiết |
| `link` | URL xem kết quả trên hệ thống (dùng [URL ứng dụng](/usage/general-settings#url-ung-dung) đã cấu hình) |

Cú pháp dùng trong template: bọc tên biến trong dấu ngoặc nhọn kép, ví dụ: `{` `{job_name}` `}`

## Lịch sử thông báo

Vào menu **Thông báo** ở sidebar để xem lịch sử gửi thông báo:
- Thời gian gửi
- Kênh (Telegram / Email)
- Người nhận
- Trạng thái (Đã gửi / Lỗi)
- Bấm **Xem** để đọc nội dung đã gửi
