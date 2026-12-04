# Gắn kỹ năng đối soát vào AI Agent

Chọn công cụ trong **AI Agents → Công cụ** trên Agent phục vụ khách hàng:

- `lookup_reconciliation_summary` tra kỳ và chỉ tiêu đối soát.
- `send_reconciliation_statement` gửi PDF vào hội thoại đang yêu cầu.

Agent giữ model, prompt chính, các công cụ khác và flow Langflow hiện tại.
Node MCP Tools dùng endpoint ERP của đúng tenant, bật Tool Mode, để trống
trường Tool và tắt cache. Header `X-Agent-Token` nhận
`CQA_ERP_AGENT_TOKEN`. Header `X-Permission-Token` nhận
`ERP_PERMISSION_TOKEN`. CQA cấp hai giá trị theo lượt yêu cầu.

CQA chỉ cấp quyền đối soát cho sự kiện Zalo xác thực khi chế độ tương ứng đã
bật, khách có mã hợp lệ và có nhãn **Cần quản lý**. Quyền của Agent tiếp tục
giới hạn danh sách công cụ. Xem [cách cấu hình backend](../docker/reconciliation/README.md).

Khi tra cứu thành công, Agent nhận kỳ và nhãn chỉ tiêu. CQA giữ hai số trong
lượt đang xử lý, kiểm tra lại CRM và gửi các giá trị được xác nhận vào đúng
hội thoại. Vì vậy Langflow không lưu số tài chính trong lịch sử của Agent.
Những Agent khác có thể chọn hai tool này cùng hợp đồng MCP. Việc đọc hoặc
gửi từ một kênh mới vẫn cần đường cấp quyền phù hợp từ backend.

Dùng [prompt](reconciliation-system-prompt.md) để sửa cách Agent hiểu yêu cầu.
Kiểm tra Google bằng lệnh chỉ đọc của backend trước khi bật chế độ Zalo.
