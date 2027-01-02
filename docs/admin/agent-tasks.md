# Giao việc (multi-agent)

Tab **Agents AI → Giao việc** cho người có quyền AI Agents giao việc cho một AI
agent ngay trên app, không cần Zalo. Agent nhận việc tự làm, có thể chia việc
con cho agent khác, hỏi lại người giao, tạo file, soạn email và soạn tin trả lời
khách [trên mọi kênh](#hoi-thoai-moi-kenh), đều chờ duyệt.

Khi [công tắc Agents AI](./agents.md#cong-tac-agents-ai) tắt, lượt đang chạy
dở được làm nốt, việc còn lại nằm chờ và không giao được việc mới. Bật lại thì
việc đang chờ chạy tiếp.

Nhân viên có trợ lý AI riêng thì giao việc ở trang [Trợ lý của tôi](./my-assistants.md).
Hai trang dùng chung một bộ chạy và một giao diện; ở tab này, mục **Nhân viên** cho
người quản lý thấy các trợ lý đó có việc gì, tốn bao nhiêu và dừng được; nội dung chỉ người
giao và chủ tài khoản đọc được. Việc của chính người đang xem không
lặp lại ở đây nếu họ đã có trang Trợ lý của tôi.

## Khác Bộ điều phối thế nào

| | Bộ điều phối (tab có sẵn) | Giao việc (tab này) |
| --- | --- | --- |
| Dùng cho | Tin chat Zalo đến | Việc người giao trên app |
| Ai chọn agent | Bộ điều phối chọn 1 agent cho mỗi tin (`agents/router.go`) | Người giao chọn agent; agent tự chia việc con |
| Giọng chung của bộ | Có | Không (chỉ prompt của agent) |
| Tool | Tool của agent | Tool của agent chạy được ngoài chat + tool việc giao |
| Dữ liệu | `ai_teams`, trí nhớ chat | `agent_tasks` |

Hai phần dùng chung cấu hình agent (prompt, model, tool). Danh sách "Được giao
việc con cho" độc lập với thành viên Bộ điều phối.

## Ai làm gì

| Vai | Làm được |
| --- | --- |
| Người có quyền AI Agents (ghi) | Giao việc, trả lời câu hỏi, nâng ngân sách, dừng, xóa |
| Người giao việc gốc của cây, hoặc chủ | Duyệt / từ chối email agent soạn (người khác chỉ xem, API trả 403) |
| Chỉ người giao việc gốc | Duyệt / từ chối [tin trả lời khách](#hoi-thoai-moi-kenh), vì tin gửi đi dưới tên họ |
| Người có quyền AI Agents (đọc) | Xem cây việc, lịch sử, tải file (trừ việc có dữ liệu khách mà họ chưa được xem, xem bên dưới) |
| Chủ / admin | Thêm: sửa **Giới hạn**; mở phiên chạy ở tab Phiên agent |
| Agent nhận việc | Agent đang bật, runtime Native, phục vụ nhân viên (không phải bán hàng, không phải khách) |

Agent làm việc **thay cho người giao việc** (người giao việc gốc của cả cây):

- Mỗi lượt chạy kiểm tra lại người đó còn trong công ty và còn quyền AI Agents
  (ghi). Mất quyền thì việc dừng hẳn, không gọi model.
- Agent chỉ dùng tool có dữ liệu mà người đó được xem trên app: ví dụ không có
  quyền Knowledge (đọc) thì việc giao không có `search_knowledge`. Bảng nhóm
  tool → quyền ở `agents.ToolGroupPermission`; nhóm tool mới phải khai ở đó.
  Tool cần nhiều quyền khai ở `agents.ToolPermission`: tra đơn và bảng kê cần
  Đơn hàng + CRM (kết quả có mã và tên khách), tra công nợ một khách cần
  Công việc + CRM như trang báo cáo công nợ.
- Lượt chạy đọc đơn hàng, khách hàng hoặc công nợ thì cây việc được đánh dấu
  quyền cần có (`agent_tasks.data_permissions`). Đồng nghiệp thiếu quyền đó vẫn
  thấy tên việc và trạng thái, nhưng kết quả, câu hỏi, lịch sử và file bị ẩn, và
  họ không trả lời thay được. Người giao việc và chủ luôn xem được.
- Việc gắn với một hội thoại thì đồng nghiệp không có quyền Hội thoại chỉ thấy
  "Việc về một hội thoại", không thấy tên khách và lời giao.

Trong cửa sổ sửa agent, mục **Việc được giao** chọn các agent mà agent này được chia việc con
(không chọn ai thì agent tự làm hết) và **Chi phí tối đa một việc**, dùng khi người giao không đặt ngân sách.

## Một việc chạy thế nào

1. Người giao viết việc ở ô đầu trang và chọn agent. Kết quả mong muốn, tên ngắn và
   ngân sách nằm trong **Tùy chọn**.
2. Bộ chạy nền (hàng đợi Redis `agent_tasks`) cho agent chạy một **lượt**. Lượt
   dùng runtime Native, token quyền ký riêng cho việc đó (tier private, có
   `agent_task_id`) và một credential gắn với token (`agent-task-erp:`).
3. Trong lượt, agent gọi tool. Kết thúc lượt bằng một trong:
   - `finish_task`: ghi kết quả, việc xong.
   - `delegate_task` rồi `wait_for_tasks`: tạo việc con, tạm dừng; khi mọi
     việc con kết thúc, việc cha tự chạy lượt mới và đọc kết quả việc con.
   - `ask_assigner`: hỏi người, tạm dừng tới khi có trả lời (hiện ở hộp
     **Agent đang chờ bạn**).
   - `send_email`: email **không gửi ngay**; việc chờ người bấm **Duyệt và gửi**.
4. Mỗi lượt là một phiên ở tab Phiên agent (nguồn "Việc giao"), ai xem được thì [theo quyền xem của việc](./agent-sessions.md#quyen-va-luu-tru).

## Tool

| Tool | Ai có | Ghi chú |
| --- | --- | --- |
| `finish_task`, `ask_assigner`, `check_task`, `wait_for_tasks` | Mọi lượt việc giao | Ẩn khỏi cấu hình agent |
| `list_teammates`, `delegate_task` | Agent có danh sách giao tiếp | Chỉ giao cho agent trong danh sách và nhận được việc |
| `read_file` | Mọi lượt việc của [trợ lý riêng](./my-assistants.md#gui-file-cho-tro-ly) | Chỉ đọc file của cây việc, và file của việc cũ mà `past_work` cho thấy. Ảnh và bản scan do model AI nhìn rồi chép lại, tính vào chi phí của việc. Ẩn khỏi cấu hình. Agent công ty không có, kể cả khi lưu tên tool này vào agent. Hỏi CQA dùng cùng bộ đọc cho [file gửi trong khung chat](./app-chat.md#gui-file) |
| `past_work` | Mọi lượt việc của [trợ lý riêng](./my-assistants.md#tro-ly-nho-gi) | Chỉ đọc, ẩn khỏi cấu hình. Agent công ty không có, kể cả khi lưu tên tool này vào agent |
| `search_drive` | Chọn ở agent công ty hoặc [trợ lý riêng](./my-assistants.md#tim-trong-kho-google-drive) | Chỉ đọc kho ghi chú Google Drive, theo quyền của người giao tại lúc gọi. Việc đã đọc ghi chú không mở cho mọi nhân viên thì chỉ người giao và chủ tài khoản xem được nội dung. Agent nội bộ có công cụ này còn [trả lời nhân viên nhắn riêng trên Zalo](./drive-knowledge.md#hoi-tren-zalo). [Hỏi CQA](./app-chat.md#kho-google-drive) có sẵn công cụ này |
| `second_brain_read`, `second_brain_draft`, `second_brain_save` | Không chạy trong việc giao | Chỉ có khi người có quyền **Train second brain** tự nhắn [Hỏi CQA hoặc chatbot Zalo](./drive-knowledge.md#train-bang-chat). Ẩn khỏi cấu hình agent |
| `search_web` | Chọn ở agent công ty hoặc [trợ lý riêng](./my-assistants.md#tim-tren-web), và Owner bật ở thẻ Firecrawl | Chỉ đọc web công khai qua Firecrawl, tối đa 10 lần mỗi cây việc; từ chối khi cây việc đã đọc dữ liệu khách hàng hoặc số liệu trong app. Hỏi CQA có [công tắc riêng](./app-chat.md#tra-web) |
| `search_law` | Chọn ở agent công ty hoặc [trợ lý riêng](./my-assistants.md), khi máy chủ đã nối kho luật | Chỉ đọc [kho văn bản pháp luật](./legal-search.md). Không cần quyền riêng; không làm việc bị khóa đường ra web |
| `propose_order`, `propose_complaint`, `propose_customer_message` | Chọn ở agent công ty hoặc [trợ lý riêng](./my-assistants.md#soan-đon-hang-khieu-nai-va-tin-cho-khach) | Chỉ soạn bản nháp; người giao duyệt trên trang thì app mới ghi đơn, ghi khiếu nại hay gửi tin |
| `app_read` | Mọi lượt việc giao | [Đọc số liệu các trang trong app](./app-read.md), đúng những trang người giao được xem. Chỉ đọc, ẩn khỏi cấu hình |
| `email_customer` | Tick trong nhóm "Khách hàng", ở agent công ty hoặc trợ lý riêng | [Soạn mail cho khách](./customer-email.md); gửi tới email của khách trên Cloudify sau khi duyệt. Người giao cần quyền CRM: sửa |
| `read_conversations`, `propose_reply` | Tick trong nhóm "Khách hàng", ở agent công ty hoặc trợ lý riêng; hoặc việc có gắn hội thoại (chỉ hội thoại đó) | [Hội thoại mọi kênh](#hoi-thoai-moi-kenh). Quyền cần có ghi ở đó |
| `create_file` | Mọi lượt việc giao | CSV / Excel / md / txt, tối đa 30 file, 5 MB một file mỗi cây |
| `find_people` | Tick trong nhóm "Làm việc nhóm" | Tên, email, vai trò của thành viên công ty |
| `send_email` | Tick trong nhóm "Làm việc nhóm" | Chỉ tới email thành viên công ty, kèm file của cây, gửi sau khi duyệt, qua kênh email ở Cài đặt > Thông báo |
| Tool ERP / tài liệu có nhãn "Chạy được khi giao việc" | Theo agent | Tra sản phẩm, tồn kho, hàng sắp về, đơn hàng, khách hàng, công nợ của một khách, bảng kê giao hàng, vận đơn, khuyến mãi B2B, tài khoản nhận tiền, tài liệu, hướng dẫn agent; soạn vận đơn, soạn nhắc nợ. Gợi ý sản phẩm và lịch sử mua của khách cần người giao là chủ hoặc quản trị viên, như trang có dữ liệu đó |

Danh sách này là cờ `Tasks` ở `agents/catalog.go` (test `TestToolsThatServeTasks`
ghim đúng từng tên). Bật cờ cho một tool là mở nó cho mọi agent đang tick tool đó.

Tool cần một cuộc chat đã xác minh (giỏ hàng, tạo đơn, đối soát Zalo, việc nội
bộ, nhiệm vụ bán hàng...) **không** chạy trong việc giao: server ERP MCP không
liệt kê và từ chối gọi chúng với token việc giao, kể cả khi token tự ghi thêm.
Sổ công nợ theo kỳ (`lookup_debt`) cũng không: hỏi một kỳ mà thiếu mã khách sẽ
trả về sổ của mọi khách.

Tra cứu trong việc giao khác trong chat ở ba điểm:

- **Không giành chỗ với chat.** Báo cáo nặng trên Cloudify (công nợ, phiếu xuất
  kho) mà việc giao cần để tra đơn, khách, công nợ chạy từng cái một ở làn riêng
  (`pkg.WithCloudifyBackground`), ngoài `CLOUDIFY_MAX_HEAVY_CONCURRENT`. Nhiều
  việc cùng tra thì xếp hàng với nhau, không với lượt chat.
- **Không có ai để hỏi lại.** Khi chat sẽ hỏi "khách nào?", "mấy ngày?" hay "cả
  dòng hay một mã?", việc giao không nhắn Zalo và không giữ trạng thái chờ. Agent
  nhận lỗi `more_detail_needed` kèm câu hỏi và cách gọi lại cho đủ. Hướng dẫn
  tra đơn và tra công nợ cũng có bản riêng cho việc giao (`orderTaskPolicy`,
  `debtTaskPolicy`), thay cho phần hỏi lại trong chat.
- **Phạm vi hẹp thì không đọc gì.** Quyền "Bot nội bộ" ở đơn hàng, khách hàng,
  công nợ để khác "tất cả" thì việc giao không biết khách nào được phân cho ai,
  nên từ chối thay vì trả dữ liệu của mọi khách.

## Hội thoại mọi kênh {#hoi-thoai-moi-kenh}

Agent công ty, trợ lý riêng và các agent được chia việc con dùng chung hai công cụ, trên Zalo OA, Zalo cá nhân,
Messenger, Instagram và Shopee:

| Công cụ | Người giao cần quyền | Làm gì |
| --- | --- | --- |
| **Đọc hội thoại mọi kênh** (`read_conversations`) | Hội thoại: xem | Xem các hội thoại (cả bộ lọc khách đang chờ trả lời), đọc tin, tìm chữ, mở file và ảnh khách gửi |
| **Soạn tin trả lời mọi kênh** (`propose_reply`) | Hội thoại: sửa. Zalo OA và Zalo cá nhân của công ty: thêm Nhắn bằng Zalo công ty. Zalo riêng: chỉ chủ của nó | Soạn tối đa 10 tin một lần, mỗi hội thoại một tin, kèm được file. Tin chỉ đi khi người giao bấm **Duyệt và gửi**, và đi ngay lúc đó: muốn hẹn giờ thì nhắn [Hỏi CQA](/admin/app-chat#hen-gio-gui-khach) |

**Agent được đọc tới đâu**

- Tick công cụ thì đọc được mọi hội thoại mà người giao đọc được ở trang **Tin nhắn**.
- Không tick mà việc có gắn hội thoại thì chỉ đọc và soạn trả lời được đúng hội thoại đó. Việc con cũng vậy.
- Hội thoại được gắn vào việc khi giao từ [Hỏi CQA cạnh một hội thoại](/usage/messages#luong-tro-ly), hiện trên thẻ xác nhận. Bấm **Giao lại** thì giữ hội thoại cũ và bỏ ra được.
- Agent hay trợ lý có công cụ **Tìm trên web** (hoặc giao việc được cho nơi có công cụ đó) thì không tự gắn: Hỏi CQA phải chọn gắn hội thoại hay để trợ lý ra web, vì việc có dữ liệu khách không ra web được. Xem dòng **Hội thoại** trên thẻ trước khi xác nhận.
- Mã khách ERP chỉ gắn với hội thoại Zalo. Messenger, Instagram và Shopee không có mã khách, nên agent không tự kết luận hai
  tài khoản trùng tên là một người.

**Duyệt tin**

- Agent phải đọc tới tin cuối của hội thoại mới soạn được. Khách nhắn chen vào lúc agent đang làm thì agent đọc lại rồi soạn.
- Người duyệt thấy câu cuối của khách, và từng tin sẽ gửi cho ai, ở kênh nào, từ Zalo nào. Sửa lời hoặc bỏ bớt tin ngay tại đó, trên trang này hoặc
  ngay trong [Hỏi CQA](./app-chat.md#giao-viec-cho-agent).
- Khách nhắn thêm sau khi soạn thì tin mới hiện phía trên bản nháp (10 tin gần nhất, nhiều hơn thì trang nhắc mở hội thoại). Có tin mới mà người duyệt chưa thấy thì app chưa gửi gì,
  hiện tin đó ra để đọc rồi duyệt lại.
- Trang nhắc khi tin vào hội thoại khác với việc, vào nhóm nội bộ, vào nhóm giữ giá riêng, hoặc kèm file của hội thoại khác.
- Tin đi như khi chính người giao bấm Gửi ở trang Tin nhắn: cùng quyền, cùng giới hạn của kênh, dưới tên họ. Mỗi tin chỉ gửi một lần.
- Kết quả ghi rõ từng tin: đã gửi, lỗi, hay chưa rõ. Tin chưa rõ thì kiểm tra trong hội thoại, agent không soạn lại.
- Trợ lý vừa soạn đơn vừa soạn tin thì đó là hai lần duyệt riêng.

Muốn agent xử lý khách ở mọi kênh: mở **Agents AI → sửa agent → Công cụ → Khách hàng**, tick hai công cụ này. Ví dụ việc giao:
“Xem khách nào nhắn từ sáng mà chưa ai trả lời, tra tồn kho rồi soạn tin trả lời từng người”.

Đọc hội thoại là đọc dữ liệu khách hàng: việc đó không ra web nữa. Chatbot trên các kênh không có hai công cụ này.

Code: `agenttask/conversations.go`, `api/handlers/task_conversations.go`, `task_replies.go`, gửi qua `inbox`.

## Chi phí

Mỗi lượt chạy có gọi model ghi một dòng vào nhật ký chi phí AI với tác vụ
`agent_task`, kèm agent đã chạy và người giao việc, kể cả lượt lỗi. Số này cũng
cộng vào ngân sách của cây việc. Nguồn là "Phân tích (Job)", nên các biểu đồ chi
phí Chatbot (theo agent, theo nhân viên) giữ nguyên ý nghĩa: chỉ tính lượt chat.
Lời gọi AI bên trong một công cụ (ví dụ đoán mã sản phẩm) ghi dòng riêng và chưa
cộng vào ngân sách của cây việc.

## Rào chắn (tab Giao việc → Giới hạn)

| Giới hạn | Mặc định | Tối đa |
| --- | --- | --- |
| Số tầng việc con | 3 | 5 |
| Việc con của một việc | 5 | 20 |
| Tổng việc trong một cây | 20 | 100 |
| Lượt chạy của một việc | 12 | 50 |
| Lần gọi tool trong một lượt | 20 | 60 |
| Giờ chờ người trả lời | 24 | 336 |
| Ngân sách một cây (USD) | 2 | 100 |
| Trợ lý riêng của một nhân viên | 3 | 20 |
| Việc trợ lý riêng mở cùng lúc, mỗi nhân viên | 2 | 20 |
| Chi phí cao nhất một việc của trợ lý riêng (USD) | 5 | 100 |
| [Lịch tự làm việc](./my-assistants.md#chay-theo-lich) của một nhân viên | 3 | 20 |

- Chống vòng lặp: không giao cùng mục tiêu cho cùng agent trong cùng nhánh.
- Hết ngân sách: việc dừng và hỏi người có nâng ngân sách không.
- Không ai trả lời trong hạn: việc lỗi và báo về việc cha.
- Dừng một việc dừng cả các việc con đang mở.

## Lưu và dọn

- Bảng `agent_tasks`, `agent_task_events`, `agent_task_files`.
- Cây đã kết thúc bị xóa theo mốc "giữ phiên" của chính sách lưu trữ ở tab
  Phiên agent (cùng bộ dọn `agentsession.Pruner`). Xóa tenant xóa cả các bảng này.

## API

Tất cả dưới `/api/v1/tenants/:id/agent-tasks`.

- `GET ?status=open|attention|done|<status>&agent=&limit=&before=&scope=`: các việc người giao.
  `scope` trống là việc của agent công ty, `mine` là việc của trợ lý riêng của người đang
  xem, `personal` là việc của mọi trợ lý riêng (quyền AI Agents).
- `GET /inbox?scope=`: việc đang chờ người.
- `GET /agents?scope=`: agent nhận được việc, kèm ngân sách của từng agent và mức cao nhất.
- `GET|PUT /limits`: giới hạn (PUT: chủ / admin), kèm `email_ready`, `runner_ready`.
- `POST` `{agent_id, title, goal, expected, budget_usd, conversation_id}`: giao việc. `conversation_id` là hội thoại việc này nói về,
  để trống được; `agent_task_conversation_refused` (400) khi không còn hoặc người giao không được xem tin nhắn. Kèm file cho trợ lý riêng thì
  gửi `multipart/form-data`: trường `task` là JSON trên, mỗi file một trường `files`. Lỗi
  `agent_task_file_refused` kèm `file` và `reason`; `agent_task_files_refused` khi agent không nhận
  file; `agent_task_files_too_large` (413).
- `GET /:taskId`: cả cây `{root_id, tasks, events, files}`; file người giao gửi có `uploaded: true`.
- `GET /:taskId/session?id=`: các bước của một lượt chạy (trống = lượt đang chạy), cho người
  giao việc và owner.
- `POST /:taskId/answer` `{text}` | `{decision: approve|reject, approval_id, text, items}` | `{budget_usd}`. `items`
  `[{key, text, last_id}]` là các tin được chọn gửi; `agent_task_conversation_moved` (409) khi hội thoại có tin mới hơn `last_id`,
  chưa gửi gì và vẫn duyệt lại được.
- `POST /:taskId/cancel`, `DELETE /:taskId` (cây đã kết thúc).
- `GET /:taskId/files/:fileId`: tải file.

Sự kiện realtime: `agent_tasks_updated`.

## Cần có để chạy

- Redis (cùng `REDIS_URL` của hàng đợi khác). Không có Redis: việc vẫn lưu,
  tab báo "chưa chạy được".
- Agent Native có nhà cung cấp AI và model.
- Trợ lý riêng đọc PDF: `pdftotext` (gói `poppler-utils`, có sẵn trong image).
- Muốn gửi email: một kênh email (SMTP / Resend) đang bật ở Cài đặt > Thông báo.
