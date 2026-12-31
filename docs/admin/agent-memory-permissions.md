# Trí nhớ AI

Đây là các ghi nhớ nhân viên chủ động dạy AI. Khi cần xem điều app rút ra từ những lần trao đổi với khách, vào [Insights khách](/usage/customer-insights).

## Thêm và kiểm tra ghi nhớ

1. Mở **Trí nhớ AI → Ghi nhớ → Thêm ghi nhớ**. Viết một chỉ dẫn cụ thể, ví dụ “Khi tóm tắt công việc cho tôi, đưa việc quá hạn lên đầu”.
2. Chọn **Cá nhân** nếu chỉ áp dụng cho mình. Chọn **Toàn công ty** khi có quyền và chỉ dẫn phù hợp với mọi người.
3. Nếu chỉ dẫn gắn với khách cụ thể, nhập đúng **Mã khách liên quan** rồi nhấn Enter. Chỉ cần mã, không cần tên. Có thể chọn **Chuyên đề playbook** để gắn với một hướng dẫn nghiệp vụ.
4. Bấm **Lưu**. App báo ngay nếu có mã khách sai dạng. Với ghi nhớ hạn chế tin tự động, app báo cả khi nó chưa chặn được tin nào. Tìm lại theo nội dung, phạm vi hoặc nguồn ghi. Khi quy tắc hết hiệu lực, dùng **Bỏ ghi nhớ** để AI ngừng dùng.

Người có quyền [Train second brain](./drive-knowledge.md#train-bang-chat) nhắn bot “ghi nhớ” một quy định hay quy trình chung của công ty thì bot ghi vào kho ghi chú Google Drive, không vào trang này. Muốn bot giữ ở đây thì nói rõ là bot cần nhớ hoặc làm theo.

Dạy qua chat thì nhắn “nhớ giúp anh…” cho [Hỏi CQA](./app-chat.md) (app hoặc Telegram), hoặc chat riêng với bot trên Zalo OA, Zalo cá nhân, kể cả kênh [Internbot](./dong-nghiep.md#internbot). Sửa một ghi nhớ qua chat thì bản mới giữ phạm vi, mã khách và chuyên đề cũ, trừ khi bạn nói đổi.

## Vì sao có tin bị giữ lại? {#ai-da-chan}

Bật **Hạn chế tin tự động gửi khách** cho chỉ dẫn giới hạn tin hệ thống tự gửi. Ví dụ, một khách không muốn bị nhắc nợ trước 9 giờ. Ghi nhớ có gắn mã khách thì được xét kể cả khi không bật.

Trước khi tự nhắn khách, app hỏi AI xem có trái với điều đã dạy không:

| Tin tự động | Khi bị giữ thì ai biết, gửi lại ở đâu |
| --- | --- |
| [Chiến dịch CRM](/usage/campaigns#ai-dang-giu): nhắc nợ, ưu đãi, tin chung | Cảnh báo Zalo của kênh. Lịch lặp thì lượt sau hỏi lại. Lịch một lần thì bấm **AI đang giữ … khách · Gửi lại** |
| Chăm sóc sau đơn | Cảnh báo Zalo của kênh. Tin này không tự gửi lại |
| [Lời chào hàng trước](/usage/sales-missions) của nhiệm vụ bán hàng | Bot hỏi người phụ trách nhiệm vụ |
| [Gửi đối soát định kỳ](/usage/reconciliation#kiem-tra-va-gui) | Báo cáo lượt gửi và cảnh báo Zalo của kênh. Gửi bằng email thì xem ở trang tác vụ. Bấm **AI đang giữ … khách · Gửi lại** |
| [Nhắc phí vận chuyển Dropship](/usage/dropship#cong-no-phi-van-chuyen) | Cảnh báo Zalo của kênh. Owner hoặc Admin mở vận đơn, bấm **Vẫn gửi VietQR** |
| Nhắc nợ sau khi khách xác nhận đơn | Cảnh báo Zalo của kênh. Tin này không tự gửi lại |

- Tin về chính đơn của khách như báo đơn, giao hàng, vận đơn không hỏi AI. Tin nhân viên tự bấm gửi cũng vậy, trừ **Gửi ngay** của chiến dịch và đối soát.
- Không có ghi nhớ liên quan thì tin đi ngay, không tốn lượt gọi AI. AI không trả lời được thì tin được giữ lại cho người xem.
- Cảnh báo Zalo đi tới [nơi nhận bàn giao của kênh](./staff-alerts.md). Kênh chưa đặt nơi nhận thì chỉ xem được ở tab **AI đã chặn**. Lời của cảnh báo sửa ở **AI Engines › Prompt cho các tác vụ AI › Cảnh báo hệ thống**.
- **Ghi nhớ cá nhân chỉ được xét với khách mà người dạy phụ trách trên CRM**. Dạy điều hạn chế tin tự động cho khách người khác phụ trách thì app và bot nói ngay là chưa có tác dụng. Khi đó nhờ người phụ trách dạy, hoặc lưu phạm vi **Toàn công ty**.
- App so theo mã khách, bỏ phần tên phía sau. “S084” và “S084 - Chợ Bảo Hộ” dùng chung ghi nhớ.

Người có quyền **CRM · Xem** thấy tab **AI đã chặn**. Dùng bộ lọc **Chỉ việc bị giữ**, đối chiếu loại tin, ghi nhớ liên quan và gợi ý xử lý. Đây là nơi xem quyết định, không phải nút gửi lại tin.

## Ai được xem và sửa? {#ai-duoc-xem-va-sua}

| Việc | Ai được |
| --- | --- |
| Dạy, sửa ghi nhớ cá nhân | Chính người đó, trên trang này, Hỏi CQA, Telegram và Zalo 1:1 của họ. Console thử đọc được ghi nhớ nhưng không lưu gì |
| Xem ghi nhớ cá nhân của người khác | Chủ, hoặc người có **Cấu hình AI (ghi)**, bật **Của mọi nhân viên** |
| Dạy, sửa ghi nhớ **toàn công ty** | Chủ, hoặc người có **Cấu hình AI (ghi)** (`agentmemory.CanTeachCompany`) |
| Gỡ (lưu trữ) ghi nhớ của người khác | Như dòng trên. Không ai **sửa nội dung** ghi nhớ cá nhân của người khác |
| Xem ghi nhớ toàn công ty chung chung | Mọi thành viên |
| Xem ghi nhớ toàn công ty **về một khách** | Người xem được khách đó: có CRM (đọc), hoặc phụ trách nhóm CRM của khách, hoặc lượt chat có phạm vi khách ERP "all". Người dạy toàn công ty xem được hết |

Ghi nhớ nhắc đến nhiều khách yêu cầu quyền xem tất cả khách được gắn vào ghi nhớ.
Quyền qua nhóm CRM áp dụng cho nhóm chưa lưu trữ và liên kết nhân viên đang hoạt động.
Quy tắc khách áp dụng ở mọi nơi AI đọc trí nhớ: prompt, `recall_memory`, ghi
nhớ đi kèm kết quả tool, trang Trí nhớ AI và hồ sơ khách. [Trợ lý riêng](./my-assistants.md#tro-ly-nho-gi)
đọc ghi nhớ của chủ nó khi làm việc, không ghi thêm; ghi nhớ gắn khách thì chủ phải có CRM (đọc). Người rời công ty
(không còn trong workspace) không còn quyền nào, kể cả khi Zalo vẫn liên kết.

Ghi nhớ cá nhân theo tài khoản, không theo Zalo. Gắn một Zalo của nhân viên sang tài khoản khác thì người mới không thấy
ghi nhớ của người cũ. Gỡ liên kết thì Zalo đó cũng không đọc được nữa. Lúc gắn, app hỏi bạn [có phải vẫn là một người](./users.md#lien-ket-zalo-da-day-bot).
