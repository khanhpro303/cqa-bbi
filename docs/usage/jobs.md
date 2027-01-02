# Tác vụ AI

Tác vụ giúp CQA phân tích hội thoại, chạy công việc định kỳ hoặc gửi báo cáo. Menu và các nút bạn thấy phụ thuộc vào quyền của mình.

## Quyền cần có

| Việc cần làm | Quyền |
| --- | --- |
| Xem danh sách, chi tiết, lịch sử chạy và kết quả | Đọc **Tác vụ AI** |
| Tạo, sửa, chạy, dừng và chạy thử | Sửa **Tác vụ AI** |
| Xóa tác vụ, kết quả hoặc lịch sử chạy | Xóa **Tác vụ AI** |

Một số loại còn đòi hỏi quyền ở phần liên quan. Ví dụ báo cáo vận hành cần quyền đọc Tin nhắn, tác vụ đối soát cần quyền CRM.

## Danh sách tác vụ

Mở **Tác vụ AI** để xem tên, mô tả, trạng thái hoạt động, lần chạy gần nhất và trạng thái lần chạy đó. Có thể đổi giữa chế độ bảng và thẻ. Lựa chọn này được nhớ trên thiết bị.

Owner và Admin có thể thấy thêm nút tạo tác vụ gom nhóm sản phẩm Messenger hoặc gợi ý sản phẩm nếu công ty chưa có tác vụ tương ứng.

## Chọn đúng loại

| Loại | Dùng khi |
| --- | --- |
| Phân tích chất lượng CSKH | Chấm Đạt, Không đạt hoặc Bỏ qua theo bộ quy tắc và đưa ra bằng chứng |
| Phân loại chat | Gán một hoặc nhiều nhãn theo nội dung hội thoại |
| Bật/Tắt Chatbot tự động | Đổi trạng thái tự động trả lời của các kênh Zalo theo lịch |
| Đồng bộ & Cache sản phẩm ERP | Nạp danh mục sản phẩm để chatbot tra cứu |
| Đồng bộ & Cache khách hàng ERP | Nạp danh sách khách hàng để tra cứu nhanh |
| Báo cáo vận hành hằng ngày | Tổng hợp Zalo, Messenger, khiếu nại, đơn và chất lượng phục vụ |
| Gửi đối soát định kỳ cho khách | Lấy file đúng khách, đúng kỳ và gửi theo lịch |
| Báo tiền chuyển khoản (SePay) | Báo giao dịch phù hợp tới nơi nhận đã chọn |
| Báo cáo công nợ khách hàng | Làm mới, xem và nhắc công nợ theo cấu hình |

Các màn chuyên biệt có trường và lịch chạy riêng. Không phải loại nào cũng dùng đủ sáu bước của tác vụ phân tích.

Xem hướng dẫn riêng cho [báo cáo vận hành](/usage/ops-reports), [gửi đối soát](/usage/reconciliation), [thông báo SePay](/admin/sepay-transfer-notify) và [gợi ý sản phẩm](/admin/recommendations).

## Tạo tác vụ phân tích

Với **Phân tích chất lượng CSKH** và **Phân loại chat**, quy trình gồm sáu bước.

1. Nhập tên, mô tả và chọn loại tác vụ.
2. Chọn một hoặc nhiều kênh đầu vào. Chat của nhân viên với bot và nhóm nội bộ trên các kênh này không được phân tích. Muốn AI xem app và nhóm nội bộ để gợi ý việc nên làm thì dùng [Đề xuất hôm nay](/usage/work-suggestions).
3. Nhập quy tắc QC và điều kiện bỏ qua, hoặc tạo các nhãn phân loại kèm mô tả rõ ràng.
4. Chọn nơi nhận kết quả. Có thể chọn nhiều đường gửi đã cấu hình.
5. Chọn lịch phân tích và lịch gửi kết quả.
6. Kiểm tra lại rồi tạo tác vụ.

::: details Minh họa quy trình ở giao diện cũ
![Tạo tác vụ phân tích](/screenshots/tao-cong-viec.png)
:::

### Lịch phân tích

- **Theo lịch** chạy bằng biểu thức cron.
- **Sau mỗi lần đồng bộ** chạy khi dữ liệu chat vừa được đồng bộ.
- **Chạy thủ công** chỉ chạy khi người có quyền bấm nút.

Ví dụ `0 7 * * *` là 7 giờ mỗi ngày. Lịch dùng múi giờ của hệ thống đã cấu hình.

### Lịch gửi kết quả

Tác vụ phân tích hỗ trợ không gửi, gửi ngay, gửi định kỳ hoặc gửi một lần vào thời điểm chọn. Phần cấu hình nơi nhận được giải thích tại [Thông báo](/usage/notifications).

## Chạy và theo dõi

Trong chi tiết tác vụ phân tích, bấm **Chạy ngay** rồi chọn một chế độ.

| Chế độ | Phạm vi |
| --- | --- |
| Chưa được đánh giá | Mọi hội thoại mà tác vụ này chưa từng phân tích |
| Từ lần gần nhất | Lấy hội thoại gần nhất đã đánh giá làm mốc. Hội thoại cũ hơn mốc không được lấy |
| Theo điều kiện | Chọn khoảng ngày, giới hạn số hội thoại hoặc cả hai. Phải có ít nhất một điều kiện |

Với Messenger Insights, **Từ lần gần nhất** còn lấy hội thoại có tin nhắn mới hơn kết quả AI hiện tại.

**Chạy thử** dùng tối đa 3 hội thoại để kiểm tra quy tắc và cấu hình AI. Các tác vụ điều khiển, cache và báo cáo chuyên biệt có nút chạy phù hợp với loại đó.

Khi tác vụ đang chạy, trang hiển thị tiến độ và nút **Dừng**. Lịch sử vẫn ghi lại lần chạy đã dừng.

## Sửa và xóa

Bấm **Sửa** để cập nhật cấu hình hiện tại. Một số loại chuyên biệt khóa việc đổi loại sau khi tạo để tránh thay đổi ý nghĩa dữ liệu.

Xóa tác vụ là thao tác không thể hoàn tác. Với tác vụ hệ thống hoặc tác vụ gắn với tính năng khác, giao diện có thể giới hạn nút sửa hay xóa.

Xem [Kết quả phân tích](/usage/results) để hiểu tab Kết quả và Lịch sử chạy.
