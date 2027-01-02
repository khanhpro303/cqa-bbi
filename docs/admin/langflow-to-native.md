# Chuyển từ Langflow sang native

Agent **native** gọi thẳng model của công ty và công cụ của CQA, không cần máy chủ Langflow. Agent mới luôn chạy native. Trang này dành cho công ty còn agent tạo từ trước đang chạy trên flow, và cho người vận hành máy chủ muốn gỡ Langflow.

Hai cách chạy dùng chung công cụ, quyền theo người nhắn và cách nhận ra nhân viên hay khách, nên chuyển từng agent một được. Nên chuyển **Trợ lý nội bộ** trước, rồi tới agent trả lời khách.

## 1. Chuẩn bị

| Kiểm tra | Ở đâu | Vì sao |
| --- | --- | --- |
| Khóa API của nhà cung cấp AI | **Cài đặt → Cấu hình AI**, Owner nhập | Agent native trả lời bằng khóa này, không dùng khóa nằm trong Langflow. Chi phí cũng tính vào khóa này. |
| Token cho bot khách và bot nhân viên | **AI Engines → Cloudify ERP** | Agent native vẫn cần hai token này. Thiếu token thì agent vẫn nói chuyện nhưng không tra được dữ liệu. |
| System prompt của agent | **Agents AI**, mở agent | Agent để trống prompt là đang dùng prompt trong flow (node **Agent**, ô prompt hoặc biến `SYSTEM_PROMPT` của Langflow). Chép nguyên văn vào agent trước khi chuyển. Nếu Bộ điều phối có **Giọng chung** thì agent đang chạy bằng Giọng chung: chỉ cần viết một câu ngắn về vai trò. |
| Công cụ gắn thêm trong flow | Các node nối vào **Tools** của node Agent | Native chỉ có công cụ chọn trong **Agents AI**. Công cụ nào chỉ có trong flow thì mất khi chuyển. |
| Trí nhớ chat | Biến `CHAT_MEMORY_ENABLED` trên máy chủ không đặt là `false` | Trên Zalo OA, agent native đọc hội thoại trước đó từ trí nhớ chat. |

## 2. Chuyển agent

Làm trong **Agents AI → Agent chuyên môn**, theo [các bước ở trang Agents AI](./agents.md#chuyen-agent-khoi-langflow). Cần quyền **AI Agents · Sửa**. App gọi thử model trước, model không trả lời thì agent giữ nguyên.

Tin nhắn kế tiếp chạy theo cách mới, trên mọi kênh dùng agent đó. Kiểm tra ngay:

1. **AI Engines → Sức khoẻ chatbot**, bấm **Kiểm tra lại**: dòng **Model trả lời nhân viên** hoặc **Model trả lời khách hàng / nhóm** đạt và ghi đúng nhà cung cấp, model.
2. Nhắn cho bot trên Zalo: một câu tra tồn kho hoặc đơn hàng rồi so với ERP, một câu nối tiếp để chắc bot nhớ câu trước, một câu hỏi tài liệu, một câu ngoài quyền của người hỏi (bot phải từ chối).
3. **Agents AI → [Phiên agent](./agent-sessions.md)**: lượt vừa rồi ghi **Native** và liệt kê công cụ đã gọi.

Muốn thử trước mà chưa đổi bot đang trả lời khách: tạo agent mới cho khách, chép đủ prompt, công cụ, nhãn tài liệu và hướng dẫn từ agent cũ, thêm vào một **Bộ điều phối** mới rồi bấm **Thử**. Ổn thì gán bộ đó cho một kênh ít khách ở tab **Kênh**.

## Khác biệt nên biết

- Agent nội bộ chạy native nhận được [việc giao trên app](./agent-tasks.md) và đổi được trạng thái việc khi [báo tiến độ trong nhóm nội bộ](./dong-nghiep.md). Agent Langflow chỉ ghi chú.
- Một lượt native tối đa 2 phút trên Zalo OA, 45 giây trên Zalo cá nhân, và 8 lần gọi công cụ. Đổi số lần ở mục **Model AI** của agent nếu agent hay phải tra nhiều bước.
- Trên Zalo cá nhân, phiên đang chat dở lúc chuyển bắt đầu trí nhớ hỏi đáp mới. Tin gần đây vẫn có trong ngữ cảnh.
- Agent native dùng model riêng của mình. Muốn bot vẫn trả lời khi model đó lỗi thì chọn [model dự phòng cho agent](/usage/ai-settings#model-du-phong-agent). Mặc định không có.

::: warning Mọi nhóm Zalo OA
Trên Langflow, cả nhóm dùng chung một cuộc hội thoại. Trên native, bot chỉ nhớ tin của chính người đang hỏi và câu bot đã trả lời họ. Nhóm bật **Trợ lý nhóm** thì mỗi lượt bot được gọi đều đọc kèm khoảng 12 tin gần nhất của cả nhóm. Khách hỏi nối tiếp câu của người khác trong nhóm có thể phải nhắc lại. Nhóm trên Zalo cá nhân không bị khác biệt này.
:::

## Quay lại Langflow

Chỉ được khi máy chủ Langflow và cấu hình của nó còn đó. Mở agent, đưa phiên bản trước khi chuyển về từ **Lịch sử phiên bản** rồi lưu. App gọi thử flow trước và từ chối nếu flow không trả lời. Flow không biết các câu đã hỏi trong lúc chạy native.

## 3. Gỡ Langflow khỏi máy chủ

Phần này cho người vận hành máy chủ. Tới hết bước dừng container vẫn quay lại được, bước xoá thì không.

### Chắc rằng không còn ai dùng

Thẻ **… agent còn chạy Langflow** ở **Agents AI** biến mất khi công ty đó đã chuyển xong. Kiểm lại cả máy chủ bằng truy vấn chỉ đọc:

```sql
-- Agent chưa chuyển, ở mọi công ty, kể cả agent đang tắt.
SELECT tenant_id, `key`, name, kind, audience, is_active
FROM ai_agents
WHERE runtime <> 'native';

-- Việc trình duyệt còn chạy trên flow.
SELECT id, tenant_id, agent_id, status
FROM browser_tasks
WHERE runtime = 'langflow' AND status IN ('queued', 'running', 'waiting_for_human');
```

**Đi tiếp khi** cả hai truy vấn không trả dòng nào. Agent đang tắt cũng cần chuyển: bật lại sau khi gỡ Langflow thì nó im lặng. Xem thêm danh sách flow trong Langflow để biết có flow nào phục vụ hệ thống khác ngoài CQA.

### Sao lưu

- **Database của Langflow**: `pg_dump` riêng database đó, rồi mở thử bằng `pg_restore --list`.
- **Thư mục compose, dữ liệu và `.env` của Langflow**, gồm khoá mã hoá (`LANGFLOW_SECRET_KEY`). Thiếu khoá này thì bản sao lưu không mở được các khoá đã lưu trong Langflow.
- **Flow**: chạy `scripts/export_langflow_flows.py` nếu muốn có bản đọc được, đã che khoá.

Bản sao lưu chứa khoá thật. Để ở nơi chỉ quản trị viên đọc được, không đưa vào git.

### Dừng và bỏ cấu hình

Dừng container Langflow (`docker stop`), chưa xoá, rồi hỏi thử lại từng bot. Sau đó bỏ cấu hình trong `.env` của CQA và tạo lại container `app`:

| Biến | Còn dùng cho | Làm gì |
| --- | --- | --- |
| `LANGFLOW_API_URL`, `LANGFLOW_FLOW_ID`, `LANGFLOW_PUBLIC_FLOW_ID` | Chỉ các flow | Bỏ |
| `LANGFLOW_API_KEY` | Các flow, và làm khóa OpenAI thay thế khi nhà cung cấp mặc định là OpenAI mà công ty chưa lưu khóa | Lưu khóa OpenAI ở **Cài đặt → Cấu hình AI** của từng công ty, rồi bỏ |
| `LANGFLOW_EMBEDDING_API_KEY` | Tạo vector cho tài liệu chatbot, kho Google Drive và trí nhớ chat, khi không có `CHAT_MEMORY_EMBEDDING_API_KEY` và công ty chưa lưu khóa OpenAI | **Giữ**, hoặc đặt `CHAT_MEMORY_EMBEDDING_API_KEY` trước, giữ nguyên model đang dùng |
| `LANGFLOW_EMBEDDING_MODEL`, `LANGFLOW_EMBEDDING_BASE_URL` | Bản ghi hội thoại thô trong Astra, mặc định tắt | **Giữ** nếu `ASTRA_RAW_CHAT_HISTORY_WRITE` đang bật |
| `ASTRA_DB_*`, `CHAT_MEMORY_*` | Không thuộc Langflow | **Giữ** |

Giá trị từng lưu trong app nằm ở `app_settings`, các khoá `ai_engine_langflow_url`, `ai_engine_langflow_token`, `ai_engine_langflow_flow_id`, `ai_engine_langflow_public_flow_id`. Giao diện không còn chỗ xoá bốn dòng này nên xoá trong database. Đừng xoá `ai_engine_system_prompt*`.

### Xoá

1. Xem ai còn dùng chung trước khi xoá: `docker network inspect` với mạng của Langflow, và xem dịch vụ nào trên máy chủ gắn vào địa chỉ gateway của mạng đó. Còn dùng chung thì chỉ `docker rm` container Langflow, không `docker compose down`, vì lệnh đó xoá cả mạng.
2. Xoá image bằng `docker image rm`.
3. Xoá đúng database của Langflow. Tài khoản database có thể sở hữu cả database khác: kiểm tra trước, còn dùng thì giữ tài khoản.
4. Xoá thư mục dữ liệu, rồi bỏ tên miền, đường hầm và cấu hình reverse proxy của Langflow.

Không dùng `docker system prune`, `docker network prune` hay `docker volume prune` trên máy chủ dùng chung: các lệnh đó xoá cả thứ của hệ thống khác.

### Đổi các khoá từng nằm trong Langflow

Khoá đã lưu trong Langflow vẫn còn trong bản sao lưu, nên tạo khoá mới rồi thu hồi khoá cũ:

- Khoá nhà cung cấp AI mà flow dùng. Khoá nào CQA cũng đang dùng thì lưu khoá mới ở **Cài đặt → Cấu hình AI** trước.
- Token Astra DB. CQA đang dùng cùng token thì cập nhật ở **AI Engines → Bộ nhớ Astra DB** và `.env` trước.
- Hai token agent ở **AI Engines → Cloudify ERP**.

## Phần còn lại trong mã nguồn

Mã chạy Langflow vẫn còn trong backend cho công ty chưa chuyển và để đọc lịch sử cũ. Không agent nào có `runtime = 'langflow'` thì phần mã này không chạy.
