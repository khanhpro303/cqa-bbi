# Cách bot nhận tin

Trước khi agent đọc một tin nhắn, app phải biết cuộc chat đang mở hay đóng, bot có nên lên tiếng không, và đưa cho agent những tin nào đã nói trước đó. Phần này dùng một luật chung cho mọi kênh thay vì mỗi kênh một kiểu.

Có hai công tắc, bật riêng từng cái: [Gõ từ khóa mở phiên kèm câu hỏi](#tu-khoa-kem-cau-hoi) và [Đọc đủ tin cũ trước khi trả lời](#doc-du-tin-cu). Còn [Nhường nhân viên vừa trả lời tay](#nhuong-nhan-vien) thì bật trong cài đặt từng kênh.

Chỉnh ở **Agents AI › Kênh › Cách bot nhận tin**. Owner hoặc admin có quyền sửa Agents AI và xem AI Engines mới đổi được, người khác chỉ xem. Mỗi lần đổi có dòng **Đổi cách bot nhận tin** trong [Nhật ký hoạt động](/usage/activity-logs).

## Ba mức {#ba-muc}

| Mức | Ai theo cách mới |
|---|---|
| **Tắt** | Không ai. Bot chạy như trước |
| **Nhân viên** | Người nhắn là nhân viên đã xác thực |
| **Mọi người** | Cả nhân viên và khách |

Bật cho nhân viên trước, dùng thử vài ngày rồi mới bật cho mọi người. Tắt là về như cũ từ tin nhắn tiếp theo, không cần cập nhật app.

## Gõ từ khóa mở kèm câu hỏi {#tu-khoa-kem-cau-hoi}

Áp dụng cho chat riêng. Từ khóa đặt ở **Kênh chat › Cài đặt kênh › Chatbot & Session**.

| Người nhắn gõ | Khi tắt | Khi bật |
|---|---|---|
| `chào bull` | Mở phiên, gửi câu chào | Như cũ |
| `chào bull ơi, còn size L không` | Bot im | Mở phiên và trả lời luôn, không gửi câu chào |
| `còn size L không` lúc phiên đã đóng | Bot im | Như cũ: có đặt từ khóa thì ai cũng phải gõ |
| `chào bull` lúc phiên đang mở | Zalo cá nhân mở lại phiên và chào, Zalo OA đưa cho agent, khách OA chưa xác thực thì bot im | Như cũ |
| Từ khóa đóng, ví dụ `tạm biệt` | Đóng phiên | Như cũ. Phải gõ đúng y, `tạm biệt size M nha` không đóng phiên |

- Tin phải **bắt đầu** bằng từ khóa và sau từ khóa phải hết từ: `chào bullet` không tính.
- Phiên đang mở thì tin có từ khóa kèm câu hỏi là tin thường, không mở phiên mới.
- Gõ không dấu (`chao bull`) là một từ khóa khác. Muốn nhận cả hai thì điền `chào bull; chao bull`.
- Khách báo hàng lỗi ngay sau từ khóa thì bot ghi nhận, báo lại và mở phiên luôn.
- Các trường hợp không cần từ khóa từ trước vẫn vậy: trả lời tin giao việc, trả lời trợ lý riêng, duyệt email, duyệt ghi chú, khách đang thương lượng với agent bán hàng.
- **Trong nhóm không đổi.** Vẫn phải gọi tên, tag bot hoặc gõ đúng y từ khóa, hoặc bật [chế độ trợ lý nhóm](/admin/group-assistant).

### Ô từ khóa để trống {#tu-khoa-de-trong}

- **Zalo cá nhân**: không cần từ khóa, ai đã được [duyệt chat](/usage/personal-zalo#duyet-chat-va-nhom) nhắn riêng là bot trả lời.
- **Zalo OA, mức Tắt hoặc Nhân viên**: dùng từ khóa mặc định của hệ thống (`CHATBOT_SESSION_KEYWORD`, thường là `chào bull`). Ô hiện sẵn từ khóa đó bằng chữ mờ.
- **Zalo OA, mức Mọi người**: không cần từ khóa, ai nhắn riêng bot cũng trả lời, kể cả người lạ. Trong nhóm, từ khóa mặc định vẫn là một cách gọi bot như cũ.

Để không kênh nào tự đổi cách trả lời, app đã điền sẵn từ khóa mặc định vào các Zalo OA đang để trống, một lần. Zalo OA kết nối mới cũng được điền sẵn. Vì vậy đổi `CHATBOT_SESSION_KEYWORD` về sau chỉ có tác dụng với kênh kết nối sau đó; kênh đang có thì sửa trong cài đặt kênh. Khi bạn chọn **Mọi người**, app liệt kê các kênh còn để trống rồi mới hỏi xác nhận.

## Đọc đủ tin cũ trước khi trả lời {#doc-du-tin-cu}

Khi bật, agent ở kênh nào cũng đọc chat riêng theo cùng một mức: **20 tin gần nhất trong 24 giờ**, mỗi tin tới 4.000 ký tự, cả đoạn tới 24.000 ký tự. Trong nhóm xem bên dưới.

Ví dụ bot hỏi “Bạn lấy màu nào?”, phiên đóng, rồi khách nhắn `chào bull, màu đen nha`. Bot đọc được câu mình vừa hỏi nên làm tiếp đúng sản phẩm đó.

| | Khi tắt | Khi bật |
|---|---|---|
| Phiên đã đóng rồi mở lại trên Zalo OA | Agent không đọc tin của phiên trước | Đọc tiếp tin của phiên trước |
| Tin dài | Zalo OA cắt còn 1.200 ký tự, Zalo cá nhân còn 500 | Tới 4.000 ký tự |
| Tin nhân viên gõ tay trên OA | Agent chỉ biết trong vài phút | Đọc trong 24 giờ, ghi rõ là lời nhân viên |
| Tin nhân viên gõ tay trên Zalo cá nhân | Lẫn với lời bot | Tách riêng lời bot và lời nhân viên |
| Tin khách trích dẫn trong chat riêng | Đọc đoạn đầu | Đọc tới 3.000 ký tự, như chat riêng của nhân viên |

- **Đóng phiên vẫn là đóng hẳn.** Phiên đóng thì bot không trả lời cho tới khi có từ khóa. Công tắc này chỉ để bot nhớ đã nói gì khi phiên mở lại.
- **[Hồ sơ khách và tóm tắt phiên](/usage/customer-insights) giữ nguyên.** Đó là trí nhớ dài hạn. Phiên nào đã nằm trọn trong các tin đang đọc thì lời tóm tắt của chính phiên đó không đưa vào lần nữa.
- **Không đọc lẫn người khác.** Người nhắn đổi vai (khách thành nhân viên hay ngược lại) hoặc đổi mã khách thì agent chỉ đọc từ lúc đổi, kể cả khi đổi giữa phiên. Khách OA vừa bị gỡ quyền không đọc lại được tin lúc còn quyền. Phiên đã xóa trong app, kể cả tin nhân viên gõ tay trong lúc đó, cũng không được đọc.
- **Trong nhóm** Zalo OA, agent đọc tin của chính người đang hỏi và câu bot trả lời họ, như cũ. Nhóm Zalo cá nhân đọc 15 tin trong 6 giờ, như cũ, nhưng không còn bị cắt còn 500 ký tự.
- **Internbot** đọc theo công tắc này khi trả lời nhân viên và khi soạn nháp cho khách (mức **Mọi người**).
- Agent còn chạy trên Langflow của Zalo OA vẫn nhớ theo cách của Langflow cho tới khi được [chuyển](/admin/agents#chuyen-agent-khoi-langflow).

Agent đọc nhiều hơn nên mỗi câu trả lời tốn thêm tiền AI. Bật cho nhân viên trước, xem [Chi phí AI ở Trang chủ](/usage/dashboard) tăng bao nhiêu rồi mới bật cho mọi người.

## Nhường nhân viên vừa trả lời tay {#nhuong-nhan-vien}

Khi nhân viên đang nói chuyện với khách, bot dễ chen vào giữa câu. Bật mục này thì bot chờ nhân viên trước, và chỉ trả lời khi không ai trả lời tiếp.

Bật ở **Kênh chat › Cài đặt kênh › Chatbot & Session › Nhường nhân viên vừa trả lời tay**, riêng từng kênh Zalo OA và Zalo cá nhân. Mặc định tắt. Ai sửa được cài đặt kênh thì đổi được.

| Chuyện xảy ra trong chat riêng | Bot làm gì |
|---|---|
| Nhân viên vừa gõ tay, khách nhắn tiếp | Chờ 3 phút 30. Khách nhắn thêm thì tính lại từ tin mới, lâu nhất 7 phút |
| Nhân viên trả lời trong lúc bot chờ | Im |
| Hết giờ chờ mà không ai trả lời | Trả lời tất cả các tin khách vừa gửi |
| Nhân viên trả lời trong lúc bot đang soạn | Bỏ câu đang soạn |
| Nhân viên gõ tay đã lâu hơn số phút đặt ở ô bên dưới (mặc định 30) | Trả lời như bình thường |

- **Không phải chờ** khi tin gọi tên bot, bắt đầu bằng từ khóa mở phiên, xin gặp nhân viên, hoặc trả lời đúng câu bot đang hỏi như chọn số và xác nhận đơn. Đang chờ mà người nhắn gọi tên bot thì bot trả lời luôn cả các tin trước đó.
- **Tính là gõ tay**: tin nhân viên gõ trên ứng dụng Zalo, trên OA Manager và trên trang [Tin nhắn](/usage/messages#tra-loi-khach) của CQA, kể cả tin hẹn giờ gửi. Tin do bot hay app tự gửi, kể cả thông báo đơn, thì không tính.
- **Áp dụng cho mọi người nhắn**: nhân viên, khách và khách chưa xác thực.
- **Trong nhóm không đổi**, vì nhóm đã có [chế độ trợ lý nhóm](/admin/group-assistant).
- Nên bật [Đọc đủ tin cũ](#doc-du-tin-cu) trước, để khi trả lời bot biết nhân viên đã nói gì.
- **Khách báo hàng lỗi** thì khiếu nại luôn được ghi, kể cả khi nhân viên đã trả lời. Chỉ lời xác nhận gửi khách là chờ, và không gửi nữa nếu nhân viên đã trả lời. Zalo OA ghi ngay lúc khách nhắn, Zalo cá nhân ghi khi hết giờ chờ. Trên Zalo cá nhân, nhân viên trả lời rồi khách nhắn thêm câu nữa thì lời xác nhận vẫn được gửi.
- **Người nhắn là nhân viên** thì bot chờ xong vẫn trả lời, vì đó có thể là việc họ giao.
- Nhân viên gõ tay trong vòng 5 giây sau tin của khách thì coi như đang trả lời tin trước đó, nên bot vẫn lo tin mới.

Hai kênh Zalo còn khác nhau khi nhân viên trả lời đúng lúc bot đang soạn: Zalo OA vẫn báo việc bot vừa làm xong, như lên đơn nháp, và vẫn trả lời nếu người nhắn là nhân viên. Zalo cá nhân bỏ cả câu, như trước giờ.

## Kiểm tra vì sao bot im {#vi-sao-bot-im}

Log của `cqa-app` ghi lý do bằng cùng một bộ mã ở mọi kênh: dòng `[intake]` khi mở phiên hoặc khi Zalo cá nhân im, dòng `[zalo-drop]` khi Zalo OA im.

| Mã | Nghĩa |
|---|---|
| `open_keyword` | Tin chỉ có từ khóa mở |
| `open_keyword_and_text` | Tin bắt đầu bằng từ khóa mở và có câu hỏi |
| `no_keyword_set` | Kênh không đặt từ khóa |
| `expected_reply` | Bot đang chờ câu trả lời này nên không cần từ khóa |
| `called` | Trong nhóm, tin gọi bot |
| `no_session` | Phiên đã đóng và tin không có từ khóa |
| `not_addressed` | Trong nhóm Zalo OA, tin không gọi bot |
| `end_keyword` | Từ khóa đóng |

Dòng có chữ `staff answered` nghĩa là bot im vì nhân viên đã trả lời tay.

## Internbot, Telegram, Hỏi CQA và MCP ngoài {#kenh-khac}

Zalo cá nhân ở chế độ Internbot không dùng từ khóa: nhân viên đã liên kết nhắn riêng là được trả lời. Telegram và Hỏi CQA không có từ khóa hay phiên phải mở: người đã đăng nhập nhắn là được trả lời. Hai kênh này từ trước đã đọc 20 tin gần nhất của đoạn chat, mỗi tin tới 4.000 ký tự, nên không cần công tắc. Ở cả ba nơi này không có nhân viên khác gõ chen vào chat riêng nên cũng không có phần nhường. MCP ngoài chỉ cho công cụ khác đọc dữ liệu, không nhận tin nhắn nên không có phần này.
