# Kết nối kênh chat

CQA hỗ trợ **Zalo OA**, **Facebook Messenger**, **Zalo cá nhân**, **Instagram** và **Shopee**. Một workspace có thể kết nối nhiều kênh cùng lúc.

| Loại kênh | Cách nhận dữ liệu | Hướng dẫn |
| --- | --- | --- |
| Zalo OA | Đồng bộ qua API của ứng dụng Zalo OA | Các bước bên dưới |
| Facebook Messenger | Đồng bộ Page và nhận một số sự kiện qua webhook | [Kết nối Facebook Messenger](./facebook.md) |
| Zalo cá nhân | Gateway nhập hội thoại 1:1 và nhóm | [Kết nối Zalo cá nhân](./personal-zalo.md) |
| Instagram, Shopee | Đọc và gửi qua tài khoản Pancake của công ty | [Kết nối qua Pancake](#pancake) |

## Thêm kênh

Vào menu **Kênh chat** ở sidebar, bấm **Thêm kênh**.

---

## Zalo OA

### Yêu cầu

- Tài khoản Zalo Developers ([developers.zalo.me](https://developers.zalo.me))
- Một Zalo OA đang hoạt động, bạn phải là **quản trị viên (admin)** của OA
- Một tài khoản Zalo cá nhân (dùng để đăng nhập)
- **Deploy trên VPS**: cần tên miền + SSL (Zalo yêu cầu callback HTTPS). Xem [Tên miền & SSL](/guide/domain-ssl)
- Nếu thử cục bộ, kiểm tra địa chỉ chuyển hướng được chấp nhận trong ứng dụng Zalo đang dùng.

### Bước 1: Chuẩn bị địa chỉ nhận callback

Khi deploy trên VPS, Zalo yêu cầu callback URL phải là HTTPS:
- Trỏ domain về IP VPS (ví dụ `cqa.yourdomain.com`)
- Bật SSL trong `.env` (xem [Tên miền & SSL](/guide/domain-ssl))

::: tip Khi thử trên máy cá nhân
Địa chỉ callback sau khi cấp quyền và địa chỉ webhook nhận sự kiện có mục đích khác nhau. Máy chủ bên ngoài không truy cập được `localhost` của bạn để gửi sự kiện. Dùng đúng địa chỉ của môi trường thử nghiệm khi cần kiểm tra webhook.
:::

### Bước 2: Tạo ứng dụng trên Zalo Developers

1. Truy cập [developers.zalo.me](https://developers.zalo.me) → đăng nhập bằng tài khoản Zalo cá nhân.

![Trang Zalo Developers](/screenshots/zalooa/zalooa-1.png)

2. Click vào **avatar** góc trên bên phải → chọn **"Thêm ứng dụng mới"**.

![Thêm ứng dụng mới](/screenshots/zalooa/zalooa-2.png)

3. Điền thông tin ứng dụng:
   - **Tên hiển thị**: đặt tên ứng dụng (ví dụ: Chat Quality Agent)
   - **Danh mục**: chọn Kinh doanh
   - **Mô tả**: mô tả ngắn về ứng dụng
4. Tick "Tôi đã đọc và đồng ý..." → Click **"Tạo ID ứng dụng"**.

![Tạo ID ứng dụng](/screenshots/zalooa/zalooa-3.png)

### Bước 3: Điền thông tin và kích hoạt ứng dụng

Sau khi tạo xong, bạn sẽ được chuyển đến trang **Thông tin ứng dụng**. Ứng dụng lúc này ở trạng thái "Chưa kích hoạt".

1. Điền đầy đủ các trường bắt buộc:
   - **Điện thoại liên hệ**
   - **Email liên hệ**
   - **Icon ứng dụng** (512x512)

![Điền thông tin ứng dụng](/screenshots/zalooa/zalooa-4.png)

2. Click **"Lưu thay đổi"**.

3. Bật toggle **"Kích hoạt"** ở góc trên bên phải → trạng thái chuyển thành **"Đang hoạt động"**.

![Kích hoạt ứng dụng](/screenshots/zalooa/zalooa-5.png)

4. Tại trang này, sao chép và lưu lại:
   - **ID ứng dụng** (App ID)
   - **Khóa bí mật của ứng dụng** (Secret Key) — click icon con mắt để hiện, rồi click icon copy

![App ID và Secret Key](/screenshots/zalooa/zalooa-6.png)

### Bước 4: Xác thực domain

Zalo yêu cầu xác thực quyền sở hữu domain trước khi cho phép sử dụng callback URL.

1. Trong menu bên trái, vào **Xác thực domain**
2. Nhập domain CQA (ví dụ `cqa.yourdomain.com`)
3. Chọn phương thức xác thực **DNS TXT Record** (khuyến nghị):
   - Zalo cung cấp 1 giá trị TXT record
   - Vào nhà cung cấp DNS, thêm bản ghi TXT cho domain với giá trị Zalo cung cấp
   - Chờ DNS cập nhật (5-15 phút)
   - Quay lại Zalo bấm **Xác thực**

::: tip Dùng TXT Record
Nên dùng phương thức **DNS TXT Record** vì không cần thay đổi gì trên server CQA. Các phương thức khác (upload file HTML, thêm meta tag) yêu cầu tùy chỉnh thêm.
:::

### Bước 5: Chọn quyền API và thiết lập Callback URL

1. Trong menu bên trái, vào **Sản phẩm** → **Official Account** → **Thiết lập chung**.

![Menu Official Account](/screenshots/zalooa/zalooa-7.png)

2. Tại mục **"Chọn quyền cần yêu cầu được cấp từ OA"**, tick chọn các quyền:
   - **Quản lý thông tin OA** — lấy thông tin OA, danh sách người dùng
   - **Quản lý trường thông tin người dùng** — lấy danh sách và chi tiết trường thông tin
   - **Quản lý tin nhắn người dùng** — lấy danh sách hội thoại của OA và hội thoại với người dùng cụ thể

![Chọn quyền API](/screenshots/zalooa/zalooa-11.png)

::: danger Quan trọng
Quyền **"Quản lý tin nhắn người dùng"** là **bắt buộc** để CQA đọc được tin nhắn.
:::

3. Tại mục **"Official Account Callback Url"**, nhập URL callback: `https://cqa.yourdomain.com/api/v1/channels/zalo/callback`
4. Click **"Cập nhật"**.

![Thiết lập Callback URL](/screenshots/zalooa/zalooa-10.png)

### Bước 6: Liên kết ứng dụng với OA

1. Trong menu bên trái, vào **Official Account** → **Quản lý OA**.
2. Tại mục **"Liên kết với Official Account"**, chọn OA cần kết nối từ dropdown.
3. Click **"Liên kết"**.

![Liên kết OA](/screenshots/zalooa/zalooa-8.png)

::: warning Lưu ý
- Bạn cần đồng thời là quản trị viên của cả OA và ứng dụng để thực hiện liên kết.
- Nếu Zalo cảnh báo đã có app liên kết đến OA này, bạn nên dùng App đó (nhớ phân quyền đầy đủ). Vì liên kết mới sẽ hủy kết nối của app cũ.
:::

### Bước 7: Kết nối kênh trên CQA

1. Trong CQA, vào **Kênh chat** → click **"+ Kết nối kênh mới"**
2. Điền các thông tin:
   - **Loại kênh**: chọn Zalo OA
   - **Tên kênh**: đặt tên để phân biệt (ví dụ: Minh An)
   - **App ID**: dán App ID đã lấy ở Bước 3
   - **App Secret**: dán Secret Key đã lấy ở Bước 3
   - **Chu kỳ đồng bộ**: chọn tần suất (mặc định: Mỗi 15 phút)
   - **Lưu trữ file/ảnh từ cuộc chat**: bật nếu muốn tải file ảnh về server
3. Click **"Tạo & Xác thực qua Zalo"**

![Form kết nối trên CQA](/screenshots/zalooa/zalooa-12.png)

### Bước 8: Cấp quyền trên Zalo

1. Trình duyệt mở trang xác thực của Zalo
2. Đăng nhập bằng tài khoản Zalo admin của OA (nếu chưa đăng nhập)
3. Kiểm tra 3 quyền API đã chọn:
   - Quản lý thông tin OA
   - Quản lý trường thông tin người dùng
   - Quản lý tin nhắn người dùng
4. Tick **"Tôi đã đọc và hoàn toàn đồng ý..."** → Click **"Cấp quyền"**

![Cấp quyền trên Zalo](/screenshots/zalooa/zalooa-13.png)

5. Zalo redirect về CQA. Hệ thống tự động nhận authorization code và lấy OA Access Token.
6. **Kết nối hoàn tất!** Trạng thái kênh chuyển thành "Đã kết nối".

### Lưu ý về Zalo OA

- Kênh mới có sẵn từ khóa mở phiên mặc định: người nhắn riêng phải gõ từ khóa thì bot mới trả lời. Đổi trong **Cài đặt kênh chat**, tab **Chatbot & Session**. Xem [Cách bot nhận tin](/admin/chat-intake) trước khi để trống ô này.
- Nhân viên hay trả lời tay trên OA thì bật **Nhường nhân viên vừa trả lời tay** ở cùng tab, để bot không chen ngang. Xem [cách hoạt động](/admin/chat-intake#nhuong-nhan-vien).
- Bot tự đọc ảnh và file người nhắn gửi để hiểu ngữ cảnh. File của khách chưa xác thực mặc định không được tự đọc; bật bằng công tắc **Đọc file của khách chưa xác thực** trong **Cài đặt kênh chat**, tab **Nhóm Zalo**. Xem [loại file và giới hạn](./personal-zalo.md#bot-doc-file).

::: tip Khi thiếu tin nhắn
Đối chiếu lần đồng bộ thành công gần nhất với tin gốc trên OA. Mỗi lần đồng bộ chỉ lấy được dữ liệu nguồn còn cung cấp. Nếu có lỗi xác thực, kiểm tra đúng OA rồi dùng **Xác thực lại**. Nếu kênh báo giới hạn lượt gọi, chờ trước khi thử lại.
:::

---

## Facebook Messenger

Hướng dẫn kết nối Facebook Messenger chi tiết (có ảnh minh họa) tại trang riêng:

**[Kết nối Facebook Messenger](/usage/facebook)**

---

## Zalo cá nhân

Chọn **Zalo cá nhân** trong hộp kết nối, tạo kênh rồi quét QR ngay tại trang chi tiết. Kênh có phạm vi đồng bộ riêng cho chat 1:1, nhóm hoặc cả hai, cùng các tab liên kết danh tính và duyệt truy cập.

Xem quy trình đầy đủ tại **[Kết nối và vận hành Zalo cá nhân](/usage/personal-zalo)**.

---

## Instagram và Shopee qua Pancake {#pancake}

CQA không nối thẳng vào Instagram hay Shopee mà dùng tài khoản Pancake của công ty. Trang Instagram hoặc shop phải được kết nối trong Pancake trước.

1. Trong Pancake, mở đúng trang đó và lấy hai mục:
   - **Page ID**: có trong đường dẫn trên trình duyệt. Instagram bắt đầu bằng `igo_`, Shopee bắt đầu bằng `spo_`.
   - **Page access token**: ở **Cài đặt → Công cụ → Public API access token**.
2. Trong CQA, vào **Kênh chat → Kết nối kênh mới**, chọn **Instagram** hoặc **Shopee**, đặt tên kênh và dán hai mục trên.
3. Bấm **Tạo**. CQA hỏi Pancake ngay lúc này, nên sai Page ID hoặc token thì báo lỗi luôn và chưa tạo kênh.

Lần đồng bộ đầu tự chạy sau vài phút và lấy hội thoại của 7 ngày gần nhất. Muốn có ngay thì bấm **Đồng bộ ngay**. Shop có rất nhiều hội thoại thì cần vài lượt mới đủ. Sau đó tin mới về sau khoảng 15 giây. Trả lời khách tại [Tin nhắn](./messages.md#instagram-shopee).

- **Quyền**: quyền Sửa **Kênh chat** để kết nối và đổi token, quyền Sửa **Hội thoại** để trả lời khách.
- **Đổi token**: mở cài đặt kênh, dán vào ô **Page access token mới**. Token được mã hóa và không hiện lại. Tạo token mới trong Pancake thì token cũ mất hiệu lực, nhớ dán lại ở đây.
- Hai kênh này không có chatbot và không vào báo cáo **Chất lượng CSKH**.

---

## Đồng bộ tin nhắn

Sau khi kết nối kênh, bấm nút **Đồng bộ ngay** (icon refresh) để lấy tin nhắn.

### Đồng bộ lần đầu

- Hệ thống sẽ tải toàn bộ tin nhắn có thể truy cập
- Zalo OA và Facebook lấy dữ liệu mà token và API nguồn cho phép tại thời điểm chạy.
- Zalo cá nhân nhận tin qua gateway; nút đồng bộ yêu cầu gateway nhập các tin đang chờ.
- Quá trình có thể mất vài phút tùy số lượng tin nhắn

### Trạng thái đồng bộ

Mỗi kênh hiển thị trạng thái:
- **Thành công** (tick xanh): Đồng bộ lần cuối thành công
- **Đang chạy** (loading): Đang đồng bộ
- **Lỗi** (dấu X đỏ): Đồng bộ thất bại — kiểm tra log hoặc xác thực lại

### Xác thực lại

Nếu Zalo OA hoặc Facebook báo lỗi xác thực, bấm **Xác thực lại** để bắt đầu luồng cấp quyền mới. Với Zalo cá nhân, mở chi tiết kênh để **Kết nối lại** hoặc lấy mã QR mới. Với Instagram và Shopee, dán Page access token mới trong cài đặt kênh.

---

## Quản lý kênh

### Xem chi tiết kênh

Chọn thẻ hoặc dòng của một kênh để xem các thông tin sau.

- Thông tin kết nối
- Số cuộc hội thoại đã đồng bộ
- Lịch sử đồng bộ
- Trạng thái kết nối

Danh sách kênh có chế độ **Thẻ** và **Danh sách**. Từ mỗi kênh, người có quyền phù hợp có thể bật/tạm dừng, đồng bộ, kiểm tra kết nối, mở cài đặt hoặc xóa. Nút bật chatbot còn phụ thuộc công tắc **Agents AI** của công ty.

### Tắt kênh tạm thời

Gạt công tắc trên card kênh để tạm dừng. Tin nhắn gửi và nhận trong lúc kênh tắt được xử lý khác nhau:

- **Zalo cá nhân**: không vào hệ thống, kể cả khi bật lại. Tài khoản vẫn đăng nhập. Tin gửi trước khi tắt mà chưa kịp đồng bộ sẽ vào hệ thống khi bật lại. Nếu tài khoản bị mất kết nối trong lúc kênh tắt, Zalo có thể gửi lại một số tin gần đây khi kết nối lại.
- **Facebook, Instagram, Shopee và chat 1:1 của Zalo OA**: được đồng bộ bù sau khi bật lại (Zalo OA có giới hạn số cuộc chat mỗi lần đồng bộ).

### Xóa kênh

Bấm icon thùng rác trên card kênh.

::: danger Cảnh báo
Xóa kênh sẽ xóa luôn **tất cả cuộc hội thoại và tin nhắn** đã đồng bộ từ kênh đó. Chiến dịch đang chạy trên kênh sẽ tạm dừng. Thao tác này không thể hoàn tác.
:::

### Xóa dữ liệu hội thoại (giữ kênh)

Trong chi tiết kênh, **Xóa cuộc chat** xóa **toàn bộ hội thoại và tin nhắn hiện có của kênh** trong CQA, cùng các kết quả phân tích liên quan. Kết nối được giữ lại. Lần đồng bộ sau có thể nhập lại phần dữ liệu nguồn vẫn cung cấp. Hãy kiểm tra đúng kênh trước khi xác nhận.
