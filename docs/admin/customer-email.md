# Soạn và gửi mail cho khách

Công cụ MCP **Soạn và gửi mail cho khách** (`email_customer`): AI viết mail theo yêu cầu của nhân viên, app gửi tới
email của khách trên Cloudify sau khi nhân viên đồng ý với đúng nguyên văn đó.

Đây là công cụ **gắn thêm**. Không agent nào có sẵn, kể cả agent cũ; chỉ agent hoặc trợ lý riêng được tick mới có.
Bot trả lời khách không bao giờ có công cụ này.

## Bật

1. **Kênh email**: bật một kênh SMTP hoặc Resend ở **Cài đặt › Thông báo**. Mail đi từ địa chỉ của kênh đó, khách trả lời
   cũng về đó. Có nhiều kênh thì chọn ở **Agents AI › Giao việc › Giới hạn › Kênh gửi email đã duyệt**; để trống thì
   dùng kênh đang bật đầu tiên.
2. **Tick công cụ** trong nhóm **Khách hàng** của agent (đối tượng nhân viên) hoặc của [trợ lý riêng](./my-assistants.md).
3. **Quyền**: người nhờ gửi cần quyền **CRM: sửa** trên app.

## Dùng ở đâu

| Nơi | Cách duyệt |
| --- | --- |
| Chat riêng của nhân viên với bot, trên Zalo OA, Zalo cá nhân và Internbot (nhân viên đã liên kết với kênh) | App hiện nguyên văn người nhận, tiêu đề, file kèm, nội dung ngay dưới câu trả lời của bot. Nhân viên đồng ý ở **tin nhắn sau** thì mới gửi |
| Việc giao cho agent công ty hoặc trợ lý riêng | Việc dừng lại chờ. Người giao (hoặc chủ workspace) đọc nguyên văn trên trang rồi bấm **Duyệt và gửi** |

Trong chat riêng, bot nội bộ còn phải được bật quyền xem **khách hàng** trong phân quyền ERP; phạm vi của quyền đó cũng là
phạm vi khách được gửi. Nhóm Zalo, màn chạy thử và bản nháp Internbot gửi nhóm giám thị không gửi mail được.

Bước duyệt trong chat giống nhau ở mọi kênh:

- Phần **📧 MAIL CHỜ DUYỆT, CHƯA GỬI** do app gắn vào, không phụ thuộc AI có nhớ đọc lại hay không. Mail chưa tới được nhân viên (Zalo không nhận tin, mất kết nối) thì không gửi được, và app hiện lại dưới câu trả lời kế tiếp.
- Trong lúc có mail chờ, câu trả lời ngắn như "ok" vẫn tới agent đã soạn mail, kể cả khi phiên chat đã đóng hoặc đội có nhiều agent.
- Vừa nhờ lên đơn vừa nhờ soạn mail trong một tin: app hỏi xác nhận đơn trước, mail hiện sau khi nhân viên đã trả lời về đơn.
- Muốn sửa thì nhắn điều cần sửa: bot soạn lại và app hiện bản mới. Không muốn gửi nữa thì nhắn bỏ, bot hủy bản nháp.
- Vừa nhờ [ghi second brain](./drive-knowledge.md#train-bang-chat) vừa nhờ soạn mail: bản ghi hiện trước, mail hiện ở câu trả lời kế tiếp. Tin chỉ có `LƯU` kèm mã không phải là đồng ý gửi mail.
- Đang chờ cả duyệt mail lẫn duyệt giá của nhiệm vụ bán hàng: “ok” không kèm mã câu hỏi (`NV...`) thì không duyệt giá. Từ đó câu hỏi giá chỉ nhận câu trả lời có kèm mã.

[Hỏi CQA](./app-chat.md) không có sẵn công cụ này: giao việc cho agent hoặc trợ lý đã được tick.

## Người nhận

- App lấy email từ danh sách khách hàng ERP đã lưu (trường `EMAIL` của Cloudify, cột Email ở tác vụ lưu khách hàng). AI không
  tự đưa địa chỉ vào được. Hồ sơ có nhiều email, cách nhau bằng dấu phẩy, chấm phẩy hay khoảng trắng, thì gửi tới tất cả
  trong cùng một mail (tối đa 10).
- Khách chưa có email thì bot báo rõ. Bổ sung email trên Cloudify rồi chạy lại tác vụ lưu khách hàng.
- Trong chat Zalo, cả mail tối đa khoảng 1.500 ký tự để đọc lại trọn trong một tin. Mail dài hơn (tới 5.000 ký tự) thì giao việc trên app.
- Mỗi mail một khách. Không có gửi hàng loạt.

## File kèm

Mỗi mail kèm tối đa 5 file, tổng 10 MB. Tên và dung lượng file nằm trong bản nháp để người duyệt xem.

| Nơi | File kèm được |
| --- | --- |
| Mọi nơi | File trên Google Drive: bot tự tìm trong thư mục công ty đã kết nối, hoặc nhân viên gửi link file (xem [bên dưới](#file-tren-google-drive)) |
| Chat riêng của nhân viên với bot trên Zalo | File và ảnh chính nhân viên đó gửi bot trong chat này, 24 giờ qua, 10 file gần nhất: PDF, Word, Excel, PowerPoint, CSV, TXT, ảnh JPG, PNG, WebP. Gửi file trước hoặc cùng lúc nhờ soạn mail |
| Việc giao trên app | File của việc đó và các việc con: file agent tạo ra và file người giao gửi kèm (chỉ trợ lý riêng nhận file kèm). Mở xem được trên trang việc trước khi duyệt |

- File phải còn đúng nội dung như lúc soạn thì mới gửi. Zalo không còn giữ file, hoặc file đã đổi, thì bot không gửi và nhờ gửi lại file.
- Nhiều ảnh thì bot đánh số theo thứ tự gửi (Ảnh 1 gửi trước nhất) kèm giờ gửi, để nhân viên đối chiếu trước khi đồng ý.
- Với nhân viên không dùng trợ lý riêng, app chỉ nhớ file từ lúc có agent công ty được tick công cụ này và người đó có quyền CRM: sửa; file gửi trước đó thì gửi lại.
- Chưa kèm được file của Tài liệu chatbot.

### File trên Google Drive

Hai cách, đều không cần thư mục riêng cho file gửi khách:

- **Bot tự tìm.** Nhân viên nói cần file gì, ví dụ "gửi khách S001 catalogue LS2 mới nhất". Bot tìm theo tên và nội dung trong [thư mục Google Drive đã kết nối](./drive-knowledge.md), kể cả thư mục con. Có nhiều file gần giống thì bot đưa tên, ngày sửa và link để nhân viên chọn.
- **Nhân viên gửi link.** Link một file Google Drive, Google Docs, Sheets hoặc Slides đã mở cho **Bất kỳ ai có đường liên kết** và cho tải xuống. File không cần nằm trong thư mục đã kết nối. Link thư mục không dùng được.

Ai lấy được file nào trong thư mục đã kết nối:

| Người nhờ gửi | File lấy được |
| --- | --- |
| Chủ workspace, quản trị viên | Mọi file |
| Nhân viên khác | File mở cho bất kỳ ai có link, và file được chia sẻ cho tài khoản Google mà nhân viên đã liên kết trong Hồ sơ cá nhân |

- Google chỉ cho app xem một file được chia sẻ cho ai khi tài khoản dịch vụ là **Người chỉnh sửa** của thư mục. Nếu chỉ là Người xem thì nhân viên không phải quản trị viên cần gửi link.
- Ghi chú `.md` và lối tắt không kèm được. Google Docs, Sheets, Slides được gửi dưới dạng PDF.
- Bản duyệt ghi tên file, dung lượng, ngày sửa và link để mở xem. App giữ đúng nội dung lúc soạn: file trên Drive đổi sau đó thì khách vẫn nhận bản đã duyệt. Bản giữ này bị xóa ngay sau khi gửi hoặc bỏ; nếu không ai duyệt thì bị xóa trong khoảng hai giờ.
- Việc giao có đụng tới file Drive không mở công khai thì chỉ người giao và chủ workspace xem được nội dung.

## Nội dung

Cách AI viết và phần ký tên sửa ở **AI Engines › Prompt cho các tác vụ AI**:

- **Soạn mail cho khách** (`chatbot_customer_email_tool`): giọng văn, bố cục, điều không được viết.
- **Mail cho khách: phần ký tên** (`customer_email_frame`): mặc định ký tên người nhờ gửi và tên công ty.
- **Mail cho khách: hỏi nhân viên duyệt trong chat** (`customer_email_read_back`): đoạn app gắn dưới câu trả lời của bot khi có mail chờ duyệt.

## An toàn

- Trong chat, AI là bên hiểu câu trả lời của nhân viên có phải là đồng ý hay không; app chỉ chặn việc gửi ngay ở tin vừa soạn. Cần chắc hơn thì giao việc và bấm duyệt trên trang.
- Bản nháp trong chat hết hạn sau 30 phút. Soạn lại cho cùng khách thì bản mới thay bản cũ; soạn ở một tin nhắn sau thì các bản
  đang chờ trước đó bị bỏ và bot báo lại.
- Lúc gửi, app kiểm tra lại quyền, phạm vi khách, email của khách và kênh email. Có gì đổi thì không gửi và báo lý do.
- Mỗi bản chỉ gửi một lần. Mất kết nối giữa chừng thì báo "chưa rõ" và không tự gửi lại.
- Khách vừa được gửi mail trong 30 phút qua (từ chat) thì bot nói trước khi soạn thêm.
- Mỗi lần gửi được ghi ở **Nhật ký hoạt động**: người nhờ gửi, khách nào, địa chỉ nào, tiêu đề, file kèm (với việc giao chỉ ghi số file), kết quả và lỗi nếu có.

Code: `api/handlers/customer_email.go`, `api/handlers/customer_email_files.go`, `api/handlers/customer_email_mcp.go`,
`api/handlers/customer_email_drive.go`, `drivekb/files.go`, `drivekb/public.go`, `workers/customer_email.go`, bảng `customer_emails` và `customer_email_files`,
seam `agenttask/proposals.go`.
