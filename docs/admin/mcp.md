# Kết nối MCP

MCP (Model Context Protocol) cho phép một AI bên ngoài như Claude, ChatGPT hoặc Codex **đọc** dữ liệu trong app để trả lời bạn, ví dụ:

- "Hôm nay có bao nhiêu cuộc chat, bao nhiêu vi phạm nghiêm trọng?"
- "Tóm tắt các khiếu nại đang mở, cái nào quá hạn?"
- "Khách nào nhắn về giao trễ trong tuần này?"

AI bên ngoài **chỉ đọc**. Nó không sửa, không gửi tin, không chạy công việc nào trong app.

## Tạo kết nối

Vào menu **Kết nối MCP** → **Tạo kết nối mới** và chọn một trong hai loại. Cần quyền xem **Cài đặt hệ thống**. Mỗi người tự tạo kết nối của mình, không dùng chung. Ai đang dùng nhờ kết nối của đồng nghiệp cần tạo kết nối riêng.

| Loại | Dùng cho | Cách hoạt động |
|------|----------|----------------|
| **Đăng nhập** | Claude (web, desktop, điện thoại), ChatGPT | Dán Client ID và Client Secret vào ứng dụng, rồi đăng nhập bằng tài khoản CQA |
| **Mã truy cập** | Codex, Claude Code, Cursor | Dán mã vào cấu hình trên máy, dùng được 90 ngày. Khi tạo phải nhập lại mật khẩu CQA |

::: danger Chỉ hiện một lần
Client Secret và mã truy cập chỉ hiện một lần khi tạo. Nếu quên sao chép, hãy thu hồi kết nối và tạo lại.
:::

Địa chỉ máy chủ MCP hiện ở đầu trang, có dạng `https://cqa.yourdomain.com/mcp`.

### Claude

1. Tạo kết nối loại **Đăng nhập**, giữ nguyên các địa chỉ quay về đã điền sẵn.
2. Trong Claude, vào **Settings → Connectors → Add custom connector**.
3. Dán địa chỉ máy chủ MCP. Mở **Advanced settings**, dán Client ID và Client Secret.
4. Bấm **Connect**, đăng nhập bằng tài khoản CQA đã tạo kết nối.

### ChatGPT

Bật **Developer mode**, thêm một kết nối MCP mới với địa chỉ máy chủ, chọn xác thực OAuth và dán Client ID, Client Secret. Nếu ChatGPT hiện một địa chỉ quay về khác với địa chỉ điền sẵn, tạo lại kết nối trong CQA với địa chỉ đó.

### Claude Code

```bash
claude mcp add --transport http cqa https://cqa.yourdomain.com/mcp --header "Authorization: Bearer MÃ_TRUY_CẬP"
```

### Codex

Thêm vào `~/.codex/config.toml`:

```toml
[mcp_servers.cqa]
url = "https://cqa.yourdomain.com/mcp"
http_headers = { Authorization = "Bearer MÃ_TRUY_CẬP" }
```

### Cursor

Thêm vào `~/.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "cqa": {
      "url": "https://cqa.yourdomain.com/mcp",
      "headers": { "Authorization": "Bearer MÃ_TRUY_CẬP" }
    }
  }
}
```

## AI bên ngoài đọc được gì

Mỗi lần AI gọi, app kiểm tra lại quyền hiện tại của người tạo kết nối trong công ty đó. Trước hết phải có quyền xem **Cài đặt hệ thống**, rồi đến quyền của từng phần:

| Công cụ | Nội dung | Quyền cần thêm |
|---------|----------|----------------|
| `cqa_list_tenants` | Các công ty đọc được | |
| `cqa_get_tenant` | Tên công ty, số kênh, số công việc | |
| `cqa_list_channels` | Kênh chat, lần đồng bộ gần nhất | Kênh chat |
| `cqa_list_conversations` | Danh sách cuộc hội thoại của mọi kênh; lọc được khách đang chờ trả lời, kèm vài tin mới nhất. Mã khách và lọc theo mã khách cần thêm quyền CRM | Tin nhắn |
| `cqa_get_messages` | Tin nhắn của một cuộc hội thoại, kèm tên file. AI bên ngoài không mở được file | Tin nhắn |
| `cqa_search_messages` | Tìm trong tin nhắn, tối đa 90 ngày gần nhất | Tin nhắn |
| `cqa_get_stats` | Số hội thoại, tin nhắn, vi phạm, nhãn | Tin nhắn |
| `cqa_list_jobs` | Công việc phân tích và lần chạy gần nhất | Công việc |
| `cqa_get_job_results` | Đánh giá, vi phạm, nhãn của một lần chạy | Công việc và Tin nhắn |
| `cqa_search_violations` | Vi phạm chất lượng | Công việc và Tin nhắn |
| `cqa_get_notification_logs` | Thông báo đã gửi, thành công hay lỗi | Công việc hoặc Nhật ký |
| `cqa_list_complaints` | Khiếu nại và số lượng theo trạng thái | Khiếu nại |
| `cqa_list_internal_work` | Việc nội bộ đang mở: quản trị thấy tất cả, người khác chỉ thấy việc của mình, việc mình giao và việc của người mình quản lý | |
| `cqa_list_work_suggestions` | [Đề xuất hôm nay](/usage/work-suggestions): việc nên làm mà AI thấy khi tự xem app, kèm trang và tin làm căn cứ. Chỉ xem, không nhận hay đánh dấu được | Đề xuất hôm nay |
| `cqa_list_activity` | Nhật ký hoạt động: thao tác nào làm bao nhiêu lần, mấy người, mấy ngày, trên mục nào. Không có tên người và chi tiết | Nhật ký |
| `cqa_list_chat_sessions` | Phiên chat của khách với bot: tóm tắt, kết quả, ý định, vấn đề | Tin nhắn |
| `cqa_get_ops_report` | Báo cáo vận hành ngày. Phần tóm tắt nội dung chat cần thêm quyền Tin nhắn | Báo cáo vận hành |

Owner và Admin luôn có đủ các quyền này.

## Giới hạn của kết nối bên ngoài

MCP bên ngoài chỉ có các công cụ đọc trong bảng trên. Khi hỏi ngay trong [Hỏi CQA](./app-chat.md), bạn có thể thấy thêm công cụ tùy quyền. Hãy kiểm tra danh sách thao tác trong khung chat. Các giới hạn dưới đây áp dụng cho kết nối MCP bên ngoài.

- Không có công cụ lấy khóa API, mật khẩu, cấu hình kênh, lời nhắc của bot hoặc cấu hình nơi nhận thông báo.
- Mật khẩu, mã OTP và khóa API mà khách hoặc nhân viên lỡ gửi trong chat: app che một số dạng thường gặp như `mật khẩu: ...` hoặc `OTP 123456`, nhưng không bắt được mọi cách viết.
- Không hỗ trợ gửi tin, giao việc, xử lý khiếu nại, tạo đơn, chạy công việc hay chiến dịch.
- Không có công cụ truy vấn trực tiếp đơn hàng, tồn kho, giá, công nợ trong ERP, kho tài liệu hoặc trí nhớ của bot.

## An toàn

- Nội dung AI đọc được gửi tới nhà cung cấp AI đó, gồm cả tên khách và tin nhắn. Chỉ kết nối ứng dụng công ty cho phép dùng.
- Tin nhắn do khách viết có thể chứa câu lệnh nhằm lừa AI. App đã nhắc AI coi đó là dữ liệu, nhưng hãy cẩn thận khi cùng một cuộc trò chuyện còn nối với công cụ gửi mail hoặc sửa file.
- Bấm **Thu hồi** để cắt kết nối ngay. Đổi hoặc đặt lại mật khẩu cũng cắt mọi kết nối AI bên ngoài của người đó: kết nối đăng nhập phải đăng nhập lại, mã truy cập phải tạo lại.
- Kết nối đăng nhập không dùng trong 30 ngày phải đăng nhập lại.
- Tạo, đăng nhập và thu hồi kết nối được ghi vào [Nhật ký hệ thống](/usage/activity-logs).
