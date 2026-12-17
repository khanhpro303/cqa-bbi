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
- Trang tự làm mới khi có phiên mới (tín hiệu `agent_sessions_updated`) và đọc
  lại mỗi 5 giây khi còn phiên đang chạy.

## Lưu trữ và xóa

- Lưu 2 tầng, dọn mỗi giờ (lần đầu 1 phút sau khi khởi động):
  - **Bước** (suy nghĩ, lời gọi tool, log trình duyệt): giữ
    `AGENT_SESSION_RETENTION_DAYS` ngày (mặc định 14). Quá hạn thì xóa bước,
    phiên vẫn còn yêu cầu, kết quả, câu trả lời và báo "đã dọn chi tiết".
  - **Phiên**: giữ `AGENT_SESSION_RUN_RETENTION_DAYS` ngày (mặc định 90,
    không ngắn hơn tầng bước, tối đa 365). Quá hạn thì xóa hẳn.
- Mỗi tenant chỉnh được 2 số này trên trang (nút **Lưu trữ**, cần quyền ghi
  `ai_agent_management` và `sales_agent_management` vì áp dụng cả phiên Sales).
  Lưu trong `app_settings`, khóa
  `agent_session_retention`. Để 0 là dùng mặc định của máy chủ.
- Phiên đang chạy (chưa quá 15 phút không cập nhật) và tác vụ trình duyệt chưa
  xong (đang chờ, đang chạy, chờ duyệt, chờ kiểm tra) không bao giờ bị dọn hay xóa.
- Xóa tay trên trang: nút xóa trong chi tiết phiên, chọn nhiều phiên rồi
  **Xóa đã chọn**, hoặc **Xóa theo bộ lọc** (xóa các phiên khớp bộ lọc hiện tại
  và cũ hơn mốc đã chọn; trang đếm trước rồi mới hỏi xác nhận). Cần quyền ghi
  `ai_agent_management`; phiên của Sales agent cần thêm quyền ghi
  `sales_agent_management`. Mỗi lần xóa ghi vào nhật ký hoạt động
  (`agent_sessions.delete`).
- Ảnh chụp và file của tác vụ trình duyệt do browser runner giữ, theo
  `BROWSER_MCP_RETENTION_HOURS`; app không xóa các file này.
- Nguồn phiên mới chỉ cần cài `agentsession.Pruner` (dọn theo chính sách) và
  `agentsession.Deleter` (xóa tay), rồi `RegisterPruner` lúc khởi động.

## API

- `GET /api/v1/tenants/:id/agent-sessions?source=&state=&agent=&q=&limit=&before=&before_id=`
  trả `{sessions, next, sources}`. `state`: `active`, `attention`, `done`, `failed`.
- `GET /api/v1/tenants/:id/agent-sessions/:sessionId` trả `{session, events}`.
  `sessionId` có dạng `run:<id>` hoặc `browser:<taskId>`.
- `DELETE /api/v1/tenants/:id/agent-sessions/:sessionId`: xóa 1 phiên. 404 khi
  không thấy, 409 `agent_session_not_deletable` khi phiên đang chạy hoặc thiếu quyền.
- `POST /api/v1/tenants/:id/agent-sessions/delete` body `{ids}` (tối đa 200) trả
  `{deleted, kept}`.
- `POST /api/v1/tenants/:id/agent-sessions/delete-matching?source=&state=&agent=&q=&before=&dry_run=1`
  xóa (hoặc chỉ đếm với `dry_run`) tối đa 5000 phiên khớp bộ lọc, cũ hơn `before`
  (bắt buộc). Trả `{count, more}`.
- `GET|PUT /api/v1/tenants/:id/agent-sessions/retention` đọc/lưu
  `{steps_days, runs_days}`; trả `{policy, default, custom, max_days}`.
