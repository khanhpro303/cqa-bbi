# Thông báo và lịch sử gửi

CQA dùng các đường gửi chung để chuyển kết quả tác vụ, cảnh báo chiến dịch, bàn giao, cảnh báo AI và thông tin nội bộ. Trang **Lịch sử thông báo** giúp kiểm tra hệ thống đã gửi gì, tới đâu và kết quả ra sao.

## Cấu hình đường gửi

Owner hoặc Admin mở **Cài đặt → Thông báo** để tạo đường gửi. Người có quyền **Cài đặt hệ thống · Xem** có thể đọc danh sách. Mỗi đường có tên, nơi nhận, loại nhà cung cấp và trạng thái bật riêng. Thông tin bí mật được lưu mã hóa.

Kiểm tra địa chỉ hoặc nhóm nhận trước khi bấm **Test gửi**. Nút này gửi thông báo thật đến nơi nhận đã cấu hình. Lưu thành công chưa chứng minh nơi nhận đã nhận được tin.

Tác vụ có thể chọn nhiều đường gửi tại bước **Đầu ra**. Cảnh báo chiến dịch và các tính năng khác chỉ hiển thị những đường phù hợp.

## Các loại đầu ra

| Loại | Nơi nhận |
| --- | --- |
| SMTP hoặc Resend | Một hay nhiều địa chỉ email |
| Telegram | Chat hoặc nhóm theo cấu hình bot |
| Zalo OA | Người nhận hoặc nhóm phù hợp với kênh |
| Zalo cá nhân | Nhóm đã được xác nhận cho mục đích nội bộ |

Với Zalo, tác vụ chọn kênh và nhóm ngay trong bước Đầu ra. Với SMTP, Resend và Telegram, nơi nhận nằm trong đường gửi dùng chung.

Link trong nội dung gửi dùng **Cài đặt → Chung → URL ứng dụng**. Hãy cấu hình URL truy cập thật để người nhận không nhận link `localhost`.

## Lịch sử thông báo

Mở **Lịch sử thông báo** ở menu bên trái. Tài khoản cần quyền đọc **Tác vụ AI** hoặc **Nhật ký**.

Mỗi dòng có thời gian, nguồn, kênh gửi, người nhận và trạng thái. Bấm vào dòng để xem tiêu đề, nội dung và lỗi nếu có.

### Lọc theo nguồn

Trang hỗ trợ các nguồn như tác vụ, chiến dịch, bàn giao, lỗi AI, việc nội bộ, kiểm soát bộ nhớ agent và cảnh báo công nợ đơn hàng.

### Lọc theo trạng thái

| Trạng thái | Cách hiểu |
| --- | --- |
| Đã gửi | Nhà cung cấp hoặc kênh gửi đã chấp nhận thao tác gửi |
| Chưa xác nhận | Hệ thống chưa có bằng chứng xác nhận giao thành công |
| Lỗi | Có lỗi khi chuẩn bị hoặc gửi. Mở chi tiết để đọc nguyên nhân |

“Đã gửi” không bảo đảm người nhận đã đọc tin.

## Khi thông báo lỗi

1. Mở dòng lỗi để đọc thông báo kỹ thuật.
2. Kiểm tra đúng nguồn và người nhận.
3. Mở **Cài đặt → Thông báo**, xác nhận đường gửi vẫn bật rồi gửi thử.
4. Với tác vụ, kiểm tra đường gửi còn được chọn trong cấu hình tác vụ.
5. Sau khi sửa, chạy thử hoặc thực hiện lại thao tác có chủ đích. Lịch sử cũ vẫn giữ nguyên để đối chiếu.

## Xóa lịch sử

Owner và Admin có thể xóa lịch sử thông báo theo 7 ngày gần nhất, 30 ngày gần nhất, khoảng tự chọn hoặc toàn bộ.

Thao tác này chỉ xóa bản ghi lịch sử trong CQA. Tin đã gửi ở email, Telegram hoặc Zalo không bị thu hồi. Việc xóa được ghi vào Nhật ký hệ thống.
