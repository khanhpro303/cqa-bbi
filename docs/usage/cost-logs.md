# Nhật ký chi phí

Trang **Nhật ký chi phí** ghi từng lượt sử dụng model trong công ty. Tài khoản cần quyền đọc **Nhật ký** để mở trang.

## Nội dung bảng

| Cột | Ý nghĩa |
| --- | --- |
| Thời gian | Thời điểm lượt gọi được ghi nhận |
| Nhà cung cấp | Dịch vụ AI đã xử lý yêu cầu |
| Model | Model được sử dụng |
| Input tokens | Token đầu vào |
| Output tokens | Token đầu ra |
| Chi phí USD | Chi phí được ghi cho lượt gọi |
| Chi phí VND | Chi phí USD nhân tỷ giá VND của công ty |

Logo trong hai cột nhà cung cấp và model giúp phân biệt nhanh các dịch vụ đang dùng.

## Lọc dữ liệu

Bạn có thể lọc theo nhà cung cấp, ngày bắt đầu và ngày kết thúc. Danh sách tự tải lại khi thay đổi bộ lọc. Bảng có 20 dòng mỗi trang và sắp xếp lượt mới nhất trước.

::: warning Tổng cuối bảng
Tổng USD và VND ở cuối bảng chỉ cộng các dòng đang hiển thị trên trang hiện tại. Đây không phải tổng của toàn bộ kết quả đã lọc. Dùng Trang chủ để xem tổng chi phí theo kỳ.
:::

Tỷ giá lấy từ cấu hình công ty. Việc đổi tỷ giá làm thay đổi số VND hiển thị khi đọc nhật ký, còn số USD đã ghi vẫn giữ nguyên.

## Kiểm soát chi phí

- Dùng điều kiện Bỏ qua rõ ràng để loại hội thoại không cần AI xử lý.
- Chạy theo khoảng ngày hoặc giới hạn số hội thoại khi kiểm tra quy tắc mới.
- Chọn model phù hợp với độ khó của tác vụ tại phần cấu hình AI.
- Kiểm tra Trang chủ theo tuần hoặc tháng để phát hiện mức tăng bất thường.

Giá model thay đổi theo nhà cung cấp, vì vậy trang này dùng số chi phí hệ thống đã ghi thay cho bảng giá cố định trong tài liệu.
