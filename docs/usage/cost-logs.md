# Nhật ký chi phí

Trang **Nhật ký chi phí** cho biết AI đang tốn tiền vào việc gì, và ghi từng lượt gọi AI trong công ty. Tài khoản cần quyền đọc **Nhật ký** để mở trang.

## Xem tiền đi vào đâu

Phần đầu trang gồm tổng chi phí, mức tăng giảm so với kỳ liền trước, biểu đồ theo thời gian và danh sách các khoản lớn nhất.

- Biểu đồ luôn chỉ tách **5 khoản lớn nhất**, phần còn lại gom vào **Khác**, dù công ty có bao nhiêu nhân viên, agent hay tác vụ.
- Bấm một khoản để xem sâu hơn ngay tại chỗ. Ví dụ: **ERP** → **Đối chiếu mã sản phẩm** → từng người dùng. Bấm **✕** trên nhãn, hoặc nút quay lại của trình duyệt, để trở ra.
- Bấm một cột để xem riêng ngày đó. Khoảng dài trên 45 ngày gom theo tuần, trên 190 ngày gom theo tháng.
- Bấm **Khác** để mở toàn bộ danh sách và tìm theo tên. Danh sách hiện tối đa 500 mục.

Có 6 cách chia, trang chỉ hiện cách nào còn tách được phần đang xem:

| Chia theo | Ý nghĩa |
| --- | --- |
| Nhóm việc | Bot trả lời, Xử lý tin nhắn, Trợ lý và agent, Phân tích, Khiếu nại, Việc nội bộ, Bán hàng, CRM, ERP, Đối soát, Kho tri thức, Báo cáo |
| Tác vụ | Từng tác vụ AI, cùng tên với tab **Model tác vụ** |
| Người dùng | Khách hoặc nhân viên nhắn cho bot, và nhân viên giao việc cho agent. Zalo đã gắn với tài khoản trong app tính chung một người, kể cả Zalo đã liên kết trên từng bot và Zalo riêng của nhân viên. Việc không do ai yêu cầu nằm ở **Hệ thống tự chạy** |
| Agent | Agent đã xử lý. Trợ lý riêng chỉ ghi là của ai, không lộ tên chủ nhân đặt |
| Kênh | Zalo OA, Fanpage và các kênh khác. Việc không qua kênh nằm ở **Hệ thống / Job** |
| Model | Model đã dùng |

Người dùng và kênh hiện bằng ảnh đại diện CQA đang có. Chưa có ảnh thì hiện chữ cái đầu của tên hoặc logo của ứng dụng (Zalo, Messenger, Instagram, Shopee).

Địa chỉ trang giữ nguyên phần đang xem, nên có thể lưu lại hoặc gửi cho người có quyền **Nhật ký**.

## Từng lượt gọi AI

Bảng bên dưới liệt kê các lượt gọi của đúng phần đang xem ở trên.

| Cột | Ý nghĩa |
| --- | --- |
| Thời gian | Thời điểm lượt gọi được ghi nhận |
| Dùng cho | Lượt gọi này trả tiền cho tác vụ nào, thuộc nhóm việc nào |
| Provider | Dịch vụ AI đã xử lý yêu cầu |
| Model | Model được sử dụng |
| Input tokens | Token đầu vào |
| Output tokens | Token đầu ra |
| Chi phí USD | Chi phí được ghi cho lượt gọi |
| Chi phí VND | Chi phí USD nhân tỷ giá VND của công ty |

Nhân viên hỏi bot trong nhóm chat được tính vào **Bot trả lời khách, nhóm chat**, vì nhật ký chỉ tách riêng nhân viên khi họ nhắn 1:1 với bot nội bộ.

Các lượt chạy nền ghi trước khi hệ thống lưu tên tác vụ hiện là **Tác vụ chạy nền (dữ liệu cũ)**.

## Lọc dữ liệu

Khoảng ngày, **Nguồn** (chatbot với khách và nhóm chat, chatbot với nhân viên, tác vụ chạy nền) và **Nhà cung cấp AI** áp dụng cho cả biểu đồ lẫn bảng. Mặc định là 28 ngày gần nhất. Bảng có 20 dòng mỗi trang và sắp xếp lượt mới nhất trước.

::: warning Tổng cuối bảng
**Cộng trang này** ở cuối bảng chỉ cộng các dòng đang hiển thị. Tổng của toàn bộ phần đang xem nằm ở đầu trang.
:::

Tỷ giá lấy từ cấu hình công ty. Việc đổi tỷ giá làm thay đổi số VND hiển thị khi đọc nhật ký, còn số USD đã ghi vẫn giữ nguyên.

## Kiểm soát chi phí

- Dùng điều kiện Bỏ qua rõ ràng để loại hội thoại không cần AI xử lý.
- Chạy theo khoảng ngày hoặc giới hạn số hội thoại khi kiểm tra quy tắc mới.
- Chọn model phù hợp với độ khó của tác vụ tại phần cấu hình AI.
- Kiểm tra theo tuần hoặc tháng để phát hiện mức tăng bất thường, rồi bấm vào cột cao để biết khoản nào gây ra.

Giá model thay đổi theo nhà cung cấp, vì vậy trang này dùng số chi phí hệ thống đã ghi thay cho bảng giá cố định trong tài liệu.
