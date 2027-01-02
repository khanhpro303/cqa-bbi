# Hỏi bot về số liệu trong app

Nhân viên hỏi bot bằng lời, bot đọc số ở đúng các trang của app rồi trả lời. Ví dụ: "Tháng này có bao nhiêu hội thoại tiềm năng cao?", "Còn khiếu nại nào quá hạn không?", "Chiến dịch tuần trước gửi được bao nhiêu tin?".

Dùng được ở ba nơi, không cần bật hay cài đặt thêm:

- **Chat riêng với bot trên Zalo**, khi Zalo của nhân viên đã liên kết với tài khoản app.
- **[Chat trong app](./app-chat.md)**.
- **[Việc giao cho agent](./agent-tasks.md)** và [trợ lý riêng](./my-assistants.md): agent đọc đúng những trang người giao việc được xem.

Khách hàng, nhóm Zalo và nhân viên chưa liên kết tài khoản không dùng được. Nhân viên khai báo từ trước mà chưa gắn với kênh nào cũng chưa dùng được, xoá dòng cũ rồi khai báo lại đúng kênh Zalo là có.

## Bot đọc được gì

Mỗi phần cần đúng quyền của trang tương ứng, kiểm tra lại ở mỗi câu hỏi. Đổi quyền trong **Người dùng** là có hiệu lực ngay.

| Phần | Trả lời được | Cần quyền xem |
| --- | --- | --- |
| Trang chủ | Hội thoại với khách trong kỳ theo loại kênh (không tính chat nội bộ), kênh và tác vụ đang bật, số vi phạm QC | Hội thoại |
| Chất lượng CSKH | Hội thoại tiềm năng cao, vừa, thấp, đã chuyển đổi, nhu cầu, sản phẩm được hỏi, phản hồi, tốc độ trả lời, đang chờ và quá hạn | Chất lượng CSKH |
| Khiếu nại | Theo trạng thái, mức độ, loại, quá hạn, mở và xử lý trong kỳ | Khiếu nại |
| Việc nội bộ | Việc người hỏi được xem: đang mở, quá hạn, theo người nhận | Mọi thành viên |
| Vi phạm QC (Tác vụ AI) | Số vi phạm theo mức độ, quy tắc, kênh | Công việc và Hội thoại |
| Báo cáo vận hành | Tổng số của báo cáo ngày đã lập | Báo cáo vận hành |
| Kênh chat | Kênh bật, tắt, lần đồng bộ cuối | Kênh chat |
| Tác vụ AI | Tác vụ bật, tắt, lần chạy cuối, số lần lỗi. Lần chạy của tác vụ công nợ cần thêm quyền CRM | Công việc |
| CRM | Số khách theo trạng thái, khách mới, nhóm khách hàng, nhóm nội bộ | CRM |
| Chiến dịch | Theo trạng thái, tin đã gửi, lỗi, sắp gửi | CRM |
| Nhiệm vụ bán hàng | Theo trạng thái, đang đàm phán, đã chốt, cần quản lý | Nhiệm vụ bán hàng |
| Theo dõi đơn hàng | Đơn đã gửi khách, khách đã xác nhận, chờ xác nhận | Đơn hàng |
| Nhật ký chi phí | Chi phí trong kỳ, hôm nay, tháng này, theo nhóm việc, tác vụ và kênh | Nhật ký |
| Lịch sử thông báo | Đã gửi, lỗi, chưa xác nhận, theo nguồn | Công việc hoặc Nhật ký |
| Tài liệu chatbot | Tài liệu sẵn sàng, đang xử lý, lỗi, đã tắt | Knowledge |

Kỳ mặc định là từ đầu tháng tới nay. Hỏi được hôm nay, hôm qua, tuần này, tuần trước, tháng này, tháng trước, 7 ngày, 30 ngày hoặc khoảng ngày cụ thể: tối đa 366 ngày, riêng Chất lượng CSKH tối đa 92 ngày.

## Cần biết khi đọc số

- **Tiềm năng cao** đếm theo hội thoại Fanpage, từ phân tích AI mới nhất của mỗi hội thoại, như trang **Chất lượng CSKH**. "Đã chuyển đổi" là một mức riêng. Bot luôn kèm số hội thoại chưa được phân tích.
- Mỗi hội thoại chỉ giữ phân tích mới nhất, nên số của tháng cũ giảm dần khi khách nhắn lại. Không nên so hai tháng với nhau bằng số này.
- Kỳ có nhiều hội thoại thì lần hỏi đầu có thể mất thời gian. Bot báo đang tổng hợp, hỏi lại sau khoảng một phút là có. Số được giữ 5 phút, câu trả lời ghi rõ tính lúc nào.
- Bot chỉ đọc, không sửa hay gửi gì. Nguyên văn tin nhắn, số điện thoại, bằng chứng khiếu nại và giá sàn của nhiệm vụ bán hàng không nằm trong kết quả.
- [Đề xuất hôm nay](/usage/work-suggestions) mở đầu mỗi lượt xem bằng mọi module người nhận được xem, nên module mới có mặt ở đó ngay.
- Nhật ký hoạt động và phiên chat không có ở đây: Hỏi CQA và nhắn riêng bot Zalo xem bằng `app_find` (`activity_logs`, `chat_sessions`), AI bên ngoài bằng `cqa_list_activity`, `cqa_list_chat_sessions`.
- Chưa có: cài đặt, người dùng, nhãn thủ công trên Meta và Pancake, Dropship.

Xem cách tạo, thử và theo dõi nhiệm vụ tại [Nhiệm vụ bán hàng](../usage/sales-missions.md).

## Dành cho người phát triển

Tất cả nằm sau một công cụ `app_read` của `/mcp/erp/:tenantId`; mỗi phần là một giá trị của tham số `module`. Người hỏi có quyền phần nào thì mô tả công cụ chỉ liệt kê phần đó.

- Công cụ tự có theo lượt của nhân viên có tài khoản app (`agents.Selection.ApplyTo`), không tick ở agent. Mỗi lần liệt kê và mỗi lần gọi đều đọc lại người hỏi là ai và quyền hiện tại (`appReadPersonOf`).
- **Thêm một phần**: thêm một mục vào `appReadModules` (`backend/api/handlers/app_read_modules.go`) với quyền của trang, tham số và hàm đọc. Hàm đọc phải đếm như trang đếm, dùng lại hàm của trang khi có.
- `servedBy` ghi tên công cụ khác đã trả lời trọn phần đó. Lượt nào có công cụ đó thì không thấy phần này. Trong Chat trong app, vài công cụ `cqa_*` cũng đếm được nhưng tính một tháng lùi từ hôm nay; mô tả của `app_read` dặn bot dùng nó cho mọi câu hỏi theo kỳ.
- `background` dành cho phần tổng hợp ngầm (Chất lượng CSKH): không chiếm chỗ chạy của các phần khác trong lúc chờ.
- Cách đếm phân tích AI viết ở cả trang (`frontend/src/utils/service-quality.ts`) và máy chủ (`insightTally`). Hai bên cùng chạy một bộ mẫu `backend/servicequality/testdata/insight_aggregate_parity.json`; sửa một bên thì test bên kia không đạt.
- [Kết nối MCP](./mcp.md) cho AI bên ngoài không đổi và không có công cụ này.
