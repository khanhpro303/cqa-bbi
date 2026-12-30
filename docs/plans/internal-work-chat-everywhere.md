# Kế hoạch: cập nhật việc nội bộ từ mọi kênh chat

Ngày 30/12/2026. Trạng thái: đang làm ở [PR 530](https://github.com/khanhpro303/cqa-bbi/pull/530).

## Mục tiêu

Nhân viên báo tiến độ ở đâu thì bảng việc cũng đúng ngay: chat riêng, reply tin nhắc, chat in app, Telegram, nhóm nội bộ.

| Chỗ đứt | Hiện tại | Sau khi làm |
|---|---|---|
| 1. Việc bot tự ghi từ chat | Chỉ thấy và sửa được trên web | Tra và báo tiến độ được qua bot |
| 2. Reply tin nhắc trong chat riêng | AI tự đọc mã trong tin trích; phiên đã đóng thì bị bỏ qua | Nối cứng tin với việc, không cần mở phiên |
| 3. Reply trong nhóm nội bộ | Bot chỉ được tra tài liệu | Báo tiến độ được, theo luật bên dưới |

Không sửa lõi harness (runtime, task runner) và không dựng hệ thống thứ hai. Mọi thay đổi dùng lại tool `internal_work_find`, `internal_work_progress` và phần ghi chung trong `backend/casework`.

## Luật trong nhóm (cần chốt)

| Tình huống | Đề xuất |
|---|---|
| Nhóm nào | Chỉ nhóm gắn nhãn **Nội bộ** trong CRM, bật riêng từng nhóm, mặc định tắt. Nhóm khách: không bao giờ |
| Khi nào bot xử lý | Reply tin việc của bot, hoặc gọi bot kèm mã việc. Bot không tự đoán từ chuyện trò |
| Báo đang làm, xong, dời giờ dự kiến, ghi chú | Người được giao, người giao, quản lý trực tiếp, quản trị viên |
| Người khác báo "xong" hộ | Từ chối, nói rõ ai phụ trách |
| Xem việc | Chỉ việc thuộc nhóm đó. Hỏi "việc của tôi" thì bot mời nhắn riêng |
| Giao việc mới, hủy, mở lại, đổi lịch nhắc | Vẫn ở chat riêng, app hoặc web |
| Zalo chưa gắn tài khoản CQA | Không ghi, báo cần liên kết |

## Bước 1: bot thấy việc tự ghi từ chat

Làm được ngay, không phụ thuộc nhánh khác.

- `backend/casework/managed_work.go`: `SearchManagedWork` trả cả việc tự ghi (đang bị loại ở `scopedManagedBoard`). Quyền xem giữ như web.
- `backend/casework`: thêm đường ghi trạng thái và ghi chú cho việc tự ghi, dùng chung quy tắc với web. Khóa dòng và kiểm tra trạng thái cũ để không ghi đè nhau. Người được giao và quản trị viên được cập nhật.
- `backend/api/handlers/dong_nghiep_plan.go`, `app_chat_work.go`: Zalo riêng, chat in app và Telegram chọn đúng đường ghi theo loại việc.
- Yêu cầu hạn, giờ dự kiến hoặc lịch nhắc cho việc tự ghi: tool trả lý do rõ ràng, vì loại việc này chưa có các trường đó.
- Mô tả tool, prompt và tài liệu khớp với hành vi mới (nguyên tắc 9).

**Xong khi:** hỏi "tôi có việc gì" thấy cả hai loại; báo xong qua Zalo riêng, app và Telegram thì web đổi ngay; người không liên quan vẫn không thấy việc.

## Bước 2: reply tin nhắc trong chat riêng

Chờ nhánh `claude/work-alert-replies` gộp xong, rồi làm tiếp trên đó.

- Dùng lại bảng nối tin với việc của nhánh đó cho tin giao việc và tin nhắc. OA hiện chưa lưu mã tin gửi riêng nên phải bổ sung (`backend/engine/dong_nghiep_reminders.go`).
- Khi nhân viên reply đúng tin việc: mở phiên không cần từ khóa, theo cách đang dùng cho tin của trợ lý riêng, và đưa mã việc đã xác minh cho AI. AI gọi `internal_work_progress` như hiện nay.
- Bot nhắn lại trạng thái vừa ghi.
- Kênh không có agent Đồng nghiệp: giữ cách ghi chú của nhánh trên.
- Đổi câu "việc vẫn mở, cập nhật trên web" của nhánh đó ở nơi bot đã đổi được trạng thái.

**Xong khi:** phiên đã đóng, reply "xong rồi" vào tin nhắc T202 thì T202 chuyển Đã xong trên cả OA và Zalo cá nhân; có nhiều việc mở vẫn đúng việc; tin gửi lại không ghi hai lần.

## Bước 3: cập nhật trong nhóm nội bộ

Làm sau bước 2.

- Công tắc trên nhóm nội bộ trong CRM, mặc định tắt, chỉ chủ đơn vị và quản trị viên đổi được. Làm cả web và mobile.
- Quyền ký riêng cho lượt trong nhóm, chỉ gồm `internal_work_find` và `internal_work_progress`. Không nới `staffChatMCPScope`, vì email khách và báo tin nhóm cũng dùng hàm này.
- Kiểm tra lại ngay lúc ghi: nhóm còn là nội bộ, người gửi còn là nhân viên, đúng quyền trên việc.
- Kết quả trong nhóm chỉ gồm việc thuộc nhóm đó.
- Nhóm đã bật: tin nhắc đổi "nhắn riêng chatbot" thành "trả lời tin này".

**Xong khi:** người được giao reply trong nhóm thì việc cập nhật; người khác bị từ chối; nhóm khách và nhóm chưa bật giữ nguyên hành vi cũ.

## Kiểm tra cho mỗi bước

1. Cập nhật chỉ mục GitNexus rồi chạy `impact` trước khi sửa. Chỉ mục hiện đã cũ, còn thiếu một số hàm.
2. Viết test trước, chạy với MySQL và Redis, đủ OA và Zalo cá nhân. Chạy lại 74 test việc nội bộ hiện có.
3. Rà phân quyền, UI web và mobile, mô tả trong app, tài liệu, changelog.
4. Subagent phản biện, sửa hết phát hiện, chạy `detect_changes`, rồi mới mở PR.

## Rủi ro

- **Nhánh song song:** `claude/work-alert-replies` chưa commit và vẫn đang được sửa. Bước 2 và 3 không bắt đầu trước khi nhánh này gộp.
- **Báo nhầm "xong":** lịch nhắc dừng và người được giao không tự mở lại được. Người giao hoặc quản lý mở lại.
- **Tin cũ trên OA:** tin nhắc riêng gửi trước khi cập nhật không nối được.
- **Chưa kiểm tra production:** cần xem kênh nào đã có đúng một agent Đồng nghiệp và nhân viên nào chưa liên kết Zalo trước khi bật.

## Ngoài phạm vi

Giao việc trong nhóm, đính kèm file trong chat in app, nhóm Telegram, và quyền ghi cho Claude/ChatGPT nối qua MCP.
