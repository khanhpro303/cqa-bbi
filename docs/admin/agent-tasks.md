# Giao việc (multi-agent)

Tab **Agents AI → Giao việc** cho người có quyền AI Agents giao việc cho một AI
agent ngay trên app, không cần Zalo. Agent nhận việc tự làm, có thể chia việc
con cho agent khác, hỏi lại người giao, tạo file và soạn email chờ duyệt.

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

Trong cửa sổ sửa agent, mục **Giao việc tiếp cho agent khác** chọn các agent mà
agent này được chia việc con. Không chọn ai thì agent tự làm hết.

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
4. Mỗi lượt là một phiên ở tab Phiên agent (nguồn "Việc giao").

## Tool

| Tool | Ai có | Ghi chú |
| --- | --- | --- |
| `finish_task`, `ask_assigner`, `check_task`, `wait_for_tasks` | Mọi lượt việc giao | Ẩn khỏi cấu hình agent |
| `list_teammates`, `delegate_task` | Agent có danh sách giao tiếp | Chỉ giao cho agent trong danh sách và nhận được việc |
| `read_file` | Mọi lượt việc của [trợ lý riêng](./my-assistants.md#gui-file-cho-tro-ly) | Chỉ đọc file của cây việc, và file của việc cũ mà `past_work` cho thấy. Ảnh và bản scan do model AI nhìn rồi chép lại, tính vào chi phí của việc. Ẩn khỏi cấu hình. Agent công ty không có, kể cả khi lưu tên tool này vào agent. Hỏi CQA dùng cùng bộ đọc cho [file gửi trong khung chat](./app-chat.md#gui-file) |
| `past_work` | Mọi lượt việc của [trợ lý riêng](./my-assistants.md#tro-ly-nho-gi) | Chỉ đọc, ẩn khỏi cấu hình. Agent công ty không có, kể cả khi lưu tên tool này vào agent |
| `search_drive` | Tick ở [trợ lý riêng](./my-assistants.md#tim-trong-kho-google-drive) | Chỉ đọc kho ghi chú Google Drive, theo quyền của người giao tại lúc gọi. Không hiện ở form agent công ty; lưu tên tool này vào agent công ty bị từ chối. [Hỏi CQA](./app-chat.md#kho-google-drive) có sẵn công cụ này |
| `second_brain_read`, `second_brain_draft`, `second_brain_save` | Không chạy trong việc giao | Chỉ có khi người có quyền **Train second brain** tự nhắn [Hỏi CQA hoặc chatbot Zalo](./drive-knowledge.md#train-bang-chat). Ẩn khỏi cấu hình agent |
| `search_web` | Tick ở [trợ lý riêng](./my-assistants.md#tim-tren-web), và Owner bật ở thẻ Firecrawl | Chỉ đọc web công khai qua Firecrawl, tối đa 10 lần mỗi cây việc; từ chối khi cây việc đã đọc dữ liệu khách hàng. Không hiện ở form agent công ty. Hỏi CQA có [công tắc riêng](./app-chat.md#tra-web) |
| `propose_order`, `propose_complaint`, `propose_customer_message` | Tick ở [trợ lý riêng](./my-assistants.md#soan-đon-hang-khieu-nai-va-tin-cho-khach) | Chỉ soạn bản nháp; người giao duyệt trên trang thì app mới ghi đơn, ghi khiếu nại hay gửi tin. Agent công ty không có |
| `email_customer` | Tick trong nhóm "Khách hàng", ở agent công ty hoặc trợ lý riêng | [Soạn mail cho khách](./customer-email.md); gửi tới email của khách trên Cloudify sau khi duyệt. Người giao cần quyền CRM: sửa |
| `create_file` | Tick trong nhóm "Làm việc nhóm" | CSV / Excel / md / txt, tối đa 30 file, 5 MB một file mỗi cây |
| `find_people` | Tick trong nhóm "Làm việc nhóm" | Tên, email, vai trò của thành viên công ty |
| `send_email` | Tick trong nhóm "Làm việc nhóm" | Chỉ tới email thành viên công ty, kèm file của cây, gửi sau khi duyệt, qua kênh email ở Cài đặt > Thông báo |
| Tool ERP / tài liệu có nhãn "Chạy được khi giao việc" | Theo agent | Tra sản phẩm, tồn kho, hàng sắp về, đơn hàng, khách hàng, công nợ của một khách, bảng kê giao hàng, vận đơn, tài liệu, hướng dẫn agent |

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
- `POST` `{agent_id, title, goal, expected, budget_usd}`: giao việc. Kèm file cho trợ lý riêng thì
  gửi `multipart/form-data`: trường `task` là JSON trên, mỗi file một trường `files`. Lỗi
  `agent_task_file_refused` kèm `file` và `reason`; `agent_task_files_refused` khi agent không nhận
  file; `agent_task_files_too_large` (413).
- `GET /:taskId`: cả cây `{root_id, tasks, events, files}`; file người giao gửi có `uploaded: true`.
- `GET /:taskId/session?id=`: các bước của một lượt chạy (trống = lượt đang chạy), cho người
  giao việc và owner.
- `POST /:taskId/answer` `{text}` | `{decision: approve|reject, text}` | `{budget_usd}`.
- `POST /:taskId/cancel`, `DELETE /:taskId` (cây đã kết thúc).
- `GET /:taskId/files/:fileId`: tải file.

Sự kiện realtime: `agent_tasks_updated`.

## Cần có để chạy

- Redis (cùng `REDIS_URL` của hàng đợi khác). Không có Redis: việc vẫn lưu,
  tab báo "chưa chạy được".
- Agent Native có nhà cung cấp AI và model.
- Trợ lý riêng đọc PDF: `pdftotext` (gói `poppler-utils`, có sẵn trong image).
- Muốn gửi email: một kênh email (SMTP / Resend) đang bật ở Cài đặt > Thông báo.
