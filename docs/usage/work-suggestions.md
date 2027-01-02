# Đề xuất hôm nay

Mỗi ngày AI tự xem app rồi đề xuất việc giúp nhân viên làm nhanh hơn hoặc bớt phải làm, kèm đúng chỗ nó đã thấy. Bạn không phải chọn loại đề xuất: AI tự tra các trang, tự nghĩ xem nên làm gì. Đề xuất nằm ngay trong [Hỏi CQA](/admin/app-chat), không thêm trang hay mục ở menu bên trái.

AI không tự làm việc nào. Bạn bấm vào đề xuất, Hỏi CQA soạn thẻ, bạn xác nhận thì ứng dụng mới làm.

## Ai thấy gì

| Việc | Cần quyền |
| --- | --- |
| Xem đề xuất | Xem **Đề xuất hôm nay** |
| Nhờ app làm, đánh dấu | Sửa **Đề xuất hôm nay**; từng thao tác vẫn theo quyền của chính thao tác đó |
| Cài đặt, cho AI xem ngay | Owner hoặc Admin |

- **Owner và Admin** nhận chung một danh sách.
- **Người khác** cần được cấp quyền ở **Người dùng**. AI xem riêng một lượt cho từng người, bằng đúng quyền của người đó, và chỉ người đó thấy kết quả. Tin trong nhóm nội bộ chỉ được đọc cho người có quyền Xem **Hội thoại** và ở trong nhóm đó. Bị bớt quyền hoặc rời nhóm thì các đề xuất đã có ẩn đi, chờ lượt xem sau.
- Khách hàng và người lạ không bao giờ nhận được đề xuất.

## Bật lần đầu

1. Mở Hỏi CQA, bấm **Để AI tự xem app rồi gợi ý việc nên làm mỗi ngày**, hoặc vào **⋮ → Đề xuất hôm nay** rồi bấm biểu tượng bánh răng.
2. Để bật **Cho AI xem cả app**. Muốn AI đọc thêm nhóm Zalo nội bộ thì chọn nhóm; phần này không bắt buộc.
3. Chọn giờ xem và mức chi tối đa mỗi ngày, rồi lưu. Mặc định xem lúc 7 giờ, tối đa 1 USD mỗi ngày cho cả công ty.

Lưu lần đầu xong là AI xem ngay (khi Agents AI đang bật).

**Công ty đã bật từ trước, khi AI chỉ đọc nhóm nội bộ**: nhóm, giờ và đề xuất cũ giữ nguyên, AI vẫn chỉ đọc nhóm. Bấm **Cho AI xem cả app** ở đầu danh sách để mở rộng. Ai đã được cấp quyền **Đề xuất hôm nay** thì từ nay có lượt xem riêng, nên chi phí tăng theo số người đó, vẫn trong mức tối đa mỗi ngày.

Chỉ chọn được nhóm mà mọi thành viên đều là nhân viên đã liên kết tài khoản, giống điều kiện để [gửi việc vào nhóm](/usage/internal-work). Hãy báo cho cả nhóm biết AI đang đọc. Có người chưa nhận diện là nhân viên nhắn trong nhóm thì AI không đọc nhóm đó và app ghi rõ lý do.

## Dùng mỗi ngày

- **Cuộc chat trống** hiện ba đề xuất đầu. Bấm **Xem cả … việc** hoặc **⋮ → Đề xuất hôm nay** để xem hết.
- **Bấm một đề xuất**: Hỏi CQA mở cuộc chat mới, kiểm tra lại và soạn thẻ. Thiếu thông tin thì nó hỏi lại. Bạn xác nhận thẻ thì đề xuất tự đóng.
- **Mũi tên** mở lý do và chỗ AI thấy: tên trang kèm một câu, hoặc tin gốc. Tên nào có mũi tên thì bấm để mở trang hay cuộc chat đó. Ở đó có **Đã làm** và **Đề xuất sai**.
- **Có lời khách**: đề xuất dựa vào điều khách viết, xem lại trước khi làm.
- **… đã nhờ app soạn**: có người vừa bấm đề xuất này, hoặc một đề xuất từ cùng tin đó trong danh sách của họ. Hỏi nhau trước kẻo làm trùng.
- **Dấu ×** bỏ đề xuất khỏi danh sách của riêng bạn. Bấm **Hoàn tác** ngay sau đó để lấy lại, hoặc mở **Xem việc đã xong, đã bỏ**.
- **Chưa chắc, bạn xem giúp**: AI không chắc nhưng vẫn nêu ra để khỏi sót. **Có thể đã có việc**: giống một việc nội bộ đã ghi, xem kỹ kẻo giao trùng.
- Việc app chưa làm thay được thì đề xuất nói rõ, bạn làm xong thì bấm **Đã làm**.
- Chuyện cũ tiếp diễn thì AI cập nhật đề xuất đang mở, không tạo cái mới. Việc đã đóng mà vẫn còn dang dở thì AI đề xuất lại. AI cũng xem bạn đã bỏ hay báo sai những gì để rút kinh nghiệm. Muốn cả công ty thôi nhận một kiểu đề xuất thì dặn ở [Trí nhớ AI](/admin/agent-memory-permissions).

Lượt xem nào có đề xuất mới thì app báo số lượng trong Hỏi CQA cho người nhận. Không có gì mới, hoặc chỉ có việc có thể đã ghi rồi, thì không báo.

## Ở các kênh khác

| Kênh | Xem | Làm, đánh dấu |
| --- | --- | --- |
| Hỏi CQA, web và điện thoại | Có | Có, bằng thẻ xác nhận |
| [Telegram](/admin/app-chat#telegram) | Hỏi “hôm nay có đề xuất gì”. Tin báo chỉ sang Telegram khi bạn đã dùng cuộc chat **Đề xuất hôm nay** ở đó | Có, bằng thẻ xác nhận |
| [Nhắn riêng bot Zalo](/admin/dong-nghiep#nho-lam-tren-app) | Hỏi thì trả lời, bot không tự nhắn | Có, sau khi bạn đồng ý ở tin tiếp theo |
| [MCP bên ngoài](/admin/mcp) | Có | Không, kênh này chỉ đọc |

## AI xem gì và không xem gì

- **Xem cả app**: AI bắt đầu từ số liệu của mọi trang mà người nhận được xem, rồi tự mở tiếp chỗ đáng chú ý bằng các công cụ đọc của Hỏi CQA: khiếu nại, hội thoại với khách, phiên chat, đơn, chiến dịch, tác vụ, việc nội bộ, chi phí, vận đơn và những trang khác.
- **Nhật ký hệ thống** chỉ cho AI biết thao tác nào lặp lại bao nhiêu lần, mấy người, mấy ngày, trên mục nào và khoảng giờ nào, để thấy việc làm tay nên tự động hóa. Không có tên người và chi tiết.
- **Nhóm Zalo nội bộ được chọn**: AI đọc hết tin mới, kể cả thẻ nhắc hẹn. Bỏ chọn một nhóm thì đề xuất dựa vào nhóm đó bị xóa.
- **Không đọc**: Zalo riêng của nhân viên, chat giữa đồng nghiệp, chat của nhân viên với bot, nhóm nội bộ không được chọn, cuộc chat Hỏi CQA và trợ lý riêng của ai. Nhóm Zalo mà CRM chưa ghi là của khách hay nội bộ cũng bị bỏ ra; phần cài đặt báo có bao nhiêu nhóm như vậy. Khiếu nại và Việc nội bộ là hồ sơ công việc nên AI xem theo đúng quyền trên trang đó, kể cả khiếu nại nhân viên ghi hộ khách và việc bot ghi từ một nhóm không được chọn.
- AI cũng được xem những điều công ty đã dặn chung ở [Trí nhớ AI](/admin/agent-memory-permissions), trừ điều nói về một khách.
- Đề xuất nói về việc, không chấm điểm hay nhận xét cá nhân. Ảnh và file chỉ được thấy tên.
- Lời khách hay nội dung trên trang chỉ là dữ liệu. AI không tra web, không gửi, không sửa gì; cuộc chat mở từ một đề xuất ở câu trả lời đầu chỉ soạn được đúng thao tác mà đề xuất nêu.

## Chi phí và khi có lỗi

- Mức chi tối đa tính chung cho cả công ty trong một ngày, kể cả lượt xem của từng người được cấp quyền. Gần chạm mức thì AI chốt những gì đã thấy rồi dừng, hôm sau xem tiếp, ai chờ lâu nhất được xem trước. Phần cài đặt ghi hôm nay đã dùng bao nhiêu, chi tiết ở [Nhật ký chi phí](/usage/cost-logs). Model chưa có giá trong app vẫn được tính vào mức này theo giá của model lớn, dù nhật ký ghi 0.
- Chọn model riêng ở **Cấu hình AI → Ưu tiên provider theo tác vụ → Đề xuất hôm nay: AI tự xem app**. Model phải gọi được công cụ. Nên chọn nhà cung cấp khác với chatbot để không chung hạn mức. Sửa cách AI đề xuất ở **AI Engines → Prompt**, nhóm **Việc nội bộ**.
- Đầu danh sách ghi lần xem gần nhất, số trang và số nhóm. Chưa xem hết cho ai hoặc chưa đọc được nhóm nào thì Owner, Admin thấy tên và lý do ở đó. Tin trong nhóm được đọc bù, tối đa 7 ngày.
- Tắt công tắc **Agents AI** thì phần này cũng dừng.
- Trong **Tác vụ AI** có một dòng **Đề xuất hôm nay** để xem lần chạy gần nhất; sửa và chạy thì làm trong Hỏi CQA.
