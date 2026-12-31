# Gửi đối soát cho khách

CQA có hai cách phục vụ đối soát.

- **Tác vụ định kỳ** tự lấy đúng file trên Google Drive rồi gửi cho danh sách khách theo lịch.
- **Trợ lý trong hội thoại** tra số liệu hoặc gửi file khi khách đã xác thực chủ động hỏi.

Hai cách dùng chung quy tắc nhận diện khách, phạm vi mã khách và nguồn file. Quyền được kiểm tra lại ngay trước lúc gửi.

## Tạo tác vụ gửi định kỳ

Người tạo hoặc sửa tác vụ cần đồng thời có quyền **Tác vụ · Sửa** và **CRM · Sửa**.

1. Mở **Tác vụ AI → Tạo mới**.
2. Chọn **Gửi đối soát định kỳ cho khách** và đặt tên dễ nhận biết.
3. Chọn kênh gửi. Hệ thống hỗ trợ Zalo cá nhân đang chạy Chatbot, Zalo cá nhân chạy Internbot, Zalo OA đang bật chatbot và tuyến email trong **Cài đặt → Thông báo**. Với Internbot, file chỉ đi thành bản nháp tới nhóm giám thị.
4. Tìm theo mã hoặc tên khách. Với Zalo, chọn nhắn riêng cho khách đã liên kết hoặc gửi vào nhóm CRM. Với email, kiểm tra địa chỉ nhận.
5. Bấm **Kiểm tra lại quyền gửi**. Khách chưa đủ điều kiện vẫn có thể được lưu, nhưng sẽ bị bỏ qua nếu tới lúc chạy vẫn chưa đủ điều kiện.
6. Chọn tháng của file theo ngày gửi, lời nhắn và lịch gửi.
7. Xem các lượt chạy sắp tới, kiểm tra phần tổng kết rồi lưu tác vụ.

Mỗi tác vụ hỗ trợ tối đa 150 khách. Tháng của file được chọn từ tháng gửi đến tối đa 12 tháng trước.

## File được lấy như thế nào

Với mỗi mã khách, CQA tìm thư mục có dạng **Đối soát &lt;mã KH&gt;** trên Google Drive, chọn bản xuất mới nhất đúng mã và đúng tháng rồi chuyển sang PDF để gửi.

Ví dụ, tác vụ chạy ngày 01/12 và chọn **Tháng trước ngày gửi** sẽ lấy file tháng 11. Khách chưa có file đúng kỳ được bỏ qua và có lý do trong lịch sử.

Nguồn Drive phải được bật trên máy chủ. Nếu màn hình báo nguồn file chưa sẵn sàng, tác vụ chưa thể gửi dù lịch và danh sách khách đã hợp lệ.

## Lời nhắn đi kèm

| Lựa chọn | Cách dùng |
| --- | --- |
| **Lời nhắn mẫu** | Một mẫu chung, tự điền tên, mã khách và kỳ đối soát. |
| **AI soạn riêng** | AI dùng Insights của đúng khách để điều chỉnh cách xưng hô và nội dung. Nếu AI lỗi, CQA dùng lời nhắn mẫu. |
| **Chỉ gửi file** | Chỉ có trên Zalo. Email luôn cần nội dung thư. |

Có thể kèm các số liệu chính của file vào lời nhắn. Prompt và mẫu được chỉnh ở **AI Engines → Prompt cho các tác vụ AI → Gửi đối soát định kỳ cho khách**. Model dùng cho nội dung AI nằm ở **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ → Đối soát**.

Nút **Xem thử** không gửi cho khách. Nếu chọn AI, mỗi lần xem thử có một lượt gọi model.

## Đặt lịch

- Lịch tháng cho phép chọn ngày 1 đến 28 hoặc **Ngày cuối tháng**.
- Lịch tuần cho phép chọn nhiều thứ và chu kỳ từ mỗi tuần đến bốn tuần một lần.
- Chu kỳ cách tuần cần ngày bắt đầu để xác định tuần gửi đầu tiên.
- Giờ gửi dùng múi giờ của hệ thống đang hiển thị trên màn hình.

Phần **Các lượt gửi sắp tới** cho biết thời điểm chạy và kỳ file tương ứng. Hãy kiểm tra phần này trước khi lưu.

## Kiểm tra và gửi

Trang chi tiết tác vụ có các thao tác sau.

| Thao tác | Có gửi cho khách | Mục đích |
| --- | --- | --- |
| **Kiểm tra (không gửi)** | Không | Kiểm tra lại quyền, nơi nhận và file của từng khách. |
| **Gửi ngay** | Có | Chạy một lượt ngoài lịch. Màn hình yêu cầu xác nhận trước khi gửi. |
| **Gửi lại khách lỗi/bỏ qua** | Có | Chỉ chạy lại khách lỗi hoặc bị bỏ qua trong một lượt đã chọn. |
| **AI đang giữ … khách · Gửi lại** | Có | Gửi cho khách bị giữ vì trái với [điều đã dạy AI](/admin/agent-memory-permissions#ai-da-chan). Đọc lý do ở từng dòng rồi xác nhận, AI không hỏi thêm. |
| **Tạm dừng lịch** | Không | Ngăn lượt định kỳ mới. Lịch và cấu hình vẫn được giữ. |

Mỗi khách chỉ nhận một lần trong một lượt. Trạng thái **Chưa xác nhận** nghĩa là Zalo hoặc máy chủ không trả lời rõ kết quả. CQA không tự gửi lại trạng thái này để tránh khách nhận hai lần. Hãy kiểm tra hội thoại rồi xử lý tay nếu cần.

Các tab **Các lượt gửi**, **Kiểm tra gần nhất**, **Khách nhận** và **Lịch sử chạy** lưu kết quả cùng lý do lỗi hoặc bỏ qua.

## Điều kiện để một khách nhận được file

- Khách hoặc nhóm CRM thuộc đúng công ty và đúng mã khách.
- Khách có nhãn **Cần quản lý**, hoặc đang được quản lý qua nhóm hợp lệ.
- Liên kết Zalo, nhóm CRM hoặc email vẫn còn hợp lệ tại thời điểm gửi.
- Kênh gửi đang hoạt động và đúng chế độ.
- File đúng mã khách và đúng kỳ tồn tại trên nguồn Drive.

Với Internbot, tác vụ không gửi thẳng cho khách. CQA chỉ có thể đưa bản nháp vào nhóm giám thị khi luồng đó được cấu hình phù hợp.

## Đối soát trong hội thoại

Khi agent được cấp các công cụ **Tra kỳ đối soát** và **Gửi file đối soát**, khách đã xác thực có thể hỏi số liệu hoặc yêu cầu file trong cuộc trò chuyện đang dùng.

- Trợ lý chỉ dùng mã khách liên kết với người đang hỏi.
- Nếu có nhiều mã, trợ lý phải hỏi khách chọn mã trước.
- File được gửi lại vào đúng hội thoại nguồn sau khi quyền được kiểm tra lần cuối.
- Chat nhóm Internbot không gửi file trực tiếp cho khách. Luồng này giữ giới hạn chuyển qua nhóm giám thị.

## Xử lý lỗi thường gặp

| Hiện tượng | Cách kiểm tra |
| --- | --- |
| Không có kênh gửi | Bật chatbot cho Zalo OA, dùng Zalo cá nhân ở chế độ Chatbot hoặc tạo tuyến email. |
| Không tìm thấy nơi nhận | Kiểm tra liên kết khách Zalo, nhóm CRM và mã khách. |
| Khách chưa gửi được | Kiểm tra nhãn Cần quản lý, quyền của nhóm và trạng thái kênh. |
| Không có file đúng kỳ | Kiểm tra tên thư mục, mã khách, tháng của file và bản xuất mới nhất trên Drive. |
| Nguồn file chưa sẵn sàng | Nhờ quản trị máy chủ kiểm tra kết nối nguồn đối soát Drive. |
| Lượt gửi chưa xác nhận | Kiểm tra trực tiếp trên Zalo trước khi gửi tay. Không bấm gửi lại hàng loạt. |

Xem [nguồn Drive dành cho đối soát](/reference/env-vars#drive-doi-soat) và [phân quyền người dùng](/admin/users). Kho Google Drive trong Tài liệu chatbot được cấu hình riêng và không cấp tệp cho tác vụ đối soát.
