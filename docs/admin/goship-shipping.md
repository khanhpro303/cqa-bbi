# Vận chuyển qua Goship (webhook mọi hãng)

Goship là cổng chung: một kết nối vừa **tạo đơn** vừa **nhận trạng thái** vận đơn của mọi hãng (GHN, GHTK, Viettel Post, J&T, Best, SPX, EMS, VNPost...). Vận đơn tạo trên Goship hay tạo ngay trong CQA đều về trang **Giao hàng Dropship**, hiện thành thẻ theo dõi hành trình và được AI đọc ngay qua công cụ `lookup_shipment`.

Các kết nối trực tiếp (GHN, GHTK, Viettel Post, VNPost) vẫn dùng được song song.

Nếu bạn cần thao tác hằng ngày thay vì cấu hình kỹ thuật, xem [Giao hàng Dropship](../usage/dropship.md). Trang này tập trung vào kết nối Goship, webhook, đồng bộ và các giới hạn kế toán.

| Quyền | Phạm vi |
| --- | --- |
| **Giao hàng Dropship · Xem** | Xem vận đơn, hành trình, bản đồ và tình trạng thông báo. |
| **Giao hàng Dropship · Sửa** | Tạo vận đơn, gán định danh, lấy báo giá và yêu cầu đối soát hãng. |
| Owner hoặc Admin | Lưu token, đăng ký webhook, bật kế toán và xác nhận tiền đã thu. |

## 1. Lấy thông tin trên Goship

Đăng nhập Goship, vào **Cài đặt > Kết nối API**. Tài khoản thật ở `shop.goship.io`, tài khoản thử nghiệm ở `dev-shop.goship.io`; token của bên nào chỉ dùng được ở môi trường đó.

| Thông tin | Dùng để |
|---|---|
| **Access token** (hạn 10 năm, bắt đầu bằng `eyJ`, lấy ở **Lấy Access Token trực tiếp**) | CQA gọi API Goship: kiểm tra kết nối, đăng ký webhook, tra lại vận đơn. Dán cả `Bearer ...` hay xuống dòng cũng được, CQA tự làm sạch. |
| **Client Secret** của API Account | CQA kiểm chữ ký `x-goship-hmac-sha256` của mỗi webhook. Webhook sai chữ ký bị từ chối. |

Sandbox (`sandbox.goship.io`) dùng token sandbox riêng và **không gửi webhook**.

## 2. Cấu hình trong CQA

Không cần bật gì thêm: ở mọi công ty (tenant), ai có quyền **Giao hàng Dropship** đều thấy menu này. Giống KiotViet hay SePay, khi công ty lưu kết nối hãng vận chuyển đầu tiên, webhook, thông báo hành trình và công cụ AI `lookup_shipment` tự chạy cho công ty đó. Mỗi công ty dùng chung địa chỉ HTTPS công khai mà máy chủ đã cấu hình.

Trang **Giao hàng Dropship > Kết nối hãng vận chuyển** (chỉ owner/admin):

1. Ở thẻ **Goship**, nhập Token API và Client Secret, chọn môi trường, bấm **Lưu kết nối**.
2. Bấm **Kiểm tra kết nối**: CQA gọi Goship bằng token và liệt kê webhook đang có.
3. Bấm **Đăng ký webhook**: CQA tự đăng ký địa chỉ webhook của mình trên Goship (sự kiện "Tất cả"). Không cần dán tay. Địa chỉ webhook lấy từ `CQA_DROPSHIP_PUBLIC_URL` của máy chủ hoặc `APP_URL` nếu chưa đặt biến riêng.
4. Khi Goship gửi webhook đầu tiên, thẻ hiện "Webhook gần nhất ... trước".

Để thử luồng khi chưa có đơn thật: bật **Môi trường thử nghiệm**, lưu, rồi dùng **Gửi webhook thử**. CQA ký và gửi một webhook giống Goship tới chính mình, tạo vận đơn thử (mã `GSSIM...`). Gửi tiếp với trạng thái khác để đi tiếp hành trình của cùng vận đơn.

## 3. Tạo vận đơn từ CQA qua Goship

Tab **Tạo vận đơn**, chọn nguồn **Goship**:

1. Nhập mã khách hàng và mã đơn. Có thể gõ mã hoặc tên để tìm trong danh sách khách. Khi công ty bật kế toán, đơn thật chỉ nhận mã có trong danh sách khách hàng hoặc đã gắn cho nhóm CRM để tránh ghi nhầm công nợ.
   Khi Goship bật cả môi trường thật và thử nghiệm, form có nút chọn **Thật / Thử nghiệm** (mặc định Thật).
2. Chọn tỉnh và phường của người gửi và người nhận (địa chỉ 2 cấp mới, danh sách lấy từ Goship). Địa chỉ người gửi được nhớ cho lần sau.
3. Nhập kích thước, cân nặng, giá trị hàng rồi bấm **Xem giá các hãng**. CQA hỏi Goship giá của mọi hãng nhận tuyến này, xếp rẻ nhất lên đầu, kèm thời gian giao và tỷ lệ giao thành công.
4. Chọn một hãng, bấm tạo. Goship đặt đơn với hãng đó; CQA lưu vận đơn, đọc lại phí thật và theo dõi tiếp bằng webhook.

Cách tính tiền giữ như các nguồn khác: shop trả phí vận chuyển, khách không trả tiền khi nhận (không thu hộ). Nếu hãng từ chối sau khi Goship nhận đơn, CQA ghi nhớ mã đơn lỗi, tự hủy nó trên Goship và hiện lý do của hãng; webhook về sau của đơn lỗi đó bị bỏ qua. Bấm tạo lại thì CQA hủy xong đơn lỗi trước rồi mới đặt đơn mới, nên một đơn không bao giờ có hai vận đơn sống. Nếu Goship từ chối lệnh hủy, mã đơn lỗi hiện ở mục "Đơn lỗi chưa hủy được" để nhân viên kiểm tra trên Goship, CQA chỉ cho tạo lại khi Goship xác nhận đã hủy hoặc mã vận đơn cũ không còn tồn tại.

### Kế toán phí vận chuyển theo công ty

Công ty đã bật kết nối Goship thật có thể tạo đơn thật. Chủ công ty hoặc quản trị viên có thể vào **Giao hàng Dropship → Kết nối hãng vận chuyển → Kế toán phí vận chuyển** để chọn cách xử lý cho công ty đang mở.

- **Tắt** (mặc định cho công ty mới). CQA theo dõi vận đơn, cập nhật phí và gửi thông báo hành trình như thường lệ. Đơn tạo từ CQA trong thời gian này không phát sinh chứng từ hay VietQR, kể cả khi bật kế toán về sau.
- **Bật**. Nhập tên trường và ID chi nhánh trên Cloudify rồi lưu. CQA dùng kết nối Cloudify, tên chi nhánh và tài khoản VietQR của chính công ty. Trước khi đặt đơn thật, CQA kiểm tra mã khách, chi nhánh và tài khoản nhận tiền. Nếu thiếu thông tin, CQA dừng để tránh bỏ sót công nợ. Nếu Goship báo lỗi sau khi nhận đơn, kế toán cần kiểm tra lại phí.

Khi tắt kế toán, các tác vụ ghi chứng từ và gửi tin công nợ đang chờ sẽ tạm dừng. Bật lại để tiếp tục với cấu hình đã gắn với đơn. Thao tác này không hủy chứng từ đã ghi hay yêu cầu đã gửi đi. Đơn thử nghiệm không ghi sổ.

Nếu máy chủ vẫn bật kế toán BBI qua biến môi trường cũ, CQA yêu cầu ID công ty BBI hợp lệ khi khởi động. Nếu công ty chưa có cài đặt kế toán, CQA nhập cấu hình cũ một lần và dừng khởi động nếu thiếu thông tin chi nhánh. CQA giữ nguyên mọi cài đặt đã lưu trên giao diện, kể cả khi quản trị viên vừa tắt kế toán trong lúc máy chủ khởi động.

### Nhóm nhận thông báo

Nhóm khách **không bắt buộc**. Mã khách hàng là thứ gắn vận đơn với khách; nhóm chỉ là nơi nhận thông báo, có thể là nhóm Zalo OA hay nhóm Zalo cá nhân (bất kỳ kênh nào đã đăng ký cách gửi).

- Không chọn nhóm: vận đơn vẫn tạo và theo dõi bình thường, chỉ không gửi tin vào nhóm. Tin công nợ và VietQR chờ nhân viên xử lý.
- Nhóm gắn một mã khách nhận thông báo hành trình và có thể nhận tin công nợ kèm VietQR khi đơn được tính phí cho khách.
- Nhóm gắn nhiều mã khách: chỉ nhận thông báo hành trình. Tin công nợ chờ kiểm tra, để khách này không thấy nợ của khách khác.
- Nhóm chưa nhận được tin (ví dụ Zalo cá nhân chưa bật Chatbot hoặc nhóm chưa được duyệt) hiện chữ "chưa sẵn sàng" và không được tự chọn. Thông báo của nhóm đó chờ tối đa 24 giờ, thưa dần; quá hạn thì tin hành trình bỏ qua, tin công nợ chuyển nhân viên kiểm tra.
- Nhóm có chủ đại lý (ẩn giá) không bao giờ nhận tin công nợ hay VietQR.

Tin gửi vào nhóm ghi tên công ty trong **Cài đặt**, không ghi cứng tên nào.

## 4. CQA làm gì với mỗi webhook

- Kiểm chữ ký HMAC, trả `200` để Goship không gửi lại (Goship thử lại 3 lần, cách 3 phút).
- Gặp lại cùng trạng thái thì bỏ qua; trạng thái cũ đến muộn chỉ thêm vào hành trình, không lùi trạng thái.
- Đổi mã trạng thái của Goship (900 đến 919, 1000) thành giai đoạn chung: Đã tạo đơn, Đang lấy hàng, Đang vận chuyển, Đang giao, Đã giao, Giao chưa thành công, Đang hoàn, Đã hoàn, Đã hủy, Sự cố.
- Mã trạng thái, hãng hay trường dữ liệu mới mà CQA chưa biết vẫn được lưu và hiện ra, không làm hỏng luồng.
- Vận đơn tạo ngoài CQA hiện ở nhóm **Chờ gán**. Xem mục 4.1 để gán định danh.
- Khi hãng báo đã lấy hàng (giai đoạn Đang vận chuyển hoặc Đang giao), CQA gửi **Thông báo 3.2** cho khách nếu vận đơn đã có mã khách và nối với một đơn Cloudify của đúng khách đó, không có trên bảng kê giao hàng. Vận đơn chờ gán thì gửi sau khi nhân viên gán. Xem mục **Thông báo 3.2** trong [Báo đơn hàng Cloudify](cloudify-order-notify.md).

### 4.1. Gán định danh cho vận đơn tạo ngoài CQA

Bấm **Gán định danh** trên vận đơn ở nhóm **Chờ gán**:

1. **Mã đơn hàng Cloudify** (ví dụ `ĐH000016`): CQA điền sẵn mã tham chiếu của hãng (với Goship là `order_id` shop nhập lúc tạo đơn) và tra trên Cloudify. Tìm thấy đơn thì CQA tự điền mã khách của đơn, báo nếu đơn đã hủy hoặc đã lên bảng kê. Mã tham chiếu không phải mã đơn thì ô được xoá để nhân viên tự nhập. Mã khách nhập tay phải khớp với khách của đơn.
2. **Mã khách hàng** và **Nhóm nhận thông báo**: như khi tạo vận đơn từ CQA.
3. **Tính phí vận chuyển cho khách**: bật khi shop trả phí hộ và cần thu lại. CQA chờ hãng xác nhận phí, lập phiếu chi ERP, gửi tin công nợ kèm VietQR vào nhóm của khách, và lập phiếu thu khi kế toán xác nhận đã nhận tiền, giống vận đơn tạo từ CQA. Tắt thì vận đơn chỉ để theo dõi.

Vận đơn đã gán vẫn **Bổ sung định danh** được: nối đơn Cloudify nếu còn thiếu, thêm nhóm nhận tin nếu chưa có, hoặc bật tính phí khi đang chỉ theo dõi. Gán nhầm thì dùng **Sửa định danh** (mục 4.2); đã bật tính phí thì không tắt lại.

Để tính phí, công ty cần bật kế toán phí vận chuyển và có mã khách hợp lệ, kết nối Cloudify cùng tài khoản VietQR nhận tiền. Vận đơn phải chưa hủy và nhóm nhận tin phải được phép xem giá. Vận đơn nhập ngoài CQA chỉ tự động tính phí qua Goship, GHN hoặc GHTK khi hãng xác nhận phí, bên trả phí và không thu COD trong cùng lần cập nhật. Vận đơn Viettel Post nhập ngoài CQA vẫn dùng được để theo dõi. VietQR lấy theo mục **Dùng cho phí giao hàng chi hộ** trong **Báo đơn hàng Cloudify → VietQR thanh toán**; để trống thì dùng mã của phiếu xác nhận.

### 4.2. Tự gán, sửa gán nhầm, lọc và đồng bộ

- **CQA tự gán**: vận đơn tạo ngoài CQA mang mã đơn (Goship `order_id`) khớp đúng một đơn Cloudify chưa hủy, tạo trong 30 ngày trước vận đơn (ngày vận đơn tính theo mốc sớm nhất hãng báo, kể cả khi CQA nhận vận đơn muộn), có mã khách và khách có tối đa một nhóm nhận tin, thì CQA tự gán (chỉ theo dõi, không tính phí). Khách có nhiều nhóm, đơn đã hủy hay đơn cũ thì vẫn chờ nhân viên gán. Đơn Cloudify chưa có thì CQA hỏi lại trong 3 ngày. Thẻ vận đơn ghi **CQA tự gán**.
- **Sửa định danh**: mở vận đơn đã gán, bấm **Sửa định danh**, chọn lại khách, nhóm và đơn. Chỉ có khi vận đơn chưa tính phí và chưa có phiếu nào. Đổi sang nhóm khác thì nhóm mới nhận thông báo vận đơn và các tin còn chờ; tin đã gửi cho nhóm cũ không thu hồi được. Chỉ sửa khách hay mã đơn mà nhóm giữ nguyên thì nhóm không nhận lại tin. Thông báo 3.2 (đã lấy hàng) chỉ gửi một lần cho mỗi kiện: đã gửi cho đơn cũ thì không gửi lại cho đơn mới.
- **Khách chưa có nhóm**: vận đơn vẫn được theo dõi, thẻ ghi **Chưa có nhóm nhận tin**. Tạo nhóm cho khách rồi bấm **Bổ sung định danh** để chọn nhóm, nhóm sẽ nhận thông báo vận đơn.
- **Ai phụ trách**: thẻ và chi tiết ghi nhóm nhận tin, người tạo (đơn tạo từ CQA) hoặc người gán (đơn tạo ngoài CQA).
- **Lọc**: dưới ô tìm mã có lọc theo khách (kể cả **Chưa gán khách**), nhóm và người tạo hoặc gán.
- **Đồng bộ**: ngoài webhook, CQA đọc lại vận đơn tạo trong 3 ngày qua trên Goship mỗi 30 phút, nên webhook bị lỡ vẫn có vận đơn. Ở thẻ kết nối Goship bấm **Đồng bộ vận đơn** để đọc ngay 7 ngày qua. CQA đọc vận đơn mới nhất trước và dừng sau khoảng 40 giây (lịch 30 phút: khoảng 100 giây) hoặc 2.000 vận đơn; khi dừng sớm, thông báo nói rõ vận đơn cũ hơn có thể chưa được đọc.

## 5. AI đọc vận đơn

Gán công cụ **Tra hành trình vận đơn** (`lookup_shipment`) cho agent trong **AI Agents**. Agent có công cụ này tự nhận chủ đề hướng dẫn `van-chuyen`.

- Khách chỉ thấy vận đơn của mình, không thấy phí, tiền thu hộ hay mã nội bộ.
- Nhân viên thấy đủ, kèm thống kê theo giai đoạn và vận đơn chưa gán khách.
- Tra đúng mã vận đơn của vận đơn chưa gán khách: khách, và nhân viên chỉ được xem một số khách, chỉ thấy trạng thái và hành trình (như trang tra cứu của hãng); nhân viên xem được mọi khách tra được bằng mọi mã và thấy đủ để gán.
- Mô tả công cụ và hướng dẫn trả lời sửa được ở **AI Engines** (`chatbot_shipment_tool`, `chatbot_shipment_guide`).

Trong chat Zalo, các công cụ vận đơn theo phạm vi **Đơn hàng** đã cấu hình cho bot, không theo bảng phân quyền người dùng. Trong Hỏi CQA và trợ lý cá nhân, chúng theo quyền **Giao hàng Dropship** của từng người.

Hai công cụ cho nhân viên (lượt nhân viên có quyền ghi đơn hàng, đúng phạm vi khách của nhân viên):

- **Gán vận đơn cho khách** (`assign_shipment`): gán vận đơn tạo ngoài CQA theo mã vận đơn, mã khách, tên nhóm và mã đơn nhân viên nói; cũng sửa gán nhầm khi chưa tính phí. Không bật tính phí. Cần quyền **Sửa đơn** của trợ lý nội bộ và chỉ làm cho khách trong phạm vi quyền đó; lượt chạy thử hay xem trước Internbot không gán thật. Mã khách gõ sai hoa/thường được đổi theo mã trong danh sách. Người gán là tài khoản CQA của nhân viên nếu Zalo của họ đã nối tài khoản, nếu không thẻ ghi **Trợ lý AI gán**.
- **Soạn sẵn vận đơn** (`draft_shipment`): trợ lý gửi link mở form **Tạo vận đơn** đã điền sẵn người nhận, hàng và mã đơn. Nhân viên mở link, kiểm tra, chọn giá cước rồi tự bấm Tạo; trợ lý không tạo vận đơn thật. Thông tin nằm sau dấu `#` của link nên không đi qua máy chủ. Cần cài **app_url** trong Cài đặt. Mã đơn in trên vận đơn phải là chữ không dấu (DH000016, không phải ĐH000016) như form Tạo vận đơn yêu cầu; nguồn đặt trong link chưa bật thì form báo để nhân viên chọn lại.
- Mô tả hai công cụ sửa ở **AI Engines** (`chatbot_shipment_assign_tool`, `chatbot_shipment_draft_tool`).

Lượt chạy theo agent tự nhận danh sách công cụ. Chỉ với flow Langflow cũ chạy không theo agent, bấm làm mới danh sách trên node **MCP Tools** để thấy `lookup_shipment`.

## 6. Bản đồ theo dõi và báo khách

Tab **Vận đơn & công nợ** có bản đồ bên cạnh danh sách (màn hình hẹp thì bấm **Bản đồ vận đơn** để mở).

- Mỗi tuyến nối tỉnh gửi với tỉnh nhận mà hãng báo. Xe trên tuyến đứng theo trạng thái (lấy hàng, vận chuyển, đang giao, đã giao), là **vị trí ước tính**, không phải GPS, vì hãng không gửi tọa độ. Đơn đang hoàn hay gặp sự cố đứng ở bước xa nhất mà hành trình đã tới; đơn đã hoàn hay đã hủy nằm ở điểm gửi.
- Bấm xe hay tuyến có một đơn thì mở đơn đó; có nhiều đơn thì lọc danh sách theo tuyến.
- Đơn chưa có tỉnh gửi hay nhận vẫn ở danh sách, chỉ không có trên bản đồ.
- Chữ **Trực tiếp** cạnh tiêu đề nghĩa là trang đang nghe kênh sự kiện của công ty (SSE). Webhook của hãng tới thì danh sách, bản đồ và chi tiết đơn tự cập nhật, đơn vừa đổi trạng thái sáng lên vài giây. Chữ **Đang kết nối lại** nghĩa là trang đang nối lại, bấm **Tải lại danh sách** nếu cần.

### Báo khách

Mở một vận đơn, bấm **Báo khách** (có khi hãng đã nhận đơn và cấp mã vận đơn). Thẻ chỉ có những gì khách được xem: trạng thái, tuyến, hành trình gần nhất, các trường catalog không dành riêng cho nhân viên và link tra cứu của hãng. Không có phí, tiền thu hộ, công nợ hay mã nội bộ.

- **Sao chép ảnh** hoặc **Tải ảnh PNG**: ảnh của thẻ để gửi khách.
- **Sao chép nội dung**: cùng thông tin, dạng tin nhắn chữ.
- **Link cho AI chụp**: link dạng `…/dropship?code=<mã vận đơn>&id=<id vận đơn>&share=1` mở thẳng thẻ của đúng vận đơn này (bỏ `&share=1` thì mở chi tiết vận đơn). Link tự gõ chỉ có `code` thì CQA chỉ mở khi mã khớp đúng một vận đơn, khớp nhiều thì chỉ lọc danh sách. Tác vụ trình duyệt hay agent chụp màn hình chờ phần tử `[data-capture="shipment-share-card"][data-ready="true"]` rồi chụp đúng phần tử đó. Link cần đăng nhập CQA như mọi trang khác.

## Lỗi thường gặp

| Thông báo | Cách xử lý |
|---|---|
| Token này của môi trường thử nghiệm / thật | CQA đã thử token ở môi trường còn lại và Goship nhận. Bật hoặc tắt **Môi trường thử nghiệm** cho đúng, dán lại token rồi lưu. |
| Đây không phải access token | Thường là dán nhầm Client ID hoặc Client Secret vào ô Token. Lấy token ở **Lấy Access Token trực tiếp**. |
| Token bị từ chối | Cả hai môi trường đều từ chối: token đã bị thu hồi hoặc chép thiếu. Lấy token mới. |
| Địa chỉ ứng dụng phải là https | Quản trị máy chủ cần đặt `CQA_DROPSHIP_PUBLIC_URL` hoặc `APP_URL` thành địa chỉ HTTPS công khai của CQA. |
| Cần lưu Client Secret trước | Nhập Client Secret rồi lưu, sau đó mới đăng ký webhook. |
| Chỉ gửi webhook thử khi ở môi trường thử nghiệm | Bật Môi trường thử nghiệm và lưu kết nối. |
| Không có hãng nào nhận tuyến này | Goship không có hãng nào đi được tuyến hoặc kiện này. Kiểm tra tỉnh, phường và kích thước. |
| Môi trường vận chuyển đã đổi | Kết nối của môi trường đang chọn đã tắt. Tải lại trang và chọn lại. |
| Lần tạo trước bị hãng từ chối và chưa hủy xong | Kiểm tra và hủy mã vận đơn cũ trên Goship, sau đó bấm tạo lại. |
| Mã khách hàng không có trong danh sách khách hay nhóm CRM | Kiểm tra lại mã. Nếu là khách mới, đồng bộ danh sách khách từ ERP hoặc gắn mã cho nhóm CRM trước. |
