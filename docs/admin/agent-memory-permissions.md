# Trí nhớ AI: ai được làm gì

Trí nhớ AI (`backend/agentmemory`) là điều nhân viên dạy AI. Quyền dựa trên
quyền workspace sẵn có, không thêm nhóm quyền mới.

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
nhớ đi kèm kết quả tool, trang Trí nhớ AI và hồ sơ khách. [Trợ lý riêng](./my-assistants.md#trợ-lý-nhớ-gì)
đọc ghi nhớ của chủ nó khi làm việc, không ghi thêm; ghi nhớ gắn khách thì chủ phải có CRM (đọc). Người rời công ty
(không còn trong workspace) không còn quyền nào, kể cả khi Zalo vẫn liên kết.
