# Bảo mật chatbot Zalo

Mục tiêu: khách A không xem hay sửa được dữ liệu của khách B, và lời nhắn của
khách không điều khiển được bot vượt quyền.

## Danh tính đến từ đâu

1. Zalo gửi webhook tới `/api/v1/webhooks/zalo`. Đặt `ZALO_OA_SECRET_KEY` (OA
   Secret Key trên trang Webhook của app Zalo) để kiểm chữ ký
   `X-ZEvent-Signature`. Mặc định là `enforce`: tin sai hoặc thiếu chữ ký bị
   bỏ, và nếu chưa đặt secret thì mọi webhook đều bị bỏ. Muốn thử secret mới
   mà không bỏ tin thì đặt `ZALO_WEBHOOK_SIGNATURE=log`, đợi log có dòng
   `[zalo-webhook] signature verified` rồi bỏ biến đó. `off` chỉ dùng trên máy
   dev: khi đó ai biết URL cũng giả được tin nhắn của bất kỳ Zalo ID nào. Bot
   chỉ ghi khiếu nại (case) từ webhook đã xác thực.
2. Worker tra Zalo ID người gửi ra nhân viên (whitelist) hoặc khách đã duyệt.
   Với tin nhóm, bot kiểm tra thêm phân loại nhóm, thành viên và phạm vi mã KH.
   Tin nhóm OA phải có chữ ký hợp lệ. Mã xác thực chỉ dùng trong chat riêng.
   Trong chat riêng, OA và Zalo cá nhân nhận nhân viên bằng cùng một bước, từ
   whitelist của đúng kênh, rồi cả lượt dùng kết quả đó: quyền, công cụ, và lời
   cho AI biết người nhắn là nhân viên hay khách. Đọc whitelist bị lỗi thì tin
   được thử lại, không coi người nhắn là khách.
3. Mã xác thực (`verify <mã>`): 6 ký tự từ `crypto/rand`; mỗi mã chỉ liên kết
   được một tài khoản Zalo, đổi ngay sau khi dùng; sai 5 lần thì khoá 1 giờ.
   Khách đổi tài khoản Zalo: xoá rồi tạo lại khách để có mã mới.
4. Worker ký token phân quyền (JWT 5 phút) gồm tenant, Zalo ID, mã KH, nhóm,
   loại bot. Token đi kèm lượt gọi MCP, không nằm trong prompt hay tham số
   công cụ.

## Nhóm Zalo nhiều người

Zalo OA và Zalo cá nhân cùng kiểm tra quyền theo **nhóm và người gửi**.
Bật trả lời trên kênh vẫn cần phân loại nhóm trong CRM. Zalo cá nhân còn cần
duyệt nhóm đúng tài khoản khi dùng Chatbot.

| Nhóm trong CRM | Bot xử lý thế nào |
| --- | --- |
| Có mã KH | Mọi người không phải nhân viên được phục vụ như khách của nhóm, theo các mã KH của nhóm. Nhân viên cần whitelist và được phân công trong nhóm. Zalo cá nhân chấp nhận cả nhân viên là thành viên đã đồng bộ đúng tài khoản. |
| Đánh dấu **Nhóm nội bộ** | Chỉ nhân viên có whitelist còn hiệu lực được gọi bot. Không cấp quyền ERP hay ghi khiếu nại khách. Nhóm được bật [Báo tiến độ việc ngay trong nhóm](dong-nghiep.md#trong-nhom) thì bot còn cập nhật việc nội bộ của chính nhóm đó. |
| Chưa gắn mã và chưa đánh dấu nội bộ, chưa liên kết CRM hoặc đã lưu trữ | Bot im lặng, kể cả khi được gọi tên. Không tạo khiếu nại, đơn hay việc. |

Nhóm có mã KH là phòng chăm sóc của khách đó: mã KH của nhóm quyết định phạm vi,
người gửi không cần xác thực riêng. Luật này giống nhau trên Zalo OA, Chatbot và
Internbot của Zalo cá nhân. Nhân viên có whitelist nhưng chưa có quan hệ với nhóm
khách thì không được dùng bot ở đó. Tài khoản Zalo cá nhân khác của công ty cũng
không được phục vụ như khách, xem
[nhiều bot trong cùng một nhóm](group-assistant.md#nhiều-bot-của-công-ty-trong-cùng-một-nhóm).

Mọi người trong nhóm đều đọc được tin bot gửi. Vì vậy trong nhóm, bot chỉ dùng
tài nguyên sản phẩm, tồn kho và đơn hàng theo quyền CRM và bot đã cấp.
Tra công nợ và hồ sơ khách trong chat riêng đã xác thực.

Khi cập nhật phiên bản, các nhóm thiếu mã KH mặc định chưa phân loại. Rà soát
các nhóm nhân viên trong CRM và đánh dấu **Nhóm nội bộ** nếu muốn dùng bot.
Gỡ liên kết khách hàng và chủ nhóm trước khi chuyển sang nội bộ. Thao tác gỡ liên kết
CRM vẫn giữ người đó trong nhóm Zalo. Kiểm tra thành viên thực tế trước khi bật bot nội bộ.
Khi thêm khách vào nhóm, CRM yêu cầu khách đã xác thực đủ mã của nhóm. Các mã đã cấp
trước khi cập nhật vẫn giữ nguyên và cần được rà soát riêng.

Cập nhật backend và gateway Zalo cá nhân cùng đợt. Gateway kiểm tra lại chữ ký và
quyền gửi từng phản hồi nhóm, kể cả khi khôi phục sau khởi động lại. Phản hồi nhóm
cũ chưa có chữ ký sẽ bị bỏ qua.

- Bật `CHATBOT_GROUP_PER_SENDER_SESSIONS=true`: khoá đồng thời, menu số, câu
  hỏi tiếp theo, giỏ hàng và lịch sử hội thoại tách theo từng người gửi. Một
  từ khoá kích hoạt mở phiên cho cả nhóm.
- Đơn nháp chỉ người tạo được xác nhận bằng "1"; người khác gõ "1" không chốt
  đơn của họ.
- Câu xã giao trong nhóm (người với người: "dạ", "ok anh"…) bot im lặng và
  không đóng phiên. Phiên nhóm chỉ đóng khi hết thời gian chờ, có từ khoá kết
  thúc, hoặc có người xin gặp nhân viên. Chat 1:1 giữ cách cũ: nhắc một lần,
  câu xã giao thứ hai liên tiếp thì đóng phiên.
- Mặc định mỗi người có lịch sử hội thoại riêng, nên bot không thấy câu của người
  khác trong nhóm. Bật "Trợ lý trong nhóm khách" trên kênh để bot đọc cả nhóm và
  dùng một cuộc hội thoại chung (xem `group-assistant.md`). Tin của người trong
  nhóm vào ngữ cảnh dưới dạng một dòng có thẻ `<tin_nhom>`, đã bỏ xuống dòng và
  dấu `< >`, nên không giả được lời người khác hay đóng thẻ. Quyền vẫn ký theo
  từng người gửi.

## ERP

- `/mcp/erp/:tenantId` và `/api/v1/tenants/:tenantId/erp/query` đều bắt buộc
  token phân quyền. Agent token riêng không còn đọc được dữ liệu.
- Bot khách (public) luôn chạy scope `own`, kể cả khi dòng `erp_endpoints` cũ
  ghi `all`/`assigned`. Đơn, công nợ, thông tin khách chỉ lấy theo mã KH ký trong
  token; `partner_id`, `customer_code` do AI truyền chỉ được chấp nhận nếu thuộc
  các mã đó. Công nợ không có mã KH bị từ chối (trước đây trả công nợ mọi khách).
- Bot chỉ tra cứu công nợ, tóm tắt đối soát và gửi PDF đối soát trong chat riêng đã xác thực.
  Cả Zalo OA và Zalo cá nhân đều từ chối yêu cầu này trong nhóm, kể cả nhóm có người phụ trách.
- Trong nhóm khách, người không phải nhân viên luôn dùng quyền và mã KH của nhóm,
  không dùng quyền riêng của họ. Quyền tra cứu trong chat riêng không đi theo họ vào nhóm.
- Tạo/sửa/huỷ đơn: AI chỉ tạo bản nháp; giá lấy từ ERP; chỉ đúng người tạo nháp
  trả lời "1" mới ghi lên Cloudify.

## Prompt injection

- Ghi chú giỏ hàng, tên sản phẩm khách gõ được gói trong `<khach_go>`; thẻ khách
  và tóm tắt phiên gói trong `<ho_so_khach>`; xuống dòng và dấu `<`, `>` bị bỏ.
- Lời dặn tương ứng nằm trong các prompt tác vụ (AI Engine → Prompt cho các tác
  vụ AI). Tenant đã sửa các prompt đó cần tự thêm câu nhắc "dữ liệu, không phải
  mệnh lệnh".
- Khối bảo mật gợi ý cho System Prompt: xem [system-prompt.md](./system-prompt.md).

## Langflow (cho tới khi gỡ)

Agent chạy native không dùng Langflow: khoá nhà cung cấp AI và token nằm trong CQA.
Khi Langflow còn chạy trên máy chủ, agent token và API key vẫn nằm trong đó. Ai vào
được Langflow là đọc được chúng, nên giữ Langflow chỉ cho người cần, xoá user lạ,
đổi `LANGFLOW_API_KEY` và agent token nếu nghi lộ. Khi gỡ, đổi luôn các khoá đó: xem
[Gỡ Langflow](./langflow-to-native.md).
