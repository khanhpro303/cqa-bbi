# Gợi ý sản phẩm (upsell, mở rộng mã, tương tự)

Giai đoạn 1 của bộ gợi ý: tầng 1.1 (vector khẩu vị theo thời gian), tầng 2.1 (query vector động) và tầng 3 (lọc quy tắc, chia luồng). Code ở `backend/recommend`, trang `/:tenant/recommendations`.

## Dữ liệu (job đêm, tầng 1.1)

Job loại `product_recommendations` (bật ở trang Gợi ý sản phẩm, mặc định `30 1 * * *`, cũng hiện ở trang Công việc; mỗi tenant một job cố định, các job cùng loại khác bị tắt) làm 3 việc:

**Gắn DB bán hàng (bắt buộc, chỉ chủ sở hữu):** ô "Mã tenant trong DB bán hàng" ở trang Gợi ý sản phẩm, ví dụ `bbi`. Chỉ chọn được mã nằm trong biến môi trường máy chủ `RECOMMEND_SALES_TENANTS` (phân cách bằng dấu phẩy, mặc định `bbi`). Mục `<tenant id>:ma` chỉ cho đúng tenant đó; mục chỉ có `ma` chỉ có hiệu lực khi máy chủ có đúng một tenant (cài một công ty như hiện nay). Máy chủ dùng chung nhiều công ty phải ghi rõ tenant cho từng mã. Nhóm quyền không bật "Tồn kho" thì bot không thấy cờ còn hàng/số tồn. Job chỉ đọc `cloudify_sale_details` có `tenant_code` bằng mã này, và chỉ đọc vòng đời SKU khi tenant đã gắn (bảng vòng đời không có cột tenant). Để trống thì job chỉ đồng bộ vector, không đọc lịch sử. Đổi hoặc bỏ mã thì lịch sử và vector khẩu vị của mã cũ bị ẩn ngay; lần làm mới tiếp theo xoá hẳn, và một lần làm mới đang chạy với mã cũ sẽ không được công bố.

1. **Vector sản phẩm**: đọc `$vector` của từng SKU trong collection Astra `AstraDBProductCollection` (cùng kho vector mà tìm sản phẩm đang dùng) vào bảng `rec_sku_vectors`, kèm dòng, nhóm hàng, thương hiệu và vòng đời SKU (`cloudify.cloudify_sku_lifecycle`). SKU đã rời danh mục vẫn giữ vector 3 năm để đơn cũ còn nói lên khẩu vị.
2. **Lịch sử bán hàng**: đọc (read-only, giới hạn 300 giây) `cloudify.cloudify_sale_details` trong DB `bbi` qua `POSTGRES_URL`, chỉ `model_goc = 'sale.document'`, `so_luong_ban > 0`, `don_gia > 0`, trong N tháng (mặc định 24). Mã khách = phần trước " - " của `ma_khach_hang`. Trả hàng chưa tính (khoảng 4% doanh số).
   Mỗi lần chạy ghi một bản mới (`run_id`) mà bot chưa thấy; chỉ khi tính xong mọi vector khẩu vị mới chuyển sang bản mới trong một transaction (con trỏ `recommend_active_run` trong app_settings, vector khẩu vị cũng mang `run_id`). Bản trước được giữ thêm một lần chạy cho các lượt đọc đang dở, bản cũ hơn bị xoá. Bot đọc lịch sử bằng một câu SQL kèm con trỏ nên không đọc phải bản đang bị xoá. Mỗi tenant chỉ một lần làm mới tại một thời điểm, kể cả khi chạy nhiều máy chủ (khoá MySQL `GET_LOCK`). Lần chạy lỗi, trả 0 dòng, hoặc ít hơn một nửa lần trước (khi không rút ngắn số tháng) thì giữ nguyên dữ liệu cũ và báo lỗi trên trang.
3. **Vector khẩu vị**: với mỗi khách, trung bình có trọng số các vector dòng đã nhập, trọng số mỗi (dòng, ngày) là `e^(-λ·Δt) · ln(1 + số lượng)`, `λ = ln 2 / chu kỳ bán rã`. Nhóm hàng nhập nhiều nhất cũng được lưu. Bảng `customer_taste_profiles`.

Mã `_DK` được gom về dòng thật. Nhóm hàng trong "Nhóm hàng không bao giờ gợi ý" (mặc định KM2603, Sample, Dịch Vụ, Vật Tư, Bán thành phẩm, Công cụ dụng cụ) không thành dòng gợi ý và không tính vào khẩu vị.

## Lúc chat (tầng 2.1 và 3)

MCP tool `recommend_products` (gán cho trợ lý ở Agents AI; bot một prompt cũ có sẵn mọi tool):

- **Sản phẩm đang bàn** = giỏ hàng đang lên của cuộc chat + `products` agent truyền vào.
- **Query** = `normalize(w · khẩu vị + (1 − w) · trung bình vector sản phẩm đang bàn)`, `w` mặc định 0.4. Thiếu một phía thì dùng phía còn lại; thiếu cả hai thì tool trả `no_signal` để bot hỏi khách quan tâm mẫu nào.
- **Lọc cứng**: đã trong đơn, khách vừa nhập trong N ngày (mặc định 3), chưa có giá, ngoài phạm vi sản phẩm của người hỏi, hết hàng ở 1.KHO-TONG (khi đọc được tồn; nếu không đọc được thì giữ lại và báo bot xác nhận trước khi chốt).
- **Upsell**: so với mốc (sản phẩm đang bàn, hoặc 3 dòng khách nhập nhiều nhất), cosine ≥ 0.85, cùng nhóm hàng (tuỳ chọn), giá bán thấp nhất cao hơn ít nhất 5%, hoặc là mẫu "Mới" không rẻ hơn. Xếp theo query.
- **Mở rộng mã**: trong top ứng viên, thuộc các nhóm hàng khách nhập nhiều nhất, khách chưa từng nhập, giá nằm trong khoảng giá khách hay nhập ở nhóm đó ± 30%.
- **Tương tự**: phần còn lại của top ứng viên.

Lịch sử chỉ được đọc khi nhóm quyền của người hỏi bật "Đơn hàng" (cả bot khách và bot nội bộ); không có quyền này thì `recommend_products` chỉ dựa vào sản phẩm đang bàn. Khách tự hỏi chỉ đọc lịch sử của mã KH của mình; nhân viên tra hộ theo phạm vi quyền "Đơn hàng" như `lookup_order`. Giá, mã cha, nhóm, vector, cờ "mẫu mới" và tồn của một dòng chỉ tính từ các biến thể nằm trong phạm vi "Sản phẩm" của người hỏi; mã hoặc tên sản phẩm ngoài phạm vi được coi như không tồn tại; nhóm hàng mạnh của khách cũng tính lại theo phạm vi; sản phẩm đang bàn ngoài phạm vi không thành mốc gợi ý. Tồn của dòng gồm cả tồn của mã `_DK`. Khách không thấy số tồn. "Vừa nhập trong N ngày" tính theo ngày lịch ở Việt Nam.

MCP tool `customer_purchase_history` tóm tắt 12 tháng (tối đa 24): số ngày nhập, nhóm hàng và dòng nhập nhiều, vài đơn gần đây. Doanh số chỉ hiện cho nhân viên.

Cách bot dùng hai tool (khi nào gợi ý, nói thế nào) là mô tả tool, sửa ở AI Engine: "Gợi ý sản phẩm (upsell, mở rộng mã, tương tự)" và "Lịch sử nhập hàng của khách". Sau khi deploy cần làm mới danh sách MCP Tools trong các flow Langflow nếu còn dùng bot một prompt.

## Trang Gợi ý sản phẩm

Quyền `ai_agents` (xem/sửa). Ô thử và danh sách khách chỉ dành cho chủ sở hữu và quản trị (đọc được lịch sử mọi khách). Mã tenant DB bán hàng chỉ chủ sở hữu sửa. Nút làm mới trả lỗi 409 nếu đang có lần chạy khác; trang chỉ tải lại trạng thái trong lúc chờ nên không mất thông số đang sửa. Trang có: trạng thái và số liệu, lịch chạy đêm, nút làm mới ngay, các thông số trên, và ô thử chạy như nhân viên (thấy điểm tương đồng, số dòng bị loại theo từng lý do).

## Chưa làm (giai đoạn sau)

Tầng 1.2 (chu kỳ nhập lại), 1.3 (mua kèm), 4 (chấm điểm tổng hợp, gợi ý số lượng). Upsell theo biên lợi nhuận: dữ liệu `lai_gop` theo dòng còn nhiễu, người dùng chọn so theo giá bán.
