# Nhật ký hệ thống

Trang **Nhật ký hệ thống** ghi các thay đổi và lần chạy quan trọng trong công ty. Tài khoản cần quyền đọc **Nhật ký**.

## Đọc một dòng nhật ký

Mỗi dòng cho biết thời gian, hành động, người thực hiện và mô tả ngắn. Màu và biểu tượng giúp nhận biết thành công, thông tin, cảnh báo hoặc lỗi.

Bấm vào dòng để mở chi tiết. Phần kỹ thuật có mã sự kiện, mã đối tượng, nội dung gốc và lỗi gốc khi có. Đây là thông tin hữu ích khi cần đối chiếu với bộ phận hỗ trợ.

Tác vụ nền có thể hiện người thực hiện là **Hệ thống**. Một lần chạy thất bại vẫn có thể có sự kiện “hoàn tất”, nhưng dòng đó được hiển thị theo trạng thái lỗi dựa trên kết quả thực tế.

## Lọc theo khu vực

Bộ lọc nhóm sự kiện theo công việc, bán hàng, AI và quản trị. Các lựa chọn chi tiết gồm tác vụ, đồng bộ, kênh, chất lượng CSKH, chiến dịch, CRM, đơn hàng, SePay, cấu hình AI, tài liệu chatbot, người dùng và cài đặt.

Chọn **Lần chạy tác vụ** để chỉ xem các sự kiện có mã bắt đầu bằng `job.run`. Chọn **Tác vụ AI** sẽ bao gồm cả tạo, sửa, xóa và chạy tác vụ.

## Dùng khi kiểm tra sự cố

1. Chọn khu vực gần với thao tác gặp lỗi.
2. Đối chiếu thời gian và người thực hiện.
3. Mở dòng để đọc đối tượng, nội dung và lỗi gốc.
4. Nếu thao tác có gửi tin, mở thêm [Lịch sử thông báo](/usage/notifications).
5. Nếu là tác vụ AI, mở tab Lịch sử chạy của tác vụ để xem số liệu và lỗi của lần chạy.

Nhật ký giúp xác định “ai đã làm gì” và trạng thái của thao tác. Nhật ký không thay thế dữ liệu nghiệp vụ ở CRM, Tin nhắn hoặc đơn hàng.

## Xóa nhật ký

Chỉ Owner có thể xóa Nhật ký hệ thống. Có thể chọn 7 ngày gần nhất, 30 ngày gần nhất, khoảng tự chọn hoặc toàn bộ.

Đây là thao tác không thể hoàn tác. Sau khi xóa, hệ thống tạo một dòng mới ghi nhận chính thao tác dọn nhật ký.
