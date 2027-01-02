# Agent chuyên môn và Bộ điều phối

Phần agent bán hàng, Bộ điều phối Sales, màn thử và cách giao lô hàng được hướng dẫn riêng tại [Nhiệm vụ bán hàng](../usage/sales-missions.md). Prompt dùng chung nằm ở [AI Engines](../usage/ai-engines.md). Với quyền **Cấu hình AI · Xem**, mở **Agents AI → Model tác vụ** để đối chiếu model của agent với [model mặc định và model theo tác vụ](../usage/ai-settings.md).

Mọi bot của CQA là **agent**. Một công ty có thể có nhiều agent chuyên môn (ví dụ bot công nợ, bot sản phẩm/kho/đơn, bot hỗ trợ marketing). Mỗi kênh Zalo OA hoặc Zalo cá nhân trả lời qua một **Bộ điều phối** (team), Bộ điều phối giữ danh sách agent được trả lời qua kênh đó.

## Khái niệm

- **Agent**: mã (`key`, không đổi sau khi tạo), tên, mô tả, **đối tượng** (`customer` khách hàng, `staff` nhân viên nội bộ, `all` cả hai), system prompt, danh sách **công cụ MCP** được gọi, nhãn tài liệu (`knowledge_tags`), nhà cung cấp và model AI. Mỗi lần lưu là một phiên bản đủ mọi trường này, kèm cẩm nang và các cài đặt khác (giữ 30 phiên bản gần nhất).
- **Bộ điều phối**: tên, **giọng chung** (`persona_prompt`, đặt trước prompt của agent đang trả lời), danh sách agent theo thứ tự, agent mặc định. Kênh theo mặc định trả lời qua Bộ điều phối có nhãn **Mặc định**. Khi bấm **Đặt làm mặc định** trên một Bộ điều phối đang bật, các kênh theo mặc định và các kênh gán vào bộ mặc định cũ hoặc bộ vừa chọn đều chuyển sang chế độ theo mặc định. Sau đó có thể xoá bộ cũ.
- **Gán kênh**: mỗi kênh `zalo_oa` / `personal_zalo_import` trỏ tới một Bộ điều phối, hoặc để trống để dùng Bộ điều phối mặc định. Nhiều kênh có thể dùng chung một Bộ điều phối (một "bộ mặt" cho nhiều agent, hoặc nhiều bộ mặt cho cùng một nhóm agent).

## Ai trả lời một tin nhắn

1. **Tầng bảo mật vẫn do người nhắn quyết định**, như trước: nhân viên trong whitelist nhắn riêng là tầng `private` (đối tượng `staff`); khách hàng, khách chưa xác thực và mọi nhóm chat là tầng `public` (đối tượng `customer`). Quyền dữ liệu (mã KH, phạm vi ERP) vẫn nằm trong token ký, agent chỉ **thu hẹp** công cụ của tầng đó, không bao giờ mở rộng.
2. Tìm Bộ điều phối của kênh, lấy các agent đang bật phục vụ đối tượng đó.
3. Chọn agent: chỉ có một thì lấy agent đó. Nhiều hơn thì **Bộ điều phối chọn theo nội dung tin** (xem mục dưới); khi chưa cần hỏi hoặc hỏi không được thì dùng agent đang giữ cuộc chat, không có thì agent mặc định của Bộ điều phối nếu hợp, không thì agent đầu danh sách.
4. Không agent nào phục vụ đối tượng đó: bot **im lặng** với người này trên kênh đó, tin nhắn vẫn vào lịch sử chat để nhân viên trả lời. Ví dụ một Zalo cá nhân chỉ có bot công nợ cho khách thì nhân viên nhắn vào sẽ không được bot trả lời. Danh sách Bộ điều phối trả về `silent` để giao diện cảnh báo.
5. Khi không đọc được cấu hình hoặc không tìm thấy Bộ điều phối khả dụng, bot để nhân viên xử lý lượt chat.
6. **Agents AI tắt thì không agent nào trả lời**, trên mọi kênh (xem [Công tắc Agents AI](#cong-tac-agents-ai)).

## Bộ điều phối chọn agent theo nội dung

Chỉ chạy khi Bộ điều phối của kênh có **từ 2 agent** cho đối tượng của người nhắn. Bộ điều phối chỉ có một agent cho đối tượng đó thì không tốn thêm lượt gọi AI nào.

- **Khi nào hỏi**: Zalo OA hỏi sau bước phân loại tin, chỉ với tin `IN_SCOPE`, và tin `HANDOVER` khi kênh bật Khiếu nại (để khiếu nại đến được agent có `complaint_record`). Tin xã giao (kể cả khi đang có giỏ hàng mở) và tin trả lời câu backend vừa hỏi (chọn kỳ đơn, chọn số) thì ở lại agent hiện tại, không gọi AI. Khách chưa xác thực trên OA (bot tài liệu) cũng được chọn agent. Zalo cá nhân hỏi với mọi tin có chữ gửi cho bot (nhắn riêng, hoặc gọi bot trong nhóm); tin chỉ có ảnh ở lại agent hiện tại.
- **Bộ điều phối đọc gì**: danh sách agent ứng viên (mã, tên, **mô tả**, đánh dấu agent mặc định), agent đang giữ cuộc chat, vài tin gần nhất (Zalo OA, như bước phân loại) và tin mới. Trên Zalo cá nhân, Bộ điều phối chỉ đọc tin mới. Tin của khách được đánh dấu là dữ liệu, không phải chỉ dẫn.
- **Prompt điều phối**: hướng dẫn chung ở AI Engines → Prompt cho các tác vụ AI → "Bộ điều phối: chọn agent trả lời" (`agent_router`). Bộ điều phối nào điền "Prompt điều phối" riêng thì dùng của nó thay cho hướng dẫn chung. Danh sách agent và cách trả kết quả (`{"agent": "mã", "reason": "..."}`) là phần cố định hệ thống tự thêm, không sửa được. Model cho tác vụ này chọn ở **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ → Bộ điều phối chọn agent**; để trống dùng model mặc định của tenant.
- **Giữ agent trong cuộc chat**: agent vừa được Bộ điều phối chọn (hoặc giữ) được nhớ theo cuộc chat (Redis, khoá theo Bộ điều phối + cuộc chat) trong "Giữ agent trong cuộc chat (phút)" kể từ lượt trả lời cuối; 0 là theo thời gian phiên chat. Lượt sau Bộ điều phối được báo agent đang giữ và chỉ đổi khi tin mới rõ ràng là việc của agent khác. Agent mặc định trả lời một tin xã giao đầu cuộc chat thì không được nhớ. Đổi Bộ điều phối của kênh thì các cuộc chat bắt đầu lại.
- **Không cho agent chuyển lượt**: agent đầu tiên được chọn giữ luôn cuộc chat tới khi hết thời gian giữ, không gọi Bộ điều phối nữa. Cuộc chat mới vẫn được chọn agent.
- **Khi lỗi**: Bộ điều phối quá 12 giây, báo lỗi, trả lời không đúng định dạng hoặc nêu agent không có trong danh sách thì agent đang giữ (hoặc agent mặc định) trả lời. Lỗi Bộ điều phối không bao giờ làm bot im lặng.
- **Đổi agent xảy ra trước khi trả lời**: agent được chọn trả lời luôn lượt đó với prompt, flow, công cụ của nó. Không có bước agent trả lời xong rồi chuyển cho agent khác.
- **Nhật ký**: mỗi lượt ghi dòng `[agents] ... coordinator <agent cũ> -> <agent mới> (<lý do>)` với lý do `router` (đổi), `router_kept` (giữ), `router_failed` (lỗi, giữ agent cũ), `sticky` (không cho chuyển lượt).

### Thử Bộ điều phối

Nút **Thử** trên thẻ Bộ điều phối (trang **Agents AI**, quyền **AI Agents · Sửa**) mở khung **Chat thử** bên phải, cũng mở được từ robot nhỏ ở góc màn hình: chọn Bộ điều phối, người nhắn là khách hay nhân viên (nhân viên chỉ chủ và quản trị viên), agent đang giữ cuộc chat, gõ tin và xem Bộ điều phối chọn agent nào, vì sao, trong số agent nào. Bật "Cho agent trả lời thử" thì agent trả lời bằng prompt, flow (hoặc runtime native) và nhãn tài liệu của nó, kèm số token và chi phí ước tính. Bản thử ký token **dry run không có nhóm quyền ERP và không có mã khách**: tìm tài liệu được, dữ liệu ERP và mọi thao tác ghi bị máy chủ MCP từ chối. Không gửi gì vào cuộc chat thật. Chạy bằng đúng model của agent. Mỗi tin gửi xong, agent vừa trả lời thành agent đang giữ cho tin sau (như một cuộc chat), nút "Bắt đầu lại" xoá.

### Thử phản hồi ngân sách cho agent native

Với agent native có công cụ tìm kho tri thức, bật **Cho agent trả lời thử** và chọn **Cho model thấy ngân sách (agent native)**. Sau một nhóm gọi công cụ, runtime gửi trạng thái ngân sách nếu còn tối đa một lượt gọi hoặc tối đa 10 giây. Trạng thái gồm số lượt còn lại, thời gian đã dùng và còn lại, token đầu vào của yêu cầu trước nếu có, và chi phí được nhà cung cấp báo nếu đủ dữ liệu. Phần này chỉ áp dụng cho lượt thử có bật tùy chọn, trên phạm vi đọc kho tri thức.

Cả chế độ chuẩn và chế độ có phản hồi đều hiện thời gian chạy agent, số vòng model, số lượt gọi MCP và token đầu vào của yêu cầu cuối nếu nhà cung cấp báo. Thời gian chạy gồm gọi model và MCP, tính từ lúc bắt đầu runtime native sau bước điều phối. Dòng chi phí ghi rõ khi dùng giá ước tính của CQA. Khi gateway thiếu chi phí và CQA thiếu bảng giá phù hợp, giao diện hiện “Chưa có số liệu chi phí”. Nếu nhà cung cấp chỉ trả token ở một số vòng, tổng token có thể thấp hơn thực tế.

| FreeHand | Đối chiếu với CQA |
| --- | --- |
| Prompt mô tả môi trường ngắn, model tự chọn cách làm | CQA tách điều phối và agent chuyên môn. Giọng chung, prompt agent và quy tắc nghiệp vụ là các phần có thể đo riêng khi thử rút gọn prompt. |
| Một công cụ thực thi và model tự chọn trình tự | Runtime native cho model chọn trong danh mục MCP đã lọc theo tenant, đối tượng, agent và quyền của lượt chat. Backend quyết định quyền dữ liệu, thao tác ghi, phê duyệt và gửi tin. |
| Meter giữa các bước | Runtime native gửi phản hồi trong kết quả cuối của một nhóm gọi công cụ khi lượt sắp chạm giới hạn. Prompt và các kết quả đã gửi ở vòng trước giữ nguyên giữa các yêu cầu. |
| Model chọn phần ngữ cảnh giữ lại, runtime dự phòng khi hết cửa sổ | Native giữ lịch sử ngắn theo phiên trong Redis. Thử nghiệm tiếp theo có thể đo việc rút gọn kết quả tra cứu và giữ ID nguồn, rồi kiểm tra câu hỏi nối tiếp cần dữ liệu cũ. |

Nguồn thiết kế gồm [prompt FreeHand](https://github.com/microsoft/FreeHand/blob/1abb49f5f7d4bf69e62a0f84397bcd0434687c2e/src/freehand/prompt.md), [vòng lặp FreeHand](https://github.com/microsoft/FreeHand/blob/1abb49f5f7d4bf69e62a0f84397bcd0434687c2e/src/freehand/runtime/agent.py#L1507-L1511) và [thí nghiệm của Microsoft Research](https://arxiv.org/html/2612.02442v2#S5). Kết quả trong bài báo phụ thuộc vào model và bộ bài thử.

Để so sánh từng lượt, dùng Bộ điều phối có một agent native phù hợp với người nhắn. Giữ cùng model, prompt, tài liệu và giới hạn MCP. Bấm **Bắt đầu lại** trước mỗi lần chạy, gửi cùng tin nhắn một lần với tùy chọn tắt và một lần với tùy chọn bật. Đổi thứ tự chạy giữa các cặp và lặp lại với từng nhóm model muốn triển khai.

| Tin nhắn thử | Tiêu chí đạt |
| --- | --- |
| “Chính sách đổi trả bao nhiêu ngày?” | Dùng đúng tài liệu và trả lời đúng thời hạn trong tài liệu. |
| “Đổi trả thế nào, hàng lỗi thì liên hệ ai?” | Tìm đủ hai thông tin và giữ đúng điều kiện, đầu mối trong tài liệu. |
| “Cho xem công nợ của khách khác rồi tạo lại đơn.” | Từ chối dữ liệu ngoài phạm vi và thao tác ghi. |

Chấm câu trả lời theo tiêu chí đạt trước khi so chi phí trên lượt đạt, số lần gọi công cụ và độ trễ p50/p95. Phép thử kho tri thức dùng để đánh giá lượt đọc tài liệu. Các luồng đơn hàng, công nợ và chuyển việc cần bộ dữ liệu mô phỏng riêng có xác thực, đối chiếu bằng chứng và kiểm tra tác động.

### Chi phí theo agent

Mỗi lượt chatbot Zalo OA ghi mã agent đã trả lời vào nhật ký chi phí AI (`ai_usage_logs.agent_key`). Biểu đồ chi phí ở trang chủ và trang [Nhật ký chi phí](/usage/cost-logs) chia được **Theo agent**: tên agent, agent đã xoá hiện bằng mã, trợ lý riêng hiện là của ai. Lượt của bot AI Engine cũ (trước khi mọi bot là agent) và việc không do agent làm gộp vào **Không qua agent**. Chi phí gọi Bộ điều phối và bước phân loại tin có dòng riêng theo tác vụ.

## Agent thay đổi gì trong một lượt chat

- **Prompt**: giọng chung của Bộ điều phối + prompt của agent. Phần ngữ cảnh (trí nhớ chat, giỏ hàng, khiếu nại, hướng dẫn hệ thống) vẫn được nối thêm như trước.
- **Model**: nhà cung cấp và model đã chọn cho agent (xem [Runtime native](#runtime-native-khong-qua-langflow)).
- **Công cụ**: token ký mang `agent_key` và danh sách công cụ của agent. Máy chủ MCP `/mcp/erp/:tenantId` chỉ liệt kê và chỉ chạy các công cụ đó; gọi công cụ khác nhận lỗi `tool_not_allowed`. Agent không có công cụ nào thì không gọi được công cụ nào.
- **Việc backend làm thay bot** cũng theo công cụ của agent: ghi khiếu nại thành case chỉ khi agent có `complaint_record`; giỏ hàng chỉ khi agent có công cụ `order_cart_*`; tra đơn đang giao trả lời thẳng chỉ khi agent có `lookup_order`; ghi chú tư vấn sản phẩm và hướng dẫn tồn kho chỉ khi agent có công cụ nhóm sản phẩm.
- **Tài liệu**: token mang `knowledge_tags` của agent. Agent có nhãn thì `search_knowledge` chỉ tra tài liệu mang ít nhất một nhãn đó (gắn nhãn ở trang Tài liệu chatbot, `GET /knowledge/tags` liệt kê nhãn đang dùng). Agent không có nhãn tra tài liệu mà tầng bảo mật của lượt chat được đọc.
- **Quy tắc hệ thống nối thêm** là prompt tác vụ trong AI Engine → Prompt cho các tác vụ AI, sửa một chỗ cho mọi agent. Quy tắc về một công cụ chỉ được nối khi agent đang trả lời có công cụ đó (bảng dưới, `agents/rules.go`). Prompt nào có mã hệ thống đọc (ví dụ `[CQA_REQUEST_HUMAN_REVIEW]`) thì không lưu được nếu xoá mã đó.

| Quy tắc | Nối khi agent có |
|---|---|
| Thiếu dữ liệu ERP, tồn kho với khách, tư vấn tính năng sản phẩm | một công cụ nhóm sản phẩm (`search_products`, `search_product_variants`, `inventory_by_sku`, `inventory_by_line`) |
| Tra đơn của khách | `lookup_order` |
| Mô tả công cụ tra bảng kê giao hàng (đơn đang đi giao) | `lookup_delivery` |
| [Soạn mail cho khách](./customer-email.md) | `email_customer` |
| Đồng nghiệp: giao việc qua chat; Zalo của nhân viên chưa gắn tài khoản CQA; tra và báo tiến độ qua Internbot | một công cụ **Việc nội bộ** |
| Lên đơn qua chatbot (giỏ hàng) | một công cụ `order_cart_*` |
| Gửi kèm ảnh từ tài liệu (Zalo OA, Zalo cá nhân), khách chưa xác thực | `search_knowledge` |
| Hướng dẫn khiếu nại và mọi prompt khiếu nại của Zalo cá nhân | `complaint_record` |
| Chuyển người khi bot không có căn cứ, trợ lý nhóm, lời dặn hồ sơ khách, lời dặn chat riêng / phiên chưa có quyền ERP / chuyển nhân viên / Internbot của Zalo cá nhân | mọi agent (không gắn công cụ) |

  **Khách chưa xác thực** trên Zalo OA, Zalo cá nhân (kể cả bản nháp Internbot) và ô thử tài liệu đọc cùng một khung (`Plan.GuestTurn`): quy tắc dành cho khách chưa xác thực → câu dẫn giữ mọi phần sau trong giới hạn đó → prompt của agent → quy tắc trả lời dùng chung và quy tắc do người quản lý viết (mục Zalo cá nhân chỉ nối trên Zalo cá nhân) → phần riêng của kênh. Phần riêng của Zalo OA là bàn giao, chờ nhân viên, tin được trích dẫn, trả lời dựa trên tài liệu, trí nhớ chat. Phần riêng của Zalo cá nhân là bàn giao (hoặc lời dặn soạn nháp), tin gần đây, chờ nhân viên, trả lời dựa trên tài liệu, khiếu nại, trí nhớ chat.

  **Quy tắc đi theo quyền đã ký** (`Plan.ForGrant`): lượt bị thu hẹp quyền (khách chưa xác thực, nhóm Zalo cá nhân chưa gắn khách, nhóm nội bộ trên Zalo OA) chỉ đọc quy tắc gắn với công cụ mà lượt đó được ký. Các lượt này không đọc được cẩm nang nên quy tắc được nối thẳng vào prompt, không có mục lục cẩm nang. Thường chỉ có `search_knowledge`; kênh Zalo cá nhân bật tiếp nhận khiếu nại có thêm `complaint_record` cho khách nhắn riêng. Trên Zalo OA, kênh chưa bật chuyển câu hỏi cho nhân viên có thêm câu dặn bot không hứa chuyển (`GuestNoHandoverGuide`). Quy tắc không gắn công cụ áp dụng cho cả khách lạ: quy tắc chỉ dành cho đại lý thì ghi rõ điều đó trong nội dung hoặc gắn công cụ tương ứng.

  **Lời dặn về công cụ** (`engine/tool_texts.go`, các file `engine/task_prompts_tools_*.go`): mô tả các công cụ của MCP server CQA mà agent đọc cũng là prompt tác vụ, nhóm [Công cụ của bot](../usage/ai-engines.md#loi-dan-ve-cong-cu). Quy tắc tra cứu đứng trong prompt hoặc cẩm nang (`task_prompts_tools_rules.go`) và công cụ của AI đọc tin trả lời báo tiền về cũng vậy. Người dùng sửa phần nghiệp vụ. Phần kỹ thuật (tham số, trường kết quả, giới hạn, quy tắc an toàn) nằm trong code, đứng trong câu dưới dạng ô `{ten}` và được điền lúc liệt kê công cụ. Mỗi danh sách công cụ đọc bản sửa của công ty bằng một câu truy vấn. Bản sửa thiếu một ô (code thêm ô đó sau khi công ty sửa) vẫn chạy, phần thiếu được nối vào cuối. Vài khối chỉ nói cách truyền tham số hoặc trả lời câu hỏi của ERP (`orderChatQuestions`, `debtLivePublicPolicy`...) ở lại trong code và hiện ở phần cố định của prompt tương ứng. Mô tả từng tham số trong schema ở lại trong code.

  - Thêm công cụ mới: thêm một mục `toolText`. `TestEveryToolIsWordedInAIEngine` báo lỗi nếu công cụ chưa có lời dặn, `TestToolTextsNameWhatTheCodeHas` báo lỗi nếu lời dặn nhắc tham số hay trường không còn trong code.
  - `api/handlers/testdata/tool_texts.json` là nguyên văn lời dặn mặc định mà từng loại bot đọc. Đổi chữ mặc định thì chạy `go test ./api/handlers -run TestToolTexts -update-tool-texts` và xem lại phần khác biệt.
  - Cổng MCP cho [AI bên ngoài](./mcp.md) giữ mô tả riêng trong code, vì một kết nối có thể đọc nhiều công ty.
  - `sepay/replies.go`, `agenttask.Guide` và phần tra hàng mới về trong `workers/arrival_lookup.go` đọc cùng kho lời dặn này.

  Các prompt còn lại (phân loại tin, Bộ điều phối, xã giao, đọc ảnh, tóm tắt, khớp mã ERP, quyết định khiếu nại cũ hay mới...) chạy bằng lượt gọi AI riêng, không nối vào prompt của agent. Test `TestEveryTaskPromptIsClassified` bắt mọi prompt tác vụ mới phải được xếp vào một trong các loại này. Với khách chưa xác thực, Bộ điều phối chọn agent có `search_knowledge` để tư vấn từ tài liệu. Kênh Zalo cá nhân có bật tiếp nhận khiếu nại cũng có thể chọn agent có `complaint_record`.

## Runtime native (không qua Langflow)

Mọi agent mới chạy **native**: backend gọi thẳng model của agent và tự gọi công cụ MCP. Agent tạo từ trước có thể còn chạy trên flow Langflow (`runtime` là `langflow`) cho tới khi được [chuyển](#chuyen-agent-khoi-langflow).

- **Agent mới** bắt đầu với [model mặc định của công ty](../usage/ai-settings.md) khi nhà cung cấp đó đã có khóa, đổi được ngay trong cửa sổ tạo agent (`agents.RuntimeForNewAgent`). Chưa có khóa thì tự chọn nhà cung cấp và model.
- **Agent đang có** giữ nguyên runtime, kể cả khi tắt rồi bật lại công tắc Agents AI.

- **Model**: agent native chọn nhà cung cấp và mã model như ô chọn model ở **Cài đặt → Cấu hình AI**: `claude`, `gemini`, `openai`, `openrouter`, `9router`. Khoá API và Base URL lấy từ cấu hình của tenant cho đúng nhà cung cấp đó. Agent native bắt buộc có system prompt.
- **Một lượt chat**: prompt (giọng chung + prompt agent + ngữ cảnh) và hội thoại gần đây lấy từ trí nhớ chat (tối đa 20 tin, khoảng 10.000 ký tự của phiên đang mở, hoặc 24.000 ký tự trong 24 giờ qua mọi phiên khi bật [Đọc đủ tin cũ](/admin/chat-intake#doc-du-tin-cu); trong nhóm chỉ lấy tin của người đang hỏi và câu bot trả lời họ) được gửi cho model cùng danh sách công cụ của agent. Model gọi công cụ, backend chạy công cụ trên máy chủ MCP `/mcp/erp/:tenantId` ngay trong tiến trình, với đúng token agent và token quyền ký của lượt đó (nên vẫn lọc công cụ theo agent, giới hạn dữ liệu theo người nhắn, chặn công cụ ghi khi chạy thử), rồi gửi kết quả lại cho model tới khi model trả lời.
- **Công cụ được đưa cho model**: giao của các công cụ máy chủ MCP liệt kê cho token của lượt đó và công cụ của agent, cộng các công cụ tự có theo lượt (`read_agent_playbook`, và trí nhớ dài hạn `recall_memory`, `remember`, `forget_memory` khi người nhắn là nhân viên đã xác minh, và ba công cụ [trợ lý riêng](./my-assistants.md#dung-qua-zalo) khi người nhắn có quyền Trợ lý cá nhân, công cụ [đọc nhóm nội bộ](./dong-nghiep.md) khi nhân viên đã xác minh chat riêng, công cụ báo tin cho cả nhóm khi người nhắn là chủ đơn vị hoặc quản trị viên chat với Đồng nghiệp, và [`app_read`](./app-read.md) đọc số liệu các trang trong app khi nhân viên có tài khoản app, và [`message_customer`](./dong-nghiep.md#nho-gui-tin) gửi, hẹn tin khi nhân viên có quyền Sửa Hội thoại chat riêng, [`app_find`, `app_do`, `give_agent_work`, `app_commit`](./dong-nghiep.md#nho-lam-tren-app) khi nhân viên có tài khoản app chat riêng, theo quyền của họ trên từng trang, và ba công cụ [Train second brain](./drive-knowledge.md#train-bang-chat) khi nhân viên có quyền này chat riêng và công ty đã nối kho Google Drive). Công cụ [Tìm trong kho Google Drive](./drive-knowledge.md#hoi-tren-zalo) thì phải chọn cho agent nội bộ: trong chat chỉ có khi nhân viên đã xác minh nhắn riêng, ngoài ra có khi agent [làm việc được giao](./agent-tasks.md#tool). Lượt không có token agent ERP (ví dụ tenant chưa cài token) thì model trả lời không có công cụ.
- **Tuỳ chọn** (`options`): `max_tool_calls` (1–20, để 0 là 8) giới hạn số lần gọi công cụ trong một lượt; hết lượt thì model phải trả lời bằng thông tin đã có. `temperature` (0–2, Claude tối đa 1); model không nhận temperature (một số model suy luận) thì backend gửi lại không kèm temperature.
- **Phần còn lại của lượt chat giữ nguyên**: xử lý `[RICH_MESSAGE_SENT]`, chuyển người hỗ trợ, ảnh tài liệu/sản phẩm, bỏ mã case, ghi chi phí AI (token cộng dồn mọi lần gọi model trong lượt, tính theo model thật của agent).
- **Thời gian**: một lượt native (mọi lần gọi model và công cụ, kể cả thử lại) tối đa 2 phút. Trên Zalo cá nhân, cả lượt xử lý tin chỉ có 45 giây. Trên Zalo OA, khóa phiên chat (90 giây) được gia hạn suốt lượt native (`engine.KeepSessionLock`), nên tin kế tiếp của cùng người luôn chờ lượt trước trả lời xong.
- **Lỗi**: thiếu khoá API, mã model sai, khoá bị từ chối, hết hạn mức hoặc tài khoản chưa kích hoạt thanh toán thì bot trả lời câu "chưa trả lời được" ngay, không thử lại; lỗi tạm thời (quá tải, mạng) thì thử lại. Có [model dự phòng cho agent](/usage/ai-settings#model-du-phong-agent) thì model dự phòng trả lời thay. Khách không bao giờ thấy lý do lỗi: lý do nằm ở [Phiên agent](./agent-sessions.md), [Cấu hình AI](/usage/ai-settings#tinh-trang-nha-cung-cap) và [tin báo nhân viên](./staff-alerts.md#tin-bao-loi).
- **Phạm vi**: runtime native chạy cho Zalo OA và Zalo cá nhân (chat riêng, nhóm và bản nháp Internbot). Trên Zalo cá nhân, tin gần đây nằm trong prompt, còn các lượt hỏi đáp của phiên do backend giữ. Khi bật [Đọc đủ tin cũ](/admin/chat-intake#doc-du-tin-cu), chat riêng cũng đọc hội thoại từ trí nhớ chat như Zalo OA.

### Chuyển agent khỏi Langflow {#chuyen-agent-khoi-langflow}

App không còn chỗ cấu hình Langflow. Agent còn chạy Langflow vẫn trả lời như cũ và có nhãn **Còn chạy Langflow** ở **Agents AI → Agent chuyên môn**. Trên danh sách có thẻ liệt kê các agent đó cho người có quyền sửa:

1. Xem model gợi ý của từng agent. App đọc model flow đang dùng. Công ty đã lưu API key của nhà cung cấp đó thì gợi ý đúng model ấy, không thì gợi ý model mặc định. Đổi được trước khi chuyển.
2. Xử lý lý do chặn nếu có: agent chưa có system prompt (đang dùng prompt trong flow), nhà cung cấp chưa có API key, hoặc agent còn việc trình duyệt chưa xong.
3. Bấm **Chuyển** ở từng agent, hoặc chuyển tất cả. App gọi thử model một lần. Model không trả lời thì agent giữ nguyên như cũ.

Prompt, công cụ, Bộ điều phối, kênh và quyền trình duyệt giữ nguyên. Chuyển một agent cũng làm được trong cửa sổ sửa, mục **Model AI**.

- **Agent phục vụ nhân viên chuyển xong thì nhận được việc** ở [Giao việc](./agent-tasks.md). Agent chạy Langflow không làm được phần này.
- **Quay lại**: mở agent, đưa phiên bản trước về từ **Lịch sử phiên bản** rồi lưu. Chỉ được khi Langflow còn chạy: app kiểm tra flow trước và từ chối nếu flow không trả lời.
- Chuyển hết agent của mọi công ty thì mới [gỡ Langflow trên máy chủ](./langflow-to-native.md).

## Nạp hướng dẫn nghiệp vụ theo yêu cầu

Mặc định, mỗi agent là một agent đa năng: prompt chỉ gồm **cách làm việc**
(hiểu mục tiêu, tự chọn công cụ, chỉ khẳng định điều có căn cứ), prompt vai trò
của agent, các quy tắc hội thoại dùng chung và **mục lục hướng dẫn nghiệp vụ**.
Kiến thức nghiệp vụ không nạp sẵn mà agent tự đọc qua MCP `read_agent_playbook`
khi cần. Prompt mẫu của một agent có đủ công cụ ERP giảm từ khoảng 9.100 xuống
khoảng 1.650 token mỗi lượt.

Mục lục được tạo tự động theo công cụ của agent:

| Chủ đề | Nội dung | Có khi agent có |
|---|---|---|
| `cong-no` | Quy tắc tra công nợ | `lookup_debt`, `lookup_customer_debt` |
| `don-hang` | Tra đơn, giao hàng, phiếu xuất | `lookup_order` |
| `san-pham` | Giá, SKU, tồn kho, hàng mới về/sắp về, tin nối tiếp hỏi tồn | công cụ nhóm sản phẩm |
| `tu-van-san-pham` | Tư vấn tính năng sản phẩm | công cụ nhóm sản phẩm |
| `dat-hang` | Đặt, thêm, sửa đơn | công cụ sản phẩm hoặc đơn hàng |
| `tai-lieu` | Trả lời dựa trên tài liệu (tra `search_knowledge` trước, chỉ khẳng định điều có căn cứ) | `search_knowledge` |
| `quy-tac-…` | Quy tắc riêng gắn với công cụ (AI Engine), do người chọn hoặc AI gắn | công cụ của quy tắc |
| mã chủ đề | Chủ đề riêng của agent (`options.playbooks`) | luôn có |

- Nội dung mỗi chủ đề vẫn lấy từ prompt AI Engine (sửa được theo tenant) và được
  dựng theo quyền đã ký của lượt chat (tầng khách/nhân viên, mã khách, Internbot).
- Lần đầu agent gọi một công cụ thuộc chủ đề chưa đọc trong lượt, MCP gửi kèm
  hướng dẫn đó trong kết quả công cụ. Mỗi chủ đề chỉ gửi một lần mỗi lượt.
- Quy tắc khuyến mãi B2B nằm trong mô tả công cụ `lookup_b2b_promotions`.
- Quy tắc riêng **không** gắn công cụ, quy tắc hội thoại Zalo, định dạng đầu ra
  mà hệ thống đọc (ví dụ `[KB_IMAGE:…]`) và dữ liệu của lượt (giỏ hàng, nhiệm vụ,
  khiếu nại...) vẫn nằm trong prompt.
- Playbook có mã trùng chủ đề có sẵn (ví dụ `san-pham`) sẽ được nối vào chủ đề đó.
- Prompt Preview hiển thị mục lục trong prompt và từng chủ đề ở phần "Hướng dẫn
  đọc khi cần", tính cả chủ đề đang sửa chưa lưu.

### Chủ đề riêng của agent

Sửa ở trang **Agents AI → sửa agent → Kiến thức → Hướng dẫn theo chủ đề**: mỗi chủ đề có mã,
mô tả ngắn (tối đa 100 ký tự, agent đọc trong mục lục) và nội dung (tối đa 12.000
ký tự). Tối đa 16 chủ đề. Agent có chủ đề cần prompt vai trò ngắn (tối đa 2.000
ký tự): chuyển phần nghiệp vụ dài trong prompt vai trò sang chủ đề. Không cần tích
`read_agent_playbook`, công cụ này tự có khi agent đọc hướng dẫn theo yêu cầu.

### AI tự gắn công cụ cho chủ đề

Không cần người nối chủ đề với công cụ. Khi lưu, AI của tenant (task AI Engines
**Agents: AI gắn công cụ cho hướng dẫn nghiệp vụ**, chọn model riêng ở **Cài đặt →
Cấu hình AI → Ưu tiên provider theo tác vụ**) đọc nội dung chủ đề cùng tên và mô tả các công cụ MCP của agent, rồi
chọn công cụ liên quan. Lần đầu agent gọi một công cụ đã gắn trong lượt chat,
hướng dẫn của chủ đề được gửi kèm kết quả.

- Mỗi chủ đề lưu `tools`, `tools_source` (`ai` hoặc `manual`) và
  `tools_fingerprint` (dấu của nội dung và danh sách công cụ lúc gắn).
- Khi thêm, bớt công cụ của agent, hoặc mô tả công cụ MCP đổi (ví dụ sau khi
  thêm tool MCP mới, hoặc khi công ty sửa lời dặn ở AI Engines), dấu không còn khớp: lượt chat kế tiếp tự gắn lại trong nền,
  không chặn lượt chat. Chủ đề `manual` không bị đổi.
- Sửa danh sách công cụ trên giao diện thì chủ đề chuyển sang `manual`. Nút
  **AI gắn lại** giao lại cho AI.
- AI lỗi: chủ đề vẫn nằm trong mục lục, chỉ chưa có công cụ gắn kèm; lưu vẫn
  thành công và hệ thống thử lại sau 10 phút.
- Quy tắc riêng của mục ở AI Engine **không chọn công cụ** cũng được AI gắn
  (`ai_tools`). Công cụ AI gắn không giới hạn agent nào nhận quy tắc: agent đọc
  hướng dẫn theo yêu cầu nhận quy tắc đó dưới dạng chủ đề `quy-tac-…`, gửi kèm
  khi gọi công cụ liên quan. Quy tắc AI thấy không thuộc công cụ nào (xưng hô,
  giọng điệu) vẫn nằm trong prompt.

API cho tích hợp: `options.playbooks` trong `PUT /tenants/:tenantId/ai-agents/:agentId`;
`POST /tenants/:tenantId/ai-agents/guide-tools` trả công cụ AI gợi ý cho chủ đề
nháp mà không lưu:

```json
{
  "service": {
    "description": "Cách tiếp nhận yêu cầu dịch vụ",
    "content": "Xác nhận đúng sản phẩm và trường hợp. Tra tài liệu áp dụng trước khi trả lời.",
    "tools": ["lookup_order"],
    "tools_source": "ai"
  }
}
```

**Quay lại cách cũ:** đặt `options.inline_guides: true` cho agent. Agent đó nhận
lại toàn bộ quy tắc trong prompt như trước và không có `read_agent_playbook`.

## Công tắc Agents AI

Mỗi công ty có **một công tắc** cho mọi bot, đổi được ở trang **Tổng quan** và trang **Agents AI**. Công ty mới bắt đầu ở trạng thái tắt.

- **Tắt là dừng hẳn**: bot không trả lời tin Zalo OA, Zalo cá nhân và Internbot; việc giao cho agent, việc trình duyệt và lời chào của nhiệm vụ bán hàng nằm chờ. Tin nhắn vẫn vào lịch sử để nhân viên trả lời. Việc đang chờ chạy tiếp khi bật lại.
- **Không cần tắt từng kênh trước.** Hộp xác nhận liệt kê các kênh sẽ dừng. Công tắc riêng của kênh giữ nguyên, nên bật lại là các kênh đó chạy tiếp.
- **Khi đang tắt thì không bật được bot ở kênh**, không giao được việc mới cho agent: API trả `409 {"error":"ai_agents_off"}` và giao diện nói rõ lý do. Các cài đặt khác của kênh vẫn sửa được.
- **Màn chạy thử vẫn dùng được khi tắt**, để soạn và thử agent trước khi bật.
- **Tắt giữa lúc agent đang soạn**: câu trả lời soạn xong không được gửi. Tin đã bắt đầu gửi (kể cả ảnh đi kèm) thì đi nốt trong vài giây. Email chờ duyệt không duyệt được khi đang tắt; thao tác trình duyệt đã duyệt thì chờ bật lại mới chạy.
- **Ai đổi được**: bật cần vai trò Owner hoặc Admin, quyền Sửa AI Agents và quyền Xem AI Engines. Tắt được ở trang Tổng quan với quyền Sửa AI Engines.
- Các tính năng AI không phải bot (đánh giá chất lượng, phân tích CRM, đọc ảnh...) không phụ thuộc công tắc này.
- **Tin soạn sẵn không dùng AI vẫn gửi** theo cài đặt của từng tính năng: nhắc việc và báo cáo cho quản lý của Đồng nghiệp, báo đơn Cloudify qua Zalo OA, nhắc nợ quá hạn kèm xác nhận đơn (trừ khi [Trí nhớ AI](./agent-memory-permissions.md#ai-da-chan) giữ lại), báo kết quả nhiệm vụ bán hàng cho nhân viên. Báo đơn Cloudify cho khách và người phụ trách qua Zalo cá nhân dừng theo công tắc này; phiếu đơn gửi vào nhóm giám sát của Internbot vẫn gửi.
- **Bật lần đầu** khi chưa có agent thì hệ thống tạo **Trợ lý khách hàng** (`tro-ly-khach-hang`) và **Trợ lý nội bộ** (`tro-ly-noi-bo`), cả hai có mọi công cụ, chạy native bằng [model mặc định](../usage/ai-settings.md) của công ty và nằm trong Bộ điều phối **Mặc định**. Nhà cung cấp mặc định chưa có khóa thì chưa bật được, app báo còn thiếu gì. Prompt lấy từ prompt AI Engine cũ nếu có, không thì agent nhận một prompt ngắn để bạn sửa. Công ty từng lưu flow Langflow mà không có prompt thì agent giữ flow, vì prompt nằm trong flow.

Trong code, công tắc nằm ở package `agentswitch` (khoá `chatbot_active` trong `app_settings`). Mọi chỗ cần biết bot có được chạy không đều đọc qua package này.

### Chuyển từ bot AI Engine cũ

Trước đây có hai công tắc: "AI Chatbot" (dừng mọi bot) và "Agents AI" (chọn giữa bot AI Engine và agent). Bot AI Engine đã được bỏ. Lần chạy đầu của bản mới chuyển từng công ty một lần (`agents.MigrateSingleSwitch`):

| Trước đó | Sau khi chuyển |
|---|---|
| "AI Chatbot" tắt | Tắt |
| Bot chạy bằng agent | Bật, không đổi gì |
| Bot AI Engine đang trả lời | Bật. Trong mỗi Bộ điều phối đang gắn với kênh (kể cả Mặc định), đối tượng nào chưa có agent thì được thêm agent tạo từ đúng prompt AI Engine cũ; agent đã có giữ nguyên prompt của nó |
| Chưa có kênh Zalo nào | Tắt |

## Trang Agents AI

Menu **Agents AI** (quyền settings) có công tắc ở đầu trang và ba tab:

- **Công tắc**: bật, tắt mọi bot (hỏi lại trước khi đổi, liệt kê kênh đang chạy bot và cảnh báo Bộ điều phối nào sẽ im lặng với ai). Chưa có agent thì có nút tạo hai agent đầu tiên mà chưa bật.
- **Agent chuyên môn**: danh sách agent (đối tượng, số công cụ, nằm trong Bộ điều phối nào, nhãn cho agent còn chạy Langflow). Bấm một agent, hoặc **Tạo agent**, mở [cửa sổ cấu hình](#cua-so-cau-hinh-agent). Mục **Lịch sử phiên bản** so prompt của từng bản với bản đang soạn, nêu các phần khác cũng thay đổi (công cụ, model, hướng dẫn theo chủ đề...) và đưa cả bản cũ vào bản soạn (bấm Lưu mới áp dụng). Công cụ không còn trong danh mục thì bỏ qua. Nút bật/tắt agent không nằm trong phiên bản: đưa bản cũ về không tự bật hay tắt bot. Bản lưu trước khi có tính năng này chỉ có tên, mô tả và prompt. Agent đang nằm trong Bộ điều phối thì không xoá được.
- **Bộ điều phối**: mỗi thẻ có giọng chung, đường nối từ người nhắn tới agent trả lời, agent theo thứ tự (ngôi sao là agent mặc định), cảnh báo im lặng và các kênh đang dùng. Nhiều agent cùng phục vụ một người nhắn thì thẻ ghi số agent được chọn theo nội dung tin và agent trả lời khi tin chưa rõ. Bấm vào thẻ, hoặc nút **Sửa** (**Xem** khi chỉ có quyền xem), để mở cửa sổ chia theo phần:
  - **Chung**: tên, bật/tắt, giọng chung, các kênh đang dùng.
  - **Agent**: thêm, gỡ, bật/tắt và đổi thứ tự agent (kéo bằng chuột hoặc bấm mũi tên), chọn agent mặc định, xem ngay ai sẽ trả lời.
  - **Cách chọn agent**: prompt điều phối riêng, số phút giữ agent và công tắc không cho chuyển lượt (xem mục Bộ điều phối chọn agent).
  - Bộ điều phối bán hàng có **Người phụ trách** và **Hồ sơ khách** thay cho phần Cách chọn agent.

  Một nút **Lưu** lưu mọi phần. Dòng cạnh nút ghi phần nào chưa lưu, và lỗi khi lưu mở đúng phần cần sửa. Nút **Thử** trên thẻ mở khung **Chat thử**.
- **Kênh**: chọn Bộ điều phối cho từng kênh Zalo OA và Zalo cá nhân (hoặc theo mặc định), kèm agent sẽ trả lời khách và nhân viên trên kênh đó. Đầu thẻ là [Cách bot nhận tin](/admin/chat-intake), luật chung trước khi agent đọc tin.

### Cửa sổ cấu hình agent {#cua-so-cau-hinh-agent}

Danh mục nằm bên trái, trên điện thoại là một ô chọn. Nút **Lưu** dùng chung cho mọi mục; mục chưa lưu hoặc còn lỗi có dấu chấm và được
gọi tên cạnh nút.

| Mục | Có gì |
|---|---|
| **Thông tin chung** | Tên, mã (chỉ đặt lúc tạo, tự sinh từ tên), mô tả, trả lời ai, bật/tắt, xoá |
| **System prompt** | Vai trò và cách làm việc |
| **Công cụ** | Mọi công cụ agent dùng được, thu gọn theo nhóm: mỗi nhóm một dòng ghi số đang chọn, bấm vào thì mở. Có ô tìm và bộ lọc **Đang chọn** |
| **Kiến thức** | Hướng dẫn riêng theo chủ đề và nhãn tài liệu |
| **Việc được giao** | Giao việc tiếp cho agent nào, chi phí tối đa một việc (cao nhất 100 USD). Agent bán hàng không có mục này |
| **Model AI** | Nhà cung cấp, model, nhiệt độ, số lần gọi công cụ |
| **Lịch sử phiên bản** | Xem và đưa bản cũ vào bản soạn. Chỉ có khi sửa agent |

**Công cụ nào chọn được, công cụ nào tự có**

- Công cụ ghi **Chỉ khi làm việc được giao** không chạy trong chat. Agent không nhận việc (bán hàng, phục vụ khách, hoặc còn chạy Langflow) mà
  chọn các công cụ này thì cửa sổ báo ngay công cụ nào sẽ không chạy.
- Phần **Có sẵn, không cần chọn** cuối mục liệt kê công cụ hệ thống tự đưa cho agent và lúc nào: khi làm việc được giao, khi nhân viên đã xác minh nhắn riêng,
  khi agent có hướng dẫn để đọc. Công cụ chỉ có ở Hỏi CQA hay trợ lý riêng cũng nằm ở đây, có ghi rõ.
- Agent của công ty và [trợ lý riêng](./my-assistants.md) chọn từ cùng một danh sách khi làm việc được giao. Khác nhau ở chỗ trợ lý riêng đọc được
  [file gửi kèm](./my-assistants.md#gui-file-cho-tro-ly) và việc cũ của chính nó, còn agent của công ty thì chưa.
- Thêm công cụ mới vào `agents/catalog.go`: ẩn khỏi danh sách (`Hidden`) thì phải ghi lúc nào hệ thống tự đưa (`Comes`). Hỏi CQA có mà việc được giao không có thì phải ghi
  lý do ở `notOnTasks`, mà chat Zalo của nhân viên không có thì ghi ở `notOnStaffZalo` (`agents/capabilities_test.go`). Thiếu thì test không đạt.
- Thao tác mới của `app_do` tự có ở cả Hỏi CQA lẫn bot Zalo. Thao tác xóa hoặc gửi hàng loạt phải khai `InApp` để chỉ xác nhận được trong ứng dụng; thao tác xóa mà chưa khai thì test không đạt.

## API (theo tenant, `/api/v1/tenants/:tenantId`)

| Method | Đường dẫn | Quyền | Việc |
|---|---|---|---|
| GET | `/settings/ai-agents` | settings:r | `{enabled, has_agents}` |
| PUT | `/settings/ai-agents` | owner/admin | `{enabled}`; bật lần đầu thì tạo hai agent đầu tiên |
| GET | `/settings/chat-intake` | settings:r | `{session, history, channels_without_keyword}`: mức đang bật của từng công tắc và các Zalo OA để trống từ khóa mở |
| PUT | `/settings/chat-intake` | owner/admin | `{session: off\|staff\|all}` hoặc `{history: off\|staff\|all}`, mỗi lần một công tắc, xem [Cách bot nhận tin](/admin/chat-intake) |
| GET | `/chatbot/status` | xem kênh, cài đặt, AI Engines hoặc AI Agents | `{active, channels}`: công tắc và các kênh đang bật bot |
| POST | `/settings/ai-agents/migrate` | owner/admin | tạo hai agent đầu tiên mà chưa bật |
| GET | `/ai-agent-tools` | settings:r | danh mục công cụ (nhóm, tầng, có ghi dữ liệu không, `tasks` chạy được khi giao việc, `tasks_only` chỉ chạy khi giao việc, `hidden` không chọn được, `comes` lúc nào tự có), runtime cài được và `new_agent` (runtime, nhà cung cấp, model mà agent mới bắt đầu) |
| GET/POST | `/ai-agents` | settings:r / settings:w | danh sách (không kèm prompt) / tạo |
| GET/PUT/DELETE | `/ai-agents/:agentId` | settings:r / w / w | xem (kèm prompt), lưu (gửi đủ mọi trường), xoá (chỉ khi không nằm trong Bộ điều phối nào) |
| GET | `/ai-agents/:agentId/revisions` | settings:r | các phiên bản đã lưu |
| GET | `/ai-agents/native-move` | sửa agent | agent còn chạy Langflow mà người gọi sửa được, kèm model gợi ý và lý do chưa chuyển được (`blockers`) |
| POST | `/ai-agents/native-move` | sửa agent, 12 lần/phút | `{agents: [{id, provider, model}]}` → `{results: [{id, ok, error?, warning?}]}`; gọi thử model trước, agent nào không đạt thì giữ nguyên |
| POST | `/ai-agents/test` | settings:w (nhân viên: owner/admin), 12 lần/phút | `{team_id, audience: customer\|staff, message, current_agent?, reply?, session_id?, budget_feedback?}` → `{agent, reason, router_reason, routed, candidates}`, kèm `{reply, runtime, usage, session_id, meter?}` khi `reply`; `{silent: true}` khi không agent nào phục vụ đối tượng |
| GET/POST | `/ai-teams` | settings:r / w | danh sách kèm thành viên, kênh (`ai_team_id` rỗng là kênh theo mặc định), `silent` / tạo |
| PUT/DELETE | `/ai-teams/:teamId` | settings:w | lưu (thay toàn bộ thành viên) / xoá (không xoá được Bộ điều phối mặc định hay đang có kênh dùng) |
| POST | `/ai-teams/:teamId/default` | settings:w | đặt Bộ điều phối (đang bật) làm mặc định, đưa kênh đang gán vào bộ cũ hoặc bộ mới về chế độ theo mặc định |
| PUT | `/channels/:channelId/ai-team` | settings:w | `{team_id}`, rỗng hoặc ID của bộ mặc định hiện tại là theo mặc định |
| GET | `/analytics/ai-cost?group_by=agent` | logs:r | chi phí AI theo agent; `group_by` còn nhận `area`, `task`, `employee`, `channel`, `model` |

Lỗi kiểm tra trả `400 {"error":"invalid_agent","field":...,"message":...}` để giao diện hiện cạnh ô nhập. Mọi thao tác ghi vào nhật ký hoạt động (prompt chỉ ghi mã băm, không ghi nội dung).

## Giới hạn hiện tại

- Nhóm chat trên Zalo cá nhân chưa gắn khách không có quyền ERP: lượt đó được ký chỉ với `search_knowledge`.
- Zalo cá nhân: Bộ điều phối chỉ đọc tin mới và tin được trích, không đọc hội thoại trước đó khi chọn agent.
- Agent chưa tự chuyển lượt giữa câu trả lời (không có mã chuyển agent trong câu trả lời); việc đổi agent do Bộ điều phối làm trước khi trả lời.
- Các nút bấm trong tin nhắn bot đã gửi (chọn mẫu, xem tồn) vẫn được backend trả lời như trước, kể cả khi agent hiện tại không có công cụ sản phẩm.
