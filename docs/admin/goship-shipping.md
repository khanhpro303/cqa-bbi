# Vận chuyển qua Goship (webhook mọi hãng)

Goship là cổng chung: một kết nối nhận trạng thái vận đơn của mọi hãng (GHN, GHTK, Viettel Post, J&T, Best, SPX, Ninja Van...). Vận đơn tạo trên Goship tự về trang **Giao hàng Dropship** của CQA, hiện thành thẻ theo dõi hành trình và được AI đọc ngay qua công cụ `lookup_shipment`.

Các kết nối trực tiếp (GHN, GHTK, Viettel Post, VNPost) vẫn giữ để tạo đơn từ CQA.

## 1. Lấy thông tin trên Goship

Đăng nhập Goship, vào **Cài đặt > Kết nối API**. Tài khoản thật ở `shop.goship.io`, tài khoản thử nghiệm ở `dev-shop.goship.io`; token của bên nào chỉ dùng được ở môi trường đó.

| Thông tin | Dùng để |
|---|---|
| **Access token** (hạn 10 năm, bắt đầu bằng `eyJ`, lấy ở **Lấy Access Token trực tiếp**) | CQA gọi API Goship: kiểm tra kết nối, đăng ký webhook, tra lại vận đơn. Dán cả `Bearer ...` hay xuống dòng cũng được, CQA tự làm sạch. |
| **Client Secret** của API Account | CQA kiểm chữ ký `x-goship-hmac-sha256` của mỗi webhook. Webhook sai chữ ký bị từ chối. |

Sandbox (`sandbox.goship.io`) dùng token sandbox riêng và **không gửi webhook**.

## 2. Cấu hình trong CQA

Không cần bật gì thêm: mọi công ty (tenant) có quyền **Đơn hàng** đều thấy menu **Giao hàng Dropship**. Giống KiotViet hay SePay, khi công ty lưu kết nối hãng vận chuyển đầu tiên, webhook, thông báo hành trình và công cụ AI `lookup_shipment` tự chạy cho công ty đó. Không cần sửa biến môi trường trên máy chủ.

Trang **Giao hàng Dropship > Kết nối hãng vận chuyển** (chỉ owner/admin):

1. Ở thẻ **Goship**, nhập Token API và Client Secret, chọn môi trường, bấm **Lưu kết nối**.
2. Bấm **Kiểm tra kết nối**: CQA gọi Goship bằng token và liệt kê webhook đang có.
3. Bấm **Đăng ký webhook**: CQA tự đăng ký địa chỉ webhook của mình trên Goship (sự kiện "Tất cả"). Không cần dán tay. Địa chỉ webhook lấy theo **URL ứng dụng** trong Cài đặt; nếu chưa khai báo, CQA dùng đúng địa chỉ https bạn đang mở CQA.
4. Khi Goship gửi webhook đầu tiên, thẻ hiện "Webhook gần nhất ... trước".

Để thử luồng khi chưa có đơn thật: bật **Môi trường thử nghiệm**, lưu, rồi dùng **Gửi webhook thử**. CQA ký và gửi một webhook giống Goship tới chính mình, tạo vận đơn thử (mã `GSSIM...`). Gửi tiếp với trạng thái khác để đi tiếp hành trình của cùng vận đơn.

## 3. CQA làm gì với mỗi webhook

- Kiểm chữ ký HMAC, trả `200` để Goship không gửi lại (Goship thử lại 3 lần, cách 3 phút).
- Gặp lại cùng trạng thái thì bỏ qua; trạng thái cũ đến muộn chỉ thêm vào hành trình, không lùi trạng thái.
- Đổi mã trạng thái của Goship (900 đến 919, 1000) thành giai đoạn chung: Đã tạo đơn, Đang lấy hàng, Đang vận chuyển, Đang giao, Đã giao, Giao chưa thành công, Đang hoàn, Đã hoàn, Đã hủy, Sự cố.
- Mã trạng thái, hãng hay trường dữ liệu mới mà CQA chưa biết vẫn được lưu và hiện ra, không làm hỏng luồng.
- Vận đơn mới hiện ở nhóm **Chờ gán**. Nhân viên gán mã đại lý để nhóm Zalo nhận thông báo (bắt đầu giao, đã giao, hoàn, hủy). Vận đơn từ Goship chỉ để theo dõi, không lập chứng từ công nợ.

## 4. AI đọc vận đơn

Gán công cụ **Tra hành trình vận đơn** (`lookup_shipment`) cho agent trong **AI Agents**. Agent có công cụ này tự nhận chủ đề hướng dẫn `van-chuyen`.

- Khách chỉ thấy vận đơn của mình, không thấy phí, tiền thu hộ hay mã nội bộ.
- Nhân viên thấy đủ, kèm thống kê theo giai đoạn và vận đơn chưa gán khách.
- Mô tả công cụ và hướng dẫn trả lời sửa được ở **AI Engine** (`chatbot_shipment_tool`, `chatbot_shipment_guide`).

Flow Langflow dùng node **MCP Tools**: bấm làm mới danh sách công cụ để thấy `lookup_shipment`.

## Lỗi thường gặp

| Thông báo | Cách xử lý |
|---|---|
| Token này của môi trường thử nghiệm / thật | CQA đã thử token ở môi trường còn lại và Goship nhận. Bật hoặc tắt **Môi trường thử nghiệm** cho đúng, dán lại token rồi lưu. |
| Đây không phải access token | Thường là dán nhầm Client ID hoặc Client Secret vào ô Token. Lấy token ở **Lấy Access Token trực tiếp**. |
| Token bị từ chối | Cả hai môi trường đều từ chối: token đã bị thu hồi hoặc chép thiếu. Lấy token mới. |
| Địa chỉ ứng dụng phải là https | **URL ứng dụng** trong Cài đặt đang là http. Sửa thành địa chỉ https của CQA, hoặc mở CQA bằng địa chỉ https để CQA tự dùng địa chỉ đó. |
| Cần lưu Client Secret trước | Nhập Client Secret rồi lưu, sau đó mới đăng ký webhook. |
| Chỉ gửi webhook thử khi ở môi trường thử nghiệm | Bật Môi trường thử nghiệm và lưu kết nối. |
