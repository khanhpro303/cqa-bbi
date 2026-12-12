# Chatbot Đồng nghiệp

## Thiết lập

1. Trong **Người dùng**, liên kết mỗi nhân viên với whitelist Zalo đang hoạt động trên OA nội bộ. Mở **Phân quyền giao việc** để đặt chức vụ, bộ phận, quản lý trực tiếp và người được phép giao. Chủ đơn vị và quản trị viên có thể giao việc trong đơn vị. Quản lý có thể giao cho cấp dưới trực tiếp. Các phạm vi bổ sung được cấp theo từng người.
2. Trong **Agents AI**, tạo một agent có đối tượng **Nhân viên** và chọn công cụ **Việc nội bộ**. Quyền `internal_work_commit` bật luồng xác nhận giao việc trên kênh. Gắn agent vào Bộ điều phối của kênh Zalo cá nhân hoặc OA dùng cho Đồng nghiệp. Mỗi Bộ điều phối chỉ có một agent Nhân viên bật luồng này.
3. Bật chatbot của đơn vị và trên kênh cần dùng. Với Zalo cá nhân, duyệt cuộc chat riêng và liên kết danh tính Zalo của người nhắn với tài khoản CQA cùng đơn vị. Với OA, cấu hình xác minh chữ ký webhook và liên kết UID của nhân viên với whitelist đang hoạt động trên đúng OA.

## Sử dụng

- Nhắn riêng Đồng nghiệp trên Zalo cá nhân hoặc trong inbox OA, ví dụ «Giao việc cho @Bbi Mia Mỹ Anh và @Bbi - Châu Châu, thông báo KM2702, KM2701 và KM2612, hạn 15:00 hôm nay, gửi kèm PDF». Có thể gửi file trong lượt chat tiếp theo. Để giao trong nhóm, nhắn `Gửi vào nhóm: <tên nhóm CRM>` trước khi xác nhận. Kiểm tra bản tóm tắt mới nhất và trả lời **Giao việc** trong cùng cuộc chat để tạo thẻ.
- Vào **Ghi nhớ hội thoại → Việc nội bộ** để xem Kanban hoặc Danh sách. Dùng nút **Tạo việc** để giao thủ công. Tại thẻ có thể chọn lịch nhắc một lần, hằng ngày hoặc hằng tuần, xem trạng thái gửi, kéo thả và cập nhật giờ dự kiến.
- Tra theo mã việc hoặc mã chương trình, ví dụ «Việc KM2702 tới đâu rồi?». Khi cập nhật từ chat riêng, gửi mã trên tin nhắc, ví dụ «T123456789012 đang làm, dự kiến 14:50 hôm nay». Trạng thái **Đã xong** dừng những lịch còn chờ của thẻ đó.

Lịch được lưu trong CQA và kiểm tra mỗi phút. Mặc định, OA gửi riêng từng nhân viên đã liên kết. Người giao có thể đổi **Gửi qua** sang nhóm Zalo nội bộ khi tạo việc trên Kanban. Nhóm phải là GMF do OA quản lý, có liên kết CRM và danh sách thành viên trùng với danh sách nhân viên whitelist đang hoạt động trên OA đó. Nhân viên cần có mặt trong danh sách thành viên đã xác minh của nhóm và có quyền giao cho người nhận. Chủ đơn vị và quản trị viên có thể dùng các nhóm nội bộ hợp lệ của đơn vị. Bot kiểm tra lại quyền giao, cấu hình nhóm và thành viên Zalo trước khi gửi. Nếu các thông tin này thay đổi, CQA ghi lý do dừng trong lịch sử.

Tin giao việc gửi trực tiếp PDF tối đa 5 MB và ảnh JPG/PNG tối đa 1 MB. Nếu giao chung một đợt trong nhóm, mỗi tệp đính kèm dùng chung được gửi một lần cho cả nhóm. Tin giao và tin nhắc dùng UID whitelist trên OA của nhóm để tag người phụ trách. Bản xem trước phải được xác nhận lại nếu liên kết UID đổi. Với tệp kênh từ chối hoặc không hỗ trợ, có thể mở liên kết trên tin để xem bản gốc sau khi đăng nhập CQA. Tin nhắc định kỳ kèm liên kết thẻ. Lịch sử hiển thị kết quả từng tệp. Bot thử tối đa ba lần đối với lỗi đọc tệp có thể phục hồi hoặc khi đã biết Zalo chưa nhận tệp. Tệp có kết quả gửi chưa xác định được giữ lại trong lịch sử để đối soát.

Công cụ MCP trong lượt model dùng để tra cứu và kiểm tra người nhận. Thao tác ghi được thực hiện qua lượt chat đã xác thực hoặc giao diện CQA. Nhân viên cập nhật tiến độ bằng cách nhắn riêng chatbot Đồng nghiệp kèm mã việc.
