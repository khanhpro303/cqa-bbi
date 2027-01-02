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
| [Việc nội bộ sắp tới hạn, tới hạn, quá hạn](#nhac-han-viec) | Người phụ trách, chưa có thì như tin việc mới | Việc nội bộ › AI tự đặt hạn cho việc nội bộ | Tắt |
| Bản nháp Internbot | Nhóm giám thị | Chung › Internbot | Theo cài đặt Internbot |
| [AI giữ lại tin tự động gửi khách](./agent-memory-permissions.md#ai-da-chan) | Nhóm bàn giao, không có nhóm thì nơi chuyển tiếp mặc định | Dùng chung cài đặt bàn giao, chưa đặt thì chỉ xem được ở tab AI đã chặn | Bật |
| Chiến dịch gửi lỗi | Nhóm cảnh báo chiến dịch | Nhóm Zalo › Cảnh báo chiến dịch | Tắt |

**Việc chạy nền** không thuộc kênh nào (phân tích, tìm kiếm theo nghĩa, đặt tên...) cũng được báo khi lỗi cần người xử lý, như hết hạn mức hay sai khóa API. Tin đi qua kênh Zalo đầu tiên đang bật **Khi AI bị lỗi** và có nơi nhận, mỗi lỗi tối đa một tin mỗi 6 giờ. Tin báo lỗi AI chỉ gửi cho nhân viên: nhóm đã gắn khách hàng không nhận được.

Nếu chọn **Không gửi qua Zalo** cho cảnh báo lỗi AI, các đường gửi Telegram/email đã cấu hình vẫn hoạt động. Nơi chuyển tiếp mặc định vẫn dùng cho các luồng hiện có, gồm cả chuyển tin khách khi bot lỗi.

## Cách đọc tin báo lỗi {#tin-bao-loi}

Tin báo AI gặp trục trặc và tin báo tác vụ chạy lỗi đều viết theo một khuôn:

- **Nguyên nhân**: viết bằng lời thường, ví dụ *Gemini đã hết hạn mức sử dụng*. Tác vụ có model dự phòng thì ghi cả model chính lẫn model dự phòng.
- **Cần làm**: việc của nhân viên (trả lời giúp người đang chờ) và việc của quản trị viên (kiểm tra khóa API, hạn mức, model). Lỗi tự hết được thì tin nói rõ.
- **Mã cho kỹ thuật**: mã lỗi ngắn, kèm nhà cung cấp và model khi biết, để chụp gửi người phụ trách kỹ thuật. Lỗi không có mã thì ghi một đoạn ngắn của lỗi gốc, đã ẩn khóa.

Nguyên văn lỗi của tác vụ xem ở **Lịch sử chạy** của tác vụ đó. Tin báo chiến dịch gửi lỗi, tin chủ nhóm chưa nhận được, bot chưa mở lời được và trợ lý riêng chưa làm được việc cũng ghi lý do bằng lời thường.

Sửa tin báo AI ở **AI Engines › Prompt cho các tác vụ AI › Cảnh báo hệ thống**. Công ty đã tự sửa tin này thì bản đã sửa được giữ nguyên; bấm khôi phục mặc định để dùng mẫu mới. Mã `{loi}` và `{model}` cũ vẫn dùng được.

Tin báo đơn Cloudify, đối soát và chiến dịch gửi vào nhóm của **khách**, không phải nhóm nhân viên.

## Tên người nhắn trong tin báo {#ten-nguoi-nhan}

Tin báo khách cần nhân viên, câu hỏi bot chưa trả lời được, phiên có vấn đề và khiếu nại đều ghi ai đã nhắn. App tra người đó lúc gửi tin, bằng đúng danh sách đang quyết định bot phục vụ họ thế nào, nên mọi kênh ghi giống nhau:

| Người nhắn | Tin báo ghi |
|---|---|
| Nhân viên đã xác minh | **Nhân viên:** tên trong danh sách nhân viên. Tin báo cần người hỗ trợ có tiêu đề **Nhân viên cần hỗ trợ** |
| Chủ tài khoản Zalo cá nhân | **Nhân viên:** tên của tài khoản app |
| Người khác trong nhóm đã gắn mã khách | **Khách:** tên nhóm trong CRM, kèm mã khách |
| Khách đã xác minh nhắn riêng | **Khách:** tên khách, kèm mã khách |
| Người app chưa biết | **Khách: (chưa xác minh)** |

Không tra được lúc gửi thì tin vẫn đi, với tên mà lượt chat đã biết. Khiếu nại đã gắn mã khách thì luôn ghi khách đó, dù ai báo.

## Báo việc nội bộ mới

Việc nội bộ là các mục trên trang **Việc nội bộ**: nhân viên hoặc khách nhờ làm một việc cần theo dõi (soạn hàng, kiểm tồn, gọi xác nhận...). Bot tạo việc khi đọc tin trong nhóm hoặc chat riêng (Zalo OA, Zalo cá nhân, Internbot).

Việc được tạo trực tiếp từ **Quản trị → Việc nội bộ** có luồng giao việc riêng: người tạo chọn người phụ trách, kênh nhắn riêng hoặc nhóm nội bộ, hạn và lịch nhắc ngay trong biểu mẫu. Cài đặt **Báo việc nội bộ mới** bên dưới áp dụng cho việc bot ghi nhận từ hội thoại và các cập nhật được định tuyến theo luồng.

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

### AI tự đặt hạn và nhắc hạn {#nhac-han-viec}

Công tắc **AI tự đặt hạn cho việc nội bộ** nằm ngay dưới *Báo việc nội bộ mới*, riêng từng kênh, mặc định tắt. Khi bật, việc bot ghi từ chat trên kênh đó có [hạn theo mức gấp](/usage/internal-work#han-ai-de-xuat). Có ít nhất một kênh bật thì Hỏi CQA, bot Telegram của nhân viên và nút **Gợi ý hạn** ở form Tạo việc cũng đề xuất hạn. Đồng nghiệp trên Zalo theo công tắc của chính kênh đang chat.

Việc bot ghi từ chat được nhắc như sau:

- Trước hạn 30 phút, đúng hạn, rồi đầu mỗi ngày làm việc, tối đa 3 lần sau hạn. Chỉ gửi trong giờ làm việc; rơi ngoài giờ thì dời sang đầu ngày làm việc kế tiếp.
- Người phụ trách nhận tin. Việc chưa có người phụ trách thì nhắn theo luồng như tin việc mới; AI chọn luồng một lần rồi dùng lại.
- Tin ghi rõ khi đó là hạn AI đề xuất và cách đổi hạn. Sửa nội dung ở mẫu tin **Việc bot tự ghi: tin nhắc hạn** trong **AI Engines → Prompt cho các tác vụ AI → Việc nội bộ**.
- Việc xong, hủy hoặc bị xóa thì dừng nhắc. Mở lại thì nhắc tiếp theo hạn còn lại. Đổi hạn thì lịch nhắc dời theo, không gửi lại tin của hạn cũ.
- Kênh không bật *Báo việc nội bộ mới* thì việc vẫn có hạn nhưng không ai nhận tin. Việc bot chuyển cho nhân viên chỉ được nhắc khi bật thêm *Báo cả việc bot chuyển cho nhân viên*. Internbot không tự nhắn trước cho ai.

Việc được giao giữ lịch nhắc và tin báo tới hạn riêng của nó, xem [Đồng nghiệp](./dong-nghiep.md).

### Trả lời tin báo việc trên Zalo {#tra-loi-tin-bao-viec}

Nhân viên **trích dẫn (Trả lời)** tin về việc trong chat riêng với bot, trên Zalo cá nhân hoặc OA, rồi nhắn nội dung. Không cần gọi từ khóa mở phiên, không cần ghi mã việc. Áp dụng cho tin *Báo việc nội bộ mới*, tin cập nhật việc, tin giao việc và tin nhắc việc.

| Kênh | Bot làm gì |
|---|---|
| Có agent [Đồng nghiệp](./dong-nghiep.md) nhận tin của nhân viên đó | Đổi trạng thái, giờ dự kiến hoặc ghi chú đúng việc được trích dẫn, rồi nhắn lại trạng thái vừa ghi. Thẻ chưa đổi thì câu trả lời kèm [trạng thái thật của thẻ](./dong-nghiep.md#trang-thai-that). Người xem được việc thì hỏi được về việc |
| Không có | Chỉ ghi nội dung vào lịch sử của việc. Việc vẫn mở cho tới khi có người đổi trạng thái ở trang **Việc nội bộ** |

- Ảnh, tệp gửi kèm tin trả lời được lưu vào việc đang mở.
- Với việc bot tự ghi từ chat, tin trả lời của người phụ trách được ghi vào lịch sử của thẻ khi việc còn mở, và bot báo cho nhân viên đã giao việc. Việc do khách nhờ thì bot không nhắn cho khách. AI đang lỗi thì tin vẫn được ghi và bot vẫn xác nhận.
- Với việc giao qua Đồng nghiệp hoặc trên web, người giao nhận [tin tiến độ](./dong-nghiep.md#su-dung) như thường lệ. Việc đã đóng thì nhờ người giao mở lại.
- Trả lời một tin về việc không đổi agent đang giữ cuộc chat khi Bộ điều phối bật **Không cho agent chuyển lượt cho nhau**.

Điều kiện: kênh đang bật bot, Zalo đã xác minh, **đã gắn với tài khoản CQA** và được cập nhật việc đó. Chưa đủ thì bot nói lý do và không ghi. Người không phụ trách mà đang nói chuyện với bot thì bot trả lời như bình thường. Tin gửi trước khi có tính năng này không nối được với việc. Tin gửi qua Internbot chỉ ghi chú vào việc.

**Trong nhóm nội bộ đã bật [Báo tiến độ việc ngay trong nhóm](./dong-nghiep.md#trong-nhom)**, trích dẫn tin việc của bot cũng đổi trạng thái đúng việc và bot trả lời ngay tại nhóm.

**Trong các nhóm khác**, nhân viên trích dẫn một tin gắn với việc để báo tiến độ thì hệ thống ghi vào việc đó. Bot không trả lời trong nhóm và không nhắn riêng cho ai. Tin gọi bot, hoặc tin nhắn khi đang nói chuyện với bot, vẫn được bot trả lời như bình thường.

#### Tin nối tiếp hay việc mới {#tin-noi-tiep}

Khi đọc hội thoại, AI thấy tin mới, tin được trích dẫn, vài tin gần đó và các việc đang mở của cuộc chat, rồi chọn:

| Tin mới | Kết quả |
|---|---|
| Trích dẫn tin đã có thẻ, hoặc nêu mã việc, và nói tiếp chuyện đó | Ghi chú vào thẻ cũ |
| Trích dẫn tin đã có thẻ nhưng nhờ một việc khác | Tạo thẻ mới |
| Không trích dẫn hay nêu mã, nhưng AI đọc hiểu và chắc là nói tiếp một việc đang mở | Ghi chú vào thẻ cũ |
| Nhờ thêm việc khác trên cùng đơn, hoặc tag nhờ một nhân viên khác người phụ trách thẻ cũ | Tạo thẻ mới |
| Có vẻ giống một việc đang mở nhưng AI chưa chắc | Tạo thẻ mới, dòng đầu phần chi tiết ghi **Có thể trùng với #mã việc** để nhân viên đối chiếu |
| Trích dẫn tin của một việc đã đóng mà vẫn cần xử lý | Tạo thẻ mới, có dòng **Có thể trùng với #mã việc** |
| Chỉ trả lời hay giải thích, không rõ của việc nào và không còn việc cần ai làm | Không tạo thẻ |
| Cảm ơn, "dạ", hỏi tiến độ hoặc nhắc lại mà không có gì mới | Không ghi gì |

Khi kênh bật **Báo việc nội bộ mới**, dòng này cũng nằm trong tin báo. Trên thẻ, [rê chuột hoặc bấm vào mã việc](/usage/internal-work) để đối chiếu. Thấy trùng thì hủy thẻ mới, không trùng thì xử lý như việc bình thường. Bot không tự gộp và không tự đóng thẻ. Tin gửi qua Internbot, tin bot đang chuyển cho nhân viên và tin nhân viên gọi bot nhờ chuyển việc thì chỉ ghi vào thẻ cũ khi có trích dẫn hoặc mã việc, để giữ bản nháp trả lời và tin bàn giao. AI có thể hiểu nhầm một yêu cầu mới là tin nói tiếp; khi đó nội dung tin nằm trong lịch sử của thẻ cũ (ảnh không kèm chữ thì lưu mô tả AI đọc được).

Tin AI tự ghi vào thẻ cũ chỉ báo **Cập nhật việc** khi kênh bật **Báo việc nội bộ mới** và người nhắn là khách, hoặc tin có tag nhân viên. Nhân viên trao đổi với nhau thì chỉ ghi vào thẻ, không báo. Cách AI phân loại sửa ở prompt **Zalo phân loại và phân công việc nội bộ**.
