# Trang chủ

Trang chủ là màn hình tổng quan của công ty đang chọn. Số liệu trên trang chỉ thuộc công ty đó.

## Chọn khoảng thời gian

Bạn có thể chọn **Hôm nay**, **7 ngày**, **28 ngày**, **Tháng này**, **Quý này**, **Năm nay** hoặc nhập ngày bắt đầu và kết thúc.

Khoảng ngày dùng múi giờ của công ty và tính trọn ngày kết thúc. Nếu ngày bắt đầu sau ngày kết thúc, trang giữ số liệu của khoảng hợp lệ gần nhất và báo lỗi ngay dưới bộ lọc.

::: info Chỉ số nào theo bộ lọc?
**Tổng hội thoại**, **Vi phạm QC trong kỳ**, **Chi phí AI trong kỳ**, hoạt động gần đây và các biểu đồ thay đổi theo khoảng ngày. **Tổng tin nhắn** dùng 30 ngày gần nhất. **Công việc đang chạy** và **Kênh hoạt động** là trạng thái hiện tại.
:::

## Đọc các chỉ số

| Chỉ số | Cách hiểu |
| --- | --- |
| Tổng hội thoại | Số hội thoại với khách có phát sinh trong khoảng ngày |
| Vi phạm QC trong kỳ | Số bản ghi vi phạm QC, không phải số hội thoại. Một hội thoại có thể có nhiều vi phạm |
| Công việc đang chạy | Số tác vụ đang bật, kể cả khi đang chờ đến lịch. Muốn biết tác vụ nào đang thực thi, kiểm tra lịch sử chạy |
| Kênh hoạt động | Số kênh chat đang hoạt động |
| Tổng tin nhắn | Tổng tin nhắn trong các hội thoại với khách của 30 ngày gần nhất |
| Chi phí AI trong kỳ | Chi phí AI phát sinh trong khoảng ngày đã chọn, quy đổi sang VND theo tỷ giá cấu hình |

**Tổng hội thoại**, **Tổng tin nhắn** và biểu đồ tin nhắn không tính chat riêng của nhân viên với bot và nhóm nội bộ. Trước bản cập nhật 31/12/2026 các số này có tính, nên số mới thấp hơn. Ai là nhân viên được xét theo liên kết hiện tại: liên kết thêm người thì chat cũ của họ cũng ra khỏi số liệu. Riêng đường **Cuộc chat** trên biểu đồ vẫn tính nhóm khách trên Zalo cá nhân mà hôm đó chỉ có nhân viên nhắn.

Kết quả QC được tạo khi chạy lại vẫn được tính theo thời điểm phân tích. Chỉ số vi phạm không mang nghĩa “vấn đề chưa xử lý”.

## Hoạt động gần đây

Trang trộn hai loại kết quả mới nhất trong khoảng ngày.

- Cảnh báo QC cho biết mức độ, quy tắc vi phạm và bằng chứng.
- Kết quả phân loại cho biết khách hàng và nhãn được gán.

Khi mục có hội thoại tương ứng, bấm vào mục đó để mở chi tiết cuộc chat và phần đánh giá.

## Biểu đồ và chi phí

Biểu đồ tin nhắn hiển thị tổng tin nhắn, số hội thoại và số tin trả lời của nhân viên theo ngày.

Biểu đồ **Chi phí AI theo ngày** dành cho người có quyền **Nhật ký**. Mỗi cột tách 5 khoản lớn nhất và **Khác**, theo đúng khoảng ngày đang chọn. Bấm một khoản hoặc một cột để xem sâu hơn ngay trên thẻ, đổi cách chia ở nút **Theo nhóm việc**. Nút **Nhật ký chi phí** mở trang đầy đủ ở đúng chỗ đang xem.

Biểu đồ tự chuyển sang cách chia tiếp theo sau mỗi 3 giây: nhóm việc, tác vụ, người dùng, agent, kênh, model. Nó đứng yên khi bạn rê chuột vào thẻ, vừa chạm vào thẻ hoặc đang xem sâu một khoản. Bấm nút tạm dừng cạnh tiêu đề để tắt hẳn. Máy đang bật chế độ giảm chuyển động thì biểu đồ không tự chuyển cho tới khi bạn bấm chạy.

Khối chi phí còn cho biết chi phí hôm nay, chi phí tháng này và bảng token theo ngày. Muốn xem từng lượt gọi AI, mở [Nhật ký chi phí](/usage/cost-logs).

## Trạng thái dịch vụ

Thẻ này kiểm tra những phần CQA đang chạy trên đó, mỗi phút một lần khi bạn mở Trang chủ. Bấm nút làm mới để kiểm tra ngay.

| Dòng | Kiểm tra gì |
| --- | --- |
| API Server | Máy chủ có trả lời không |
| Database | Kết nối cơ sở dữ liệu |
| Hàng đợi tin nhắn | Kết nối hàng đợi nhận tin từ kênh chat |
| Bộ xử lý tin nhắn | Tiến trình trả lời có đang chạy, tin có bị dồn hay đang thử lại không |
| Lịch chạy tự động | Bộ lập lịch đồng bộ và tác vụ định kỳ |
| Đồng bộ kênh chat | Kết quả lần đồng bộ gần nhất của các kênh đang bật trong công ty, trừ Zalo cá nhân (tin được đẩy vào, không đồng bộ theo lịch) |

Mọi thành viên đều thấy trạng thái. Người có quyền **AI Engines · Xem** thấy thêm số kênh đang lỗi. Thẻ không gọi thử model AI, ERP hay nền tảng chat. Muốn kiểm tra chatbot đầy đủ, mở trang [AI Engines](/usage/ai-engines).

Nếu không lấy được kết quả, thẻ báo không kiểm tra được thay vì giữ trạng thái cũ.

## Ảnh công ty

Ảnh ở đầu Trang chủ cũng xuất hiện trên thẻ công ty. Owner hoặc Admin có thể đổi ảnh tại đây. Người có quyền sửa **Cài đặt** cũng có thể đổi ảnh từ trang chọn công ty.

Mỗi công ty có tối đa 8 ảnh. Ảnh đầu tiên là ảnh bìa. Khi tải ảnh lên, kéo vị trí cắt để chọn phần muốn giữ. Xóa hết ảnh sẽ đưa giao diện về hình minh họa mặc định.

## Công tắc Agents AI

Cần **AI Engines · Xem** để thấy công tắc chung bên cạnh ảnh công ty. **AI Engines · Sửa** cho phép tắt ở Trang chủ. Để bật lại tại đây còn cần vai trò Owner hoặc Admin và **AI Agents · Sửa**. Xem [phạm vi công tắc Agents AI](/admin/agents#cong-tac-agents-ai) trước khi thay đổi.

## Dữ liệu demo

::: danger Xóa theo công ty
Nếu có cảnh báo demo, chỉ Owner thấy nút xóa. Kênh, tin nhắn, tác vụ, kết quả, các nhật ký liên quan và cài đặt bị xóa theo công ty, kể cả dữ liệu thật đã thêm vào đó. Danh sách thành viên được giữ lại. Thao tác không thể hoàn tác.
:::

Xem thêm [Dữ liệu demo](/admin/demo-data).
