# Theo dõi đơn hàng đã báo cho khách

Trang **CRM Khách hàng → Theo dõi Đơn hàng** tập hợp những đơn Cloudify mà CQA đã báo qua Zalo OA hoặc Zalo cá nhân. Đây là nơi Sale và CSKH kiểm tra khách đã nhận tin, đã xác nhận hay còn chờ phản hồi.

> Trang này chỉ hiển thị các đơn đã đi qua luồng báo đơn của CQA. Muốn tra toàn bộ đơn trên Cloudify, dùng chức năng tra đơn của trợ lý hoặc mở Cloudify.

## Quyền truy cập

| Quyền trong công ty | Có thể làm |
| --- | --- |
| **Đơn hàng · Xem** | Mở trang, tìm đơn, xem trạng thái và chi tiết trực tiếp từ Cloudify, xem ảnh bằng chứng đã lưu. |
| **Đơn hàng · Sửa** | Có thêm quyền đính kèm ảnh chụp xác nhận khi bản ghi chưa có ảnh. |

Người không có quyền **Đơn hàng · Xem** sẽ không thấy tab này trong CRM.

## Tìm và lọc đơn

1. Mở **CRM Khách hàng → Theo dõi Đơn hàng**.
2. Chọn **Tất cả**, **Chờ xác nhận** hoặc **Đã xác nhận**. Con số trên mỗi ô là số đơn của toàn bộ kết quả hiện tại.
3. Tìm theo mã đơn, mã khách, tên khách hoặc tên nhóm. Kết quả được chia 20 đơn mỗi trang.
4. Bấm **Làm mới** khi cần đọc lại danh sách. Trang cũng tự làm mới khi CQA nhận sự kiện đơn Cloudify mới.

Danh sách hiển thị mã khách, mã đơn, ngày đơn, trạng thái ERP, tổng tiền và trạng thái xác nhận của khách. Nhãn **Giữ do công nợ** xuất hiện khi quy tắc công nợ đang chặn đơn. Công nợ có thể thay đổi độc lập nên trang tự kiểm tra lại định kỳ khi cần.

## Xem chi tiết một đơn

Bấm vào dòng đơn để mở phần chi tiết.

- **Chi tiết trực tiếp từ Cloudify** gồm sản phẩm, SKU, số lượng, đơn giá, thành tiền, ghi chú và tổng tiền. Dữ liệu này được đọc lại khi mở đơn, vì vậy có thể mới hơn số liệu đã ghi nhận lúc gửi tin.
- **Hành trình xác nhận** cho biết thời điểm CQA gửi tin và thời điểm khách xác nhận. Nếu có, trang hiện tên người gửi, nội dung trả lời, mã tin và mã tin được trích dẫn.
- Nếu Cloudify tạm thời không phản hồi, phần chi tiết báo lỗi riêng. Danh sách và bằng chứng đã lưu vẫn dùng được.

## Ảnh bằng chứng xác nhận

Khi CQA đã có ảnh, bấm **Xem ảnh xác nhận** rồi tải ảnh nếu cần. Ảnh chỉ được trả về trong đúng công ty đang mở.

Nếu bản xác nhận có mã tin nhưng chưa có ảnh, người có quyền **Đơn hàng · Sửa** có thể đính kèm một ảnh PNG hoặc JPEG.

- Dung lượng tối đa là 5 MB.
- Ảnh quá lớn về kích thước điểm ảnh bị từ chối.
- Mỗi bản xác nhận chỉ lưu một ảnh. Khi một người đã tải ảnh lên, người khác không thể ghi đè ảnh đó.

Hãy dùng ảnh chụp đúng đoạn hội thoại khách xác nhận. Tránh đưa thông tin của khách khác vào cùng ảnh.

## Hiểu đúng các trạng thái

| Trạng thái trên trang | Ý nghĩa |
| --- | --- |
| **Chờ xác nhận** | CQA đã ghi nhận việc gửi đơn nhưng chưa có phản hồi xác nhận gắn với đơn. |
| **Đã xác nhận** | CQA đã nối được phản hồi của khách với đơn và lưu thời điểm xác nhận. |
| **Giữ do công nợ** | Đơn đang thuộc quy tắc giữ đơn vì công nợ. Trạng thái này không có nghĩa khách đã hoặc chưa xác nhận. |
| Trạng thái ERP | Tiến độ hiện tại do Cloudify trả về, ví dụ đang thực hiện, chờ giao, đang giao hoặc đã hoàn thành. |

## Khi số liệu chưa khớp

- Không thấy đơn thì kiểm tra **AI Engines → Báo đơn qua Zalo**, mã khách của nhóm CRM và khoảng ngày theo dõi đơn.
- Có đơn nhưng chưa có xác nhận thì kiểm tra khách có trả lời đúng tin báo đơn hay không.
- Trạng thái hoặc tổng tiền cũ thì mở đơn để trang đọc chi tiết trực tiếp từ Cloudify, sau đó bấm làm mới.
- Không mở được chi tiết thì kiểm tra kết nối Cloudify. Không nên coi lỗi đọc trực tiếp là bằng chứng đơn đã bị xoá.

Xem thêm [Báo đơn hàng Cloudify qua Zalo](../admin/cloudify-order-notify.md) và [Tạo, sửa, huỷ đơn qua chatbot](../admin/order-drafts.md).
