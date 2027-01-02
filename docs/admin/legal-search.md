# Tra cứu pháp luật

Nhân viên hỏi về pháp luật Việt Nam, bot tra kho văn bản (luật, nghị định, thông tư...) rồi trả lời kèm **số hiệu, điều, khoản** và **tình trạng hiệu lực**. Ví dụ: «thuế suất GTGT của mũ bảo hiểm là bao nhiêu», «thử việc tối đa mấy tháng».

## Dùng ở đâu

| Nơi hỏi | Cần gì |
| --- | --- |
| [Hỏi CQA](./app-chat.md), cả qua Telegram | Có sẵn khi máy chủ đã nối kho luật |
| Nhân viên nhắn riêng bot trên Zalo OA, Zalo cá nhân, Internbot | Tick **Tra cứu pháp luật** cho agent nội bộ: **Agents AI → agent → Công cụ → Tài liệu chatbot** |
| [Việc được giao](./agent-tasks.md) cho agent công ty hoặc [trợ lý riêng](./my-assistants.md) | Tick công cụ đó cho agent hoặc trợ lý |

Khách, người chưa xác minh và nhóm Zalo không dùng được: bot không tư vấn luật cho khách thay công ty. Luật là văn bản công khai nên không cần quyền riêng.

## Nên biết

- Bot được dặn chỉ kết luận từ đoạn luật tìm được, không có thì nói kho chưa có. AI vẫn có thể hiểu sai: **việc hệ trọng thì mở văn bản gốc hoặc hỏi người phụ trách pháp lý, kế toán**.
- Nói rõ thời điểm và trường hợp (ví dụ năm 2026, hộ kinh doanh) thì câu trả lời sát hơn. Biết số hiệu thì ghi luôn số hiệu.
- Kho tự cập nhật hằng tuần. Kho cập nhật trễ thì bot được dặn nói ra.
- Câu cần tra được gửi tới dịch vụ embedding để tìm theo nghĩa. Bot được dặn không đưa tên, số điện thoại, công nợ của khách vào đó; bạn cũng đừng dán dữ liệu khách vào câu hỏi luật.
- Lời dặn cho bot sửa ở **AI Engines → Prompt**: **Tra cứu pháp luật** (nhóm Công cụ của bot) và **Tra cứu pháp luật: nhận ra câu hỏi về luật** (bộ phân loại tin Zalo OA).

## Nối kho luật (quản trị máy chủ)

Kho luật là container `legal-rag` của repo RAGLegalBBI, chạy trong mạng Docker của CQA, không mở cổng và không có tên miền. Nó chỉ tìm đoạn luật; câu trả lời do model của agent trong CQA viết, nên dùng đúng nhà cung cấp ở [Cài đặt AI](/usage/ai-settings), kể cả 9router.

1. Trên máy chủ: `bash /opt/RAGLegalBBI/deploy/cai_dat.sh noi-bo`.
2. Trong `.env` của CQA đặt `LEGAL_RAG_URL=http://legal-rag:8000` và `LEGAL_RAG_KEY` bằng `TRA_CUU_KEY` trong `/opt/RAGLegalBBI/.env`, rồi tạo lại container `cqa-app`.
3. Dùng 9router qua relay cấp quyền theo IP thì kiểm tra lại IP của `cqa-app` và gọi thử `GET /v1/models`.

Muốn tắt: để trống hai biến đó và tạo lại `cqa-app`. Công cụ biến mất ở mọi kênh, phần khác không đổi.

Code: `backend/legalrag`, `backend/api/handlers/law_mcp.go`.
