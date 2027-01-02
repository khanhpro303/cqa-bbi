# Cấu hình AI

Mở **Cài đặt → AI & phân tích → Cấu hình AI**. Các kết nối, model mặc định và thứ tự nhà cung cấp theo tác vụ đều ở đây. Nếu cần thay đổi cách bot nhận tin hoặc dùng công cụ, xem [Agents AI](/admin/agents) và [AI Engines](/usage/ai-engines).

## Ai được thay đổi gì?

| Việc | Quyền trong công ty |
| --- | --- |
| Xem cấu hình, [tình trạng nhà cung cấp](#tinh-trang-nha-cung-cap) và model | **Cấu hình AI · Xem** |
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

## Nhà cung cấp AI đang lỗi? {#tinh-trang-nha-cung-cap}

Đầu trang **Cấu hình AI** có thẻ **Tình trạng nhà cung cấp AI**. Thẻ ghi kết quả những lần gọi gần nhất của bot, các trang trong app và việc chạy nền:

| Trạng thái | Nghĩa là |
| --- | --- |
| **Chạy tốt** | Lần gọi gần nhất có trả lời. |
| **Đang lỗi** | Lỗi cần người xử lý (hết hạn mức hoặc chưa kích hoạt thanh toán, khóa API không được nhận, không có model), hoặc lỗi tạm thời từ 3 lần liên tiếp trong vòng một giờ qua. Thẻ ghi lý do, việc cần làm, lỗi từ lúc nào và mã lỗi ngắn. |
| **Chưa có lượt gọi mới** | Đã có khóa nhưng chưa có lượt gọi nào, hoặc lượt gọi cũ bị lỗi và đã quá lâu để nói lên điều gì. |

Khi có nhà cung cấp đang lỗi, người có quyền **Cấu hình AI** thấy một dòng báo trên mọi trang; trên điện thoại là biểu tượng robot ở thanh trên cùng. Bấm vào để mở thẻ này. Lỗi hết hạn mức hoặc sai khóa không tự hết: sửa ở nhà cung cấp, rồi bấm nút kiểm tra trên thẻ nhà cung cấp hoặc lưu khóa mới. Đổi sang model khác thì lỗi của model cũ cũng được xóa, trừ khi còn chỗ khác đang gọi nó. Lần gọi tốt kế tiếp cũng xóa cảnh báo.

Riêng **9Router**, nút kiểm tra chỉ tải danh sách model nên chỉ xóa lỗi khóa và lỗi kết nối. Lỗi hết hạn mức hoặc sai model của từng model trong 9Router sẽ hết khi model đó trả lời lại hoặc khi bạn đổi model. Cảnh báo cần người xử lý tự tắt nếu 36 giờ không còn lượt gọi lỗi nào.

::: info Khách không thấy lỗi này
Lý do lỗi chỉ hiện trong app và trong [tin báo nhân viên](/admin/staff-alerts#tin-bao-loi). Khách trên Zalo chỉ nhận câu xin lỗi chung, hoặc được chuyển cho nhân viên.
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

### Model dự phòng cho agent {#model-du-phong-agent}

Dòng **Agent trả lời: model dự phòng** dùng chung cho mọi agent chạy trong app. Agent luôn thử model riêng của mình trước, lỗi thì model dự phòng trả lời ngay trong lượt đó, với cùng hướng dẫn và công cụ. Mặc định không có model dự phòng.

- Chọn nhà cung cấp **khác** với model của agent. Trùng nhà cung cấp thì app bỏ qua, vì hết tiền hay sai khóa là lỗi của cả nhà cung cấp.
- Chọn model dùng được công cụ. Cách viết câu trả lời có thể khác đôi chút, nên [chat thử](/admin/agents) trước.
- Chi phí tính theo model thật sự trả lời, xem ở [Nhật ký chi phí](/usage/cost-logs).

### Khi nào cần đổi ở nơi khác?

- **Agent chạy trong app** có thể dùng model riêng trong hộp sửa agent. Kiểm tra mục đó nếu đã đổi mặc định nhưng bot vẫn dùng model cũ.
- **Agent còn chạy Langflow** dùng model nằm trong flow, app không đổi được nữa. [Chuyển agent sang gọi thẳng AI](/admin/agents#chuyen-agent-khoi-langflow) rồi chọn model.
- Các bước phụ như phân tích và tóm tắt có cấu hình riêng. Tắt công tắc Agents AI không đồng nghĩa với việc dừng tất cả tác vụ dùng AI.

## 3. Chọn cách phân tích hội thoại

Vào **Cài đặt → AI & phân tích → Phân tích**. **Bật chế độ Batch** để gộp nhiều hội thoại trong một lần gọi. Có thể chọn 3, 5, 10, 15, 20 hoặc 30 cuộc chat rồi bấm **Lưu cài đặt**.

Gộp có thể giảm số lần lặp lại hướng dẫn nhưng cũng làm tăng lượng nội dung mỗi lần gọi. Với hội thoại dài, thử một nhóm nhỏ và so từng [kết quả](/usage/results) với tin gốc. Đối chiếu [Nhật ký chi phí](/usage/cost-logs) trên cùng phạm vi trước khi áp dụng cho toàn bộ lịch chạy. Không có mức tiết kiệm cố định.
