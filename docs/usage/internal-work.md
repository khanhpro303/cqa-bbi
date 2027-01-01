# Việc nội bộ

Trang **Quản trị → Việc nội bộ** giúp giao việc, theo dõi tiến độ và nhắc nhân viên qua Zalo. Mỗi người phụ trách nhận một thẻ riêng, nên một lần giao cho ba người tạo ba thẻ có cùng nội dung.

## Ai thấy và làm được gì

- Mọi thành viên workspace đã đăng nhập đều mở được tab **Việc nội bộ**.
- Nhân viên thường thấy việc được giao cho mình.
- Người giao việc, quản lý trực tiếp và người được cấp quyền giao có thể theo dõi hoặc cập nhật những việc thuộc phạm vi của họ.
- Chủ workspace và quản trị viên xem toàn bộ, xóa việc và quản lý các cột Kanban.
- Nút **Tạo việc** chỉ xuất hiện khi tài khoản có ít nhất một người nhận hợp lệ.

Người nhận phải là thành viên workspace và có danh tính Zalo đủ điều kiện nhận tin. Nếu một người có nhiều tài khoản Zalo cá nhân phù hợp, cần chọn kênh cụ thể để tránh gửi nhầm.

## Hai cách xem

- **Kanban** có các trạng thái Cần làm, Đang làm, Đã xong và Đã hủy. Có thể tìm, lọc theo phạm vi, người phụ trách và việc quá hạn.
- **Danh sách** phù hợp khi cần xem chi tiết, lịch sử, tệp đính kèm và nguồn hội thoại.
- Ở cả hai cách xem, mở chi tiết việc rồi bấm **Mở hội thoại nguồn** để tới đúng tin nhắn đã tạo ra việc. Nút chỉ hiện với người có quyền xem [Tin nhắn](/usage/messages).

Chủ workspace và quản trị viên có thể thêm, đổi tên, đổi màu, sắp xếp hoặc xóa cột. Mỗi cột vẫn thuộc một trong bốn trạng thái chuẩn. Kéo thẻ sang cột khác trạng thái sẽ cập nhật trạng thái việc.

## Tạo việc trên web

Nhấn **Tạo việc** và nhập:

- tiêu đề và chi tiết;
- một hoặc nhiều người phụ trách, tối đa 20 người;
- nơi gửi thông báo, gồm nhắn riêng hoặc nhóm nội bộ đủ điều kiện;
- hạn hoàn thành, để trống thì bấm **Gợi ý hạn** nếu đơn vị đã bật [AI tự đặt hạn](#han-ai-de-xuat);
- thời điểm và chu kỳ nhắc;
- tối đa 3 tệp PDF, JPG hoặc PNG, mỗi tệp tối đa 5 MB.

Lịch nhắc phải ở tương lai. Chu kỳ lặp hỗ trợ từ 60 phút đến 7 ngày. Nếu đặt lịch nhắc, giao diện yêu cầu có hạn hoàn thành.

Khi tạo từ một cột **Cần làm**, thẻ mới được đặt cuối cột đó. Thông báo nhóm sẽ tag người phụ trách. Khi nhắn riêng, hệ thống dùng đúng danh tính nhân viên đã liên kết trên kênh đã chọn.

## Cập nhật tiến độ

Mở thẻ để:

- chuyển giữa Cần làm, Đang làm, Đã xong và Đã hủy;
- đổi hoặc bỏ hạn;
- nhập dự kiến hoàn thành;
- thêm ghi chú;
- đặt lại lịch nhắc, đổi kênh nhắc, nhắc ngay hoặc dừng nhắc;
- xem lịch sử gửi và tệp đính kèm.

Khi việc chuyển sang **Đã xong** hoặc **Đã hủy**, các lịch nhắc đang hoạt động dừng lại. Người nhận có thể cập nhật việc đang mở của mình nhưng không tự hủy việc, và không sửa lại việc đã hoàn tất. Người giao hoặc quản lý có phạm vi rộng hơn.

## Hạn và hạn AI đề xuất {#han-ai-de-xuat}

Bấm vào hạn trên thẻ Kanban, hoặc **Đổi hạn** trong chi tiết việc, để đặt, đổi hoặc bỏ hạn ngay tại chỗ. Trên điện thoại cũng vậy. Lịch nhắc và tin báo tới hạn dời theo hạn mới.

![Đổi hạn ngay trên thẻ](/screenshots/internal-work-due-card.jpg)

![Trên điện thoại: danh sách, thẻ, chi tiết và form Tạo việc](/screenshots/internal-work-due-mobile.jpg)

| Loại việc | Ai đổi được hạn |
|---|---|
| Việc được giao | Người giao, quản lý trực tiếp của người phụ trách, chủ workspace, quản trị viên |
| Việc bot ghi nhận | Người phụ trách, chủ workspace, quản trị viên |

Đổi được qua chat với Đồng nghiệp, Hỏi CQA hoặc bot Telegram: «đổi hạn việc #T085781031133 sang 15h mai».

Kênh bật **AI tự đặt hạn cho việc nội bộ** thì việc không ai nói hạn vẫn có hạn, kèm nhãn **AI đề xuất** và lý do. AI chỉ chọn mức, hệ thống tính giờ theo [lịch làm việc](/usage/general-settings#lich-lam-viec) của đơn vị:

| Mức | Ví dụ | Hạn mặc định |
|---|---|---|
| Khẩn | Khách đang chờ, sai đơn, sai tiền, giao trong ngày | 2 giờ làm việc |
| Trong ngày | Báo giá, kiểm tồn, xác nhận đơn, gọi lại khách | Cuối ngày làm việc; tạo sau 15:00 thì 12:00 ngày làm việc kế tiếp |
| Thường | Đổi hàng, chứng từ, phối hợp bộ phận | Cuối ngày làm việc kế tiếp |
| Dài | Kế hoạch, thiết kế, việc nhiều bước | 3 ngày làm việc |
| Không hạn | Chỉ ghi nhớ hoặc theo dõi lâu dài | Không đặt hạn |

- Tin nhắn nói rõ hạn («trước 3h chiều mai») thì dùng đúng hạn đó. Tin nối tiếp nêu hạn khác thì hạn của việc bot ghi nhận đổi theo.
- Nhân viên đã sửa hạn trong app hoặc qua chat thì AI không đổi lại nữa.
- Khách không thấy hạn này. Việc mở từ trước khi bật tính năng không được tự thêm hạn.
- Sửa thời lượng từng mức ở **Công ty → Lịch làm việc**.

## Việc do bot ghi nhận

Bot có thể tạo việc từ chat Zalo OA, Zalo cá nhân hoặc Internbot khi kênh đã bật và có người nhận hợp lệ. Việc từ chat vẫn xuất hiện trong cùng tab, kèm nguồn hội thoại, bằng chứng và tệp nếu có. Tin nói tiếp một việc đã có thì bot ghi chú vào thẻ cũ, kể cả khi không trích dẫn. Không chắc thì bot vẫn tạo thẻ và ghi **Có thể trùng với #mã việc** ở đầu phần chi tiết, xem [Tin nối tiếp hay việc mới](/admin/staff-alerts#tin-noi-tiep). Rê chuột vào mã đó để xem nhanh việc kia (trạng thái, nội dung, người phụ trách), bấm để mở. Trên điện thoại, chạm vào mã rồi bấm **Mở việc này**. Việc kia đã bị xoá hoặc ngoài phạm vi bạn được xem thì app báo không mở được.

Người được tag trong **Yêu cầu gốc** và **Nhật ký xử lý** hiện kèm ảnh đại diện như ở trang [Tin nhắn](/usage/messages), áp dụng cho việc và khiếu nại từ nhóm Zalo cá nhân.

Người phụ trách, chủ workspace và quản trị viên tra và báo tiến độ các việc này được ngay trong chat: nhắn riêng [Đồng nghiệp](../admin/dong-nghiep.md) trên Zalo (kể cả kênh chế độ [Internbot](../admin/dong-nghiep.md#internbot)), hỏi ở [Hỏi CQA](../admin/app-chat.md) hoặc bot Telegram của mình, ví dụ «tôi có việc gì», «việc soạn áo FF399 xong rồi». Trạng thái ghi thẳng vào bảng này, bảng đang mở thì tải lại trang để thấy. Việc bot ghi nhận có trạng thái, ghi chú và hạn, không có giờ dự kiến và không đặt giờ nhắc riêng được: [việc này chỉ được nhắc theo hạn](../admin/staff-alerts.md#nhac-han-viec). Người phụ trách được tự hủy hoặc mở lại, như trên trang này.

Nhận tin giao việc, tin nhắc hoặc tin báo việc qua chat riêng, người phụ trách trích dẫn (Trả lời) tin đó rồi nhắn «xong rồi» hay «chiều nay xong»: bot cập nhật đúng việc, không cần từ khóa hay mã việc. Dưới câu trả lời có dòng **Trạng thái trên thẻ lúc này** nghĩa là lượt đó chưa đổi thẻ. Việc xong mà thẻ còn Cần làm hoặc Đang làm thì trả lời lại tin báo việc, hoặc đổi ở trang này. Kênh không có Đồng nghiệp, hoặc đang ở chế độ Internbot, thì nội dung chỉ được ghi chú vào việc. Cần có tài khoản CQA đã gắn Zalo. Xem [Trả lời tin báo việc trên Zalo](../admin/staff-alerts.md#tra-loi-tin-bao-viec).

Trong nhóm nội bộ, chủ workspace hoặc quản trị viên bật [Báo tiến độ việc ngay trong nhóm](../admin/dong-nghiep.md#trong-nhom) thì nhân viên trích dẫn tin việc, hoặc gọi bot kèm mã việc, để cập nhật ngay tại nhóm. Mặc định tắt.

Quy tắc gửi cảnh báo, luồng và fallback được mô tả tại [Tin báo nhân viên](../admin/staff-alerts.md). Cấu hình Đồng nghiệp và cách bot hỏi lại trước khi giao nằm tại [Đồng nghiệp](../admin/dong-nghiep.md).

## Ví dụ

Tạo việc “Kiểm tra tồn kho mẫu demo”, giao cho nhân viên phụ trách, hạn 16:00 và nhắc lúc 15:00. Người nhận cập nhật sang **Đang làm**, nhập dự kiến 15:30, rồi chuyển **Đã xong**. Người giao nhìn thấy toàn bộ lịch sử thay đổi trên thẻ.
