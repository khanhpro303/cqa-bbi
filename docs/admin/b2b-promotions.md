# Khuyến mãi B2B trong CQA

**CRM → Khuyến mãi B2B** có hai nguồn **Mini App** và **Web Dealer**. Mỗi nguồn có lịch đồng bộ, lịch sử tác vụ và trạng thái dữ liệu riêng. Trong danh sách tác vụ, hai tác vụ này tên là **Đồng bộ khuyến mãi Mini App** và **Đồng bộ khuyến mãi Web Dealer**. Có thể lọc chương trình theo mã đại lý, tên dòng hoặc SKU.

## Ai được xem và quản lý

- Người có quyền **CRM · Xem** thấy tab, hai nguồn dữ liệu và trạng thái đồng bộ.
- Owner hoặc Admin được duyệt phạm vi đại lý, bật hoặc tắt lịch nguồn và chạy đồng bộ ngay.
- Người có quyền **Tác vụ · Xem** mở được lịch sử tác vụ từ màn hình khuyến mãi.
- Agent chỉ tra được chương trình khi agent có công cụ **Tra khuyến mãi B2B**, lượt chat có quyền sản phẩm và mã đại lý đã được xác thực.

Sau khi duyệt chương trình, hãy kiểm tra ba lớp theo thứ tự. Chương trình còn hiệu lực, phạm vi có đúng mã đại lý và agent của kênh có công cụ tra cứu. Thiếu một lớp thì bot không tư vấn chương trình đó.

## Mini App (CDP)

Đặt hai biến trong môi trường chạy **CQA**.

| Biến | Giá trị |
| --- | --- |
| `CDP_PROMOTIONS_TENANT_ID` | UUID của workspace CQA được phép đọc nguồn CDP này. |
| `CDP_PROMOTIONS_READONLY_URL` | DSN PostgreSQL của `cdp_prod_db` dùng tài khoản đọc có sẵn, chỉ có quyền cần thiết để `SELECT` trên `public.za_promotion` và `public.za_promotion_condition`. Dùng TLS xác minh máy chủ nếu kết nối qua mạng. |

CQA chạy một truy vấn có tham số trong transaction PostgreSQL `READ ONLY`. Danh sách mã được duyệt, bản đồng bộ, lịch và kết quả chạy lưu trong MySQL của CQA.

### Duyệt và bật tư vấn Mini App

1. CQA quét các chương trình chưa hết hạn từ CDP mỗi 10 phút. Lịch tự bật khi CQA tạo tác vụ lần đầu cho workspace đã kết nối. Có thể bấm **Đồng bộ ngay** trong CRM.
2. Trong **Chờ duyệt**, chọn **Duyệt cho đại lý**, xem thể lệ và chọn tất cả đại lý đã xác minh hoặc nhập các mã KH cụ thể. Chương trình đang tắt hoặc chưa đến ngày bắt đầu sẽ được tư vấn khi CDP bật và đến thời điểm hiệu lực.
3. Chọn cộng số lượng giữa các SKU khi thể lệ xác nhận được trộn SKU. Chọn nhân quà theo bội số khi thể lệ cho phép, ví dụ mua 10 tặng 2 trong chương trình mua 5 tặng 1.
4. Với trợ lý đã có danh sách công cụ riêng, bật `lookup_b2b_promotions` trong **Trợ lý AI**. Tra cứu yêu cầu quyền đọc sản phẩm và mã khách đã xác minh. AI chỉ nhận chương trình đã duyệt, còn hiệu lực và đúng phạm vi đại lý.

## Web Dealer (WordPress)

| Biến | Giá trị |
| --- | --- |
| `WP_DEALER_PROMOTIONS_TENANT_ID` | UUID của workspace CQA được phép đọc nguồn này. |
| `WP_DEALER_DB_DSN` | DSN MySQL của tài khoản chỉ có quyền `SELECT`. Dùng socket được cấp quyền hoặc kết nối riêng có TLS xác minh máy chủ. |
| `WP_DEALER_TABLE_PREFIX` | `wp_` với `dealertest_dealer` và `dealers_` với `dealer_database`. Mặc định `dealers_`. |

Tài khoản cần đọc các bảng `flhcm_discount_rules`, `flhcm_discount_conditions`, `flhcm_discount_targets`, `posts`, `postmeta`, `users` và `usermeta` theo prefix đã chọn. CQA đọc trong một transaction `READ ONLY`. Nguồn thử nghiệm `dealertest_dealer` dành cho workspace kiểm thử. Nguồn production cần có schema CTKM của plugin trước khi đồng bộ.

CQA lên lịch đọc mỗi 10 phút khi kết nối được gán cho workspace. Chủ workspace và quản trị viên có thể chạy **Đồng bộ ngay** hoặc tắt lịch tại tab **Web Dealer**. Khi thiếu bảng CTKM, tab báo **Nguồn chưa sẵn sàng**. Tab hiển thị chương trình đang chạy và sắp diễn ra theo giờ Việt Nam, gồm các bậc hóa đơn, nhóm SKU, combo và phần trăm giảm từng SKU nếu có.

Phạm vi áp dụng lấy từ WordPress. Danh sách đối tượng trống ở WordPress áp dụng cho mọi đại lý đã xác minh. Danh sách giới hạn chỉ áp dụng với mã Cloudify ánh xạ được. Nếu không ánh xạ được mã nào, CRM hiện cảnh báo và trợ lý bỏ qua chương trình cho mọi lượt tra cứu theo mã đại lý. Thể lệ và phạm vi được cập nhật tại Web Dealer.

## Quyền và dữ liệu AI

**AI Engines → Prompt cho các tác vụ AI → Tra cứu khuyến mãi B2B** là nguồn quy tắc chung cho Zalo OA, Chatbot Zalo cá nhân và Internbot. CQA ghép quy tắc khi nguồn, quyền ERP và công cụ của agent cho phép. Phần riêng cho nhân viên, cho khách và câu trả lời khi chưa tra được sửa ở nhóm [Công cụ của bot](../usage/ai-engines.md#loi-dan-ve-cong-cu), mục **Sản phẩm và tồn kho**.

Vào **Agents AI**, mở từng agent rồi chọn hoặc bỏ chọn **Tra khuyến mãi B2B** trong danh sách công cụ. Muốn chỉ bật ở một số kênh, gán cho kênh đó một đội có agent được chọn công cụ này. CQA kiểm tra công cụ của agent và phạm vi sản phẩm trong mỗi lượt tra cứu. Khi kiểm tra ưu đãi theo đại lý, yêu cầu mã khách đã xác minh. Bot tự dùng mã liên kết nếu khách chỉ có một mã, và hỏi chọn đại lý nếu có nhiều mã. `lookup_b2b_promotions` có thể tra từng nguồn bằng `source=mini_app` hoặc `source=web_dealer`. Khi bỏ trống, kết quả ghi rõ nguồn cho từng chương trình.

Nhân viên whitelist có thể xem danh sách CTKM Web Dealer đang chạy trong chat Zalo 1:1 đã xác thực. Danh sách ghi rõ chương trình áp dụng cho tất cả đại lý đã xác minh và chương trình giới hạn đối tượng. Mã đại lý chỉ cần khi kiểm tra quyền hưởng của một đại lý cụ thể.

Lượt đồng bộ lỗi hoặc bản dữ liệu quá 25 phút khiến trợ lý nhờ nhân viên xác nhận chương trình của nguồn đó. CRM vẫn có thể hiện bản gần nhất với cảnh báo. CQA kiểm tra thời hạn tại thời điểm tra cứu. Khi chọn chương trình trên Web Dealer, giỏ hàng WordPress xác định cách phân bổ hàng mua, ưu đãi, tồn quà và điều kiện chốt đơn.
