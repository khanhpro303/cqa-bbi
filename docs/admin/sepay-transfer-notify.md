# Báo tiền chuyển khoản vào nhóm (SePay)

SePay gửi webhook về CQA khi tài khoản ngân hàng có giao dịch. CQA lưu mỗi giao dịch một lần.
Mỗi tác vụ **Báo tiền chuyển khoản (SePay)** đang bật sẽ lọc giao dịch rồi gửi đến nhóm Zalo OA, nhóm Zalo cá nhân, Telegram hoặc email theo cấu hình.

## Phân công thao tác

- Owner cấu hình webhook và khoá SePay tại **Cài đặt → Ngân hàng (SePay)**.
- Người có quyền **Tác vụ · Sửa** tạo tác vụ, đổi bộ lọc, gửi thử và gửi lại lượt lỗi.
- Người có quyền **Báo cáo vận hành · Xem** đọc [Nhật ký thu chi](/usage/ops-reports). Gắn hoặc sửa khách cho giao dịch cần thêm quyền **CRM · Sửa**.
- Xoá vĩnh viễn một giao dịch đã lưu chỉ dành cho Owner. Giao dịch gốc tại ngân hàng và SePay không bị xoá.

**Gửi thử** phát sinh một thông báo thật tới nơi nhận đã chọn. Hãy dùng nhóm nội bộ thử nghiệm trước khi áp dụng cho nhóm vận hành.

### Chọn nhóm Zalo nhận tin

- Với Zalo cá nhân, duyệt nhóm trên đúng tài khoản. Trong **Kênh chat → Sửa kênh → Nhóm**, chủ tài khoản hoặc quản trị viên chọn **Nhóm nội bộ nhận thông báo tác vụ**, xác nhận nhóm chỉ có nhân viên rồi lưu. Nhóm đã xác nhận cho các cảnh báo nội bộ khác cũng có thể được chọn. Nhóm gắn với khách hàng sẽ bị loại. Có thể giữ tắt chế độ tự động trả lời.
- Với Zalo OA, chọn nhóm CRM đã liên kết với OA gửi tin.
- Trong **Tác vụ AI → Báo tiền chuyển khoản (SePay)**, chọn **Tiền vào**, **Tiền ra** hoặc cả hai, sau đó chọn kênh và nhóm. Khi đổi kênh cần chọn lại nhóm. **Gửi thử** sẽ gửi một tin thật.
- Nếu kênh bị tắt hoặc nhóm cá nhân mất quyền, lần gửi sẽ báo lỗi. CQA giữ nguyên nơi nhận và kiểm tra lại khi gửi lại.

## Nhật ký thu chi

Mở **Báo cáo vận hành → Nhật ký thu chi** để xem giao dịch SePay đã gửi về CQA. Người có quyền đọc báo cáo có thể tìm theo ngân hàng, tài khoản, nội dung, khách hàng hoặc mã giao dịch và lọc theo thu, chi hoặc khoảng ngày (giờ Việt Nam). Tổng thu, tổng chi và chênh lệch tính trên tất cả các trang phù hợp với bộ lọc.

Chủ workspace có thể chọn biểu tượng thùng rác cạnh từng giao dịch trong nhật ký hoặc mở **Cài đặt → SePay → Tài khoản SePay đã gửi về → Xem giao dịch**. Kiểm tra tài khoản, số tiền và mã SePay trước khi xác nhận **Xoá vĩnh viễn**.

CQA xoá bản ghi giao dịch và nội dung webhook, đồng thời giữ mã định danh để chặn cùng giao dịch được gửi lại. Thao tác này được ghi vào nhật ký hoạt động. Giao dịch gốc tại ngân hàng và SePay, báo cáo đã tạo và thông báo đã gửi vẫn được giữ nguyên.

## Luồng

```
SePay ──POST /api/v1/webhooks/sepay/<tenantId>──▶ kiểm tra chữ ký (HMAC hoặc API Key)
      ◀── 200 {"success": true} ─────────────── lưu sepay_transactions (unique tenant + id SePay)
                                                 └▶ jobevents.Fire("sepay.transaction")
                                                     ├ lọc theo cấu hình từng tác vụ
                                                     ├ job_event_deliveries: mỗi (tác vụ, giao dịch) gửi 1 lần
                                                     ├ gửi qua nơi nhận của tác vụ (notifications)
                                                     └ Lịch sử thông báo + realtime "job_events_updated"
```

- Chữ ký sai/thiếu → 401, không lưu gì. Chưa có khoá → từ chối mọi webhook.
- SePay gửi lại cùng giao dịch → trả 200, không báo lần hai.
- Giao dịch đã lưu nhưng chưa báo (server khởi động lại giữa chừng) được xử lý lại sau 1 phút.
- Nội dung chuyển khoản chỉ được chèn vào tin báo như chữ thường; không đưa vào AI, SQL hay lệnh.
- Nhóm Zalo: CQA nhớ mã tin nhắn của mỗi tin báo (`sepay_notice_messages`) để đọc tin nhân viên trả lời.

## Cơ chế dùng chung: tác vụ chạy theo sự kiện

`backend/jobevents` thêm `schedule_type = "event"` cho Tác vụ AI. Loại tác vụ mới chỉ cần
`jobevents.Register(Spec{JobType, EventType, Match, Render})`; phần gửi, chống trùng,
gửi lại, nhật ký và realtime là dùng chung. SePay là loại đầu tiên (`backend/sepay/job.go`).

## Cấu hình trong CQA

1. **Cài đặt › Ngân hàng (SePay)** (chủ tài khoản): copy địa chỉ webhook, bấm "Tạo khoá mới"
   (HMAC-SHA256, khuyên dùng) rồi lưu. Khoá chỉ hiện một lần, lưu mã hoá.
2. **Tác vụ AI › Tạo mới › Báo tiền chuyển khoản (SePay)**: chọn tiền vào/ra, tài khoản
   (để trống = mọi tài khoản), số tiền tối thiểu, có ghi tên khách theo mã KH hay không (xem "Nhận ra khách");
   chọn nơi nhận rồi lưu. Trang tác vụ có "Gửi thử", danh sách giao dịch, "Gửi lại", "Báo ngay".
   "Gửi lại" áp dụng cho lần gửi đã báo lỗi. Nếu chưa rõ kết quả, hãy kiểm tra nơi nhận trước khi báo lại.
3. Mẫu tin báo: **AI Engines → Prompt cho các tác vụ AI → Cảnh báo → Báo tiền vào tài khoản (SePay)**.

## Nhận ra khách

- Tìm mã KH trong mã thanh toán SePay gửi về; không khớp khách nào thì tìm trong nội dung chuyển khoản.
  SePay chỉ nhận tiền tố mã thanh toán từ 2 đến 5 chữ cái, nên mã một chữ cái như `S052` luôn lấy từ nội dung.
- Khớp trọn mã gốc với mã ERP (`backend/customercode`, dùng chung với gợi ý mã KH của nhóm Zalo trong CRM):
  `S052` khớp `S052 - Đen Helmets`, không khớp `S0520`. Dãy toàn số trong nội dung không được coi là mã KH.
- Đúng một khách: dòng `Khách: ...`. Nhiều mã cùng khớp (mã chính và mã ký gửi, hoặc nội dung ghi hai mã):
  tin vẫn gửi, liệt kê tối đa 5 mã và ghi cần xác nhận, không tự chọn.
- Mẫu tin: `{neu_khach}`/`{khach}` cho một khách, `{neu_nhieu_khach}`/`{cac_khach}` cho nhiều mã. Mẫu đã sửa từ trước
  mà chưa có `{cac_khach}` thì danh sách hiện ở dòng `{khach}`.

## Nhân viên xác nhận khách bằng cách trả lời tin báo

1. Trong nhóm Zalo nhận tin báo, nhân viên bấm **Trả lời** vào tin của bot rồi ghi mã KH hoặc tên khách.
   Nếu chính tin báo đó đã ghi một khách gợi ý, chỉ cần trả lời "đúng rồi".
2. AI đọc tin, tra khách ERP rồi ghi khách vào giao dịch. Bot báo lại trong nhóm những gì đã ghi.
3. Mã trùng nhiều khách (mã chính và mã ký gửi) hoặc không tìm thấy: bot hỏi lại, chưa ghi gì.
4. Một tin có thể xác nhận nhiều giao dịch, mỗi dòng một số tiền và một mã. AI ghép theo số tiền với các giao dịch
   đã báo trong nhóm đó 3 ngày gần nhất (tối đa 20).
   Tin được ghi trọn vẹn hoặc không ghi gì: AI lỗi giữa chừng thì chưa giao dịch nào được lưu.
5. Bot hỏi lại thì trả lời ngay câu hỏi đó, chỉ cần viết ngắn như "mã chính".
6. Ghi nhầm thì trả lời lại tin báo, hoặc trả lời tin bot vừa ghi nhận. Tin **gửi** sau cùng được giữ, kể cả khi tin cũ
   được đọc trễ hơn. Lịch sử nằm trong nhật ký hoạt động.
7. Tiền không phải của khách (hoàn lại tiền công ty, chuyển nội bộ, vay, lãi ngân hàng...): trả lời tin báo và nói rõ,
   ví dụ "tiền này chị hoàn lại cho công ty". Bot ghi **Không phải tiền khách** kèm lý do, giao dịch không còn nằm trong
   danh sách chưa xác nhận. Tiền khách chuyển tới hoặc tiền trả lại cho khách vẫn là tiền của khách đó. Ghi nhầm thì trả lời lại kèm mã KH.

Điều kiện:

- Người trả lời phải là nhân viên đã liên kết trên đúng kênh Zalo đó. Tin của người khác bị bỏ qua.
- Nhóm phải đủ điều kiện nhận thông báo nội bộ như lúc gửi tin báo: không gắn khách, với Zalo cá nhân thì còn được duyệt và xác nhận.
  Quyền của nhóm và nhân viên được kiểm tra lại ngay trước khi lưu. Không cần bật tự động trả lời.
- Phải bấm **Trả lời** vào tin của bot. Tin nhắn thường trong nhóm không được đọc. Tin báo gửi trước bản cập nhật này cũng không đọc được.
- Tài khoản Zalo đang chạy bot không tự xác nhận được, vì tin của chính bot không được đọc.
- Trên Zalo cá nhân, nhân viên gửi câu hỏi khác sát với tin xác nhận thì bot ghi khách trước, rồi xử lý câu hỏi đó như bình thường.
- App khởi động lại khi đang đọc tin: tin được đọc lại sau khoảng 2 phút.
- AI lỗi: bot nói rõ là chưa đọc xong và chưa ghi gì, để nhân viên trả lời lại sau hoặc ghi trong nhật ký. Lỗi không do tin của nhân viên:
  kiểm tra model của tác vụ. Tác vụ này cần model gọi được công cụ; nếu để "Dùng model mặc định" thì đổi model mặc định cũng đổi model của nó.

Cách khác: **Báo cáo vận hành → Nhật ký thu chi**, bấm **Gắn khách**, **Xác nhận** hoặc **Sửa** ở từng giao dịch
(cần quyền xem báo cáo và quyền sửa CRM). Trong hộp này, đánh dấu **Không phải tiền khách** và ghi đây là tiền gì nếu tiền không của khách nào.
Bộ lọc **Khách hàng** lọc giao dịch đã xác nhận khách, chưa xác nhận, hoặc không phải tiền khách.

Chỉnh sửa: prompt đọc tin ở **AI Engines → Prompt cho các tác vụ AI → Cảnh báo → SePay: đọc tin nhân viên xác nhận khách**, mẫu tin báo lại ở
**SePay: bot báo đã ghi nhận khách**, mô hình ở **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ → SePay: đọc tin xác nhận khách**.

## Dữ liệu cho công nợ và đối soát

Khách của giao dịch nằm ngay trên `sepay_transactions`:

| Cột | Ý nghĩa |
|---|---|
| `customer_code`, `customer_name` | Mã KH đầy đủ như ERP (`cached_customers.ma`) và tên lúc xác nhận. Rỗng khi chưa ai xác nhận |
| `customer_confirmed_at`, `customer_confirmed_by`, `customer_confirmed_ref` | Lúc xác nhận, tên và định danh người xác nhận |
| `customer_source` | `staff_reply` (trả lời trong nhóm) hoặc `manual` (chọn trong nhật ký) |
| `customer_message_id` | Tin Zalo đã xác nhận |
| `not_customer_reason` | Đây là tiền gì, khi có người xác nhận không phải tiền khách. Lúc đó `customer_code` rỗng, các cột `customer_confirmed_*` và `customer_source` vẫn cho biết ai xác nhận. Rỗng trong mọi trường hợp khác |
| `customer_decided_at` | Lúc người đó quyết định, kể cả khi bỏ khách. Dùng để tin cũ không đè tin mới |
| `suggested_customer_code`, `suggested_customer_name` | Khách đoán từ mã trong giao dịch. Chỉ là gợi ý |

Quy tắc cho luồng làm sau:

- Tính tiền của khách **chỉ dùng** `customer_code` khác rỗng với `customer_confirmed_at IS NOT NULL`. Không cộng tiền theo cột `suggested_*`.
  `customer_confirmed_at` một mình chưa đủ: giao dịch không phải tiền khách cũng có cột này.
- Index `(tenant_id, customer_code, transaction_date)` phục vụ câu hỏi "khách X đã chuyển bao nhiêu từ ngày A đến ngày B".
  Qua API: `GET /ops-reports/sepay/transactions?customer_code=...&from=...&to=...` trả giao dịch và tổng thu, chi.
- So sánh mã KH trong SQL phải đúng từng ký tự (`CAST(... AS BINARY)`): MySQL coi `S100 - Hà` và `S100 - Hạ` là một.
- Ghi khách luôn qua `sepay.SetCustomer`: hàm này kiểm tra mã với ERP, giữ các cột khớp nhau và từ chối quyết định cũ hơn.
- Khách có thể đổi sau khi xác nhận, nên đọc lại khi tính, đừng sao chép ra bảng khác.

## Cấu hình trên my.sepay.vn

1. Kết nối tài khoản ngân hàng công ty (nên làm trước ở chế độ Test/Sandbox).
2. **Webhooks › Thêm webhook**:
   - Sự kiện: Tiền vào (thêm Tiền ra nếu cần), chọn các tài khoản muốn báo.
   - **Dùng để xác thực thanh toán: TẮT** (đây chỉ là tin báo).
   - Bỏ qua lọc theo mã thanh toán (để mọi giao dịch đều về).
   - URL: địa chỉ ở bước 1 (`https://<app>/api/v1/webhooks/sepay/<tenantId>`), kiểu `application/json`.
   - Chứng thực: **HMAC-SHA256**, dán khoá vừa tạo (hoặc API Key nếu chọn API Key trong CQA).
3. Bấm **Mô phỏng giao dịch** (Sandbox) và xem tin báo vào nhóm.
4. Khi chạy thật: bật "Tự động gửi lại khi server trả lỗi" và cảnh báo khi webhook lỗi liên tiếp.
