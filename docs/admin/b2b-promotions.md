# Khuyến mãi B2B trong CQA

**CRM → Khách hàng → Khuyến mãi B2B** hiển thị thể lệ đã đồng bộ từ CDP. Lọc theo mã đại lý, tên dòng hoặc SKU. Quản trị viên xem lịch sử chạy trong mục **Tác vụ**, đổi phạm vi áp dụng và đồng bộ ngay từ CRM.

## Kết nối nguồn

Đặt hai biến trong môi trường chạy **CQA**.

| Biến | Giá trị |
| --- | --- |
| `CDP_PROMOTIONS_TENANT_ID` | UUID của workspace CQA được phép đọc nguồn CDP này. |
| `CDP_PROMOTIONS_READONLY_URL` | DSN PostgreSQL của `cdp_prod_db` dùng tài khoản đọc có sẵn, chỉ có quyền cần thiết để `SELECT` trên `public.za_promotion` và `public.za_promotion_condition`. Dùng TLS xác minh máy chủ nếu kết nối qua mạng. |

CQA chạy một truy vấn có tham số trong transaction PostgreSQL `READ ONLY`. Danh sách mã được duyệt, bản đồng bộ, lịch và kết quả chạy lưu trong MySQL của CQA.

## Bật tư vấn

1. Trong CRM, mở **Cấu hình**, nhập mã chương trình từ CDP và chọn phạm vi đại lý. Dùng mã KH cụ thể nếu chỉ một số đại lý được áp dụng.
2. Chọn cộng số lượng giữa các SKU khi thể lệ xác nhận được trộn SKU. Chọn nhân quà theo bội số khi thể lệ cho phép, ví dụ mua 10 tặng 2 trong chương trình mua 5 tặng 1.
3. Bật lịch 10 phút/lần hoặc bấm **Đồng bộ ngay**. Kiểm tra điều kiện, phạm vi và hạn áp dụng trên CRM.
4. Với trợ lý đã có danh sách công cụ riêng, bật `lookup_b2b_promotions` trong **Trợ lý AI**. Tra cứu yêu cầu quyền đọc sản phẩm và mã khách đã xác minh. Thử câu hỏi mua đủ và mua thiếu bằng bản nháp Internbot trước khi dùng trên chatbot.

Lượt đồng bộ lỗi hoặc bản dữ liệu quá 25 phút khiến AI chuyển sang nhờ nhân viên xác nhận. CRM vẫn có thể hiện bản gần nhất với cảnh báo. CQA kiểm tra thời hạn tại thời điểm tra cứu. Với thể lệ có điều kiện bổ sung, thông tin quà chưa rõ hoặc cần kiểm tra lượt sử dụng, nhân viên xác nhận trước khi chốt đơn.
