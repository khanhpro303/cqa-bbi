# Chatbot Đồng nghiệp

## Thiết lập

1. Trong **Người dùng**, liên kết mỗi nhân viên với whitelist Zalo đang hoạt động trên OA nội bộ. Mở **Phân quyền giao việc** để đặt chức vụ, bộ phận, quản lý trực tiếp và người được phép giao. Chủ đơn vị và quản trị viên có thể giao việc trong đơn vị. Quản lý có thể giao cho cấp dưới trực tiếp. Các phạm vi bổ sung được cấp theo từng người.
2. Trong **Agents AI**, tạo một agent có đối tượng **Nhân viên** và chọn công cụ **Việc nội bộ**. Quyền `internal_work_commit` bật luồng xác nhận giao việc trên kênh. Gắn agent vào Bộ điều phối của kênh Zalo cá nhân Đồng nghiệp. Mỗi Bộ điều phối chỉ có một agent Nhân viên bật luồng này.
3. Bật chatbot của kênh Zalo cá nhân và duyệt các cuộc chat riêng dùng cho Đồng nghiệp. Người nhắn cần liên kết danh tính Zalo với tài khoản CQA cùng đơn vị.

## Sử dụng

- Nhắn riêng Đồng nghiệp, ví dụ «Giao việc cho @Bbi Mia Mỹ Anh và @Bbi - Châu Châu thông báo KM2702, KM2701 và KM2612, hạn 15:00 hôm nay, gửi kèm PDF». Có thể gửi file trong lượt chat tiếp theo. Kiểm tra bản tóm tắt và trả lời **Giao việc** để tạo thẻ.
- Vào **Ghi nhớ hội thoại → Việc nội bộ** để xem Kanban hoặc Danh sách. Dùng nút **Tạo việc** để giao thủ công. Tại thẻ có thể chọn lịch nhắc một lần, hằng ngày hoặc hằng tuần, xem trạng thái gửi, kéo thả và cập nhật giờ dự kiến.
- Tra theo mã việc hoặc mã chương trình, ví dụ «Việc KM2702 tới đâu rồi?». Khi cập nhật từ chat riêng, gửi mã trên tin nhắc, ví dụ «T123456789012 đang làm, dự kiến 14:50 hôm nay». Trạng thái **Đã xong** dừng những lịch còn chờ của thẻ đó.

Lịch được lưu trong CQA và kiểm tra mỗi phút. Tin giao việc và tin nhắc gửi riêng qua OA đến nhân viên đã liên kết. PDF và ảnh đi kèm dưới dạng liên kết riêng tư, cần đăng nhập CQA và có quyền xem thẻ. Công cụ MCP trong lượt model dùng để tra cứu và kiểm tra người nhận. Thao tác ghi được thực hiện qua lượt chat đã xác thực hoặc giao diện CQA. Bản đầu xử lý chat riêng. Tag thực trong nhóm, tệp đính kèm trực tiếp qua Zalo và chuyển tiếp phản hồi từ OA thuộc phần cần kiểm chứng thêm trên kênh.
