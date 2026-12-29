# Gợi ý sản phẩm

CQA có thể gợi ý mặt hàng hợp với lịch sử mua, sản phẩm thường mua kèm, mặt hàng đến kỳ nhập lại hoặc lựa chọn có giá bán cao hơn. Mỗi nơi hiển thị một phần khác nhau.

| Cần làm gì? | Mở ở đâu? |
| --- | --- |
| Xem gợi ý cho một khách | [Insights khách](/usage/customer-insights) → Gợi ý sản phẩm. Cần Owner hoặc Admin có quyền xem Gợi ý sản phẩm và Đơn hàng. |
| Chỉnh cách xếp hạng, nhắc nhập lại hoặc mua kèm | **Gợi ý sản phẩm**. Cần quyền Sửa của tính năng này để lưu. Ô thử dành cho Owner hoặc Admin có quyền xem cả Gợi ý sản phẩm và Đơn hàng. |
| Kiểm tra nguồn, lịch, lần làm mới và lỗi | [Tác vụ AI](/usage/jobs) → Gợi ý sản phẩm. Chỉ Owner chọn nguồn bán hàng. |
| Sửa ghi chú tư vấn hoặc ảnh cho một dòng hàng | [Tài liệu chatbot → Sản phẩm](/admin/knowledge-base) |

Nếu một khách chưa có gợi ý, kiểm tra mã khách, nguồn bán hàng và lần chạy thành công gần nhất. Xem lý do loại sản phẩm ở ô thử trước khi đổi thông số cho cả công ty. Một dòng sắp đến hạn chỉ là gợi ý dựa trên lịch sử, không có nghĩa là khách đã đặt đơn.

## Dữ liệu (job đêm, tầng 1.1)

Job loại `product_recommendations` (tác vụ "Gợi ý sản phẩm" ở trang Tác vụ AI; nút "Thêm tác vụ gợi ý sản phẩm" ở trang Tác vụ AI tạo job nếu chưa có, lịch tắt, mặc định `30 1 * * *`; mỗi tenant một job cố định, lưu lịch thì các job cùng loại khác bị tắt) làm 3 việc:

**Gắn DB bán hàng (bắt buộc, chỉ chủ sở hữu):** ô "Mã tenant trong DB bán hàng" ở trang chi tiết tác vụ "Gợi ý sản phẩm" (mục Tác vụ AI), ví dụ `bbi`. Chỉ chọn được mã nằm trong biến môi trường máy chủ `RECOMMEND_SALES_TENANTS` (phân cách bằng dấu phẩy, mặc định `bbi`). Mục `<tenant id>:ma` chỉ cho đúng tenant đó; mục chỉ có `ma` chỉ có hiệu lực khi máy chủ có đúng một tenant (cài một công ty như hiện nay). Máy chủ dùng chung nhiều công ty phải ghi rõ tenant cho từng mã. Nhóm quyền không bật "Tồn kho" thì bot không thấy cờ còn hàng/số tồn. Job chỉ đọc `cloudify_sale_details` có `tenant_code` bằng mã này, và chỉ đọc vòng đời SKU khi tenant đã gắn (bảng vòng đời không có cột tenant). Để trống thì job chỉ đồng bộ vector, không đọc lịch sử. Đổi hoặc bỏ mã thì lịch sử và vector khẩu vị của mã cũ bị ẩn ngay; lần làm mới tiếp theo xoá hẳn, và một lần làm mới đang chạy với mã cũ sẽ không được công bố.

1. **Vector sản phẩm**: đọc `$vector` của từng SKU trong collection Astra `AstraDBProductCollection` (cùng kho vector mà tìm sản phẩm đang dùng) vào bảng `rec_sku_vectors`, kèm dòng, nhóm hàng, thương hiệu và vòng đời SKU (`cloudify.cloudify_sku_lifecycle`). SKU đã rời danh mục vẫn giữ vector 3 năm để đơn cũ còn nói lên khẩu vị.
2. **Lịch sử bán hàng**: đọc (read-only, giới hạn 300 giây) `cloudify.cloudify_sale_details` trong DB `bbi` qua `POSTGRES_URL`, chỉ `model_goc = 'sale.document'`, `so_luong_ban > 0`, `don_gia > 0`, trong N tháng (mặc định 24). Mã khách = phần trước " - " của `ma_khach_hang`. Trả hàng chưa được tính trong tập này.
   Mỗi lần chạy ghi một bản mới (`run_id`) mà bot chưa thấy; chỉ khi tính xong mọi vector khẩu vị mới chuyển sang bản mới trong một transaction (con trỏ `recommend_active_run` trong app_settings, vector khẩu vị cũng mang `run_id`). Bản trước được giữ thêm một lần chạy cho các lượt đọc đang dở, bản cũ hơn bị xoá. Bot đọc lịch sử bằng một câu SQL kèm con trỏ nên không đọc phải bản đang bị xoá. Mỗi tenant chỉ một lần làm mới tại một thời điểm, kể cả khi chạy nhiều máy chủ (khoá MySQL `GET_LOCK`). Lần chạy lỗi, trả 0 dòng, hoặc ít hơn một nửa lần trước (khi không rút ngắn số tháng) thì giữ nguyên dữ liệu cũ và báo lỗi trên trang.
3. **Vector khẩu vị**: với mỗi khách, trung bình có trọng số các vector dòng đã nhập, trọng số mỗi (dòng, ngày) là `e^(-λ·Δt) · ln(1 + số lượng)`, `λ = ln 2 / chu kỳ bán rã`. Nhóm hàng nhập nhiều nhất cũng được lưu. Bảng `customer_taste_profiles`.
4. **Chu kỳ nhập lại (tầng 1.2)**: với mỗi (khách, dòng) có ít nhất 3 ngày nhập (số lượng ròng dương theo ngày lịch Việt Nam): chu kỳ = (ngày cuối − ngày đầu) / (số lần − 1), số lượng trung bình mỗi lần, độ đều (hệ số biến thiên khoảng cách), ngày đến hạn = lần cuối + chu kỳ. Với r = số ngày từ lần cuối / chu kỳ: *chưa đến hạn* khi r < 0.8, *sắp đến hạn* khi r ≥ 0.8, *quá hạn* khi r ≥ 1, *đã ngừng nhập* khi r ≥ 3 (các ngưỡng chỉnh ở trang). Bảng `customer_repurchase_cycles`. **RFM**: số ngày từ lần nhập cuối, số ngày nhập và doanh số 12 tháng (hoặc số tháng lịch sử nếu ngắn hơn), chấm 1–5 theo ngũ phân vị giữa các khách của tenant (F và M chỉ xếp hạng giữa các khách có nhập trong khoảng đó; khách không nhập được F1 M1) (ví dụ `R4F5M3`) và tên nhóm (Khách VIP, Khách trung thành, Khách mới / ít nhập, Có nguy cơ rời bỏ, Lâu không nhập, Cần chăm sóc), lưu cùng vector khẩu vị (khách không có vector sản phẩm nào vẫn có dòng để giữ RFM, nhưng không tính vào "khách có vector khẩu vị").
5. **Ma trận mua kèm (tầng 1.3)**: một giỏ = các dòng một khách nhập trong cùng một ngày, trong 6 tháng gần nhất (không quá số tháng lịch sử); giỏ hơn 60 dòng (đơn gom hàng) bị bỏ. Có giới hạn tài nguyên (1 triệu cặp khác nhau, 50 triệu lượt đếm cặp, 100 nghìn chu kỳ, 2 triệu lần nhập): vượt giới hạn thì lần làm mới báo lỗi và giữ nguyên dữ liệu cũ, cần giảm số tháng hoặc số dòng tối đa mỗi giỏ. Đếm số giỏ có A, có B, có cả hai; luật A → B giữ khi có ít nhất 3 giỏ chung, P(B|A) ≥ 5% và lift = P(B|A) / P(B) ≥ 1.2; mỗi dòng A giữ 20 luật có P(B|A) cao nhất, kèm số lượng B trung bình khi mua kèm. Bảng `rec_cobuy`. Bảng `rec_line_stats` giữ số giỏ, số khách, số lượng trung bình và trung vị mỗi lần của từng dòng trên toàn bộ khách (dùng gợi ý số lượng cho khách chưa nhập dòng đó).

Chu kỳ, luật mua kèm và thống kê dòng được tính từ cùng bản lịch sử, ghi dưới `run_id` của bản đó và chỉ hiện khi con trỏ chuyển sang bản mới (cùng lúc với vector khẩu vị); bản cũ bị xoá theo cùng quy tắc với lịch sử, và chỉ khi lần làm mới còn giữ khoá (mất khoá thì để lần sau xoá). Lúc chat, lịch sử khách và luật mua kèm được đọc từ cùng một bản. Xoá tenant xoá cả 6 bảng của bộ gợi ý.

Mã `_DK` được gom về dòng thật. Nhóm hàng trong "Nhóm hàng không bao giờ gợi ý" (mặc định KM2603, Sample, Dịch Vụ, Vật Tư, Bán thành phẩm, Công cụ dụng cụ) không thành dòng gợi ý và không tính vào khẩu vị.

## Lúc chat (tầng 2.1 đến 4.2)

MCP tool `recommend_products` (gán cho trợ lý ở Agents AI):

- **Sản phẩm đang bàn** = giỏ hàng đang lên của cuộc chat + `products` agent truyền vào.
- **Query** = `normalize(w · khẩu vị + (1 − w) · trung bình vector sản phẩm đang bàn)`, `w` mặc định 0.4. Thiếu một phía thì dùng phía còn lại; thiếu cả hai thì tool trả `no_signal` để bot hỏi khách quan tâm mẫu nào.
- **Lọc cứng**: đã trong đơn, khách vừa nhập trong N ngày (mặc định 3), chưa có giá, ngoài phạm vi sản phẩm của người hỏi, hết hàng ở 1.KHO-TONG (khi đọc được tồn; nếu không đọc được thì giữ lại và báo bot xác nhận trước khi chốt).
- **Upsell**: so với mốc (sản phẩm đang bàn, hoặc 3 dòng khách nhập nhiều nhất), cosine ≥ 0.85, cùng nhóm hàng (tuỳ chọn), giá bán thấp nhất cao hơn ít nhất 5%, hoặc là mẫu "Mới" không rẻ hơn. Xếp theo query.
- **Mở rộng mã**: trong top ứng viên, thuộc các nhóm hàng khách nhập nhiều nhất, khách chưa từng nhập, giá nằm trong khoảng giá khách hay nhập ở nhóm đó ± 30%.
- **Tương tự**: phần còn lại của top ứng viên.
- **Nhắc nhập lại (tầng 2.2)**: chu kỳ của khách tính ngay từ lịch sử (theo phạm vi sản phẩm của người hỏi), các dòng *sắp đến hạn* hoặc *quá hạn* (tuỳ chọn cả *đã ngừng nhập*), gấp nhất trước. Luồng này không áp dụng quy tắc "vừa nhập trong N ngày" (chu kỳ đã quyết định), các lọc cứng khác vẫn áp dụng; danh sách tổng hợp cũng chỉ đưa lại dòng vừa nhập khi đã đến hạn. Chưa có vector sản phẩm thì nhắc nhập lại và mua kèm vẫn chạy. Luật mua kèm và số lượng phổ biến (số liệu bán hàng của cả tenant) chỉ dùng khi người hỏi có quyền "Đơn hàng".
- **Mua kèm (tầng 2.2)**: luật A → B của các sản phẩm đang bàn (dòng chỉ thấy một phần trong phạm vi "Sản phẩm" của người hỏi không dùng luật mua kèm, vì số liệu tính trên cả dòng); nếu chưa có sản phẩm nào thì dùng 3 dòng khách nhập nhiều nhất làm mốc và chỉ lấy dòng khách chưa từng nhập. Nhiều mốc cùng chỉ vào B thì điểm = 1 − Π(1 − P(B|A)).
- **Danh sách tổng hợp `top` (tầng 4.1)**: mọi dòng có ít nhất một tín hiệu (trong top ứng viên tương đồng, có chu kỳ đang tới hạn, có luật mua kèm, hoặc là upsell) được chấm `Điểm = (w1·Mua kèm + w2·Tương đồng + w3·Đến hạn + w4·Giá bán) / (w1 + w2 + w3 + w4)`, mỗi tín hiệu trong [0, 1]: Mua kèm = điểm ở trên; Tương đồng = cosine với query chuẩn hoá trong danh sách ứng viên (cao nhất = 1, thấp nhất = 0); Đến hạn = 0 khi mới qua nửa chu kỳ, tăng dần tới 1 ở ngày đến hạn, giữ 1 khi quá hạn, 0.2 khi đã ngừng; Giá bán = log giá chuẩn hoá trong các dòng được chấm (thay biên lợi nhuận theo quyết định của người dùng). Mặc định w = 0.35 / 0.25 / 0.3 / 0.1, giữ 8 dòng.
- **Số lượng gợi ý và lý do (tầng 4.2)**: `suggested_qty` = trung bình 5 lần nhập gần nhất của khách cho dòng đó; khách chưa nhập thì số lượng trung bình khi mua kèm với sản phẩm đang bàn; không có thì trung vị mỗi lần nhập của các khách khác (`qty_basis` cho biết nguồn). Mỗi dòng có `labels` (Đến hạn nhập lại, Quá hạn nhập lại, Đã ngừng nhập, Nhập định kỳ, Hay mua kèm, Cao cấp hơn, Mẫu mới, Mở rộng nhóm hàng, Hợp khẩu vị) và `reason` bằng lời.

Một dòng chỉ xuất hiện ở một luồng (thứ tự: nhắc nhập lại, mua kèm, upsell, mở rộng mã, tương tự); `top` là bảng xếp hạng chung nên có thể trùng các luồng. `goal` nhận `all`, `top`, `reminder`, `cobuy`, `upsell`, `expand`, `similar`. Điểm từng tín hiệu chỉ hiện ở ô thử trên trang, bot chỉ thấy điểm tổng.

Lịch sử chỉ được đọc khi nhóm quyền của người hỏi bật "Đơn hàng" (cả bot khách và bot nội bộ); không có quyền này thì `recommend_products` chỉ dựa vào sản phẩm đang bàn. Khách tự hỏi chỉ đọc lịch sử của mã KH của mình; nhân viên tra hộ theo phạm vi quyền "Đơn hàng" như `lookup_order`. Giá, mã cha, nhóm, vector, cờ "mẫu mới" và tồn của một dòng chỉ tính từ các biến thể nằm trong phạm vi "Sản phẩm" của người hỏi; mã hoặc tên sản phẩm ngoài phạm vi được coi như không tồn tại; nhóm hàng mạnh của khách cũng tính lại theo phạm vi; sản phẩm đang bàn ngoài phạm vi không thành mốc gợi ý. Tồn của dòng gồm cả tồn của mã `_DK`. Khách không thấy số tồn. "Vừa nhập trong N ngày" tính theo ngày lịch ở Việt Nam.

MCP tool `customer_purchase_history` tóm tắt 12 tháng (tối đa 24): số ngày nhập, nhóm hàng và dòng nhập nhiều, vài đơn gần đây, và `repurchase_cycles` (10 chu kỳ gấp nhất). Cả tóm tắt và chu kỳ chỉ tính đơn trong đúng số tháng được hỏi và sản phẩm trong phạm vi "Sản phẩm" của người hỏi (sản phẩm đã rời danh mục không kiểm tra được phạm vi nên bị bỏ với người có phạm vi hẹp; với họ cũng không hiện tổng doanh số 12 tháng trong RFM). Doanh số chỉ hiện cho nhân viên. `customer_segment` (RFM) yêu cầu quyền xem toàn bộ sản phẩm.

Cách bot dùng hai tool (khi nào gợi ý, nói thế nào) là mô tả tool, sửa ở AI Engine: "Gợi ý sản phẩm (tổng hợp, nhắc nhập lại, mua kèm, upsell)" và "Lịch sử nhập hàng của khách". Tenant đã sửa mô tả này trước giai đoạn 2 vẫn giữ bản đã sửa ([từ nay app báo khi có bản mặc định mới](../usage/ai-engines.md#ban-mac-dinh-moi)): bấm khôi phục mặc định hoặc tự thêm các nhóm `top`, `reminder`, `cobuy` để bot biết dùng. Sau khi deploy cần làm mới danh sách MCP Tools trong các flow Langflow nếu còn dùng bot một prompt.

## Trang tác vụ "Gợi ý sản phẩm" (dashboard)

Trang chi tiết của job trong mục Tác vụ AI (quyền `jobs`). Có:

- **Thông tin tác vụ**: lịch chạy viết bằng lời ("Hằng ngày lúc 01:30"), bật/tắt, lần chạy cuối, mã DB bán hàng (chủ sở hữu chỉnh sửa trực tiếp tại mục Nguồn dữ liệu), khoảng lịch sử, đầu ra (công cụ `recommend_products`).
- **4 thẻ số liệu** của bản dữ liệu bot đang dùng: khách cần nhắc nhập (có ít nhất một dòng sắp đến hạn hoặc quá hạn, kèm số dòng), chu kỳ nhập đã tính (kèm số khách có lịch sử), cặp hàng hay mua kèm, khách đã có "khẩu vị" (kèm số dòng sản phẩm và số dòng có vector). Cần quyền `ai_agents` xem.
- **Biểu đồ qua các lần chạy** thành công gần nhất (tối đa 30), chọn một chỉ số: khách cần nhắc, chu kỳ, mua kèm, khẩu vị. Số liệu lấy từ `summary` của từng lần chạy (`due_customers`, `due_cycles`, `overdue_cycles`, `cycles`, `cobuy_rules`, `profiles`, `customers`, `purchases`, `sku_vectors`, `baskets`); các lần chạy trước bản này không có số nên không lên biểu đồ.
- **Tab**: Khách cần nhắc nhập (chủ sở hữu/quản trị có quyền "Đơn hàng"; lọc Cần nhắc / Quá hạn / Sắp đến hạn / Có vẻ đã ngừng nhập / Chưa đến hạn, tìm theo mã KH hoặc dòng, tối đa 200 dòng), Hàng hay mua kèm (chủ sở hữu/quản trị; xếp theo số lần nhập chung, tỉ lệ nhập kèm hoặc lift), Lịch sử chạy (thời gian, kết quả, cảnh báo, lỗi; lọc chỉ lần lỗi).
- **Chạy ngay** (quyền `jobs` sửa): lấy khoá làm mới trước khi trả lời; đang có lần chạy khác thì trả 409 và không ghi lần chạy lỗi. Mỗi lần chạy, kể cả từ nút này, ghi vào lịch sử chạy. Trang tự tải lại 5 giây một lần khi có lần đang chạy.
- **Sửa lịch chạy** (quyền `ai_agents` sửa): bật/tắt và giờ chạy hằng ngày, hoặc cron 5 trường cho người rành kỹ thuật.

## Trang Gợi ý sản phẩm

Quyền `ai_agents` (xem/sửa). Chỉ còn cấu hình thông số gợi ý và ô thử; thông tin tác vụ tự động, nguồn dữ liệu (mã tenant DB bán hàng), số liệu, bảng chu kỳ, bảng mua kèm, lịch và nút chạy nằm ở trang chi tiết tác vụ trong mục Tác vụ AI. Thông số chia 6 nhóm, mỗi ô có giải thích bằng lời thường, ví dụ cụ thể và giá trị mặc định: đọc lịch sử, khẩu vị và mã mới, mời mẫu cao cấp hơn, nhắc nhập lại theo chu kỳ, hàng hay mua kèm, xếp hạng danh sách chính (4 trọng số: hay mua kèm, hợp khẩu vị, đến lúc nhập lại, giá bán cao). Ô thử chạy như nhân viên (danh sách tổng hợp với điểm từng tín hiệu, các luồng, chu kỳ và RFM của khách, số dòng bị loại theo từng lý do) chỉ dành cho chủ sở hữu và quản trị. `POST /recommendations/refresh` vẫn còn cho tương thích và cũng ghi một lần chạy của job.

## Giới hạn khi đọc kết quả

Điểm gợi ý dựa trên dữ liệu đã đồng bộ. Việc xếp hạng theo giá bán không phản ánh biên lợi nhuận. Luật mua kèm tính theo từng cặp dòng hàng. Trước khi liên hệ khách, kiểm tra lại mặt hàng, giá, tồn kho và lịch gửi hiện có.
