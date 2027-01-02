# Phiên agent

Mở **Agents AI → Phiên agent** để kiểm tra một lần agent nhận câu hỏi hoặc xử lý việc. Tab này dành cho Owner hoặc Admin có quyền xem AI Agents. Một số nguồn có yêu cầu bổ sung.

## Kiểm tra một câu trả lời

1. Tìm ở cột trái theo người hỏi, nhóm, mã khách hoặc một phần nội dung yêu cầu. Bấm một trạng thái để lọc; nguồn và agent nằm sau nút bộ lọc.
2. Mở đúng thời điểm. Phiên mở ở bên phải: agent nào nhận việc, model, kênh, công cụ được gọi và kết quả cuối cùng.
3. Nếu bot trả lời sai khách hoặc thiếu thông tin, đối chiếu đối tượng và quyền trong phiên với [CRM Khách hàng](/usage/crm) và [bộ điều phối](./agents.md) của kênh.
4. Với [việc trình duyệt](./browser-tasks.md), đọc kỹ bước đang chờ trước khi duyệt. Đường dẫn cũ `?tab=browser-tasks` cũng mở **Phiên agent**.

## Màn hình

- **Tên phiên** là tên ngắn theo chủ đề do AI đặt, xem [Tên phiên](#ten-phien). Nguyên văn yêu cầu nằm trong nội dung phiên.
- **Danh sách** xếp theo ngày, phiên mới nhất ở trên. Kéo gần hết thì tự tải tiếp. Phiên trong nhóm hiện ảnh nhóm, phiên
  nhắn riêng hiện ảnh người yêu cầu, kèm logo kênh.
- **Ảnh** của người giao việc trên app là ảnh hồ sơ tài khoản. Người nhắn trên Zalo là ảnh nhân viên CQA đang giữ hoặc ảnh
  Zalo của họ. Ảnh nhóm lấy từ kênh, như ở trang **Tin nhắn**. Chưa có ảnh thì hiện chữ cái đầu tên hoặc biểu tượng nhóm.
- **Nội dung phiên** đọc từ trên xuống. Từ ba lời gọi công cụ liền nhau được gom thành một dòng, bấm vào để xem từng lời gọi.
  Phiên đang chạy mở ở bước mới nhất và tự chạy theo; kéo lên đọc lại thì màn hình đứng yên.
- **Khung dưới cùng** luôn thấy được: kế hoạch và việc chờ duyệt của tác vụ trình duyệt. Đây không phải ô chat, không nhắn
  được cho khách hay agent từ đây.
- **Điện thoại**: phiên mở thành một màn hình riêng, nút quay lại đưa về đúng chỗ đang đọc trong danh sách.
- Nút **…** cạnh ô tìm có **Làm mới**, **Cấu hình agent**, **Chọn phiên để xóa**, **Xóa theo bộ lọc** và **Thời gian lưu**.

Phiên có thể ẩn tham số nhạy cảm hoặc chỉ ghi trạng thái công cụ. Thiếu nội dung kết quả trên màn hình chưa đủ để kết luận công cụ trả về rỗng.

## Tên phiên

Mỗi phiên hiện tên ngắn theo chủ đề, ví dụ “Chào em, cho chị hỏi FF800 size L còn hàng không” thành **Tồn kho FF800 size L**.

- **Ai đặt**: model của tác vụ **Đặt tên** ([Cấu hình AI](/usage/ai-settings#_2-chon-model-cho-tung-viec)), cùng model đang đặt tên cuộc chat, việc nội bộ và khiếu nại. Sửa cách đặt tên ở **AI Engines → Prompt**, mục **Đặt tên phiên agent**.
- **Áp dụng cho mọi nguồn**: Zalo OA, Zalo cá nhân, Internbot, console thử, việc giao và việc trình duyệt. Việc giao có tên riêng thì dùng đúng tên đó, không gọi AI. Việc chưa có tên, hoặc tên chỉ là đoạn đầu của yêu cầu, được AI đặt tên, các lượt chạy sau trong bảy ngày dùng lại tên đó.
- **Tin nối tiếp** như “còn màu đen không” được đặt tên theo phiên liền trước của cùng người trong cùng cuộc chat, cách nhau không quá 30 phút. Phiên của Sales agent không được dùng để đặt tên cho phiên của agent khác.
- **Đặt tên chạy song song**, không làm chậm và không đổi câu trả lời. Lúc mới bắt đầu, hoặc khi AI lỗi, phiên hiện dòng đầu của yêu cầu. Phiên không có yêu cầu thì hiện tên nguồn.
- **AI đọc gì**: lời người nhắn (trên Zalo OA kèm mô tả ảnh, video họ gửi, nếu app đã đọc) và tên phiên liền trước; không đọc câu trả lời hay kết quả công cụ. Phần này được gửi cho nhà cung cấp của model **Đặt tên**, có thể khác nhà cung cấp của agent, và chỉ bằng API key của công ty.
- **Chi phí**: mỗi phiên thêm một lần gọi model ngắn, nên chọn model nhẹ. Ghi theo tác vụ `agent_session_title`.
- Ai không xem được phiên thì cũng không thấy tên.
- Phiên có từ trước khi có tính năng này giữ tên cũ và chỉ tìm được theo tên đó. Với phiên mới, ô tìm kiếm tìm cả trong tên và trong lời người nhắn.

Cuộc chat ở **Hỏi CQA** (trong app và Telegram) không vào trang này, tên của chúng nằm trong Lịch sử trò chuyện. [MCP ngoài](./mcp.md) chỉ đọc dữ liệu nên không có phiên.

## Nguồn phiên

| Nguồn | Từ đâu |
| --- | --- |
| Chat | Lượt chat Zalo OA / Zalo cá nhân do agent trả lời |
| Console thử | Lượt thử trên console agent, xem thử tài liệu và console Sales (handler gắn nhãn `agentsession.WithSource`) |
| Việc giao | Lượt chạy của agent khi xử lý [việc được giao](./agent-tasks.md) trong app |
| Trình duyệt | Tác vụ Trình duyệt MCP: kế hoạch, từng thao tác, bước chờ duyệt |

## Cách ghi (một mô hình chung)

- Mỗi lượt agent là một **phiên** (`agent_sessions`) với các **sự kiện**
  (`agent_session_events`): `request`, `thinking`, `tool`, `answer`, `error`.
- Mọi lượt agent trình một token quyền đã ký cho ERP MCP. Mỗi
  token có mã riêng (`jti`), phiên lấy khóa từ token này, nên lời gọi tool qua
  MCP (trong tiến trình hoặc qua HTTP) tự vào đúng phiên của lượt đó. Không cần
  sửa từng tool. Lời gọi MCP lẻ (không có lượt nào bắt đầu) thành một phiên đã xong.
- Bối cảnh lấy từ token và phạm vi AI: người yêu cầu, nhóm CRM / nhóm Zalo, kênh,
  mã khách hàng, agent, model, lượt khiếu nại hoặc việc nội bộ.
- Khiếu nại / việc nội bộ mà tool tạo ra trong lượt (`customer_case_events`) tự
  gắn vào phiên, hiện thành chip mở thẳng sang Quản trị.
- Tác vụ trình duyệt không ghi lại: trang đọc thẳng bảng `browser_tasks`. Nút
  duyệt, từ chối, xác nhận đã kiểm tra do backend gửi kèm phiên (`actions`),
  giao diện chỉ gọi đúng đường dẫn đó.
- Mỗi phiên ghi **bản cấu hình** (`agent_sessions.setup_id`): agent đã được trang
  bị gì lúc chạy. Nội dung nằm ở bảng `agent_setups`, mã tính từ chính nội dung
  nên cùng mã là cùng cấu hình, chạy bao nhiêu lượt cũng chỉ lưu một bản.
  - Gồm: agent (vai trò, công cụ, nhãn tài liệu, cẩm nang tự viết, cài đặt,
    model), giọng của Bộ điều phối, các quy tắc trả lời của lượt đó và công cụ
    được ký cho người đang hỏi. Vì vậy hai người khác quyền có thể ra hai mã.
  - Lấy từ chính những gì lượt chat đang giữ trong bộ nhớ khi ghép prompt
    (`agents.Plan.Setup`), không đọc lại từ cài đặt. Có người sửa agent, Bộ điều
    phối hay quy tắc ngay lúc đó thì phiên vẫn giữ đúng bản đã dùng.
  - Lưu nền cùng lúc với phiên. Lưu lỗi thì phiên vẫn được ghi, chỉ để trống mã;
    chạy lại cùng lượt không đổi mã đã có.
  - Không gồm mô tả agent: chỉ Bộ điều phối đọc, và nhiệm vụ bán hàng ghi thêm
    việc của từng khách vào đó.
  - Không gồm phần viết riêng cho từng lượt (tra cứu ERP theo khách và ngày, tư
    vấn sản phẩm, ảnh, khuyến mãi, trí nhớ) và chữ của cẩm nang có sẵn trong app.
    Cẩm nang nào đã đọc thì xem ở các bước của phiên.
  - Lượt của khách chưa xác thực (nhắn riêng trên Zalo OA và Zalo cá nhân) ghi
    thêm mọi quy tắc cố định của lượt đó: trả lời khách chưa xác thực, tư vấn sản
    phẩm, khiếu nại, ảnh tài liệu, khuyến mãi. Mọi khách như vậy của một agent dùng
    chung một mã, lượt có tiếp nhận khiếu nại là một mã khác.
  - Chưa có mã: nhóm Zalo cá nhân chưa gắn khách, bản nháp Internbot, việc giao
    trong app và màn hình thử.
- Tham số tool có khóa nhạy cảm (`token`, `password`, `secret`, `api_key`,
  `authorization`, `otp`, `cookie`) bị che trước khi lưu. Văn bản dài bị cắt.
- Ghi bất đồng bộ, không chặn lượt chat; hàng đợi đầy thì bỏ sự kiện và ghi log.

## Quyền và lưu trữ

- Xem: owner/admin có quyền `ai_agent_management` (đọc). Phiên của Sales agent
  cần thêm `sales_agent_management`. Phiên được xét theo id agent đã ghi (phiên
  Langflow cũ đổi key sang id lúc ghi), nên agent mới dùng lại key của agent đã xóa
  không mở được phiên cũ. Nút duyệt cần quyền ghi tương ứng.
- Phiên của [trợ lý riêng](./my-assistants.md#ai-thay-va-lam-đuoc-gi) chỉ chủ của trợ lý đó và chủ
  tài khoản thấy, mở, soát hay xóa được; admin khác không thấy.
- Phiên [việc giao](./agent-tasks.md) cho agent của công ty theo đúng quyền xem ở tab **Giao việc**: người giao và chủ tài
  khoản luôn thấy, admin khác chỉ thấy khi có quyền xem dữ liệu mà việc đã đọc. Việc đã đọc ghi chú Google Drive không mở cho
  mọi nhân viên thì admin khác không thấy. Việc đã xóa thì không còn biết đã đọc gì, nên cũng chỉ người giao và chủ tài khoản thấy.
- Tham số tool không phải JSON không được lưu. Lỗi chỉ giữ 600 ký tự đầu; lỗi từ
  dịch vụ ngoài (như model AI) chỉ giữ mã HTTP và mã lỗi ngắn, không giữ nội dung phản hồi.
- Phiên lỗi vì nhà cung cấp AI ghi rõ lý do và chỗ sửa: hết hạn mức hoặc chưa kích hoạt thanh
  toán, khóa API không được nhận, chưa có khóa, không có model đang chọn, quá nhiều yêu cầu.
  Xem thêm [Tình trạng nhà cung cấp AI](/usage/ai-settings#tinh-trang-nha-cung-cap).
- Kết quả tool chỉ được lưu khi tool đó dành cho khách (tầng `public` trong
  danh mục tool). Tool chỉ dành cho nhân viên và tool ngoài danh mục (SePay,
  báo cáo) chỉ lưu tên, tham số, trạng thái (`agents.ToolResultShareable`).
- Lượt nhân viên có quyền tra cứu SePay không được ghi trong Phiên agent. Nội dung
  của lượt này chỉ hiển thị trong cuộc chat đã yêu cầu.
- Trang tự làm mới khi có phiên mới (tín hiệu `agent_sessions_updated`) và đọc
  lại mỗi 5 giây khi còn phiên đang chạy.

## AI soát phiên

Bấm **AI soát phiên**, chọn tối đa 10 phiên rồi bấm **AI soát** (hoặc bấm
**AI soát phiên này** trong chi tiết). AI của tenant đọc các bước agent đã làm
cùng vai trò, hướng dẫn, quy tắc và công cụ của agent, rồi trả về: nguyên
nhân, bằng chứng (phiên nào), việc nên làm, và một quy tắc gợi ý khi đúng là
thiếu cách làm. Nên chọn cả phiên tốt và phiên chưa tốt cùng loại việc.

- Không lưu kết quả, không sửa vai trò hay quy tắc của agent, không gửi tin,
  không chạy lại lượt chat. Như khi mở xem trước prompt hoặc khi có tin chat,
  cẩm nang có danh sách công cụ đã cũ được AI ghép lại công cụ ở nền. Quản lý tự
  chép quy tắc sang **AI Engines → Prompt tác vụ** nếu đồng ý.
- AI được yêu cầu chọn cách sửa nhỏ nhất: sửa hay rút gọn quy tắc cũ trước khi
  thêm quy tắc mới; gốc ở công cụ hay tài liệu thì nói đúng chỗ đó. Không thấy
  gì cần sửa là kết quả hợp lệ.
- AI đọc trang bị của agent đúng như màn hình xem trước prompt
  (`buildPromptPreview`), kèm giọng của đội. Đây là cấu hình hiện tại. Phiên có bản
  cấu hình thì AI đọc thêm những điểm lúc chạy khác hiện tại (công cụ, model, nhãn
  tài liệu, cài đặt, quy tắc), để tìm đúng nguyên nhân và không đề xuất lại việc đã
  sửa. Phiên không có bản cấu hình thì AI được báo rõ là không biết.
  Phiên có bản cấu hình thì AI đọc trang bị theo đúng quyền của lượt đó: khách chưa
  xác thực, hay nhóm nội bộ chỉ được tra tài liệu, không bị đọc nhầm thành khách đã
  xác thực.
- Tên, mã khách, tên nhóm gắn với phiên, số điện thoại và mọi dãy từ 9 chữ số
  được che trước khi gửi cho AI. Tên trùng từ thông thường ("Anh", "Hàng") chỉ
  được che khi đi sau lời xưng hô hoặc trước "ơi". Không che được tên người khác
  nằm trong nội dung tin, và tên một chữ viết thường (ví dụ "lan"). Quy tắc gợi
  ý còn dính thông tin đã che thì bị bỏ.
- Nhận định không dẫn được phiên nào trong các phiên đã chọn thì bị bỏ.
- Prompt sửa được ở AI Engines (**Agents: AI soát phiên agent**). Model và thứ tự
  dự phòng chọn ở **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ**. Chi phí
  ghi vào nhật ký chi phí theo tác vụ `agent_run_review`.
- Chỉ dùng API key AI của chính tenant, không dùng key chung của máy chủ.
- Chỉ soát phiên chat, console và việc giao đã xong; không soát tác vụ trình duyệt.
- Cần quyền ghi `ai_agent_management` và quyền đọc `ai_engines`, tối đa 6 lần mỗi
  phút một người; phiên nào người dùng không xem được thì không soát được. Mỗi
  lần soát ghi nhật ký hoạt động (`agent_sessions.review`).

## Lưu trữ và xóa

- Lưu 2 tầng, dọn mỗi giờ (lần đầu 1 phút sau khi khởi động):
  - **Bước** (suy nghĩ, lời gọi tool, log trình duyệt): giữ
    `AGENT_SESSION_RETENTION_DAYS` ngày (mặc định 14). Quá hạn thì xóa bước,
    phiên vẫn còn yêu cầu, kết quả, câu trả lời và báo "đã dọn chi tiết".
  - **Phiên**: giữ `AGENT_SESSION_RUN_RETENTION_DAYS` ngày (mặc định 90,
    không ngắn hơn tầng bước, tối đa 365). Quá hạn thì xóa hẳn.
- Mỗi tenant chỉnh được 2 số này trên trang (**… → Thời gian lưu**, cần quyền ghi
  `ai_agent_management` và `sales_agent_management` vì áp dụng cả phiên Sales).
  Lưu trong `app_settings`, khóa
  `agent_session_retention`. Để 0 là dùng mặc định của máy chủ.
- Bản cấu hình được xóa khi không còn phiên nào trong hạn dùng tới nó.
- Phiên đang chạy (chưa quá 15 phút không cập nhật) và tác vụ trình duyệt chưa
  xong (đang chờ, đang chạy, chờ duyệt, chờ kiểm tra) không bao giờ bị dọn hay xóa.
- Xóa tay trên trang: nút xóa trong chi tiết phiên, **… → Chọn phiên để xóa**,
  hoặc **… → Xóa theo bộ lọc** (xóa các phiên khớp bộ lọc hiện tại
  và cũ hơn mốc đã chọn; trang đếm trước rồi mới hỏi xác nhận). Cần quyền ghi
  `ai_agent_management`; phiên của Sales agent cần thêm quyền ghi
  `sales_agent_management`. Mỗi lần xóa ghi vào nhật ký hoạt động
  (`agent_sessions.delete`).
- Ảnh chụp và file của tác vụ trình duyệt do browser runner giữ, theo
  `BROWSER_MCP_RETENTION_HOURS`; app không xóa các file này.
- Nguồn phiên mới chỉ cần cài `agentsession.Pruner` (dọn theo chính sách) và
  `agentsession.Deleter` (xóa tay), rồi `RegisterPruner` lúc khởi động.

## API

- `GET /api/v1/tenants/:id/agent-sessions?source=&state=&agent=&q=&limit=&before=&before_id=`
  trả `{sessions, next, sources}`. `state`: `active`, `attention`, `done`, `failed`.
- `GET /api/v1/tenants/:id/agent-sessions/:sessionId` trả `{session, events}`.
  `sessionId` có dạng `run:<id>` hoặc `browser:<taskId>`.
- `GET /api/v1/tenants/:id/agent-sessions/photos` nhận cùng tham số với danh sách, trả
  `{photos: {"<sessionId>": {requester, group}}, partial}` cho đúng các phiên của trang đó mà người dùng xem được. Chỉ có
  phiên có ảnh. `partial` là hết giờ khi nhà cung cấp chưa trả lời đủ, nên hỏi lại sau.
- `GET /api/v1/tenants/:id/agent-sessions/:sessionId/requester-photo` trả `{avatar, group_avatar, partial}`: ảnh của
  người yêu cầu nhắn từ Zalo và ảnh nhóm, rỗng khi không có. Quyền như xem phiên.
- `POST /api/v1/tenants/:id/agent-sessions/review` body `{ids}` (tối đa 10) trả
  `{summary, findings: [{cause, title, detail, fix, runs, rule}]}`. 409
  `agent_session_not_reviewable` khi có phiên chưa xong hoặc tác vụ trình duyệt, 409 `ai_not_configured` khi chưa
  có model, 502 `ai_review_failed` khi AI không trả lời được.
- `DELETE /api/v1/tenants/:id/agent-sessions/:sessionId`: xóa 1 phiên. 404 khi
  không thấy, 409 `agent_session_not_deletable` khi phiên đang chạy hoặc thiếu quyền.
- `POST /api/v1/tenants/:id/agent-sessions/delete` body `{ids}` (tối đa 200) trả
  `{deleted, kept}`.
- `POST /api/v1/tenants/:id/agent-sessions/delete-matching?source=&state=&agent=&q=&before=&dry_run=1`
  xóa (hoặc chỉ đếm với `dry_run`) tối đa 5000 phiên khớp bộ lọc, cũ hơn `before`
  (bắt buộc). Trả `{count, more}`.
- `GET|PUT /api/v1/tenants/:id/agent-sessions/retention` đọc/lưu
  `{steps_days, runs_days}`; trả `{policy, default, custom, max_days}`.
