# Tin báo nhân viên (nhóm nội bộ và tin nhắn riêng)

Tin báo cho nhân viên có thể gửi qua **Zalo OA** hoặc **Zalo cá nhân**. Mỗi mục trong cài đặt kênh có danh sách người nhận riêng.

| Sự kiện | Nơi nhận | Cài đặt (Sửa kênh) | Mặc định |
|---|---|---|---|
| Khiếu nại mới, khách hỏi lại, lỗi tái diễn, chuyển luồng | Nhóm của luồng khiếu nại, không có thì nhóm bàn giao | Khiếu nại › Ghi khiếu nại thành case | Tắt |
| Khách yêu cầu gặp nhân viên | Người nhận Zalo của mục này hoặc nơi chuyển tiếp mặc định | Nhóm Zalo › Khi khách yêu cầu gặp nhân viên | Theo cấu hình |
| Câu hỏi bot tra cứu mà chưa trả lời được | Nhóm bàn giao, không có nhóm thì nhắn riêng từng nhân viên whitelist | Nhóm Zalo › Chuyển câu hỏi bot chưa trả lời được cho nhân viên | Tắt |
| AI bị lỗi | Người nhận Zalo của mục này hoặc nơi chuyển tiếp mặc định, thêm Telegram/email nếu có | Nhóm Zalo › Khi AI bị lỗi | Bật |
| Vấn đề nghiêm trọng khi tóm tắt phiên chat | Người nhận Zalo của mục này hoặc nơi chuyển tiếp mặc định | Nhóm Zalo › Gửi cảnh báo vấn đề từ tóm tắt phiên | Bật |
| Việc nội bộ mới | Người phụ trách, nhân viên của luồng, hoặc nhóm của luồng | Việc nội bộ › Báo việc nội bộ mới | Tắt |
| Bản nháp Internbot | Nhóm giám thị | Chung › Internbot | Theo cài đặt Internbot |
| Chiến dịch gửi lỗi | Nhóm cảnh báo chiến dịch | Nhóm Zalo › Cảnh báo chiến dịch | Tắt |

Nếu chọn **Không gửi qua Zalo** cho cảnh báo lỗi AI, các đường gửi Telegram/email đã cấu hình vẫn hoạt động. Nơi chuyển tiếp mặc định vẫn dùng cho các luồng hiện có, gồm cả chuyển tin khách khi bot lỗi.

Tin báo đơn Cloudify, đối soát và chiến dịch gửi vào nhóm của **khách**, không phải nhóm nhân viên.

## Báo việc nội bộ mới

Việc nội bộ là các mục trên trang **Việc nội bộ**: nhân viên hoặc khách nhờ làm một việc cần theo dõi (soạn hàng, kiểm tồn, gọi xác nhận...). Bot tạo việc khi đọc tin trong nhóm hoặc chat riêng (Zalo OA, Zalo cá nhân, Internbot).

Việc được tạo trực tiếp từ **Insights khách → Việc nội bộ** có luồng giao việc riêng: người tạo chọn người phụ trách, kênh nhắn riêng hoặc nhóm nội bộ, hạn và lịch nhắc ngay trong biểu mẫu. Cài đặt **Báo việc nội bộ mới** bên dưới áp dụng cho việc bot ghi nhận từ hội thoại và các cập nhật được định tuyến theo luồng.

Cài đặt ở tab **Việc nội bộ** của Sửa kênh, riêng với khiếu nại và bàn giao, nhưng một luồng có thể dùng chung nhóm với luồng khiếu nại.

Trên kênh Zalo cá nhân, ô **Nhóm nội bộ** hiển thị các nhóm đã duyệt của chính tài khoản này và nhóm nội bộ qua OA. Nhóm cá nhân cần được chủ workspace hoặc quản trị viên xác nhận chỉ có nhân viên. Nếu nhóm đã được xác nhận trong **Khiếu nại**, bạn có thể chọn lại ngay. Nhóm đã liên kết khách hàng hoặc tài khoản đã rời sẽ không nhận được tin.

Quy tắc chọn người nhận giống nhau trên cả hai loại kênh.

1. Khi bật *Nhắn riêng người phụ trách*, bot ưu tiên nhân viên được tag và giao việc.
2. Không nhắn được người phụ trách, hoặc việc chưa có người nhận: **nhân viên cụ thể** của luồng, không có thì **nhóm nội bộ** của luồng.
3. Luồng không chọn ai, hoặc việc không thuộc luồng nào: nơi nhận ở mục *Khi việc không thuộc luồng nào*.

Khi nhắn riêng, bot ưu tiên kênh nhận việc nếu xác minh được đúng nhân viên trên kênh đó. Nếu thiếu liên kết, bot vẫn dùng kênh đã đăng ký cho nhân viên. Khi OA từ chối tin nhắn, chẳng hạn do quá 7 ngày chưa tương tác, hệ thống thử nhắn cho cùng người qua Zalo cá nhân nếu có đúng một chatbot đang bật và được phép nhắn cho họ. Tin đã gửi một phần hoặc chưa rõ kết quả sẽ không được gửi lại qua kênh khác. Nhóm vẫn nhận qua kênh đã cấu hình.

Có từ 2 luồng thì AI đọc tên và chi tiết việc rồi chọn luồng theo tên và mô tả (prompt **Xếp việc nội bộ vào luồng**, **AI Engines → Prompt cho các tác vụ AI → Việc nội bộ**). Chỉ 1 luồng thì không gọi AI. Nội dung tin sửa ở **Tin báo việc nội bộ mới** (cùng nhóm).

Mỗi kênh cấu hình tối đa 12 luồng. Mỗi luồng chọn một nhân viên cụ thể hoặc một nhóm nhận tin. Nhóm OA và nhóm Zalo cá nhân là hai lựa chọn loại trừ nhau trong cùng một luồng.

- *Luôn báo thêm vào nhóm của luồng*: nhóm cũng nhận tin khi đã nhắn riêng một người.
- *Báo cả việc bot chuyển cho nhân viên*: việc sinh ra khi bot chuyển khách cho nhân viên đã được báo vào nhóm bàn giao, nên mặc định không báo lại ở đây.

Mỗi việc chỉ báo một lần (ghi vào `last_alert_at` của việc). Nếu chắc chắn gửi thất bại, hệ thống bỏ đánh dấu để có thể thử lại. Nếu Zalo chưa xác nhận kết quả, hệ thống giữ đánh dấu để tránh báo trùng hoặc chuyển nhầm sang người khác. Tin không bao giờ gửi ngược vào chính nhóm chat sinh ra việc. Mọi lần gửi được ghi vào nhật ký thông báo với nguồn `internal_work`.

### Trả lời tin báo việc trên Zalo {#tra-loi-tin-bao-viec}

Người phụ trách **trích dẫn (Trả lời)** tin báo việc trong chat riêng với bot, trên Zalo cá nhân hoặc OA, rồi nhắn nội dung. Không cần gọi từ khóa mở phiên.

1. Bot ghi nội dung và tệp đính kèm vào đúng việc, hiện trong lịch sử của thẻ.
2. Bot báo cho nhân viên đã giao việc. Việc do khách nhờ thì bot không nhắn cho khách.
3. Bot xác nhận lại với người nhắn. Việc vẫn mở cho tới khi có người đổi trạng thái ở trang **Việc nội bộ**.

Điều kiện: kênh đang bật bot, Zalo đã xác minh, **đã gắn với tài khoản CQA** và là người phụ trách việc. Chưa đủ thì bot nói lý do và không ghi. Người không phụ trách mà đang nói chuyện với bot thì bot trả lời như bình thường. Chỉ áp dụng cho tin *Báo việc nội bộ mới* và tin cập nhật việc gửi từ khi có tính năng này, chưa áp dụng cho tin giao việc từ web và tin nhắc hạn.

**Trong nhóm**, nhân viên trích dẫn một tin gắn với việc để báo tiến độ thì hệ thống ghi vào việc đó. Bot không trả lời trong nhóm và không nhắn riêng cho ai. Tin gọi bot, hoặc tin nhắn khi đang nói chuyện với bot, vẫn được bot trả lời như bình thường.
