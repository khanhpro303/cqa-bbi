# Cấu hình AI

Mở **Cài đặt → AI & phân tích → Cấu hình AI**. Các kết nối, model mặc định và thứ tự nhà cung cấp theo tác vụ đều ở đây. Nếu cần thay đổi cách bot nhận tin hoặc dùng công cụ, xem [Agents AI](/admin/agents) và [AI Engines](/usage/ai-engines).

## Ai được thay đổi gì?

| Việc | Quyền trong công ty |
| --- | --- |
| Xem cấu hình, trạng thái kết nối và model | **Cấu hình AI · Xem** |
| Đổi model mặc định, thứ tự dự phòng, thiết lập phân tích hoặc đồng bộ model của flow được hỗ trợ | **Cấu hình AI · Sửa** |
| Nhập, thay và thử thông tin kết nối của nhà cung cấp | **Owner** |

Admin cũng cần được Owner cấp riêng [quyền AI](/admin/users). Khi cần nhờ kiểm tra, chỉ gửi tên công ty, tên tác vụ, model và thông báo lỗi đã ẩn thông tin nhạy cảm.

## 1. Lưu kết nối

Mở thẻ của nhà cung cấp. Kiểm tra trạng thái khóa đã lưu trước khi nhập lại.

| Nhà cung cấp | Thông tin cần chuẩn bị |
| --- | --- |
| Claude, Gemini, OpenAI | API key của từng nhà cung cấp. Chỉ bật URL tùy chỉnh nếu công ty dùng điểm kết nối riêng đã kiểm tra. |
| OpenRouter | API key và model. Chọn từ gợi ý hoặc nhập đúng mã model. |
| 9router | API key và địa chỉ mà máy chủ CQA truy cập được, kết thúc bằng `/v1`. |

Dùng nút kiểm tra nếu cần rồi **lưu ngay trên thẻ đó**. Kiểm tra kết nối có thể gọi dịch vụ thật và phát sinh chi phí. Sau khi lưu, bấm **Làm mới danh sách model** nếu chưa thấy lựa chọn mong muốn. Với 9router, danh sách lấy từ kết nối đã lưu.

::: tip Vì sao có tên model nhưng chạy vẫn lỗi?
Khi không tải được danh sách mới, app có thể hiện gợi ý có sẵn hoặc danh sách tải thành công trước đó. Đọc trạng thái bên cạnh nhà cung cấp, kiểm tra quyền dùng model, khóa và hạn mức. Tên có trong danh sách chưa đảm bảo một lượt gọi sẽ thành công.
:::

## 2. Chọn model cho từng việc

Trong **Cài đặt → AI & phân tích → Cấu hình AI**, bấm **Ưu tiên provider theo tác vụ**. Nếu bạn mở được trang **Agents AI** và có quyền xem **Cấu hình AI**, bạn cũng có thể chọn tab **Model tác vụ**. Hai nơi dùng chung cấu hình, chỉ cần lưu ở một nơi.

Tab **Model tác vụ** còn liệt kê model của từng agent khi có dữ liệu. Muốn đổi khóa kết nối, Owner vào **Cài đặt**.

1. Ở **Model mặc định**, chọn nhà cung cấp và model rồi bấm **Lưu model mặc định**.
2. Tìm đúng việc trong nhóm **Quanh chatbot** hoặc **Nghiệp vụ khác**. Có thể giữ **Dùng model mặc định** hoặc chọn riêng. Việc đọc ảnh cần model hỗ trợ hình ảnh.
3. Nếu cần, bấm **Thêm provider dự phòng**. Kéo thả hoặc dùng nút đưa lên, xuống để xếp thứ tự. Mỗi nhà cung cấp chỉ xuất hiện một lần trong cùng danh sách.
4. Lưu các thay đổi của tác vụ. Tải lại và kiểm tra đúng dòng, nhất là khi vừa sửa cả mặc định lẫn dự phòng.

Với việc phải xong nhanh, như phân loại tin nhóm Zalo, đọc ảnh hay hiểu tin trả lời SePay, model đứng trước trả lời chậm thì app hỏi thêm model dự phòng mà không ngắt model đang chạy. Câu trả lời nào về trước thì dùng, tổng thời gian chờ không tăng. Những lần chậm như vậy có thể tốn thêm một lượt gọi model.

Ví dụ, công ty muốn giữ nguyên model trả lời khách nhưng thay model đọc ảnh khiếu nại. Hãy sửa riêng dòng đọc ảnh và kiểm tra bằng một ảnh mẫu. Đổi model mặc định sẽ tác động đến cả những tác vụ khác đang kế thừa.

Dòng **Đặt tên: việc nội bộ, khiếu nại, cuộc chat, phiên agent** dùng chung cho bốn chỗ đó. [Phiên agent](/admin/agent-sessions#ten-phien) đặt tên cho từng lượt agent, nên model ở dòng này được gọi nhiều nhất. Việc này ngắn nên chọn model nhẹ, rẻ. Trước đây việc nội bộ và khiếu nại đặt tên bằng model của **Phân loại tin nhắn nhóm**; công ty đã chọn model ở đó thì dòng mới nhận sẵn đúng model ấy.

### Khi nào cần đổi ở nơi khác?

- **Agent chạy trong app** có thể dùng model riêng trong hộp sửa agent. Kiểm tra mục đó nếu đã đổi mặc định nhưng bot vẫn dùng model cũ.
- **Agent còn chạy Langflow** dùng model nằm trong flow, app không đổi được nữa. [Chuyển agent sang gọi thẳng AI](/admin/agents#chuyen-agent-khoi-langflow) rồi chọn model.
- Các bước phụ như phân tích và tóm tắt có cấu hình riêng. Tắt công tắc Agents AI không đồng nghĩa với việc dừng tất cả tác vụ dùng AI.

## 3. Chọn cách phân tích hội thoại

Vào **Cài đặt → AI & phân tích → Phân tích**. **Bật chế độ Batch** để gộp nhiều hội thoại trong một lần gọi. Có thể chọn 3, 5, 10, 15, 20 hoặc 30 cuộc chat rồi bấm **Lưu cài đặt**.

Gộp có thể giảm số lần lặp lại hướng dẫn nhưng cũng làm tăng lượng nội dung mỗi lần gọi. Với hội thoại dài, thử một nhóm nhỏ và so từng [kết quả](/usage/results) với tin gốc. Đối chiếu [Nhật ký chi phí](/usage/cost-logs) trên cùng phạm vi trước khi áp dụng cho toàn bộ lịch chạy. Không có mức tiết kiệm cố định.
