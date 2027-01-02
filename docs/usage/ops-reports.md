# Báo cáo vận hành

Trang **Báo cáo vận hành** có hai tab là báo cáo hằng ngày và Nhật ký thu chi SePay. Tài khoản cần quyền **Báo cáo vận hành · Xem**.

## Tạo tác vụ báo cáo

Để tạo tác vụ, xem trước hoặc tạo và gửi báo cáo, cần **Công việc · Sửa** (Tác vụ AI) và **Hội thoại · Xem**. Quyền đọc báo cáo đã có chưa đủ để chạy tác vụ.

Mở **Tác vụ AI → Tạo tác vụ mới**, chọn **Báo cáo vận hành hằng ngày**.

1. Chọn hôm qua hoặc hôm nay đến thời điểm chạy.
2. Chọn phần Zalo, Messenger hoặc cả hai.
3. Chọn số nhóm khách được liệt kê trong tin Zalo.
4. Khi chọn phần Messenger, bạn có thể bật gửi kèm ảnh biểu đồ vào nhóm Zalo. Bỏ chọn Messenger sẽ tắt và khóa tùy chọn gửi ảnh.
5. Chọn nơi nhận và lịch chạy.

Nếu không chọn kênh đầu vào, báo cáo lấy tất cả kênh Zalo và Fanpage mà tác vụ được phép đọc.

Nội dung báo cáo dựa trên dữ liệu đã có như tóm tắt phiên chat trong Quản trị, khiếu nại, đơn đã xác nhận, Messenger Insights và Chất lượng CSKH. AI tóm tắt thêm hội thoại Zalo chưa có tóm tắt và viết phần tổng quan hoặc nhận xét.

## Xem trước và gửi thủ công

Trong chi tiết tác vụ báo cáo, chọn ngày rồi dùng một trong hai nút.

- **Tạo bản xem trước** tạo và lưu báo cáo nhưng không gửi.
- **Tạo và gửi** tạo báo cáo rồi gửi ngay tới các đầu ra của tác vụ.

Báo cáo vẫn được lưu nếu tạo thành công nhưng một đầu ra gửi lỗi. Trang sẽ hiện cảnh báo để bạn kiểm tra.

## Đọc báo cáo Zalo {#doc-bao-cao-zalo}

Phần này chỉ tính chat với khách. Chat riêng của nhân viên với bot và nhóm nội bộ không được đếm và AI không tóm tắt ở đây (việc nên làm trong nhóm nội bộ xem ở [Đề xuất hôm nay](/usage/work-suggestions)). Trong nhóm khách, tin của nhân viên tính là tin nhân viên, kể cả khi họ nhắn từ Zalo riêng. Khiếu nại và đơn mà nhân viên ghi hộ khách vẫn có trong báo cáo, theo mã của khách.

::: info So với báo cáo cũ
Báo cáo lập trước bản cập nhật 31/12/2026 còn tính cả chat của nhân viên nên số hội thoại và tin khách cao hơn. Báo cáo đã lưu không tự tính lại; muốn so sánh thì tạo lại báo cáo của ngày đó.
:::

Phần Zalo hiển thị tổng số nhóm hoặc khách có trao đổi, tin khách, tin nhân viên, tin bot, khiếu nại, vấn đề chưa xử lý và đơn đã xác nhận.

Bạn có thể lọc **Cần xử lý**, **Có đơn**, hoặc tìm theo tên nhóm và mã khách hàng. Mở từng nhóm để xem tóm tắt, vấn đề chưa xử lý, vấn đề đã xử lý, khiếu nại và đơn được xác nhận. Nhãn nguồn cho biết tóm tắt đến từ AI của báo cáo hay từ phiên chat trong Quản trị.

## Đọc báo cáo Messenger

Phần Messenger có biểu đồ tin khách theo mức tiềm năng, nhận xét tổng hợp và bảng theo Fanpage. Bảng gồm số hội thoại, tin khách, tin nhân viên, phân bố tiềm năng, nhu cầu, tỷ lệ phản hồi đúng hạn, trung vị thời gian phản hồi, số quá hạn và điểm QC.

Mục **Nội dung tin gửi đi** cho biết chính xác các đoạn tin đã được tạo cho đầu ra.

## Nhật ký thu chi SePay

Tab **Nhật ký thu chi** hiển thị tổng thu, tổng chi, chênh lệch và danh sách giao dịch SePay đã gửi về CQA.

Có thể tìm theo nội dung, lọc Thu hoặc Chi, trạng thái gắn khách và khoảng ngày. Người có quyền sửa CRM có thể gắn hoặc xác nhận khách hàng cho giao dịch. Chỉ Owner có thể xóa vĩnh viễn một giao dịch khỏi CQA.

### Ghi nhận khoản không phải tiền khách

Với khoản chuyển nội bộ hoặc tiền hoàn lại cho công ty, mở phần gắn khách của giao dịch, chọn **Không phải tiền khách**, ghi ngắn gọn vào **Đây là tiền gì?** rồi lưu. Nhóm Zalo nội bộ có thể thấy lý do khi bot báo lại. Tránh nhập thông tin riêng tư.

Dùng bộ lọc **Khách hàng → Không phải khách** để tìm lại. Nếu ghi nhầm, mở giao dịch để chọn đúng mã khách hoặc **Bỏ ghi nhận**. Khoản hoàn tiền cho khách vẫn cần gắn với khách đó. Xem thêm [cách trả lời tin báo SePay trên Zalo](/admin/sepay-transfer-notify).

::: warning Xóa giao dịch
Xóa tại Nhật ký thu chi chỉ xóa bản ghi trong CQA. Thao tác không thay đổi giao dịch tại ngân hàng hoặc SePay và không thể khôi phục từ giao diện.
:::
