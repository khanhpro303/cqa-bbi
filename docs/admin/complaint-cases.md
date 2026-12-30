# Khiếu nại thành case (Insights khách → Khiếu nại)

Khi khách báo một vấn đề cần nhân viên xử lý (hàng lỗi, giao sai/thiếu/chậm, sai tiền, lỗi chứng từ, phàn nàn, đòi gặp nhân viên), bot ghi lại thành một **case** để nhân viên theo dõi tới khi xong. Khách không bao giờ thấy mã case hay chữ "ticket": bot chỉ nói đã ghi nhận và chuyển bộ phận phụ trách.

## Quyền ghi từ nhóm Zalo

Zalo OA và Zalo cá nhân chỉ tiếp nhận khiếu nại từ nhóm có mã KH trong CRM.
Nhóm nội bộ và nhóm chưa phân loại không tạo khiếu nại khách, kể cả khi có người gọi bot.

Trong nhóm khách, khiếu nại của bất kỳ ai không phải nhân viên đều ghi vào case
của nhóm, theo mã KH của nhóm, kể cả người chưa liên kết tài khoản Zalo.
Internbot giả lập đúng như vậy trong bản nháp gửi nhóm giám sát.

Trong chat riêng, nhân viên báo khiếu nại thay khách thì phải nói mã KH, trên OA
cũng như Zalo cá nhân. Thiếu mã thì bot hỏi lại và chưa ghi, không ghi nhân viên
thành khách.

## Luồng

1. **Khách gửi ảnh**: Zalo gửi sự kiện `user_send_image` / `user_send_group_image`. Worker tải ảnh từ CDN của Zalo (chỉ host `*.zdn.vn`, `*.zadn.vn`, `*.zalo.me`...), model AI của tenant đọc ảnh bằng prompt **Đọc ảnh khách gửi** (AI Engine → Prompt cho các tác vụ AI → Chatbot). Bot chính nhận nội dung dưới dạng `[Ảnh khách gửi: ...]`, hoặc `[Ảnh nhân viên gửi: ...]` khi nhân viên gửi trong chat riêng của họ. Ảnh và nội dung đọc được lưu vào tin nhắn (bảng `messages`, cột `attachments`).
2. **Phân loại**: tin khiếu nại vẫn được bộ phân loại gắn nhãn `HANDOVER`. Khi kênh bật **Ghi khiếu nại thành case** (mặc định **tắt**) và agent trả lời có system prompt cùng công cụ `complaint_record`, tin đó **đi tiếp vào bot** thay vì trả câu chuyển nhân viên soạn sẵn. Kênh chưa bật thì vẫn chạy như cũ.
3. **Bot gọi công cụ MCP `complaint_record`** (title, detail, evidence, type, severity). Cách bot dùng công cụ và trả lời khách nằm ở prompt **Bot ghi nhận khiếu nại và trả lời khách** (nhóm Khiếu nại), được nối vào system prompt cùng danh sách vấn đề khách đang được theo dõi.
4. **Decision model**: backend so vấn đề vừa báo với các case chưa xong (và case xử lý xong trong 14 ngày) của cùng cuộc chat hoặc cùng mã KH, bằng prompt **Quyết định: vấn đề cũ hay vấn đề mới**:
   - vấn đề mới → mở case mới, báo nhóm cảnh báo;
   - cùng vấn đề đang mở → thêm lượt "khách hỏi lại" vào case cũ, bot an ủi khách (nhắc nhân viên tối đa 1 lần mỗi 2 giờ);
   - cùng vấn đề đã xử lý xong mà khách nói vẫn còn lỗi → mở lại case, báo nhóm cảnh báo.
   Model lỗi thì mở case mới (trùng còn hơn mất khiếu nại). Các báo cáo của cùng cuộc chat hoặc cùng mã KH được xử lý lần lượt (khoá trong MySQL), nên hai tin đến cùng lúc không mở hai case cho một vấn đề.
5. **Lưới an toàn**: sau mỗi lượt, nếu tin `HANDOVER` mà bot không ghi case nào, hoặc bot ghi case nhưng cảnh báo không gửi được, nhóm cảnh báo nhận cảnh báo handover như trước (chỉ tính case của chính người nhắn trong lượt đó). Khi đó công cụ cũng dặn bot không hứa nhân viên sẽ liên hệ ngay. Khi tóm tắt phiên chat 1:1, vấn đề có `needs_case: true` (quy tắc ở prompt **Quy tắc phát hiện vấn đề và cảnh báo**) cũng đi qua decision model: phiên bot đã ghi thì chỉ gắn vào case cũ. Chỉ tạo case từ tóm tắt khi mọi tin của khách trong phiên đều có chữ ký Zalo hợp lệ. Phiên nhóm thì không tạo case từ tóm tắt (tóm tắt không biết vấn đề là của ai trong nhóm); vấn đề nặng vẫn vào cảnh báo phiên như cũ. Vấn đề chỉ bị bỏ khỏi cảnh báo phiên khi nhân viên đã được báo qua case.
6. **Không lộ mã**: bot không nhận mã case. Mã ticket, số phiếu viết trong tiêu đề hay **Cập nhật cho khách** bị lọc trước khi bot đọc, và câu trả lời của bot cũng được lọc lần cuối trước khi gửi khách.
7. **Case trong nhóm là của nhóm**: ai không phải nhân viên báo vấn đề trong nhóm khách thì case thuộc nhóm, theo mã KH của nhóm, kể cả khi người đó là khách đã duyệt của shop khác. Bot nhận lại case như trong chat 1:1 (tiêu đề, trạng thái, **Cập nhật cho khách**), giống danh sách case của nhóm đã có trong prompt. Case cũ đã đánh dấu riêng tư vẫn giữ nguyên.
8. **Tin gửi lại**: nếu một tin bị xử lý lại (Zalo gửi lại, lỗi mạng), bot không tính là khách hỏi lại lần nữa.
9. **Chỉ webhook đã xác thực**: bot chỉ ghi case khi tin nhắn có chữ ký Zalo hợp lệ (cần `ZALO_OA_SECRET_KEY`). Có secret thì webhook mặc định ở chế độ `enforce`.

Cảnh báo case gửi vào **nhóm cảnh báo handover** của kênh (Kênh → Nhóm Zalo), hoặc nhóm của luồng xử lý nếu có.

## Cài đặt trong kênh (Kênh → Nhóm Zalo, khi bật Ghi khiếu nại thành case)

- **Số ngày bot còn nhớ case đã xử lý xong** (`complaint_resolved_days`, mặc định 14, tối đa 90): trong số ngày này bot vẫn thấy case đã xử lý và decision model vẫn có thể mở lại nó.
- **Luồng xử lý khiếu nại** (`complaint_streams`): ví dụ Bảo hành, Khách hàng, Sản phẩm, Marketing. Mỗi luồng có tên, mô tả cho AI và nhóm nhận cảnh báo. Decision model (prompt **Quyết định: vấn đề cũ hay vấn đề mới**) xếp mỗi vấn đề mới vào một luồng theo tên và mô tả, kể cả khi khách chưa có case nào. Cảnh báo của case đi vào nhóm của luồng; luồng không chọn nhóm, nhóm không dùng được, model lỗi hoặc không luồng nào hợp thì đi vào nhóm cảnh báo handover. Case cũ được gộp thêm thì giữ luồng cũ. Nhân viên đổi luồng trong case thì nhóm của luồng mới nhận một tin báo. Trang Khiếu nại lọc được theo luồng.

## Nhân viên xử lý

Trang **Insights khách** (trước là "Trí nhớ khách"), tab **Khiếu nại**: lọc theo trạng thái (Mới, Đang xử lý, Đã xử lý, Đã đóng), loại, mức độ. Mở một case để:

- xem chi tiết, lời khách, ảnh khách gửi (kèm nội dung AI đọc được), lịch sử, và mở phiên chat gốc;
- đổi trạng thái, mức độ, loại, người phụ trách;
- ghi **Cập nhật cho khách**: bot được đọc nội dung này để báo khách khi khách hỏi lại;
- đổi sang **Đã xử lý** khi xong. Bot **không tự nhắn báo khách**: nhân viên tự báo, hoặc ghi sẵn **Cập nhật cho khách**. Trong 14 ngày sau đó bot vẫn thấy case với trạng thái "Đã xử lý xong" và cập nhật cho khách, nên khi khách hỏi "vụ hôm trước sao rồi" bot báo đã xử lý xong mà không mở lại case. Bot chỉ ghi lại (và mở lại case) khi khách nói vấn đề vẫn còn. Case **Đã đóng** thì bot không thấy.
- ghi cách đã xử lý và ghi chú nội bộ.

Trang có hai chế độ xem:

- **Kanban**: tìm theo mã phiếu, tiêu đề, nội dung, khách hoặc mã khách; lọc theo người phụ trách và việc quá hạn; kéo thẻ để đổi cột hoặc trạng thái.
- **Danh sách**: phù hợp để lọc chi tiết và mở toàn bộ lịch sử case.

Chủ workspace và quản trị viên có thể thêm, đổi tên, đổi màu, sắp xếp hoặc xóa cột Kanban. Cột chỉ là cách sắp xếp; trạng thái case vẫn là nguồn dữ liệu chính. Người có `cases:w` được kéo thẻ và cập nhật case. Xóa case cần `cases:d`. Thời hạn xử lý riêng của khiếu nại có thể được đặt trong chi tiết case và được dùng để xác định quá hạn.

Hồ sơ khách (tab Hồ sơ khách) cũng liệt kê các case của khách đó.

## Bật lên sau khi deploy

1. Deploy bản mới (bảng `customer_cases`, `customer_case_events` được tạo tự động).
2. Lượt chạy theo agent tự nhận danh sách công cụ. Chỉ với flow Langflow cũ chạy không theo agent, trên node **MCP Tools** của cả hai flow v2, bấm làm mới danh sách tool để agent thấy `complaint_record`.
3. Agent trả lời phải có system prompt thì phần hướng dẫn khiếu nại mới được nối vào. Không có system prompt thì kênh chạy như khi tắt.
4. Kênh → Nhóm Zalo: chọn nhóm cảnh báo handover, rồi **bật** công tắc **Ghi khiếu nại thành case** (mặc định tắt). Công tắc được kiểm tra cả khi bot gọi công cụ: tắt rồi thì bot không ghi case được nữa.
5. Ảnh chỉ được tải từ máy chủ ảnh của Zalo (https, không trỏ về địa chỉ nội bộ); ảnh từ nơi khác không được lưu hay hiện cho nhân viên. Model AI của tenant phải đọc được ảnh (OpenAI gpt-4o-mini/gpt-4o, Gemini, Claude có vision). Nếu không đọc được, bot nhận `[Ảnh khách gửi: chưa đọc được nội dung ảnh]` và ảnh vẫn được gắn vào case.

## Bảng

- `customer_cases`: một dòng một case (cuộc chat, mã KH, loại, mức độ, tiêu đề, chi tiết, lời khách, ảnh, trạng thái, người phụ trách, cập nhật cho khách, cách xử lý, số lần khách hỏi lại).
- `customer_case_events`: lịch sử (mở, khách hỏi lại, mở lại, gắn từ tóm tắt, đổi trạng thái, cập nhật cho khách, phân công, ghi chú).
