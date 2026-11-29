# Gợi ý sản phẩm (upsell, mở rộng mã, tương tự)

Giai đoạn 1 của bộ gợi ý: tầng 1.1 (vector khẩu vị theo thời gian), tầng 2.1 (query vector động) và tầng 3 (lọc quy tắc, chia luồng). Code ở `backend/recommend`, trang `/:tenant/recommendations`.

## Dữ liệu (job đêm, tầng 1.1)

Job loại `product_recommendations` (bật ở trang Gợi ý sản phẩm, mặc định `30 1 * * *`, cũng hiện ở trang Công việc) làm 3 việc:

1. **Vector sản phẩm**: đọc `$vector` của từng SKU trong collection Astra `AstraDBProductCollection` (cùng kho vector mà tìm sản phẩm đang dùng) vào bảng `rec_sku_vectors`, kèm dòng, nhóm hàng, thương hiệu và vòng đời SKU (`cloudify.cloudify_sku_lifecycle`). SKU đã rời danh mục vẫn giữ vector 3 năm để đơn cũ còn nói lên khẩu vị.
2. **Lịch sử bán hàng**: đọc (read-only, giới hạn 300 giây) `cloudify.cloudify_sale_details` trong DB `bbi` qua `POSTGRES_URL`, chỉ `model_goc = 'sale.document'`, `so_luong_ban > 0`, `don_gia > 0`, trong N tháng (mặc định 24). Mã khách = phần trước " - " của `ma_khach_hang`. Mỗi lần chạy thay toàn bộ bảng `customer_purchases` của tenant. Trả hàng chưa tính (khoảng 4% doanh số).
3. **Vector khẩu vị**: với mỗi khách, trung bình có trọng số các vector dòng đã nhập, trọng số mỗi (dòng, ngày) là `e^(-λ·Δt) · ln(1 + số lượng)`, `λ = ln 2 / chu kỳ bán rã`. Nhóm hàng nhập nhiều nhất cũng được lưu. Bảng `customer_taste_profiles`.

Mã `_DK` được gom về dòng thật. Nhóm hàng trong "Nhóm hàng không bao giờ gợi ý" (mặc định KM2603, Sample, Dịch Vụ, Vật Tư) không thành dòng gợi ý và không tính vào khẩu vị.

## Lúc chat (tầng 2.1 và 3)

MCP tool `recommend_products` (gán cho trợ lý ở Agents AI; bot một prompt cũ có sẵn mọi tool):

- **Sản phẩm đang bàn** = giỏ hàng đang lên của cuộc chat + `products` agent truyền vào.
- **Query** = `normalize(w · khẩu vị + (1 − w) · trung bình vector sản phẩm đang bàn)`, `w` mặc định 0.4. Thiếu một phía thì dùng phía còn lại; thiếu cả hai thì tool trả `no_signal` để bot hỏi khách quan tâm mẫu nào.
- **Lọc cứng**: đã trong đơn, khách vừa nhập trong N ngày (mặc định 3), chưa có giá, ngoài phạm vi sản phẩm của người hỏi, hết hàng ở 1.KHO-TONG (khi đọc được tồn; nếu không đọc được thì giữ lại và báo bot xác nhận trước khi chốt).
- **Upsell**: so với mốc (sản phẩm đang bàn, hoặc 3 dòng khách nhập nhiều nhất), cosine ≥ 0.85, cùng nhóm hàng (tuỳ chọn), giá bán thấp nhất cao hơn ít nhất 5%, hoặc là mẫu "Mới" không rẻ hơn. Xếp theo query.
- **Mở rộng mã**: trong top ứng viên, thuộc các nhóm hàng khách nhập nhiều nhất, khách chưa từng nhập, giá nằm trong khoảng giá khách hay nhập ở nhóm đó ± 30%.
- **Tương tự**: phần còn lại của top ứng viên.

Khách tự hỏi chỉ đọc lịch sử của mã KH của mình; nhân viên tra hộ theo phạm vi quyền "Đơn hàng" như `lookup_order`. Khách không thấy số tồn.

MCP tool `customer_purchase_history` tóm tắt 12 tháng (tối đa 24): số ngày nhập, nhóm hàng và dòng nhập nhiều, vài đơn gần đây. Doanh số chỉ hiện cho nhân viên.

Cách bot dùng hai tool (khi nào gợi ý, nói thế nào) là mô tả tool, sửa ở AI Engine: "Gợi ý sản phẩm (upsell, mở rộng mã, tương tự)" và "Lịch sử nhập hàng của khách". Sau khi deploy cần làm mới danh sách MCP Tools trong các flow Langflow nếu còn dùng bot một prompt.

## Trang Gợi ý sản phẩm

Quyền `ai_agents` (xem/sửa). Ô thử và danh sách khách cần thêm quyền `orders`. Trang có: trạng thái và số liệu, lịch chạy đêm, nút làm mới ngay, các thông số trên, và ô thử chạy như nhân viên (thấy điểm tương đồng, số dòng bị loại theo từng lý do).

## Chưa làm (giai đoạn sau)

Tầng 1.2 (chu kỳ nhập lại), 1.3 (mua kèm), 4 (chấm điểm tổng hợp, gợi ý số lượng). Upsell theo biên lợi nhuận: dữ liệu `lai_gop` theo dòng còn nhiễu, người dùng chọn so theo giá bán.
