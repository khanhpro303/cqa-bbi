# Phiên agent

Tab **AI Agents → Phiên agent** gom mọi lượt làm việc của AI agent vào một chỗ,
xem như transcript của một coding agent: yêu cầu, suy nghĩ, từng tool MCP đã gọi
(đầu vào, kết quả, thời gian), câu trả lời cuối. Tab này thay cho tab "Tác vụ
trình duyệt" cũ; link cũ `?tab=browser-tasks` vẫn mở đúng tab mới.

## Nguồn phiên

| Nguồn | Từ đâu |
| --- | --- |
| Chat | Lượt chat Zalo OA / Zalo cá nhân do agent Native hoặc Langflow trả lời |
| Console thử | Lượt thử trên console agent, xem thử tài liệu và console Sales (handler gắn nhãn `agentsession.WithSource`) |
| Trình duyệt | Tác vụ Browser MCP: kế hoạch, từng thao tác, bước chờ duyệt |

## Cách ghi (một mô hình chung)

- Mỗi lượt agent là một **phiên** (`agent_sessions`) với các **sự kiện**
  (`agent_session_events`): `request`, `thinking`, `tool`, `answer`, `error`.
- Runtime Native và Langflow cùng trình một token quyền đã ký cho ERP MCP. Mỗi
  token có mã riêng (`jti`), phiên lấy khóa từ token này, nên lời gọi tool qua
  MCP (trong tiến trình hoặc qua HTTP) tự vào đúng phiên của lượt đó. Không cần
  sửa từng tool. Lời gọi MCP lẻ (không có lượt nào bắt đầu) thành một phiên đã xong.
- Bối cảnh lấy từ token và phạm vi AI: người yêu cầu, nhóm CRM / nhóm Zalo, kênh,
  mã khách hàng, agent, model, lượt khiếu nại hoặc việc nội bộ.
- Khiếu nại / việc nội bộ mà tool tạo ra trong lượt (`customer_case_events`) tự
  gắn vào phiên, hiện thành chip mở thẳng sang Chat Memory.
- Tác vụ trình duyệt không ghi lại: trang đọc thẳng bảng `browser_tasks`. Nút
  duyệt, từ chối, xác nhận đã kiểm tra do backend gửi kèm phiên (`actions`),
  giao diện chỉ gọi đúng đường dẫn đó.
- Tham số tool có khóa nhạy cảm (`token`, `password`, `secret`, `api_key`,
  `authorization`, `otp`, `cookie`) bị che trước khi lưu. Văn bản dài bị cắt.
- Ghi bất đồng bộ, không chặn lượt chat; hàng đợi đầy thì bỏ sự kiện và ghi log.

## Quyền và lưu trữ

- Xem: owner/admin có quyền `ai_agent_management` (đọc). Phiên của Sales agent
  cần thêm `sales_agent_management`. Phiên được xét theo id agent đã ghi (phiên
  Langflow đổi key sang id lúc ghi), nên agent mới dùng lại key của agent đã xóa
  không mở được phiên cũ. Nút duyệt cần quyền ghi tương ứng.
- Tham số tool không phải JSON không được lưu. Lỗi chỉ giữ 600 ký tự đầu; lỗi từ
  dịch vụ ngoài (model, Langflow) chỉ giữ mã HTTP, không giữ nội dung phản hồi.
- Kết quả tool chỉ được lưu khi tool đó dành cho khách (tầng `public` trong
  danh mục tool). Tool chỉ dành cho nhân viên và tool ngoài danh mục (SePay,
  báo cáo) chỉ lưu tên, tham số, trạng thái (`agents.ToolResultShareable`).
- Lượt nhân viên có quyền tra cứu SePay không được ghi trong Phiên agent. Nội dung
  của lượt này chỉ hiển thị trong cuộc chat đã yêu cầu.
- Giữ `AGENT_SESSION_RETENTION_DAYS` ngày (mặc định 14), dọn mỗi giờ.
- Trang tự làm mới khi có phiên mới (tín hiệu `agent_sessions_updated`) và đọc
  lại mỗi 5 giây khi còn phiên đang chạy.

## API

- `GET /api/v1/tenants/:id/agent-sessions?source=&state=&agent=&q=&limit=&before=&before_id=`
  trả `{sessions, next, sources}`. `state`: `active`, `attention`, `done`, `failed`.
- `GET /api/v1/tenants/:id/agent-sessions/:sessionId` trả `{session, events}`.
  `sessionId` có dạng `run:<id>` hoặc `browser:<taskId>`.
