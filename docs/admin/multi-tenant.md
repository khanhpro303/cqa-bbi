# Quản lý công ty

Một tài khoản có thể tham gia nhiều công ty. Mỗi công ty có danh sách thành viên, quyền, kênh chat và cấu hình riêng. Ví dụ, bạn có thể quản lý kênh ở công ty A nhưng chỉ được xem tin nhắn ở công ty B.

## Chọn đúng công ty

- Trong menu, mở danh sách công ty để chuyển sang nơi khác. Bấm logo hoặc **Quản lý công ty** để xem các thẻ công ty.
- Khi có trên sáu công ty, bạn có thể tìm theo tên hoặc phần tên ngắn trong địa chỉ (slug). Tìm không dấu cũng được.
- Trang hiện không có công ty nào sau khi tải thành công thì kiểm tra lại tài khoản đăng nhập và danh sách thành viên với người quản lý. Nếu trang báo lỗi tải, bấm **Thử lại** trước.

Khi gửi một liên kết nội bộ, hãy sao chép địa chỉ ngay trên trang. Người nhận vẫn cần thuộc công ty đó và có quyền vào mục tương ứng. Địa chỉ có thể hiện tên ngắn như `/minh-an/messages`. App vẫn nhận các đường dẫn có mã công ty.

## Tạo công ty

1. Tại **Quản lý công ty**, tài khoản quản trị hệ thống bấm **Thêm công ty**.
2. Nhập tên từ 2 đến 100 ký tự, ví dụ **Minh An**. Kiểm tra slug được tạo sẵn, ví dụ `minh-an`.
3. Nếu cần, sửa slug sau khi nhập xong tên. Dùng 2–100 ký tự gồm chữ thường không dấu, số và dấu gạch ngang ở giữa. Nếu trùng công ty khác hoặc đường dẫn dành riêng cho ứng dụng, chọn tên khác.
4. Bấm **Lưu**, mở công ty mới và [thiết lập ban đầu](/guide/initial-setup). Người tạo là **Owner** của công ty đó. Công tắc Agents AI khởi tạo ở trạng thái tắt.

## Phân biệt các quyền

Tài khoản quản trị hệ thống thấy nút tạo và xóa trên danh sách công ty. **Owner**, **Admin**, **Member** là vai trò trong từng công ty. Việc xóa còn yêu cầu vai trò **Owner** tại công ty được chọn. Quyền thay ảnh bìa theo quyền **Sửa** của **Cài đặt hệ thống**.

Nếu một người cần chuyển bộ phận, đổi người quản lý hoặc ngừng truy cập, hãy xử lý tại [Người dùng](/admin/users). Xóa công ty là thao tác riêng, ảnh hưởng đến dữ liệu của cả công ty và không có nút hoàn tác.
