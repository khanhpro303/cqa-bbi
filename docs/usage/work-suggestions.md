# Đề xuất hôm nay

AI đọc tin mới trong các nhóm Zalo nội bộ bạn chọn, kể cả thẻ nhắc hẹn của Zalo, rồi gợi ý việc nên làm kèm đúng tin làm căn cứ. Đề xuất nằm ngay trong [Hỏi CQA](/admin/app-chat), không thêm trang hay mục ở menu bên trái.

AI không tự làm việc nào. Bạn bấm vào đề xuất, Hỏi CQA soạn thẻ, bạn xác nhận thì ứng dụng mới làm.

## Ai thấy gì

| Việc | Cần quyền |
| --- | --- |
| Xem đề xuất | Xem **Đề xuất hôm nay** và Xem **Hội thoại** |
| Nhờ app làm, đánh dấu | Sửa **Đề xuất hôm nay** và Xem **Hội thoại**; giao việc cho ai vẫn theo **Cấu hình giao việc** |
| Chọn nhóm, giờ đọc, đọc ngay | Owner hoặc Admin |

- Owner và Admin thấy mọi đề xuất. Người khác cần được cấp quyền ở **Người dùng**, và chỉ thấy đề xuất từ nhóm mà mình là thành viên. Rời nhóm hoặc mất quyền là không thấy nữa, kể cả đề xuất cũ.
- Khách hàng và người lạ không bao giờ nhận được đề xuất.

## Bật lần đầu

1. Mở Hỏi CQA, bấm **Để AI đọc nhóm Zalo nội bộ và gợi ý việc nên làm mỗi ngày**, hoặc vào **⋮ → Đề xuất hôm nay** rồi bấm biểu tượng bánh răng.
2. Chọn nhóm. Nhóm chưa dùng được thì ghi lý do ngay dưới tên.
3. Chọn giờ đọc và mức chi tối đa mỗi ngày, rồi lưu. Mặc định đọc lúc 7 giờ và 13 giờ, tối đa 1 USD mỗi ngày.

Lần đầu chọn nhóm, lưu xong là AI đọc ngay tin của 7 ngày gần nhất (khi Agents AI đang bật). Hãy báo cho cả nhóm biết AI đang đọc.

Chỉ chọn được nhóm mà mọi thành viên đều là nhân viên đã liên kết tài khoản, giống điều kiện để [gửi việc vào nhóm](/usage/internal-work). Có người chưa nhận diện là nhân viên nhắn trong nhóm thì AI không đọc nhóm đó và app ghi rõ lý do.

## Dùng mỗi ngày

- **Cuộc chat trống** hiện ba đề xuất đầu. Bấm **Xem cả … việc** hoặc **⋮ → Đề xuất hôm nay** để xem hết.
- **Bấm một đề xuất**: Hỏi CQA mở cuộc chat mới, đọc tin gốc và soạn thẻ giao việc. Thiếu người nhận hay giờ thì nó hỏi lại. Bạn xác nhận thẻ thì đề xuất tự đóng cho mọi người.
- **Mũi tên** mở lý do và tin gốc. Ở đó có **Đã làm** (đóng cho mọi người), **Đề xuất sai** và **Mở nhóm chat**.
- **Dấu ×** bỏ đề xuất khỏi danh sách của riêng bạn. Bấm **Hoàn tác** ngay sau đó để lấy lại, hoặc mở **Xem việc đã xong, đã bỏ**.
- **Chưa chắc, bạn xem giúp**: AI không chắc nhưng vẫn nêu ra để khỏi sót. **Có thể đã có việc**: giống một việc nội bộ đã ghi, xem kỹ kẻo giao trùng.
- Việc app chưa làm thay được thì đề xuất nói rõ, bạn làm xong thì bấm **Đã làm**.
- Chuyện cũ nhắc lại thì AI cập nhật đề xuất đang mở, không tạo cái mới. Việc đã đóng mà trong nhóm vẫn còn dang dở thì AI đề xuất lại. AI cũng xem bạn đã bỏ hay báo sai những gì để rút kinh nghiệm. Muốn cả công ty thôi nhận một kiểu đề xuất thì dặn ở [Trí nhớ AI](/admin/agent-memory-permissions).

Lượt đọc nào có đề xuất mới thì app báo số lượng trong Hỏi CQA cho người xem được. Không có gì mới, hoặc chỉ có việc có thể đã ghi rồi, thì không báo.

## Ở các kênh khác

| Kênh | Xem | Làm, đánh dấu |
| --- | --- | --- |
| Hỏi CQA, web và điện thoại | Có | Có, bằng thẻ xác nhận |
| [Telegram](/admin/app-chat#telegram) | Hỏi “hôm nay có đề xuất gì”. Tin báo chỉ sang Telegram khi bạn đã dùng cuộc chat **Đề xuất hôm nay** ở đó | Có, bằng thẻ xác nhận |
| [Nhắn riêng bot Zalo](/admin/dong-nghiep#nho-lam-tren-app) | Hỏi thì trả lời, bot không tự nhắn | Có, sau khi bạn đồng ý ở tin tiếp theo |
| [MCP bên ngoài](/admin/mcp) | Có | Không, kênh này chỉ đọc |

## AI đọc gì và không đọc gì

- Chỉ đọc tin trong nhóm nội bộ được chọn, từng nhóm riêng. Nội dung nhóm này không lọt sang đề xuất của nhóm khác.
- Để tránh giao trùng, AI so đề xuất với tên và mô tả của việc nội bộ đang mở: việc do người giao và việc bot ghi từ chính các nhóm được chọn. Việc bot ghi từ chat với khách không được đưa vào. Người không được xem việc đó chỉ biết là có thể đã có việc.
- AI cũng được xem những điều công ty đã dặn chung ở [Trí nhớ AI](/admin/agent-memory-permissions), trừ điều nói về một khách.
- Không đọc chat với khách, Zalo riêng của nhân viên, cuộc chat Hỏi CQA hay trợ lý riêng của ai.
- Đề xuất nói về việc, không chấm điểm hay nhận xét cá nhân.
- Ảnh và file trong nhóm chỉ được thấy tên, AI chưa xem nội dung.
- Bỏ chọn một nhóm thì các đề xuất từ nhóm đó bị xóa.

## Chi phí và khi có lỗi

- Chạm mức chi tối đa thì AI dừng, hôm sau đọc tiếp từ chỗ đang dở. Chi phí ghi vào [Nhật ký chi phí](/usage/cost-logs). Model chưa có giá trong app vẫn được tính vào mức này theo giá của model lớn, dù nhật ký ghi 0.
- Chọn model riêng ở **Cấu hình AI → Ưu tiên provider theo tác vụ → Đề xuất hôm nay: đọc nhóm nội bộ**. Nên chọn nhà cung cấp khác với chatbot để không chung hạn mức. Sửa cách AI đề xuất ở **AI Engines → Prompt**, nhóm **Việc nội bộ**.
- Nhóm nào chưa đọc được thì Owner, Admin thấy tên nhóm và lý do ở đầu danh sách. Lần sau AI đọc bù, tối đa 7 ngày.
- Tắt công tắc **Agents AI** thì phần này cũng dừng.
- Trong **Tác vụ AI** có một dòng **Đề xuất hôm nay** để xem lần chạy gần nhất; sửa và chạy thì làm trong Hỏi CQA.
