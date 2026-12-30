# Tạo, sửa, huỷ đơn qua chatbot

Chatbot Zalo có thể tạo đơn đặt hàng mới, sửa đơn hoặc huỷ đơn trên Cloudify. AI không ghi thẳng lên ERP: nó chỉ tạo **bản nháp**. Đơn chỉ được ghi khi chính người yêu cầu trả lời **1** (hoặc "xác nhận").

## Giới hạn cần nhớ

- Quyền tạo, sửa và huỷ đơn được cấp riêng theo agent, nhóm CRM và phạm vi khách của người đang hỏi.
- Khách chỉ thao tác trên mã khách đã xác thực của họ. Nhân viên chỉ thao tác trong phạm vi khách được giao.
- Internbot luôn tạo bản giả lập cho nhóm giám thị, không ghi đơn thật từ cuộc chat.
- Bản nháp hết hạn hoặc không xác định được kết quả không tự chạy lại. Nhân viên phải đối chiếu Cloudify trước khi tạo nháp mới.
- Theo dõi đơn đã báo và bằng chứng khách xác nhận nằm tại [CRM → Theo dõi đơn](../usage/orders.md).

## Lên đơn nhiều sản phẩm qua chat (giỏ hàng)

Khách (hoặc nhân viên đặt hộ) có thể lên một đơn hoàn chỉnh ngay trong cuộc chat, giống đặt trên web dealers. Ví dụ:

> **Khách:** lên đơn giúp em: FF800 Storm đen L 1 cái, kính FF800 1 cái, FF901 1 cái
> **Bot:** Dạ em đã ghi FF800 Storm Gloss Black L và kính FF800. Riêng FF901 có 2 dòng: 1) LS2 FF901, 2) LS2 FF901 Carbon. Anh lấy dòng nào ạ?
> **Khách:** carbon size M
> **Bot:** Dạ đã thêm FF901 Carbon M. Anh còn lấy gì nữa không ạ?
> **Khách:** à Storm lấy 2 cái, bỏ kính đi. Chốt
> **Bot:** *(bản xác nhận đầy đủ: từng dòng, số lượng, đơn giá, tạm tính)* Trả lời 1 để lên đơn.
> **Khách:** 1
> **Bot:** ✅ Đã lên đơn DH0001 cho KH125 - Shop A. Đơn gồm 2 sản phẩm (3 món), tạm tính ... Bên em sẽ báo khi đơn đổi trạng thái.

### Cách hoạt động

- Mỗi cuộc chat có **một giỏ hàng** (bảng `order_carts`), lưu qua nhiều lượt chat, giữ 24 giờ kể từ lần sửa cuối. Bot luôn thấy giỏ hiện tại trong system prompt, nên khách sửa lúc nào cũng được.
- Agent gọi 4 tool MCP (cần quyền `order_create`):
  - `order_cart_update`: thêm, đổi số lượng (`op=set`), bỏ (`op=remove`) sản phẩm; trả lời câu hỏi chọn sản phẩm (`pending_id` + `option` hoặc `line`/`color`/`size`). Agent ghi `product` đúng như khách gõ, **backend** tự tìm SKU.
  - `order_cart_view`, `order_cart_clear`.
  - `order_cart_checkout`: gửi bản xác nhận cuối cùng. Truyền `parent_order_code` nếu khách chỉ rõ mã cha hoặc mã con của đơn muốn đặt thêm.
- Backend phân giải sản phẩm:
  - Tên khớp **nhiều dòng** (FF901 và FF901 Carbon): không đoán, trả câu hỏi `pending` kèm lựa chọn đánh số. Chỉ khi khách gõ đúng tên đầy đủ của một dòng mới tự chọn dòng đó.
  - Đã rõ dòng nhưng **thiếu màu/size**: hỏi lại, chỉ đưa các biến thể còn hàng ở kho tổng, kèm danh sách màu và size.
  - Màu tiếng Việt ("đen") được đổi sang giá trị trong kho ("Gloss Black") bằng prompt "Khớp màu, size, thương hiệu".
  - Không tìm thấy tên nào khớp: dùng tìm kiếm gần đúng, nhưng vẫn hỏi khách xác nhận sản phẩm gần nhất.
  - Giá lấy từ `DON_GIA_BAN`, tồn lấy từ báo cáo tồn 1.KHO-TONG (giữ 2 phút). Dòng vượt tồn được đánh dấu và không cho chốt.
- Khi chốt: backend đọc lại giá và tồn, tạo bản nháp `order_actions` (gắn `cart_id`), gửi bản xác nhận đầy đủ, chờ **30 phút** trên Zalo OA và **10 phút** trên Zalo cá nhân.
  - Khách bổ sung qua nhiều lượt thì bot gom vào một giỏ. Khách có thể nói tự nhiên khi đã đủ hàng. Nếu còn lựa chọn về sản phẩm, bot hỏi gộp trước khi gửi bản xác nhận.
  - Khách sửa sau khi đã nhận bản xác nhận thì bản cũ hết hiệu lực. Bot tiếp tục gom và chờ khách yêu cầu chốt lại.
  - Khách nhắn **BỎ NHÁP** thì giỏ vẫn giữ để sửa tiếp. Khi chính khách nhắn **XÁC NHẬN** sau khi nhận bản cuối, hệ thống ghi đơn lên Cloudify, gửi mã đơn và đóng giỏ.
  - Internbot dùng cùng quy trình gom giỏ và chỉ soạn bản giả lập cho nhóm giám thị.
- Khi giỏ đang mở, câu trả lời ngắn như "2", "ok", "cái carbon" không bị bộ phân loại coi là tán gẫu và đóng phiên.
- Cron theo dõi đơn không gửi thêm tin "đơn đã được tạo" cho đơn khách vừa chốt trong chat, nhưng vẫn báo khi đơn đổi trạng thái.

### Mã đơn khi chatbot ghi Cloudify

Mỗi tài khoản ERP có một mã cha cho các đơn chatbot tạo tự động trong ngày, tính theo giờ Việt Nam. Đơn đầu dùng mã cha, ví dụ `DH0001`. Lần thứ hai dùng `DH0001-2`, sau đó là `DH0001-3`. Khách khác và ngày mới nhận mã cha tiếp theo từ cùng dãy số. Quy tắc áp dụng cho giỏ hàng, nháp tạo trực tiếp và nhiệm vụ bán hàng.

Nếu khách chỉ rõ mã cha hoặc mã con để đặt thêm, chatbot kiểm tra nhóm đơn đó trên Cloudify có đúng của khách không. Khách chốt đơn mới thì bot tạo đơn mới với mã con tiếp theo, dù đơn trước đang chờ duyệt, đã duyệt hay đã hủy. Số của đơn bot đã tạo không được dùng lại, kể cả khi đơn đó đã hủy hoặc đã xóa. Nếu lần ghi trước chưa rõ kết quả và Cloudify chưa thấy đơn đó, chatbot chưa cấp mã mới để tránh ghi hai lần.

### Sửa cách bot lên đơn

AI Engines → **Prompt cho các tác vụ AI** → **Lên đơn qua chatbot (giỏ hàng)**. Phần này được nối vào system prompt của bot khi người chat có quyền tạo đơn hoặc đang có giỏ dở. Phần giỏ hàng hiện tại và quy ước `[RICH_MESSAGE_SENT]` do hệ thống thêm, không sửa được. Lời dặn của từng công cụ giỏ hàng, tạo, sửa và huỷ đơn nằm ở nhóm [Công cụ của bot](../usage/ai-engines.md#loi-dan-ve-cong-cu). Chỉ áp dụng khi kênh hoặc AI Engines có system prompt; nếu để trống, flow dùng prompt riêng trong Langflow và bot chỉ biết giỏ hàng qua tool.

Lượt chạy theo agent tự nhận danh sách mới. Với flow Langflow cũ chạy không theo agent, mở node MCP Tools trong các flow v2 và làm mới danh sách tool để agent thấy 4 tool `order_cart_*`. Các lượt Zalo dùng giỏ từ chối `draft_order_create`, vì vậy flow cũ cần làm mới danh sách tool để tiếp tục tạo đơn qua chat.

## Luồng xử lý (bản nháp sửa, huỷ đơn)

1. Agent trong Langflow gọi một trong ba tool MCP của `/mcp/erp/:tenantId`:
   - `draft_order_create`: tham số `items` [{sku, quantity}], `note` và `parent_order_code` nếu đặt thêm theo mã cụ thể. Nhân viên đặt hộ khách thì truyền thêm `customer_code`.
   - `draft_order_update`: tham số `order_code`, `items` (chỉ các dòng cần đổi; quantity là số lượng mới, 0 để bỏ dòng), `note`, `note_mode` (`append` mặc định: thêm vào sau ghi chú cũ; `replace`: thay hẳn, chỉ khi người dùng nói rõ). Nhân viên được truyền thêm `status`. Giỏ hàng (`order_cart_update`, `order_cart_checkout`) cũng nhận `note_mode`.
   - `draft_order_cancel`: tham số `order_code`, `reason`. Huỷ đơn là chuyển `TRANG_THAI` sang `3`, không xoá đơn.
2. Backend tự dựng nội dung đơn từ dữ liệu tin cậy:
   - Khách hàng lấy từ token phân quyền. Khách chỉ đặt được cho mã của chính mình; nhân viên đặt được cho khách trong phạm vi được giao.
   - Giá lấy từ `DON_GIA_BAN` trong cache sản phẩm. Hiện chưa áp bảng giá hay chiết khấu.
   - Khi sửa hoặc huỷ, backend đọc đơn đang có trên Cloudify.
3. Backend lưu một dòng `order_actions` ở trạng thái `pending`, hết hạn sau 10 phút, rồi gửi tóm tắt đơn vào Zalo.
4. Worker đọc câu trả lời tiếp theo của đúng người đó, **trước** bộ phân loại ý định:
   - `1`, `xác nhận`, `ok`, `đồng ý`: ghi lên Cloudify.
   - `2`, `huỷ`, `không`: bỏ bản nháp.
   - Câu khác: đi tiếp vào agent như bình thường, bản nháp vẫn chờ.
5. Bản nháp được nhận bằng một lệnh UPDATE có điều kiện (`pending → executing`), nên mỗi bản nháp ghi lên ERP đúng một lần, kể cả khi Zalo gửi lặp tin nhắn.
   - Nếu Cloudify từ chối, bản nháp chuyển sang `failed`.
   - Nếu hết thời gian chờ mà không rõ kết quả, bản nháp chuyển sang `unknown` và **không** tự gửi lại. Nhân viên tra mã đơn đã cấp để đối chiếu Cloudify.

## Giữ đơn khi có công nợ quá hạn

Chủ tài khoản hoặc quản trị viên cấu hình trong **AI Engines → Cloudify ERP → Giữ đơn khi nợ quá hạn**. Cần thiết lập tác vụ **Báo cáo công nợ khách hàng** cho đúng chi nhánh và thời kỳ. Dùng **Thử với mã KH** để xem số dư quá hạn, khoản chưa rõ hạn và dấu hiệu ngày đến hạn được ước tính.

- **Tắt** là mặc định. **Chỉ báo nhân viên** cho phép chạy thử thông báo nội bộ. **Bật** áp dụng cả hai lớp kiểm tra.
- **Khi tạo đơn**, bot kiểm tra đúng mã Cloudify của đơn và đối chiếu ngưỡng ngày, số tiền và danh sách miễn thông báo. Khi khách nhắn **XÁC NHẬN**, bot tra lại trực tiếp trên Cloudify trước khi ghi đơn chờ duyệt. Nếu kết quả mới còn nợ quá hạn đạt ngưỡng, bot đánh dấu ở ghi chú dòng đầu, nhắc khách thanh toán và báo nhóm nhân viên nhận bàn giao. Nếu Cloudify đã ghi nhận hết nợ quá hạn hoặc chưa trả được kết quả mới, bot gửi tin xác nhận tạo đơn thông thường.
- **Khi duyệt qua bot**, ở chế độ bật, bot đọc lại dữ liệu mới khi lập bản nháp duyệt và ngay trước khi gửi lệnh duyệt. Mọi khoản quá hạn còn dư đều giữ đơn chờ duyệt. Ngưỡng và danh sách miễn thông báo chỉ áp dụng khi lên đơn. Nếu chưa xác minh được công nợ, bot dừng thao tác duyệt. Sau khi kế toán hạch toán thanh toán, nhân viên gửi lại yêu cầu duyệt.
- **Sau khi đã nhận nhắc nợ**, khách có thể nhắn **đã thanh toán** trong chính cuộc trò chuyện đã tạo đơn. Bot kiểm tra những đơn còn chờ duyệt và đối chiếu công nợ trên Cloudify. Nếu vẫn còn quá hạn hoặc chưa xác minh được, bot dừng trước bước xác nhận. Nếu đã hết quá hạn, khách nhắn **XÁC NHẬN DUYỆT CQA-261208-ABCDEF** theo mã bot gửi, kể cả khi chỉ có một đơn. Một lượt xác nhận áp dụng cho một đơn trong tối đa **10 phút**. Bot tra công nợ mới ngay trước khi ghi duyệt và báo kết quả theo phản hồi của Cloudify.
- Mẫu tin xác nhận, câu chốt và cảnh báo nội bộ chỉnh trong **Prompt cho các tác vụ AI**. Bot chỉ nêu số tiền ở phiên đủ quyền xem công nợ và được xem giá. Chủ nhóm nhận chi tiết qua luồng tin riêng đã cấu hình. Internbot và màn thử Sales hiển thị bản nháp để rà.

Trước khi bật cho khách, đối chiếu công nợ thực tế với kế toán và kiểm tra đơn tạo qua bot nằm ở `TRANG_THAI_DUYET = 1`. Theo dõi chế độ **Chỉ báo nhân viên** trong giai đoạn chạy thử. Khi Cloudify duyệt đơn, cấu hình thông báo tiến độ hiện có có thể báo khách bắt đầu soạn.

## Mã trạng thái Cloudify (`TRANG_THAI`)

| Mã | Ý nghĩa |
|---|---|
| 0 | Chưa thực hiện |
| 1 | Đang thực hiện |
| 2 | Hoàn thành |
| 3 | Huỷ bỏ |
| 4 | Chờ giao |
| 5 | Đang giao |

Khách chỉ sửa hoặc huỷ được đơn ở trạng thái 0 hoặc 1. Nhân viên sửa được mọi đơn chưa huỷ.

## Những điều đã kiểm chứng trên Cloudify thật (18/11/2026)

- `saorders/create` nhận mã dạng chữ cho `MA_KHACH_HANG`, `MA_HANG` và `DVT`.
- Cloudify giữ nguyên `MA_HOA_DON` gửi lên và không tự sinh số.
- `GHI_CHU` cấp đơn **không** được lưu, cả khi tạo lẫn khi sửa (thử lại trên đơn CQA-TEST ngày 06/12/2026). `GHI_CHU` của từng dòng hàng thì được lưu. Vì vậy ghi chú và thẻ `[CQA:...]` được đặt ở dòng hàng đầu tiên. Khi sửa hoặc huỷ đơn, ghi chú mới và lý do huỷ cũng được ghi vào dòng đầu tiên. Ghi chú chung mà nhân viên gõ trong Cloudify thì bot chỉ đọc được, không sửa được.
- Ô trống được Cloudify trả về là `false`. Bot đọc giá trị này thành rỗng.
- Lần sửa nào không gửi `THOI_GIAN_TAO` thì Cloudify đổi ngày đơn thành hôm nay. Vì vậy bot gửi lại đúng ngày cũ.
- `saorders/{id}/update` cần gửi **toàn bộ** đơn. Gửi riêng `TRANG_THAI` thì Cloudify trả lỗi 500. Danh sách dòng hàng bị **thay toàn bộ**: dòng nào không gửi lên sẽ bị xoá.
- Nếu SKU sai, Cloudify báo nhầm là lỗi "vượt quá số lượng tồn khả dụng". Vì vậy bot tự kiểm tra SKU trước khi gửi.

## Bật tính năng

Ba quyền mới, **mặc định tắt**: `order_create`, `order_update`, `order_cancel`.

- Nhân viên (bot nội bộ): AI Engines → phân quyền bot nội bộ → bật "Tạo đơn / Sửa đơn / Huỷ đơn (chatbot)". Khác với quyền đọc, bot nội bộ chưa cấu hình thì **không** có quyền ghi.
- Khách hàng: CRM → nhóm → phân quyền ERP → bật các quyền trên cho nhóm.

Lượt chạy theo agent tự nhận danh sách mới. Với flow Langflow cũ chạy không theo agent, mở node MCP Tools và làm mới danh sách tool, để agent thấy ba tool `draft_order_*`.
