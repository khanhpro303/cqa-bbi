# Chiến dịch CRM

Tab **CRM → Chiến dịch CRM** hỗ trợ bốn loại chiến dịch. Tất cả dùng dữ liệu nhóm CRM và kênh Zalo đã kết nối.

| Loại | Dùng khi |
|---|---|
| Tin nhắn chung | Gửi cùng một nội dung cho một hoặc nhiều nhóm |
| Gửi ưu đãi | Tạo nội dung riêng theo lịch sử mua của từng mã khách và SKU |
| Nhắc công nợ | Nhắc sắp đến hạn, đến hạn hoặc quá hạn theo dữ liệu công nợ |
| Chăm sóc sau mốc Cloudify | Gửi sau một mốc đơn hàng hoặc bảng kê giao hàng |

## Quyền

- Cần `crm:r` để xem danh sách và dashboard.
- Cần `crm:w` để tạo, sửa, kích hoạt, tạm dừng, gửi ngay hoặc xóa.
- Kênh gửi phải đang hoạt động. Hệ thống chặn kích hoạt và gửi ngay nếu kênh đã tắt hoặc không còn tồn tại.

## Tạo chiến dịch

Nhấn **Tạo chiến dịch** rồi hoàn thành ba bước.

### 1. Thông tin chung

Chọn loại chiến dịch, đặt tên, mô tả và kênh Zalo. Hỗ trợ Zalo OA và Zalo cá nhân. Sau khi tạo, loại chiến dịch không thể đổi.

### 2. Nội dung

Với tin nhắn chung, có thể nhập nội dung, liên kết, tối đa 5 ảnh và một nội dung nhắc lại cho các lượt lặp sau. Mỗi ảnh tối đa 2 MB. Nội dung dài hơn 1.800 ký tự được chia thành nhiều tin khi gửi.

Tin gửi nhóm có thể không tag, tag tất cả hoặc tag người đã chọn. Có thể đặt tag ở đầu tin hoặc thay token `{tag}` trong nội dung. Kênh Zalo cá nhân không hỗ trợ cấu hình tag này.

Với ưu đãi, nhập SKU, khoảng lịch sử mua, nguồn thông tin sản phẩm và prompt. Nguồn có thể nhập tay, lấy từ tài liệu Drive hoặc trích xuất từ website/tệp. Nên dùng **Xem trước** trên một nhóm trước khi kích hoạt.

Với công nợ, chọn các loại nhắc cần dùng và kiểm tra mẫu tin. Hệ thống ưu tiên quá hạn, rồi đến hạn hôm nay, rồi sắp đến hạn. Mỗi lần chạy chỉ gửi tối đa một loại nhắc cho một mã khách.

### 3. Đối tượng và lịch

Mỗi lượt gửi thường gồm một nhóm CRM và một lịch:

- **Lặp lại** dùng lịch định kỳ.
- **Một lần** dùng ngày giờ cụ thể.
- Chiến dịch chăm sóc Cloudify dùng sự kiện thay cho lịch cố định.

Ưu đãi dùng lịch một lần cho lượt đầu. Nhắc công nợ chỉ nhận nhóm đã gắn mã khách. Với chăm sóc Cloudify, có thể chọn các nhóm nhận hoặc để trống để áp dụng cho mọi nhóm phù hợp của kênh.

Mốc **Bảng kê giao hàng mới** gửi vào một nhóm nội bộ đã xác nhận. Nếu dùng Zalo cá nhân, giao diện yêu cầu xác nhận nhóm chỉ có nhân viên trước khi lưu.

## Trạng thái và thao tác

- **Bản nháp** chưa chạy lịch.
- **Đang chạy** nhận lịch hoặc sự kiện mới.
- **Tạm dừng** ngừng nhận lượt mới cho tới khi kích hoạt lại.
- **Đã xong**: bạn kết thúc, hoặc app tự chuyển khi nhắc nợ, ưu đãi lịch một lần đã gửi hết, hay bạn đã **Gửi ngay** chiến dịch lịch một lần.

Trong **Quản lý chiến dịch**, có thể lọc, tìm kiếm, mở dashboard, gửi ngay, tạm dừng, kích hoạt, sửa hoặc xóa. Chiến dịch chăm sóc theo mốc không có nút gửi ngay vì chỉ chạy theo sự kiện.

Nếu gửi một chiến dịch một lần trước giờ hẹn, giao diện sẽ cảnh báo và yêu cầu xác nhận. Với ưu đãi và công nợ, hệ thống cũng hiện bước xác nhận vì nội dung được cá nhân hóa theo từng khách.

### AI đang giữ khách {#ai-dang-giu}

Trước khi gửi, AI đọc những điều nhân viên đã dạy về khách trong [Trí nhớ AI](/admin/agent-memory-permissions#ai-da-chan). Tin trái với điều đã dạy, hoặc AI chưa kiểm tra được, bị giữ lại và nhân viên nhận một cảnh báo trên Zalo. **Gửi ngay** cũng hỏi AI và báo số tin bị giữ.

- **Lịch lặp**: lượt sau hỏi lại, bạn không cần làm gì.
- **Lịch một lần**: chiến dịch chưa chuyển sang **Đã xong**. Dòng chiến dịch hiện **AI đang giữ … khách · Gửi lại**. Bấm vào và xác nhận thì chỉ các khách đó nhận tin, AI không hỏi thêm. Sửa nội dung mà giữ nguyên nhóm và giờ thì khách vẫn chờ ở đây.
- **Chăm sóc theo mốc**: tin bị giữ không tự gửi lại. Dashboard của chiến dịch ghi **AI giữ lại** ở đơn đó.

## Dashboard

Màn hình tổng quan và chi tiết chiến dịch hiển thị số tin gửi, tỷ lệ thành công, lượt sắp chạy và lịch sử gần đây theo khoảng ngày. Chiến dịch chăm sóc còn hiển thị các lượt chờ, trạng thái gửi và phản hồi liên quan.

## Ví dụ an toàn

Tạo chiến dịch “Nhắc hạn tháng này”, chọn loại **Nhắc công nợ**, kênh thử nghiệm, một nhóm có mã `KH-DEMO-001` và lịch một lần. Kiểm tra mẫu tin, đối tượng và dashboard trước khi mở rộng sang nhóm khác.

## Khi chiến dịch không chạy

Kiểm tra theo thứ tự:

1. Chiến dịch đang ở trạng thái **Đang chạy**.
2. Kênh Zalo còn hoạt động.
3. Nhóm CRM còn hoạt động, đã gắn đúng kênh và có mã khách nếu loại chiến dịch yêu cầu.
4. Thời gian chạy nằm trong tương lai và đúng múi giờ công ty.
5. Với chăm sóc Cloudify, công tắc theo dõi mốc tương ứng đã bật.
6. Mở dashboard để xem lỗi gần nhất và số lượt gửi thành công/thất bại.
7. Thiếu một vài khách: xem tab **AI đã chặn** ở Trí nhớ AI.
