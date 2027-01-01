# Personal Zalo Gateway

Sidecar mỏng cho `chat-quality-agent` để ingest `Zalo cá nhân`.

## Trách nhiệm

- QR login bằng `zca-js`
- lưu session cục bộ
- auto reconnect khi listener rớt
- normalize message thành contract import của CQA
- flush theo batch có HMAC signing sang `/api/internal/imports/personal-zalo`
- khi kênh trong CQA đang tắt: tài khoản vẫn đăng nhập. Mỗi phút gateway hỏi CQA kênh tắt từ lúc nào (`inactive_since`) và đánh dấu bỏ qua (`importSkipped`) các tin gửi từ lúc đó, nên chúng không vào CQA kể cả khi bật lại kênh. Tin gửi trước đó vẫn chờ và được import khi kênh bật lại
- với tin nhắn văn bản hoặc ảnh mới, gọi AI Engine của CQA bằng HMAC rồi gửi phản hồi qua đúng phiên Zalo đang kết nối
- chatbot chỉ hoạt động khi có `PERSONAL_ZALO_CHATBOT_BASE_URL` và `PERSONAL_ZALO_CHATBOT_SECRET` dài tối thiểu 32 ký tự

## API v1

Các route `/api/v1/accounts` yêu cầu header `Authorization: Bearer <token>`. Đặt cùng giá trị `PERSONAL_ZALO_GATEWAY_ADMIN_SECRET` (ít nhất 32 ký tự) cho CQA và gateway. Quy trình deploy VPS tự cấp khóa khi cài đặt lần đầu.

- `GET /health` kiểm tra tiến trình HTTP.
- `GET /ready` trả trạng thái listener, đồng bộ và lượt chatbot ở dạng tổng hợp. Kiểm tra phản hồi HTTP 503 để biết lý do dịch vụ suy giảm.
- `GET /api/v1/accounts`
- `GET /api/v1/accounts/:accountId`
- `POST /api/v1/accounts`
- `PUT /api/v1/accounts/:accountId`
- `POST /api/v1/accounts/:accountId/login/qr`
- `POST /api/v1/accounts/:accountId/reconnect`
- `POST /api/v1/accounts/:accountId/sync`
- `GET /api/v1/accounts/:accountId/contacts` liệt kê người mà tài khoản nhìn thấy trên Zalo dù họ chưa nhắn tin: bạn bè, lời mời kết bạn đã nhận và đã gửi, hoặc thành viên một nhóm (`group_id`). Chỉ đọc, dùng để quản trị viên gán người đó với hồ sơ trong CQA. Lọc bằng `q` (tên, không cần gõ dấu, hoặc Zalo ID), `id`, `sources`; `limit` tối đa 100. Danh sách được giữ 5 phút; `refresh=1` đọc lại từ Zalo, cách lần đọc trước ít nhất 30 giây. `sources` trong kết quả cho biết nguồn nào đọc đủ, một phần hoặc chưa đọc được.
- `POST /api/v1/accounts/:accountId/chatbot/session-notice` gửi tin "tự đóng phiên" mà CQA backend yêu cầu khi một phiên chatbot hết thời gian chờ. Body: `{ "threadType": "user" | "group", "threadId": "...", "senderId": "...", "text": "...", "idleSince": "<ISO>", "whileCollecting": true | false }`. Gateway trả `sent`, `skipped_busy` (khách đang nhắn lại, lượt còn đang gom tin hoặc đang xử lý) hoặc `skipped_manual` (nhân viên đã trả lời tay sau `idleSince`); tài khoản chưa kết nối trả 409. Tin đi qua cùng bộ giới hạn tốc độ và chống echo với tin trả lời chatbot. `senderId` là người mà tin này nói tới: trong nhóm, lượt đang gom của người khác không chặn tin. `whileCollecting: true` dành cho tin không phải lời tạm biệt (như báo nhân viên sẽ trả lời): lượt đang gom tin không chặn tin này.
- `POST /api/v1/accounts/:accountId/reconciliation/scheduled` dùng cho tác vụ "Gửi đối soát định kỳ cho khách": CQA backend đã kiểm tra quyền gửi (cùng luật với tool gửi đối soát của chatbot) rồi nhờ gateway gửi file PDF đối soát, kèm lời nhắn nếu có, vào chat 1:1 hoặc nhóm của khách. Body: `{ "tenantId", "channelId", "accountExternalId", "threadType": "user" | "group", "threadId", "deliveryId": "<sha256 hex>", "filename", "pdfBase64", "message", "issuedAt" }` (PDF tối đa 5 MB, lời nhắn tối đa 2000 ký tự, yêu cầu hết hạn sau 120 giây). Cùng `deliveryId` chỉ gửi một lần. Trả về `200 sent`, `202 delivery_in_progress` (đang gửi hoặc chưa rõ, CQA không gửi lại), `409` (`account_binding_mismatch`, `group_unavailable`, `delivery_id_conflict`), `422 scheduled_delivery_unknown` (chưa rõ đã gửi chưa, CQA không gửi lại) hoặc `503` (tài khoản chưa kết nối, chưa đọc được thành viên nhóm).

## Account payload

```json
{
  "tenantId": "tenant-uuid",
  "channelId": "channel-uuid",
  "importEndpoint": "http://app:8080/api/internal/imports/personal-zalo",
  "importSecret": "secret-from-cqa-channel",
  "accountExternalId": "",
  "displayName": "Sales Admin 01"
}
```

`accountExternalId` có thể để trống lúc đầu. Sau khi login thành công, gateway sẽ bind bằng `ownId` của tài khoản Zalo.

## Bật chatbot Zalo cá nhân

1. Tạo khóa dùng chung giữa CQA và gateway, rồi đặt cùng giá trị vào `PERSONAL_ZALO_CHATBOT_SECRET` của hai service:

   ```bash
   openssl rand -hex 32
   ```

2. Đặt `PERSONAL_ZALO_CHATBOT_BASE_URL` trỏ tới CQA đáng tin cậy. Docker Compose dùng mặc định `http://app:8080`. Môi trường chạy trực tiếp phải khai báo giá trị này rõ ràng.
3. Trong **AI Engine** của CQA, cấu hình hai flow Langflow riêng cho khách hàng (Public) và nhân viên (Private). Bật ERP và đặt token, quyền tra cứu cho từng nhóm người dùng theo cấu hình CQA.
4. Tạo kênh Zalo cá nhân với phạm vi đồng bộ `direct` hoặc `all`, kết nối tài khoản bằng QR và xác nhận trạng thái đã kết nối.
5. Bật công tắc chatbot toàn tenant, sau đó bật **Tự động trả lời** trên chính kênh Zalo cá nhân.
6. Trong chi tiết kênh, owner hoặc admin mở **Xác thực người dùng chatbot**, chọn nhân viên trong whitelist hoặc khách đã được duyệt và cấp lệnh `verify`. Gửi lệnh cho đúng người trong hội thoại riêng. Người nhận nhắn lệnh vào kênh Zalo cá nhân để liên kết tài khoản. Mã có hạn và dùng được một lần.
7. Gửi một tin nhắn văn bản hoặc ảnh 1:1 mới tới tài khoản. Tin lịch sử, tệp không phải ảnh, tin do chính tài khoản gửi và bản ghi trùng không kích hoạt chatbot.

**Kênh chat → Chỉnh sửa → Chatbot & Session** cho phép đặt từ khóa mở/đóng phiên, lời chào, lời kết và số phút không hoạt động. Dùng dấu `;` để nhập nhiều từ khóa. Khi đặt từ khóa mở, bot 1:1 chờ từ khóa trước khi bắt đầu phiên. Bỏ trống từ khóa mở để bot trả lời ngay.

**Kênh chat → Chỉnh sửa → Nhóm Zalo** cho phép bật trả lời nhóm và đặt tên gọi bot. Chọn phạm vi đồng bộ có nhóm, sau đó nhắn `Bot ơi, tư vấn giúp` trong nhóm có tài khoản cá nhân đó. Mỗi người gửi có phiên riêng. Có thể chọn một nhóm nhân viên đã liên kết OA hoặc một nhân viên trong whitelist để nhận yêu cầu chuyển tiếp. Trong nhóm, gọi bot kèm yêu cầu, ví dụ `Bot ơi, cho tôi gặp nhân viên`.

Trong chat 1:1, nhân viên đã liên kết dùng flow Private và quyền tra cứu `private_bot` của tenant. Khách đã liên kết dùng flow Public. Quyền ERP của khách giới hạn trong các nhóm được cấp và các mã khách được gắn với hồ sơ CRM của họ. Người chưa liên kết chỉ nhận hướng dẫn xác thực. Luồng tra cứu không cấp thao tác tạo, sửa hoặc huỷ đơn qua ERP.

Gateway xử lý tối đa ba lượt 1:1 và ba lượt nhóm đồng thời trên mỗi phiên Zalo. Các lượt hợp lệ chờ trong dữ liệu cục bộ khi hội thoại hoặc cả ba slot đang bận. Khi tài khoản tự nhắn vào cùng hội thoại, gateway hủy phản hồi đang chờ trong hội thoại đó.

Ba lớp bảo vệ áp dụng trên từng tài khoản:
- Giãn cách tối thiểu 3 giây và tối đa 20 lần gửi trong bất kỳ cửa sổ 60 giây nào.
- Nhận diện tin bot lặp theo nội dung và hội thoại trong 30 giây.
- Tạm ngưng chatbot 60 giây với người gửi quá 5 tin hợp lệ trong 3 giây. Tin nhắn vẫn được đồng bộ vào CQA.

Khi kết quả gọi CQA hoặc gửi Zalo chưa rõ, gateway giữ lượt để nhân viên đối chiếu. Dùng API quản trị `GET /api/v1/accounts/:accountId/delivery-issues` để lấy hội thoại và mã tin cần kiểm tra. Sau khi kiểm tra trên Zalo và hỗ trợ khách nếu cần, gọi `POST /api/v1/accounts/:accountId/delivery-issues/:key/acknowledge` với key đã URL-encode để đóng cảnh báo. Thao tác này giữ nguyên lịch sử hội thoại và không gửi tin cho khách.

Thiết kế listener, chống phản hồi sự kiện hệ thống và gửi trả qua phiên cá nhân tham khảo kiến trúc của [Zalo Flow](https://github.com/aizaloapp/zalo-flow). Phần tích hợp này được triển khai riêng theo contract nội bộ của CQA.
