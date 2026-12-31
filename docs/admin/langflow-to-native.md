# Chuyển agent từ Langflow sang native

Agent **native** gọi thẳng model của công ty và công cụ của CQA, không cần máy chủ Langflow. Hai cách chạy dùng chung công cụ MCP, quyền theo người nhắn và cách nhận ra nhân viên hay khách, nên chuyển từng agent một được. Giữ Langflow chạy tới khi agent cuối cùng đã chuyển và ổn định: đó là đường quay lại.

Thứ tự nên làm: **Trợ lý nội bộ** trước, chạy vài ngày, rồi tới agent trả lời khách trên một kênh, sau cùng là các kênh còn lại.

## 1. Lập danh sách

1. Mở **Agents AI → Agent chuyên môn**, lọc **Nơi chạy** là **Langflow**. Danh sách gồm cả agent bán hàng nếu bạn có quyền xem agent bán hàng, và cả agent đang tắt.
2. Mở từng agent và ghi lại ba thứ:
   - **System prompt** có trống không. Nếu trống thì xem **Giọng chung** của Bộ điều phối chứa agent: có Giọng chung thì agent đang chạy bằng Giọng chung, không có thì đang dùng prompt nằm trong flow Langflow.
   - **Chạy trên**: có mã flow riêng không. Không có thì agent dùng flow ở **AI Engines → Chatbot & Langflow** (flow nội bộ cho nhân viên, flow khách cho khách và nhóm). Khách chưa xác thực luôn dùng flow khách ở **AI Engines**, kể cả khi agent có flow riêng.
   - **Công cụ → Trình duyệt MCP**: có đang bật không. Mục này chỉ Owner và Admin thấy.

## 2. Chuẩn bị

| Kiểm tra | Ở đâu | Vì sao |
| --- | --- | --- |
| Khóa API của nhà cung cấp AI | **Cài đặt → Cấu hình AI**, Owner nhập | Agent native trả lời bằng khóa này, không dùng khóa nằm trong Langflow. Chi phí cũng tính vào khóa này. |
| Token cho bot khách và bot nhân viên | **AI Engines → Cloudify ERP** | Agent native vẫn cần hai token này. Thiếu token thì agent vẫn nói chuyện nhưng không tra được dữ liệu. |
| Prompt trong flow | Mở flow trên Langflow, node **Agent**. Ô prompt trỏ tới `SYSTEM_PROMPT` thì xem ở biến toàn cục của Langflow | Chỉ cần với agent để trống system prompt và Bộ điều phối không có Giọng chung. Chép nguyên văn ra trước khi đổi. |
| Công cụ gắn thêm trong flow | Các node nối vào **Tools** của node Agent, và bước tìm tài liệu đứng trước nó | Native chỉ có công cụ chọn trong **Agents AI**. Công cụ hoặc bước nào chỉ có trong flow thì mất khi chuyển. |
| Trí nhớ chat | Biến `CHAT_MEMORY_ENABLED` trên máy chủ không đặt là `false` | Trên Zalo OA, agent native đọc hội thoại trước đó từ trí nhớ chat. |

## 3. Chuyển Trợ lý nội bộ

Chọn lúc ít người nhắn bot. Cần quyền **AI Agents · Sửa**.

1. Mở **Agents AI → Trợ lý nội bộ**, chưa sửa gì, bấm **Lưu** một lần. Việc này tạo một phiên bản đầy đủ để quay lại: phiên bản lưu trước 25/12/2026 chỉ giữ tên, mô tả và prompt.
2. Mục **System prompt**: nếu đang trống, dán prompt vừa chép từ flow. Đang chạy bằng Giọng chung thì viết một câu ngắn về vai trò của agent, đừng dán prompt trong flow. Agent native không lưu được khi thiếu prompt.
3. Mục **Chạy trên**: chọn **Gọi thẳng AI (native)**, rồi chọn nhà cung cấp và model. Nên chọn model trả lời nhanh: một lượt trên Zalo OA tối đa 2 phút, trên Zalo cá nhân cả lượt chỉ có 45 giây.
4. Bấm **Lưu**. Tin nhắn kế tiếp đã chạy theo cách mới, trên mọi kênh dùng agent này.
5. Nếu agent có dùng trình duyệt: đổi cách chạy làm quyền trình duyệt tự tắt. Mở lại agent, vào **Công cụ → Trình duyệt MCP** và bật lại (Owner hoặc Admin).

### Kiểm tra ngay

1. **AI Engines → Chatbot & Langflow**, thẻ **Sức khoẻ AI chatbot Zalo**, bấm **Kiểm tra lại**: kênh có agent nội bộ hiện dòng **Model trả lời nhân viên** đạt và ghi đúng nhà cung cấp, model. Đạt ở đây nghĩa là đã có khóa, chưa gọi thử model.
2. Nhắn riêng cho bot trên Zalo bằng tài khoản nhân viên đã liên kết, lần lượt:
   - Một câu tra tồn kho hoặc đơn hàng, rồi so số liệu với ERP.
   - Một câu nối tiếp ("còn màu đen thì sao") để chắc bot nhớ câu trước.
   - Một câu hỏi tài liệu nội bộ.
   - Giao một việc thử và báo xong, nếu agent có nhóm công cụ **Việc nội bộ**.
   - Một câu ngoài quyền của nhân viên đó. Bot phải từ chối.
3. **Agents AI → Phiên agent**: lượt vừa rồi ghi **Native** và liệt kê công cụ đã gọi. Agent có **Tra cứu SePay** thì lượt chat riêng của nhân viên không được ghi ở đây.

Vài ngày sau, xem lại **Phiên agent** (lượt lỗi) và **Nhật ký chi phí** theo agent trước khi chuyển tiếp.

## 4. Chuyển agent trả lời khách

Đừng sửa thẳng agent đang trả lời mọi khách. Thử trên bản sao trước:

1. **Tạo agent** mới cho khách, chạy native. Chép đủ từ agent cũ: prompt, mô tả, công cụ, nhãn tài liệu, **Hướng dẫn theo chủ đề**, lựa chọn để quy tắc nằm sẵn trong prompt và **Số lần gọi công cụ tối đa**.
2. Tạo một **Bộ điều phối** mới, thêm agent đó, chưa gắn kênh nào. Chép **Giọng chung**, **Prompt điều phối**, agent mặc định, **Giữ agent trong cuộc chat** và lựa chọn không cho chuyển lượt từ bộ cũ. Bộ cũ có agent nội bộ hoặc nhiều agent cho khách thì thêm cho đủ, nếu không bot sẽ im lặng với người thiếu agent.
3. Bấm **Thử** trên thẻ của bộ mới, bật **Cho agent trả lời thử**, chọn một khách mẫu và hỏi 15 đến 20 câu khách hay hỏi. Chat thử không gửi gì cho khách và không ghi dữ liệu.
   - Chat thử chỉ tra được tài liệu, sản phẩm và tồn kho. Phần tồn kho cần chọn khách mẫu, chỉ Owner và Admin làm được.
   - Hỏi cùng câu ở bộ cũ để so chỉ được khi công ty đã lưu khóa và flow Langflow riêng ở **AI Engines**.
   - Đơn hàng, công nợ và giỏ hàng phải thử bằng một tài khoản Zalo khách thử, sau khi gán kênh ở bước 4.
4. Vào tab **Kênh**, gán bộ mới cho **một** kênh ít khách. Theo dõi vài ngày.
5. Ổn thì gán cho các kênh còn lại, hoặc bấm **Đặt làm mặc định** trên bộ mới. Nút này chỉ đổi các kênh đang theo bộ mặc định. Kênh đã gán riêng bộ khác thì đổi tay ở tab **Kênh**.

Agent bán hàng nằm trong Bộ điều phối bán hàng, không gắn kênh. Đổi cách chạy ngay trên agent, từng agent một, lúc ít nhiệm vụ đang mở.

::: warning Mọi nhóm Zalo OA
Trên Langflow, cả nhóm dùng chung một cuộc hội thoại. Trên native, bot chỉ nhớ tin của chính người đang hỏi và câu bot đã trả lời họ. Nhóm bật **Trợ lý nhóm** thì tin mới của người khác được đọc đúng một lần, ở lượt bot được gọi. Khách hỏi nối tiếp câu của người khác trong nhóm có thể phải nhắc lại. Hãy chuyển các kênh này sau cùng. Nhóm trên Zalo cá nhân không bị khác biệt này.
:::

## 5. Quay lại Langflow

Làm được bất cứ lúc nào khi máy chủ Langflow còn chạy:

- **Agent sửa trực tiếp**: mở agent, vào **Lịch sử phiên bản**, đưa bản trước khi chuyển vào bản soạn rồi **Lưu**. Cách chạy, flow, prompt và công cụ trở lại như cũ. Bản nào chỉ có tên, mô tả và prompt thì tự chọn lại **Langflow** và mã flow ở mục **Chạy trên**. Sau đó kiểm tra lại quyền trình duyệt.
- **Kênh đã gán bộ mới**: vào tab **Kênh**, chọn lại Bộ điều phối cũ.
- **Đã đặt bộ mới làm mặc định**: bấm **Đặt làm mặc định** trên bộ cũ.

Tin nhắn kế tiếp chạy theo cách cũ. Flow không biết các câu đã hỏi trong lúc chạy native.

## Khác biệt nên biết

- Agent nội bộ chạy native nhận được [việc giao trên app](./agent-tasks.md) và đổi được trạng thái việc khi [báo tiến độ trong nhóm nội bộ](./dong-nghiep.md). Agent Langflow chỉ ghi chú.
- Một lượt native tối đa 2 phút trên Zalo OA, 45 giây trên Zalo cá nhân, và 8 lần gọi công cụ. Đổi số lần ở mục **Chạy trên** nếu agent hay phải tra nhiều bước.
- Trên Zalo cá nhân, phiên đang chat dở lúc chuyển bắt đầu trí nhớ hỏi đáp mới. Tin gần đây vẫn có trong ngữ cảnh.
- Model của agent native không tự đổi sang nhà cung cấp dự phòng khi lỗi.

## Trước khi tắt máy chủ Langflow

Chỉ tắt khi bộ lọc **Nơi chạy: Langflow** không còn agent nào, kể cả agent bán hàng và agent đang tắt mà sau này có thể bật lại, và mọi thứ đã chạy ổn một thời gian.

Xóa URL và mã flow ở **AI Engines → Chatbot & Langflow** trước khi tắt, và xóa `LANGFLOW_API_URL`, `LANGFLOW_FLOW_ID`, `LANGFLOW_PUBLIC_FLOW_ID` trên máy chủ nếu có đặt (để trống ở AI Engines thì CQA lấy ba biến này). Nếu để lại, agent mới của công ty chưa lưu khóa AI vẫn bắt đầu ở Langflow.

Giữ nguyên hai token ở **AI Engines → Cloudify ERP**: agent native cũng dùng chúng. Một số biến trên máy chủ mang tên Langflow nhưng phục vụ việc khác:

| Biến | Còn dùng cho | Trước khi xóa |
| --- | --- | --- |
| `LANGFLOW_API_URL`, `LANGFLOW_FLOW_ID`, `LANGFLOW_PUBLIC_FLOW_ID` | Chỉ các flow | Không còn agent Langflow |
| `LANGFLOW_API_KEY` | Các flow, và làm khóa OpenAI thay thế cho tác vụ AI khi nhà cung cấp mặc định là OpenAI mà công ty chưa lưu khóa | Lưu khóa OpenAI ở **Cài đặt → Cấu hình AI** |
| `LANGFLOW_EMBEDDING_API_KEY` | Tạo vector cho tài liệu chatbot, kho Google Drive và trí nhớ chat, khi không có `CHAT_MEMORY_EMBEDDING_API_KEY` và công ty chưa lưu khóa OpenAI | Đặt `CHAT_MEMORY_EMBEDDING_API_KEY` (hoặc `OPENAI_API_KEY`), giữ nguyên model đang dùng |
| `LANGFLOW_EMBEDDING_MODEL`, `LANGFLOW_EMBEDDING_BASE_URL` | Bản ghi hội thoại thô trong Astra, mặc định tắt | `ASTRA_RAW_CHAT_HISTORY_WRITE` không bật |

Sau khi tắt, mục **Chatbot & Langflow** ở **AI Engines** và phần **Chatbot Langflow** ở **Agents AI → Model tác vụ** vẫn hiện và báo chưa cấu hình, hoặc không kết nối được nếu còn để lại URL. Bot native không bị ảnh hưởng.
