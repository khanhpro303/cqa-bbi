# Quản lý tin nhắn

Vào **Tin nhắn** để đọc lại hội thoại đã đồng bộ từ Messenger, Zalo OA và Zalo cá nhân. Đây là bản lưu chỉ đọc. CQA không gửi câu trả lời từ màn hình này.

## Giao diện hộp thư

Trên máy tính, danh sách hội thoại nằm bên trái và cuộc chat đang mở nằm bên phải. Trên điện thoại, chọn một hội thoại để mở toàn màn hình, rồi dùng nút quay lại để trở về danh sách.

Mỗi dòng cho biết tên khách hoặc nhóm, kênh nguồn, thời gian tin mới nhất, số tin và trạng thái QC nếu đã có. Danh sách hiển thị theo trang để không tải toàn bộ lịch sử cùng lúc.

## Tìm và lọc

| Thao tác | Kết quả |
| --- | --- |
| Ô tìm kiếm | Tìm theo tên khách. Hệ thống chờ một nhịp ngắn sau khi gõ rồi mới tải lại. |
| Các nút loại kênh | Lọc nhanh Tất cả, Messenger, Zalo OA hoặc Zalo cá nhân. |
| **Bộ lọc → Kênh** | Chọn đúng một Page, OA hoặc tài khoản Zalo. Danh sách này đi theo loại kênh đang chọn. |
| **Bộ lọc → Đánh giá** | Chọn đã/chưa đánh giá, Đạt hoặc Không đạt. |

Số nhỏ trên nút bộ lọc chỉ đếm các bộ lọc gấp gọn. Loại kênh và từ khóa vẫn áp dụng dù không nằm trong số này.

## Đọc một hội thoại

Ba tab ở khung chi tiết gồm:

- **Tin nhắn** hiển thị nội dung, người gửi, thời gian, ảnh, sticker, file và link mà hệ thống đã lưu được. Giao diện đổi màu theo Messenger hoặc Zalo để dễ nhận nguồn.
- **Đánh giá** hiển thị lần QC mới nhất, điểm, thay đổi so với lần trước và lịch sử đánh giá. Khi chưa có tác vụ QC, tab hiện trạng thái trống.
- **Phân loại** hiển thị nhãn và tóm tắt từ các tác vụ phân loại đã chạy.

Thanh **Hành trình Messenger** chỉ xuất hiện với dữ liệu hành trình tương ứng. Link từ công việc nội bộ có thể mở đúng hội thoại và lần lượt nhảy tới các tin nguồn được dẫn chứng.

## Chia sẻ và tải một cuộc chat

- Nút **Chia sẻ** sao chép đường dẫn mở đúng hội thoại trong workspace. Người nhận vẫn phải đăng nhập và có quyền xem tin nhắn.
- Nút **Tải xuống** tạo file TXT của hội thoại đang mở. Nếu có QC, file kèm kết quả đánh giá đang hiển thị.

Hai thao tác này không gửi nội dung sang kênh chat nguồn.

## Xuất nhiều hội thoại

Người có quyền sửa **Tin nhắn** thấy nút **Xuất** phía trên danh sách.

| Tùy chọn | Mô tả |
| --- | --- |
| **Từ ngày / Đến ngày** | Khoảng thời gian bắt buộc của dữ liệu xuất. |
| **Loại kênh** | Tất cả, Messenger, Zalo OA hoặc Zalo cá nhân. |
| **TXT** | Văn bản theo từng cuộc chat, thuận tiện để người hoặc AI đọc. |
| **CSV** | Dữ liệu dạng bảng để mở bằng Excel hoặc Google Sheets. |

Xuất dữ liệu dùng phạm vi ngày và loại kênh trong hộp xuất. Các bộ lọc đang dùng ở danh sách như từ khóa, kênh cụ thể hoặc trạng thái QC không tự được chuyển vào hộp xuất.

## Khi không thấy tin mới

1. Kiểm tra đúng loại kênh, kênh cụ thể và bộ lọc đánh giá.
2. Mở **Kênh chat** để xem kênh có đang hoạt động và lần đồng bộ gần nhất có thành công không.
3. Với Zalo cá nhân, kiểm tra thêm trạng thái gateway và bấm đồng bộ trong trang chi tiết kênh.
4. Nếu kênh vừa bị tạm dừng, xem quy tắc từng loại kênh tại [Kết nối kênh chat](./channels.md).
