# Giao hàng Dropship

Trang **Giao hàng Dropship** dùng để tạo vận đơn, theo dõi hành trình, gán vận đơn tạo bên hãng cho đúng khách và xử lý phần phí vận chuyển chi hộ.

Trang có ba khu vực. Tab nào xuất hiện phụ thuộc vào quyền của người đang đăng nhập.

| Khu vực | Ai thấy | Công việc chính |
| --- | --- | --- |
| **Tạo vận đơn** | Người có quyền **Giao hàng Dropship · Sửa** | Nhập người nhận và kiện hàng, xem giá, chọn hãng rồi tạo vận đơn. |
| **Vận đơn & công nợ** | Người có quyền **Giao hàng Dropship · Xem** | Theo dõi trạng thái, tìm kiếm, xem hành trình và báo khách. |
| **Kết nối hãng vận chuyển** | Owner hoặc Admin | Lưu kết nối hãng và cấu hình kế toán phí vận chuyển. |

Quyền này tách riêng khỏi quyền **Đơn hàng**. Muốn giao việc vận đơn cho riêng trưởng kho, vào **Người dùng → Phân quyền** và chọn mẫu **Trưởng kho**. Xem [Người dùng và phân quyền](/admin/users#giao-dropship-cho-truong-kho).

## Tạo vận đơn

1. Mở tab **Tạo vận đơn** rồi chọn nguồn vận chuyển và môi trường **Thật** hoặc **Thử nghiệm** nếu kết nối hỗ trợ cả hai.
2. Nhập mã đơn hoặc phiếu Cloudify, mã khách và nhóm nhận thông báo. Nhóm không bắt buộc. Không chọn nhóm thì vận đơn vẫn được tạo và theo dõi.
3. Nhập người nhận, số điện thoại và địa chỉ. Với nguồn có danh mục địa giới, chọn tỉnh và phường từ danh sách để tránh hãng từ chối tuyến.
4. Nhập nội dung kiện, khối lượng, kích thước và giá trị khai báo. Một số hãng yêu cầu thêm mã dịch vụ.
5. Nếu nguồn hỗ trợ báo giá, bấm **Xem giá các hãng**, so sánh phí và thời gian giao rồi chọn một phương án.
6. Kiểm tra phần tóm tắt và bấm tạo vận đơn.

CQA giữ nguyên mã yêu cầu khi lần gọi hãng chưa có kết quả rõ ràng. Dùng nút thử lại trên màn hình để tránh tạo hai vận đơn cho cùng một yêu cầu.

### Môi trường thử nghiệm

Vận đơn thử nghiệm có nhãn riêng, không gửi thông báo Zalo và không yêu cầu thanh toán. Dùng môi trường này để kiểm tra kết nối, địa chỉ và hành trình trước khi tạo đơn thật.

### Nhóm nhận thông báo

- Nhóm gắn đúng một mã khách có thể nhận hành trình và tin công nợ của mã đó.
- Nhóm gắn nhiều mã khách vẫn nhận hành trình, nhưng thông tin công nợ cần được kiểm tra để tránh lộ dữ liệu của khách khác.
- Nhóm chưa sẵn sàng nhận tin được đánh dấu trên form. Vận đơn vẫn tạo được.
- Nhóm đang ẩn giá cho nhân viên của đại lý không nhận VietQR hoặc thông tin công nợ.

## Theo dõi vận đơn

Tab **Vận đơn & công nợ** có ô tìm theo mã đơn, mã vận đơn hoặc mã CQA. Có thể lọc thêm theo khách, nhóm và người tạo hoặc người gán.

Các nhóm nhanh gồm **Tất cả**, **Cần xử lý**, **Đang giao**, **Chờ gán**, **Đã giao** và **Đã đóng**. Bấm một thẻ để xem thông tin người nhận, kiện hàng, dữ liệu hãng, hành trình, thông báo bot và chứng từ Cloudify.

Chữ **Trực tiếp** cạnh tiêu đề cho biết trang đang nhận sự kiện mới. Khi hiện **Đang kết nối lại**, bấm **Tải lại danh sách** nếu cần số liệu ngay.

Bản đồ thể hiện tuyến và giai đoạn ước tính từ dữ liệu trạng thái của hãng. Đây không phải vị trí GPS của tài xế.

## Gán vận đơn tạo bên hãng

Vận đơn đồng bộ từ Goship hoặc hãng vận chuyển có thể xuất hiện trong **Chờ gán**.

1. Bấm **Gán định danh**.
2. Nhập mã đơn Cloudify. CQA tra đơn để điền mã khách và cảnh báo khi đơn đã huỷ hoặc đã lên bảng kê.
3. Chọn đúng mã khách và nhóm nhận thông báo.
4. Chỉ bật **Tính phí vận chuyển cho khách** khi công ty đã bật kế toán phí vận chuyển và thực sự cần thu lại khoản chi hộ.

Có thể **Bổ sung định danh** khi vận đơn còn thiếu đơn Cloudify hoặc nhóm. **Sửa định danh** chỉ dùng được trước khi vận đơn phát sinh phần kế toán. Tin đã gửi cho nhóm cũ không thể thu hồi.

## Báo khách

Mở chi tiết vận đơn rồi bấm **Báo khách**. Thẻ chia sẻ chỉ chứa trạng thái, tuyến, hành trình và link tra cứu mà khách được phép xem. Phí, tiền thu hộ, công nợ và mã nội bộ không nằm trên thẻ.

Có thể sao chép ảnh, tải PNG hoặc sao chép nội dung chữ để gửi cho khách.

## Công nợ phí vận chuyển

Khi kế toán phí vận chuyển được bật, luồng xử lý là

1. Hãng xác nhận phí.
2. CQA lập và kiểm tra phiếu chi quỹ trên Cloudify.
3. CQA kiểm tra công nợ tăng đúng khoản phí rồi gửi VietQR vào nhóm phù hợp.
4. Sau khi tiền thực tế vào tài khoản, Owner hoặc Admin mở vận đơn và bấm **Xác nhận đã thu**.
5. CQA kiểm tra số tiền, ngày tiền về và tài khoản trước khi lập phiếu thu ngân hàng.

Chỉ xác nhận khi đã đối chiếu sao kê. Số tiền phải khớp khoản nợ của vận đơn, ngày tiền về không được ở tương lai và số cuối tài khoản phải đúng mã nhận tiền đã cấu hình.

Tắt kế toán không ngăn tạo và theo dõi vận đơn. Các vận đơn tạo trong thời gian kế toán tắt không tự phát sinh chứng từ khi bật lại.

## Các trường hợp cần kiểm tra trước khi làm tiếp

- **Chưa xác nhận** sau khi tạo vận đơn. Mở danh sách và đối soát với hãng trước khi thử lại.
- **Hãng từ chối**. Kiểm tra tuyến, kích thước, dịch vụ và kết nối.
- **Chờ gán**. Chọn đúng khách, nhóm và đơn Cloudify trước khi gửi thông báo.
- **Cần kiểm tra phí hoặc chứng từ**. Không xác nhận tiền cho đến khi dữ liệu Cloudify và hãng khớp nhau.
- **Công nợ đã thay đổi**. Tải lại vận đơn và đối chiếu lại số tiền.
- **AI giữ lại VietQR, chờ bạn quyết**. Tin đòi phí trái với [điều đã dạy AI](/admin/agent-memory-permissions#ai-da-chan) về đại lý. Owner hoặc Admin mở vận đơn rồi bấm **Vẫn gửi VietQR**, hoặc **Xác nhận đã thu** nếu đại lý đã trả.
- **Chưa có nhóm nhận tin**. Vận đơn vẫn theo dõi được. Tạo hoặc gắn nhóm rồi bổ sung định danh nếu muốn báo khách.

Xem thêm [Cấu hình Goship](../admin/goship-shipping.md) và [Báo đơn hàng Cloudify](../admin/cloudify-order-notify.md).
