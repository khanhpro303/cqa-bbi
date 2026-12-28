# Trí nhớ AI

Đây là các ghi nhớ nhân viên chủ động dạy AI. Khi cần xem điều app rút ra từ những lần trao đổi với khách, vào [Insights khách](/usage/customer-insights).

## Thêm và kiểm tra ghi nhớ

1. Mở **Trí nhớ AI → Ghi nhớ → Thêm ghi nhớ**. Viết một chỉ dẫn cụ thể, ví dụ “Khi tóm tắt công việc cho tôi, đưa việc quá hạn lên đầu”.
2. Chọn **Cá nhân** nếu chỉ áp dụng cho mình. Chọn **Toàn công ty** khi có quyền và chỉ dẫn phù hợp với mọi người.
3. Nếu chỉ dẫn gắn với khách cụ thể, nhập đúng **Mã khách liên quan** rồi nhấn Enter. Có thể chọn **Chuyên đề playbook** để gắn với một hướng dẫn nghiệp vụ.
4. Bấm **Lưu**. Tìm lại theo nội dung, phạm vi hoặc nguồn ghi. Khi quy tắc hết hiệu lực, dùng **Bỏ ghi nhớ** để AI ngừng dùng.

Người có quyền [Train second brain](./drive-knowledge.md#train-bang-chat) nhắn bot “ghi nhớ” một quy định hay quy trình chung của công ty thì bot ghi vào kho ghi chú Google Drive, không vào trang này. Muốn bot giữ ở đây thì nói rõ là bot cần nhớ hoặc làm theo.

## Vì sao có tác vụ bị giữ lại?

**Lọc tác vụ tự động** dành cho chỉ dẫn giới hạn việc AI được tự làm. Ví dụ, một khách yêu cầu không nhận tin ưu đãi. Hãy gắn đúng mã khách và kiểm tra cả đối tượng của [chiến dịch](/usage/campaigns).

Người có quyền **CRM · Xem** thấy tab **AI đã chặn**. Dùng bộ lọc **Chỉ việc bị giữ**, đối chiếu loại tác vụ, ghi nhớ liên quan và gợi ý xử lý. Đây là nơi xem quyết định, không phải nút gửi lại tin. Trước khi gửi, vẫn cần kiểm tra điều kiện và người nhận trong chiến dịch.

## Ai được xem và sửa?

| Việc | Ai được |
| --- | --- |
| Dạy, sửa ghi nhớ cá nhân | Chính người đó (app, Zalo 1:1 của họ, console thử) |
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
