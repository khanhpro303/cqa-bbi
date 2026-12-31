# Báo đơn hàng Cloudify cho khách qua Zalo

Khi có đơn mới hoặc đơn đổi trạng thái trên Cloudify, CQA tự nhắn vào nhóm Zalo (GMF) của khách đã gắn mã KH của đơn đó.

## Màn hình liên quan

- Cấu hình nguồn và mẫu tin tại **AI Engines → Báo đơn qua Zalo**.
- Gắn mã khách và chủ nhóm tại **CRM Khách hàng → Danh bạ nhóm**.
- Theo dõi phản hồi của khách tại **CRM Khách hàng → Theo dõi Đơn hàng**. Xem [hướng dẫn vận hành](../usage/orders.md).
- Cấu hình phí vận chuyển chi hộ tại **Giao hàng Dropship → Kết nối hãng vận chuyển**. Xem [hướng dẫn Dropship](../usage/dropship.md).

Thứ tự kiểm tra an toàn là kết nối Cloudify, mã khách của nhóm, công tắc theo dõi, mốc cần báo và kênh đang phục vụ nhóm. Bật theo dõi lần đầu chỉ ghi nhận hiện trạng, không phát lại các đơn cũ.

## Vì sao không dùng websocket như Pancake

Pancake chạy được vì máy chủ Pancake **tự đẩy** sự kiện "nhãn vừa đổi" qua websocket của web Pancake, và CQA nghe chung đường đó.

Cloudify (nền Odoo) chỉ cung cấp REST: `saorders/search` lọc theo ngày tạo (`TU_NGAY`/`DEN_NGAY`) hoặc mã đơn (`SO_DON_HANG`). Tài liệu API không có webhook và đơn hàng không có trường "thời điểm sửa". Websocket `/websocket` của giao diện Odoo mặc định chỉ đẩy chat, thông báo và hoạt động, không đẩy thay đổi đơn hàng. Nếu kiểm tra thực tế (DevTools → Network → WS khi tạo hoặc sửa đơn) thấy có tin về đơn, có thể thêm một bộ nghe làm nguồn thứ ba. Nguồn đó chỉ cần gọi cùng bước `Ingest` bên dưới.

## Cách hoạt động

```
           ┌──────────── mỗi 30s ────────────┐
Cloudify ──┤ saorders/search (N ngày gần đây) ├──► Ingest ──► cloudify_order_events (outbox) ──► nhóm Zalo của mã KH
           └─ webhook /webhooks/cloudify/... ─┘   so với          (mỗi thay đổi đúng 1 dòng)
              (tuỳ chọn, đọc lại 1 đơn ngay)       snapshot
```

1. **Quét** (`backend/cloudifyorders/watcher.go`): mỗi tenant có một vòng lặp. Khoá (lease) trong DB đảm bảo chỉ một máy chủ quét mỗi tenant. Mỗi chu kỳ đọc toàn bộ đơn trong cửa sổ N ngày.
2. **So sánh** (`diff.go`): mỗi đơn được băm toàn bộ nội dung (trạng thái, dòng hàng, ghi chú, giảm giá). Nếu khác bản lưu, đơn được phân loại:
   - `created`: đơn lần đầu thấy, ngày tạo từ ngày bật tính năng trở đi.
   - `status_changed`: `TRANG_THAI` đổi.
   - `updated`: nội dung khác đổi, trạng thái giữ nguyên.
3. **Không trùng**: mỗi thay đổi có `dedup_key = hash(tenant, id đơn, bản băm cũ, bản băm mới)` duy nhất. Lượt quét và webhook cùng thấy một thay đổi thì vẫn chỉ có một sự kiện.
4. **Gửi** (`deliver.go`): sự kiện đang chờ được nhắn vào mọi nhóm Zalo có mã KH đó, gồm `crm_groups.customer_code` và `crm_group_customer_codes`. Lỗi gửi được thử lại tối đa 5 lần (30 giây, 1, 2, 4 phút). Sự kiện quá 2 giờ chưa gửi được thì bỏ qua để không báo trễ.

Lần quét đầu tiên chỉ ghi nhận hiện trạng, **không nhắn khách**, để bật tính năng không làm khách nhận tin về các đơn cũ.

## Bật tính năng

Mở **AI Engines → Báo đơn qua Zalo**.

| Mục | Mặc định | Ghi chú |
|---|---|---|
| Theo dõi đơn hàng Cloudify | tắt | Bật để bắt đầu quét. |
| Nhắn Zalo cho khách | tắt | Áp dụng các mốc đã chọn cho nhóm khách qua OA và Chatbot Zalo cá nhân. Tắt thì bộ quét vẫn ghi nhận thay đổi. |
| Chu kỳ quét | 30 giây | 15 đến 3600 giây. |
| Quét đơn trong | 7 ngày | Đơn tạo trước khoảng này sẽ không được theo dõi đổi trạng thái. |
| Báo khi | Đơn mới, Đổi trạng thái | |
| Mẫu tin | xem `settings.go` | Biến: `{ma_don} {khach_hang} {trang_thai} {trang_thai_cu} {tong_tien} {ngay}` |
| VietQR thanh toán | chưa cấu hình | Thêm các mã trong **Cấu hình chi tiết** và chọn mã dùng cho phiếu xác nhận. |

### Các mục trong Cấu hình chi tiết

Bấm **Cấu hình chi tiết** ở cuối thẻ để mở. Trên màn rộng, danh sách mục nằm bên trái. Trên điện thoại, chọn mục ở ô **Phần cấu hình**.

| Mục | Có gì |
|---|---|
| **Đơn hàng** | Bật, tắt và sửa mẫu tin của Đơn mới, TB1, TB2, Đổi trạng thái, Đơn được sửa |
| **Giao hàng** | Bật, tắt và sửa mẫu tin của TB3.1, TB3.2, TB4, Đổi trạng thái giao |
| **Nhóm có chủ nhóm** | Mẫu không giá gửi trong nhóm và mẫu có giá gửi riêng chủ nhóm |
| **VietQR thanh toán** | Các mã nhận tiền và mục đích dùng |
| **Giữ đơn khi nợ quá hạn** | Chế độ, ngưỡng cảnh báo, mã miễn và phần thử mã khách. Chỉ Owner và Admin thấy mục này |
| **Quét và webhook** | Chu kỳ quét, số ngày quét, URL webhook, API bảng kê |
| **Thay đổi gần đây** | Lịch sử thay đổi và kết quả gửi |

Mỗi mốc nằm trên một dòng: công tắc bên phải bật hoặc tắt mốc, bấm vào dòng để sửa mẫu tin. Sửa xong bấm **Lưu cấu hình**. Riêng mục **Giữ đơn khi nợ quá hạn** lưu bằng nút **Lưu giữ đơn**, còn **Tạo URL** của webhook có hiệu lực ngay. Cuối bảng ghi rõ mục nào chưa lưu.

Các công tắc và mốc ở thẻ bên ngoài lưu ngay khi bấm, và lưu luôn phần đang sửa dở trong bảng (trừ VietQR và Giữ đơn khi nợ quá hạn). Khi một công tắc bên ngoài đang tắt làm tin chưa gửi, mục đó hiện dòng nhắc nêu tên công tắc.

## Ngày giao dự kiến trong mẫu tin Zalo

Trong **Cài đặt → Lịch làm việc**, nhập giờ xuất xe (`dt`), giờ bắt đầu làm việc (`ws`), giờ tan ca (`we`) và số giờ làm việc giao hàng (`lt_bbi`). Giờ nhập theo giờ Việt Nam. Chọn ngày làm việc hằng tuần và nhập ngày nghỉ cụ thể, mỗi ngày một dòng. Lịch mặc định chọn Thứ Hai đến Thứ Bảy.

CQA lấy mốc khi đọc được trạng thái **Đã duyệt** từ Cloudify. Nếu mốc này vào ngày làm việc và đúng hoặc trước giờ xuất xe, CQA cộng `lt_bbi / (we - ws)` ngày làm việc từ ngày xác nhận, làm tròn lên nếu có phần lẻ. Nếu xác nhận sau giờ xuất xe hoặc vào ngày nghỉ, CQA bắt đầu từ ngày làm việc kế tiếp. Ngày dự kiến bỏ qua ngày nghỉ hằng tuần và ngày nghỉ cụ thể.

Dùng `{ngay_giao_du_kien}` trong mẫu **Thông báo 1 · Đơn đã duyệt, bắt đầu soạn**. Mẫu duyệt mặc định chèn ngày dự kiến khi đã điền đủ bốn giá trị. Mẫu duyệt đã lưu có biểu thức cộng ngày sẽ tự chuyển sang biến này. `{ngay_gui}` hiển thị ngày gửi theo giờ Việt Nam, còn `{ngay}` hiển thị ngày đơn hàng hoặc bảng kê. Các ngày dùng dạng `dd/mm/yyyy`.

Khi sửa một mẫu khác có biểu thức cộng ngày cũ, hãy thay biểu thức đó bằng biến ngày phù hợp trước khi lưu.

Để đồng bộ ngày nghỉ, xuất bản tab Google Sheets ở dạng CSV và dán link vào ô **Link Google Sheets ngày nghỉ**. Tab cần đọc được mà không cần đăng nhập, có cột **Ngày nghỉ** hoặc **date**, mỗi dòng một ngày theo DD/MM/YYYY hoặc YYYY-MM-DD. App kiểm tra nguồn khi lưu và gộp ngày trong Sheet với ngày nghỉ đã nhập trong app. Mỗi ngày trùng chỉ được tính một lần. [Cách xuất bản tab Google Sheets](https://support.google.com/docs/answer/183965)

App lưu tạm dữ liệu đã đọc trong tối đa 5 phút. Khi link đang dùng gặp lỗi, tin cần cộng ngày làm việc đi qua luồng thử gửi lại.

Mẫu **Thông báo 1 · Đơn đã duyệt, bắt đầu soạn** có thể dùng:

```
SOẠN HÀNG {ma_don}
Đơn hàng {ma_don} của anh/chị đã được chuyển sang bộ phận kho và bắt đầu soạn. Nếu không có thay đổi về chi tiết đặt hàng, đơn hàng dự kiến sẽ được giao vào {ngay_giao_du_kien}.
```

## Cấu hình VietQR thanh toán

- Bấm **Thêm mã** và nhập tên, ngữ cảnh sử dụng, mã BIN, số tài khoản hoặc bí danh và tên chủ tài khoản. Ví dụ, tạo một mã để thu tiền đơn hàng và một mã để thu thêm phí vận chuyển. Tên và mô tả được lưu cùng từng mã để tích hợp AI có thể dùng sau này.
- Bấm **Xem trước** cạnh mã cần kiểm tra. Hộp thoại dựng ảnh từ thông tin đang nhập, kể cả trước khi lưu. Có thể nhập số tiền và nội dung mẫu để kiểm tra QR động. VietQR Quick Link nhận thông tin tài khoản và dữ liệu mẫu để tạo ảnh. Với bí danh dài hơn 19 ký tự, CQA dùng thư viện VietQR trên máy chủ. [Tài liệu VietQR Quick Link](https://www.vietqr.io/qr-dong)
- Trong **Dùng cho phí giao hàng chi hộ (dropship)**, chọn mã nhận phí vận chuyển shop trả hộ (trang **Vận chuyển**). Mã này in trên VietQR gửi khách và là tài khoản ghi trên phiếu thu. Để **Giống mã của phiếu xác nhận** thì dùng mã của phiếu. AI đọc được mục đích này qua công cụ `lookup_payment_account` (trường `dung_cho_phi_giao_hang_chi_ho`).
- Trong **Dùng cho phiếu xác nhận**, chọn mã nhận tiền khi báo đơn mới. CQA dùng mã đó để gửi ảnh có chi tiết đơn, ảnh sản phẩm có trong cache và QR điền sẵn số tiền và nội dung chuyển khoản. Chọn **Gửi tin nhắn văn bản** để dùng mẫu tin. Tài khoản đã cấu hình trước đây tự xuất hiện và được chọn sẵn cho phiếu.

Phiếu xác nhận dùng giá và số lượng ghi nhận lúc tạo đơn. Nếu CQA đã ghi nhận đổi mã khách hàng, đổi mã đơn, hủy đơn hoặc đổi tổng tiền trước khi gửi, phiếu ban đầu được bỏ qua. Đơn mới có tổng tiền bằng 0 được gửi ảnh phiếu xác nhận không kèm QR.

Nội dung chuyển khoản là mã khách hàng Cloudify. Ví dụ, khách hàng `S084 - Chợ Bảo Hộ` có nội dung chuyển khoản `S084`.

Biến môi trường `CQA_CLOUDIFY_ORDER_WATCH_ENABLED` (mặc định `true`) bật hoặc tắt vòng quét cho cả máy chủ.

Mã trạng thái gồm `0` Chưa thực hiện, `1` Đang thực hiện, `2` Hoàn thành, `3` Hủy bỏ, `4` Chờ giao và `5` Đang giao.

## Thông báo qua Zalo cá nhân

Zalo OA và Chatbot dùng chung các mốc và mẫu tin trong thẻ báo đơn hàng. Các lựa chọn đã lưu như **Đơn mới**, **Đổi trạng thái** và **Đơn được sửa** áp dụng cho cả hai kênh. Nếu gửi phiếu đơn mới, CQA dùng VietQR đã chọn hoặc mẫu tin chữ khi chưa chọn VietQR.

Zalo OA, Chatbot và Internbot cùng đối chiếu mã MA đầy đủ trong ERP với mã đã gán cho nhóm trong CRM. Nếu đơn chứa ID khách ERP, CQA tra đúng ID đó trong cache khách hàng. Các mã cùng tiền tố như `S084` và `S084 - Chợ Bảo Hộ` có thể là hai khách ERP riêng.

- **Chatbot** gửi thẳng vào nhóm do kênh Zalo cá nhân phụ trách, đã được duyệt trước khi phát sinh sự kiện và gắn đúng mã khách trên đơn. Bật Chatbot tổng, Tự động trả lời của kênh, trả lời nhóm và mốc thông báo muốn gửi. Nhóm do OA phụ trách nhận qua OA.
- **Internbot** gửi bản nháp các mốc duyệt, đóng gói và bảng kê vào nhóm giám thị. Nếu có VietQR cho phiếu xác nhận, Internbot còn tạo bản nháp cho đơn mới mã `DH...` hoặc `ĐH...`, kể cả khi tắt **Nhắn Zalo cho khách**. Tài khoản phải tham gia nhóm của khách và nhóm giám thị phải là nhóm nội bộ.
- Mục **Thay đổi gần đây** trong **Cấu hình chi tiết** ghi riêng kết quả OA và Zalo cá nhân. **Không có nhóm OA** cho biết không tìm được nhóm OA đủ điều kiện ở lượt gửi đó.

## Nhóm có chủ nhóm: gửi đơn 2 luồng

Có chủ cửa hàng không muốn nhân viên của mình (cũng ở trong nhóm Zalo) thấy giá nhập. Khi đó gán **chủ nhóm** cho nhóm CRM và đơn được gửi theo 2 luồng:

- **A. Vào nhóm:** chi tiết đơn **không có giá** (tên hàng, số lượng; không đơn giá, thành tiền, tổng tiền, tiền thu hộ).
- **B. Riêng cho từng chủ nhóm:** chi tiết đơn **có giá**, tổng tiền và phiếu xác nhận kèm **QR thanh toán VietQR** (khi đã chọn tài khoản nhận tiền). Tin luôn mở đầu bằng `[THÔNG BÁO TỰ ĐỘNG]`. Bot không trò chuyện trong luồng riêng này.

### Cấu hình

1. **CRM › Nhóm**, bấm nút chủ nhóm (biểu tượng người đeo cà vạt) ở dòng nhóm, chọn một hoặc nhiều khách **đã xác thực** (tối đa 10). Khách xác thực qua OA hay qua Zalo cá nhân đều chọn được. Hộp thoại cho biết mỗi chủ nhóm nhận tin riêng qua đường nào. Bỏ hết chủ nhóm thì nhóm thấy giá như trước.
2. **AI Engines → Báo đơn qua Zalo**: công tắc "Gửi đơn có giá riêng cho chủ nhóm" (mặc định bật, chỉ tác dụng với nhóm có chủ) và 4 mẫu tin trong **Cấu hình chi tiết → Nhóm có chủ nhóm**:
   - Trong nhóm (không giá): đơn mới, đơn được sửa. Biến `{chi_tiet}` là danh sách hàng không giá. `{tong_tien}` và `{chi_tiet_co_gia}` luôn để trống ở đây, nên sửa mẫu cũng không lộ giá.
   - Tin riêng cho chủ nhóm (có giá): đơn mới, đơn được sửa. Thêm `{chi_tiet_co_gia}` (đơn giá, thành tiền) và `{nhom}` (tên nhóm). Thiếu tiền tố `[THÔNG BÁO TỰ ĐỘNG]` thì CQA tự thêm.
3. Cần bật "Theo dõi đơn hàng Cloudify". Đơn mới luôn báo chủ nhóm (kể cả đơn tạo từ chat); đơn được sửa chỉ báo khi đã bật sự kiện "Đơn được sửa".

### Áp dụng cho mọi loại chatbot

Trong nhóm có chủ, mọi chỗ bot nói về giá đơn đều bỏ giá: giỏ hàng, bản nháp tạo/sửa/huỷ đơn, câu chốt đơn, tra cứu đơn / giao hàng / lịch sử mua (`lookup_order`, `lookup_delivery`, `customer_purchase_history`), tin báo đơn và báo giao hàng. Áp dụng cho Zalo OA, Zalo cá nhân (Chatbot) và Internbot (bản nháp gửi nhóm giám sát ghi rõ "gửi vào nhóm bản không giá"). Hướng dẫn cho AI nằm ở prompt *Nhóm có chủ nhóm: không nói giá đơn trong nhóm* trong AI Engine, sửa được.

Giá sản phẩm khi khách hỏi giá (tra cứu sản phẩm) **vẫn hiện** trong nhóm: phần này chỉ ẩn giá của đơn hàng.

### Gửi tin riêng theo thứ tự

1. Kênh đang phục vụ nhóm: Zalo OA nhắn 1:1 (chủ nhóm phải đang quan tâm OA), hoặc Zalo cá nhân Chatbot nhắn 1:1 (chủ nhóm đã xác thực trên tài khoản đó).
2. Nhóm chỉ chạy Internbot: gửi bản nháp cho nhóm giám sát để nhân viên chuyển tay.
3. Tài khoản Zalo cá nhân Chatbot khác mà chủ nhóm đã xác thực, rồi OA duy nhất của tenant.
4. Không nhắn được ai: CQA gửi nguyên tin (kèm phiếu QR) vào **nhóm/người nhận cảnh báo handoff** của kênh (`handover_alert_group_id` hoặc nhân viên handoff của Zalo cá nhân) để nhân viên tự gửi sau. Không có nơi nhận handoff thì sự kiện ghi `failed`.

Mỗi chủ nhóm chỉ nhận một lần mỗi đơn, kể cả khi CQA phải thử lại.

## Báo khách khi đơn lên bảng kê giao hàng (BKGH)

Kho lập **Bảng kê giao hàng** trên Cloudify khi xếp hàng đi giao. Mỗi dòng của bảng kê là một phiếu xuất của một khách, và phiếu xuất cho biết nó lập từ đơn hàng nào. CQA coi một phiếu xuất vừa được thêm vào bảng kê là hàng của khách **đang được giao**, kể cả khi dòng được thêm vào một bảng kê lập từ hôm trước.

1. Mở thẻ **Báo đơn hàng Cloudify cho khách qua Zalo**, mục **Bảng kê giao hàng (BKGH)**.
2. Bật **Theo dõi bảng kê giao hàng**. Lần quét đầu chỉ ghi nhận các dòng đang có. CQA quét theo cùng chu kỳ với đơn hàng. Qua JSON-RPC, cửa sổ 3 ngày tính theo thời điểm lập hoặc cập nhật bảng kê và các dòng của bảng kê. API REST tùy chọn dùng khoảng ngày lập bảng kê.
3. Bật **Nhắn khách theo tiến độ bảng kê**. Trong **Cấu hình chi tiết → Giao hàng**, bật mốc **TB3.1 · Đơn lên bảng kê, hàng đang giao** hoặc **TB4 · Bảng kê hoàn thành, đơn đã được giao**, sửa mẫu ngay ở mốc đó rồi bấm **Lưu cấu hình**.

Biến dùng được trong câu báo: `{ma_don}`, `{khach_hang}`, `{so_bang_ke}`, `{phieu_xuat}`, `{nha_van_chuyen}`, `{nguoi_giao}`, `{dia_chi}`, `{tien_thu}` (tiền thu khi giao), `{trang_thai_giao}`, `{trang_thai_cu}` và `{ngay}` (ngày lên bảng kê). Một khách có nhiều phiếu trên cùng bảng kê nhận một tin, liệt kê các mã đơn.

- Tin đi vào đúng các nhóm như tin báo đơn hàng: nhóm Zalo OA gắn mã khách, nhóm khách của kênh Zalo cá nhân chế độ Chatbot (gửi dạng chữ), và nhóm giám thị của Internbot (bản nháp có dòng đầu **[Internbot] BẢN NHÁP BÁO GIAO HÀNG**).
- Công tắc của bảng kê tách riêng với công tắc báo đơn hàng: có thể chỉ bật một trong hai.
- Dòng lên bảng kê quá 6 giờ mới được phát hiện (ví dụ khi đang tắt theo dõi) thì chỉ ghi nhận, không nhắn khách.
- Loại **Đổi trạng thái giao** theo dõi trạng thái từng dòng và mặc định tắt. TB4 theo dõi trạng thái của bảng kê. Khi bật TB4, các dòng được báo đã giao trong lượt đó chỉ dùng mẫu TB4. Dòng giao không thành công vẫn dùng cài đặt **Đổi trạng thái giao** nếu bật.
- Ô **API bảng kê** (**Cấu hình chi tiết → Quét và webhook**) để trống: CQA đọc bảng kê qua JSON-RPC của Cloudify bằng tài khoản ERP đã cấu hình. Chỉ điền khi Cloudify mở API REST riêng cho bảng kê (ví dụ `giao_hang_bang_ke/search`).

### Thông báo 3.2: đơn gửi qua đơn vị vận chuyển

Đơn không giao bằng shipper của công ty thì không có trên bảng kê. Với các đơn này CQA dùng Thông báo 3.2 thay cho 3.1:

1. Vận đơn trên trang **Vận chuyển** (tạo từ CQA hoặc nhận qua webhook, ví dụ Goship) được nối với đơn Cloudify: mã đơn nhập lúc tạo vận đơn, ô **Mã đơn hàng Cloudify** khi gán định danh, hoặc mã tham chiếu của hãng. Vận đơn phải có mã khách, và đơn phải là đơn của đúng khách đó, nên vận đơn nhận qua webhook chỉ gửi sau khi nhân viên gán.
2. Khi hãng báo đã lấy hàng, CQA kiểm tra đơn có trên bảng kê 45 ngày gần đây không (theo mã đơn, hoặc theo phiếu xuất của đơn khi dòng bảng kê chỉ ghi phiếu xuất). Có thì bỏ qua (khách đã nhận 3.1). Không có thì xếp một tin 3.2 vào lịch sử báo đơn.
3. Tin 3.2 gửi vào cùng nhóm, cùng kênh như 3.1, theo cùng công tắc **Theo dõi bảng kê giao hàng** và **Nhắn khách theo tiến độ bảng kê**. Bật thêm mốc **TB3.2 · Đơn không có bảng kê, ĐVVC đã lấy hàng** trong **Cấu hình chi tiết → Giao hàng**.

Mẫu mặc định:

```
GIAO HÀNG {ma_don}
Đơn hàng {ma_don} của anh/chị đang trên đường vận chuyển.
Anh/chị theo dõi Mã vận đơn: {ma_van_don} của ĐVVC: {nha_van_chuyen} để nắm thông tin ngày nhận hàng.
```

Ngoài các biến của 3.1, mẫu 3.2 có `{ma_van_don}` (mã vận đơn của hãng) và `{link_theo_doi}`. `{nha_van_chuyen}` là tên hãng (ví dụ GHTK qua Goship). Mỗi vận đơn gửi tối đa một tin 3.2. Đơn chưa nối, đơn đã hủy, khách không khớp hoặc vận đơn thử nghiệm thì không gửi. Đơn lên bảng kê sau khi đã xếp tin thì tin bị bỏ qua lúc gửi với lý do **Đã có bảng kê**.

AI cũng tra được bảng kê bằng công cụ MCP `lookup_delivery`, cùng phạm vi khách như `lookup_order`. Mô tả công cụ sửa trong AI Engine › prompt **Tra bảng kê giao hàng (đơn đang đi giao)**.

## Báo nhóm nội bộ khi có bảng kê mới (chiến dịch CRM)

Chiến dịch CRM loại "Chăm sóc sau mốc Cloudify" với mốc **Bảng kê giao hàng mới** gửi ngay một tin vào nhóm nội bộ của chatbot trợ lý nội bộ. Nội dung tin do nhân viên viết trong chiến dịch, CRM chỉ điền biến:

| Biến | Ý nghĩa |
|---|---|
| `{so_bang_ke}`, `{ngay}` | Số bảng kê, ngày lập |
| `{so_khach}`, `{so_don}` | Số khách, số đơn trên bảng kê (một đơn đi trên 2 phiếu xuất vẫn tính 1) |
| `{tong_gia_tri}` | Tổng giá trị các đơn, lấy từ đơn bán Cloudify (SO_LUONG × DON_GIA trừ giảm giá) |
| `{tong_tien_thu}` | Tổng tiền thu khi giao (SO_TIEN_PHAI_THU của bảng kê) |
| `{danh_sach_ma_khach}` | Mã khách, cách nhau dấu phẩy |
| `{ma_khach}`, `{ten_khach}`, `{so_don_khach}`, `{ma_don_khach}`, `{gia_tri_khach}`, `{tien_thu_khach}` | Biến của từng khách |

Dòng nào trong mẫu có biến của từng khách sẽ được lặp lại cho mỗi khách, theo thứ tự trên bảng kê. Ví dụ:

```
Có bảng kê giao hàng mới {so_bang_ke} lập ngày {ngay}: {so_khach} khách, {so_don} đơn, tổng giá trị {tong_gia_tri}.
• {ma_khach} – {ten_khach}: {so_don_khach} đơn ({ma_don_khach}), {gia_tri_khach}
```

Cách lấy số liệu khi gửi:

- Chỉ khi mẫu có biến ngoài `{so_bang_ke}`/`{ngay}`, CRM mới đọc dòng của bảng kê từ Cloudify (JSON-RPC `giao.hang.bang.ke.chi.tiet`, theo id bảng kê).
- Giá trị đơn lấy từ bản chụp đơn của bộ theo dõi đơn; đơn chưa có thì đọc thẳng Cloudify (tối đa 40 đơn một tin).
- Cloudify lỗi: thử lại sau 5 phút (lý do `cloudify_check_pending`). Bảng kê chưa có dòng nào: chờ và thử lại (`delivery_list_empty`).
- Còn đơn chưa đọc được giá trị: chờ tối đa 30 phút (`order_value_pending`), sau đó vẫn gửi và ghi "chưa rõ" hoặc "(chưa tính N đơn)".
- Tin dài quá 1.800 ký tự: bớt khách cuối danh sách và thêm dòng "… và N khách khác".
- Dòng thêm vào bảng kê sau khi đã gửi tin không được báo lại.

## Báo tiến độ từ lúc duyệt đến lúc giao

Trong thẻ **Báo đơn hàng Cloudify cho khách qua Zalo**, bật **Theo dõi đơn hàng Cloudify** và **Nhắn Zalo cho khách**. Chọn **Đã duyệt, bắt đầu soạn** và **Đã đóng gói** trong các sự kiện gửi thông báo. Để gửi TB3 và TB4, bật thêm **Theo dõi bảng kê giao hàng** và **Nhắn khách theo tiến độ bảng kê**, rồi chọn các mốc cần gửi.

1. **Bắt đầu soạn** khi Cloudify xác nhận đơn đã duyệt qua `TRANG_THAI_DUYET`.
2. **Đóng gói xong, sẵn sàng giao** khi phát hiện phiếu xuất đã ghi sổ gắn với đơn. Mẫu hỗ trợ biến `{phieu_xuat}`.
3. **Đang giao** khi phiếu xuất lên bảng kê giao hàng.
4. **Đã giao** khi bảng kê chuyển sang **Hoàn thành**. Mỗi khách nhận tối đa một tin TB4 cho một bảng kê. Đơn có phiếu xuất giao không thành công trên cùng bảng kê được bỏ khỏi tin này, kể cả khi một phần đã giao. Mẫu mặc định là `Dạ đơn hàng {ma_don} của anh/chị đã được giao ạ.`

Sửa mẫu trong **Cấu hình chi tiết**: TB1 và TB2 ở mục **Đơn hàng**, TB3 và TB4 ở mục **Giao hàng**. Hai mốc đầu có thể bật riêng và mỗi mốc được ghi nhận một lần cho mỗi đơn. Nếu các đơn cùng mã cha, đúng cùng tài khoản ERP và cùng mốc đến hạn trong một lượt gửi, chatbot gửi một tin theo mã cha và liệt kê các mã con có trong lượt đó. OA và Chatbot cũng gộp các đơn cùng mã cha và khách khi chuyển từ cùng trạng thái cũ sang cùng trạng thái mới. Phiếu xác nhận và thanh toán vẫn ghi theo mã đơn cụ thể để đối chiếu đúng số tiền. TB4 mặc định tắt và cần quan sát thấy bảng kê chuyển trạng thái trước khi gửi. Thông báo gửi theo nhịp quét Cloudify, mặc định 30 giây. Webhook khi có cấu hình giúp CQA đọc lại trạng thái duyệt sớm hơn. Chatbot gửi đến nhóm khách đã liên kết trong CRM. Internbot gửi bản nháp vào nhóm giám thị.

## Webhook (tuỳ chọn, độ trễ khoảng 1 giây)

Nếu bên Cloudify bật được **Automated Action → Send Webhook Notification** (Odoo 17 trở lên) trên model đơn bán hàng, khi tạo hoặc khi cập nhật:

1. Bấm **Tạo URL** trong **Cấu hình chi tiết → Quét và webhook** để lấy URL dạng `https://<cqa>/api/v1/webhooks/cloudify/<tenant>?secret=...`. URL chỉ hiện một lần. CQA chỉ lưu bản băm của secret.
2. Dán URL vào Automated Action và chọn gửi kèm trường `name` (mã đơn).

CQA không tin nội dung webhook. Nó chỉ dùng mã đơn để đọc lại đơn đó từ Cloudify. Nếu không có mã đơn, CQA quét ngay một lượt. Lượt quét định kỳ vẫn chạy làm lưới an toàn.

## Giới hạn

- Chỉ nhắn vào **nhóm Zalo** đã gắn mã KH. Khách chỉ chat 1:1 với OA chưa được nhắn, vì Zalo OA giới hạn tin chủ động ngoài khung tương tác.
- Đơn bị xoá không được báo: không phân biệt được "bị xoá" với "nằm ngoài cửa sổ".
- Mỗi lượt quét đọc toàn bộ đơn trong cửa sổ. Nếu số đơn lớn, nên tăng chu kỳ hoặc giảm số ngày.

## Theo dõi khách xác nhận đơn hàng

Mở **CRM khách hàng → Theo dõi Đơn hàng**. Tab hiển thị các lượt gửi phiếu xác nhận qua nhóm Zalo OA. Kết quả gửi qua Zalo cá nhân nằm trong lịch sử **Thay đổi gần đây** của thẻ báo đơn hàng. Trạng thái Cloudify và trạng thái khách xác nhận được hiển thị riêng. Khi mở một đơn, CRM gọi trực tiếp Cloudify theo mã đơn để đọc trạng thái, chi tiết sản phẩm, chiết khấu và tổng tiền hiện tại.

Khách có thể dùng **Trả lời** trên phiếu trong nhóm rồi nhắn “OK”, “duyệt”, hoặc ghi rõ mã đơn trong tin nhắn. Với tin nhắn không có trích dẫn hay mã đơn, bot chỉ ghi nhận khi lịch sử GMF cho thấy khách nhắn ngay sau phiếu. Tài khoản Zalo của khách cần được duyệt trong CRM, có trong nhóm và được gắn đúng mã khách hàng. LLM của tenant phân loại câu xác nhận tự nhiên. CRM lưu nguyên văn, người gửi, thời điểm và mã tin nhắn từ webhook đã xác thực.

Khi chế độ **Giữ đơn khi nợ quá hạn** là **Chỉ báo nhân viên** hoặc **Bật**, CQA tra lại đơn và công nợ trên Cloudify sau khi lưu xác nhận hợp lệ từ nhóm Zalo OA. Nếu đúng đơn vẫn chờ duyệt và mã khách còn khoản quá hạn, chế độ **Chỉ báo nhân viên** gửi cảnh báo đến nhóm nội bộ nhận bàn giao của kênh. Chế độ **Bật** gửi lời nhắc thanh toán kèm mã đơn vào nhóm khách; lời nhắc trái với [điều đã dạy AI](./agent-memory-permissions.md#ai-da-chan) thì báo nhóm nội bộ thay cho khách. Nếu chưa xác minh được dữ liệu, CQA vẫn lưu câu xác nhận của khách. Việc xác nhận phiếu chỉ cập nhật trạng thái xác nhận trong CRM.

### Ảnh chụp hội thoại Zalo

CRM có thể lưu ảnh PNG do Cloudflare Browser Run chụp trực tiếp trên **Zalo OA Manager**. Việc chụp chạy sau khi lưu xác nhận. Nhân viên có quyền sửa Cài đặt cũng có thể đính kèm ảnh chụp PNG hoặc JPEG tối đa 5 MiB. CRM giữ nguyên tệp đầu tiên được lưu.

Để bật Cloudflare trên máy chạy worker CQA:

1. Tạo token Cloudflare cấp quyền **Browser Run - Edit** cho tài khoản chạy trình duyệt. Cấu hình `ZALO_ORDER_SCREENSHOT_CF_ACCOUNT_ID` và `ZALO_ORDER_SCREENSHOT_CF_API_TOKEN` trong môi trường worker.
2. Đăng nhập [Zalo OA Manager](https://oa.zalo.me/chatv2) bằng một trình duyệt riêng có quyền đọc nhóm của OA cần theo dõi. Xuất Playwright storage state bằng `context.storageState({ indexedDB: true })`. Dùng phiên riêng của OA, vì trạng thái này chứa thông tin đăng nhập.
3. Cấu hình biến môi trường bí mật `ZALO_ORDER_SCREENSHOT_PROFILE` dưới dạng JSON một dòng. Điền `tenant_id` và `channel_id` đúng với kênh Zalo OA trong CRM, `zalo_oa_id` bằng ID chính thức của OA và `zalo_group_ids` bằng danh sách nhóm được phép chụp. Chỉ cấu hình nhóm thử nghiệm trong lần chạy đầu tiên. Đặt đối tượng Playwright storage state vào `storage_state`.
4. Áp dụng cấu hình cho worker và kiểm tra bằng một đơn gửi đến nhóm thử nghiệm. Worker tra cứu hai ID tin nhắn trong lịch sử GMF rồi đối chiếu thời điểm và nội dung với giao diện OA Manager trước khi chụp. Thu hồi hoặc làm mới phiên trình duyệt khi tài khoản đăng xuất hay hết hạn.

Workflow **Configure Zalo Browser Run** mặc định dùng `scope=pilot` với ID nhóm thử nghiệm. Khi cần chụp cho mọi nhóm GMF đang hoạt động và liên kết với kênh OA này trong CRM, đặt `"all_linked_groups": true` trong profile, bỏ `zalo_group_ids`, rồi áp dụng bằng `scope=all_linked_groups` và để trống ID nhóm. Nhóm mới liên kết với kênh sẽ thuộc phạm vi này. Có thể dùng lại token Cloudflare và phiên Zalo OA còn hiệu lực.

Cloudflare nhận trạng thái đăng nhập và xử lý trang Zalo trong trình duyệt từ xa. Hạn chế quyền của tài khoản Zalo dùng để chụp và để các biến cấu hình trong nơi lưu bí mật của hệ thống. Worker giữ lại xác nhận trong CRM khi phiên hết hạn, lịch sử GMF không còn hai tin liên quan hoặc hai bong bóng không thể hiển thị cùng lúc. Xem [Cloudflare Browser Run custom scripts](https://developers.cloudflare.com/browser-run/script/) và [lịch sử nhóm GMF](https://stc-developers.zdn.vn/docs/v2/official-account/nhom-chat-gmf/quan-ly/group_conversation).
