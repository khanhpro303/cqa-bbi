# Khuyến mãi B2B trong CQA

**CRM → Khách hàng → Khuyến mãi B2B** hiển thị thể lệ từ CDP. Chủ workspace và quản trị viên duyệt chương trình trong **Chờ duyệt**, đổi phạm vi đại lý và xem lịch sử trong mục **Tác vụ**. Danh sách chương trình đã duyệt có thể lọc theo mã đại lý, tên dòng hoặc SKU.

## Kết nối nguồn

Đặt hai biến trong môi trường chạy **CQA**.

| Biến | Giá trị |
| --- | --- |
| `CDP_PROMOTIONS_TENANT_ID` | UUID của workspace CQA được phép đọc nguồn CDP này. |
| `CDP_PROMOTIONS_READONLY_URL` | DSN PostgreSQL của `cdp_prod_db` dùng tài khoản đọc có sẵn, chỉ có quyền cần thiết để `SELECT` trên `public.za_promotion` và `public.za_promotion_condition`. Dùng TLS xác minh máy chủ nếu kết nối qua mạng. |

CQA chạy một truy vấn có tham số trong transaction PostgreSQL `READ ONLY`. Danh sách mã được duyệt, bản đồng bộ, lịch và kết quả chạy lưu trong MySQL của CQA.

## Bật tư vấn

1. CQA quét các chương trình chưa hết hạn từ CDP mỗi 10 phút. Lịch tự bật khi CQA tạo tác vụ lần đầu cho workspace đã kết nối. Có thể bấm **Đồng bộ ngay** trong CRM.
2. Trong **Chờ duyệt**, chọn **Duyệt cho đại lý**, xem thể lệ và chọn tất cả đại lý đã xác minh hoặc nhập các mã KH cụ thể. Chương trình đang tắt hoặc chưa đến ngày bắt đầu sẽ được tư vấn khi CDP bật và đến thời điểm hiệu lực.
3. Chọn cộng số lượng giữa các SKU khi thể lệ xác nhận được trộn SKU. Chọn nhân quà theo bội số khi thể lệ cho phép, ví dụ mua 10 tặng 2 trong chương trình mua 5 tặng 1.
4. Với trợ lý đã có danh sách công cụ riêng, bật `lookup_b2b_promotions` trong **Trợ lý AI**. Tra cứu yêu cầu quyền đọc sản phẩm và mã khách đã xác minh. AI chỉ nhận chương trình đã duyệt, còn hiệu lực và đúng phạm vi đại lý.

Chủ workspace và quản trị viên có thể bật hoặc tắt công cụ trong **Khuyến mãi B2B → Cấu hình → Bot được tra khuyến mãi**. Ba công tắc **Zalo OA**, **Zalo cá nhân** và **Internbot** độc lập, kể cả khi cùng một tài khoản Zalo cá nhân chuyển giữa Chatbot và Internbot. CQA kiểm tra công tắc lúc bot gọi ERP MCP. Quyền của trợ lý và điều kiện áp dụng của chương trình vẫn được kiểm tra trong mỗi lượt tra cứu.

Lượt đồng bộ lỗi hoặc bản dữ liệu quá 25 phút khiến AI chuyển sang nhờ nhân viên xác nhận. CRM vẫn có thể hiện bản gần nhất với cảnh báo. CQA kiểm tra thời hạn tại thời điểm tra cứu. Với thể lệ có điều kiện bổ sung, thông tin quà chưa rõ hoặc cần kiểm tra lượt sử dụng, nhân viên xác nhận trước khi chốt đơn.
