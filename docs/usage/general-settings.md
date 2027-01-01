# Cài đặt công ty

Chọn đúng công ty rồi mở **Cài đặt**. Các mục hiện theo quyền **Cài đặt hệ thống** và **Cấu hình AI**. Nếu chỉ thấy nhóm **AI & phân tích** và **Trợ giúp**, hãy kiểm tra quyền **Cài đặt hệ thống** với người quản lý.

## Chung

Vào **Công ty → Chung**. Muốn lưu thay đổi cần quyền **Sửa** của **Cài đặt hệ thống**.

| Mục | Cần kiểm tra |
| --- | --- |
| Tên công ty | Kiểm tra đúng đơn vị đang làm việc. Phần tên ngắn trong địa chỉ được đặt khi [tạo công ty](/admin/multi-tenant). |
| Múi giờ | Chọn múi giờ dùng cho lịch công việc. Với giờ Việt Nam, chọn `Asia/Ho_Chi_Minh`. |
| Ngôn ngữ | Chọn Tiếng Việt hoặc English cho công ty. |
| Tỉ giá USD → VND | Nhập số đồng tương ứng 1 USD. Khi chưa có giá trị, biểu mẫu gợi ý 26.000. Xem [Nhật ký chi phí](/usage/cost-logs) để đối chiếu. |
| URL ứng dụng | Dùng địa chỉ mà người nhận thông báo mở được, ví dụ `https://crm.example.com`. Không thêm dấu `/` ở cuối hoặc đường dẫn tới một màn hình cụ thể. |

Bấm **Lưu cài đặt**. Khi mở lại trang, kiểm tra giá trị đã lưu. Nếu một liên kết nhận được mở sai công ty, kiểm tra cả tên miền và phần địa chỉ công ty trong liên kết đó.

## Lịch làm việc {#lich-lam-viec}

Lịch này dùng khi tính ngày giao dự kiến cho đơn Cloudify đã duyệt và [hạn AI đề xuất cho việc nội bộ](/usage/internal-work#han-ai-de-xuat). Lịch chạy [Tác vụ AI](/usage/jobs) được đặt trong từng tác vụ.

1. Trong **Công ty → Lịch làm việc**, chọn ít nhất một ngày làm việc trong tuần.
2. Điền ngày nghỉ cụ thể, mỗi dòng một ngày theo `DD/MM/YYYY` hoặc `YYYY-MM-DD`. Nếu dùng Google Sheets, chọn đúng trang tính có cột **Ngày nghỉ** hoặc **date** và dùng liên kết xuất bản mà app đọc được không cần đăng nhập. Chỉ đưa dữ liệu lịch nghỉ vào trang tính đó.
3. Để tính thời gian xử lý giao hàng, nhập đủ giờ xuất xe, giờ bắt đầu, giờ tan ca và số giờ chuẩn bị. Các mốc giờ dùng giờ Việt Nam, dạng `HH:mm`. Nếu chưa sử dụng, để trống cả bốn ô.
4. Lưu và kiểm tra một đơn có ngày duyệt sát cuối tuần hoặc ngày nghỉ.

Ngay bên dưới là **Thời hạn việc nội bộ theo mức**: số giờ, số ngày làm việc và mốc giờ cho từng mức gấp mà AI chọn. Giờ bắt đầu hoặc giờ tan ca để trống thì hạn tính theo 08:00-17:00. Thay đổi chỉ áp dụng cho việc mới.

## Địa lý giao hàng

App cộng số ngày của vùng giao hàng vào ngày đã tính theo lịch làm việc. Ví dụ, nếu lịch cho ngày 10 và vùng thêm 2 ngày, ngày dự kiến là ngày 12.

Trong **Địa lý giao hàng**, tìm tỉnh trên danh sách hoặc chọn trên bản đồ. Kiểm tra vùng, số ngày cộng thêm và dòng dự kiến của tỉnh trước khi bấm **Lưu thay đổi**. Số ngày là số nguyên từ 0 đến 365. TP. Hồ Chí Minh cố định thêm 0 ngày. Nếu bản đồ chưa tải được, danh sách tỉnh vẫn dùng được.

## Các mục còn lại

- **Thông báo & kết nối** có [cấu hình nơi nhận thông báo](/usage/notifications), [Ngân hàng (SePay)](/admin/sepay-transfer-notify) và tài khoản [Facebook](/usage/facebook). Quyền lưu tùy từng kết nối.
- **AI & phân tích** có [Cấu hình AI và Phân tích](/usage/ai-settings). Quyền sửa cài đặt công ty không tự cấp quyền quản lý AI.
- **Trợ giúp** cho phép [xem lại hướng dẫn](/usage/new-user-guide) theo tài khoản hiện tại.
