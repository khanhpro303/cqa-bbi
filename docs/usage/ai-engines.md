# AI Engines

Trang **AI Engines** gom các kết nối và hướng dẫn mà chatbot, agent và một số tác vụ AI dùng chung. Mỗi công ty có cấu hình riêng. Các mục hiện ra theo vai trò và quyền của người đang đăng nhập.

## Ai được xem và sửa

- Cần quyền **AI Engines — Xem** để mở trang.
- Cần quyền **AI Engines — Sửa** để lưu prompt và các cấu hình được phép.
- Chỉ **Owner** được xem hoặc đổi khóa kết nối Langflow, Astra DB, parser, Firecrawl, Steel và Kitesurf (Cloudflare), đồng thời chạy kiểm tra kết nối Langflow.
- **Owner** và **Admin** có quyền phù hợp mới thấy các mục KiotViet, SePay và Trình duyệt MCP.

Nếu một ô chỉ cho xem, hãy kiểm tra [quyền của bạn tại công ty đang mở](../admin/users.md) trước khi yêu cầu thay đổi.

## Các nhóm trên trang

### Vận hành AI

| Mục | Dùng để làm gì | Kiểm tra sau khi đổi |
| --- | --- | --- |
| **Chatbot & Langflow** | Địa chỉ Langflow, Application Token, flow cho khách và flow nội bộ. Thẻ **Sức khoẻ AI chatbot Zalo** phía trên kiểm tra từng kênh theo cách agent đang chạy: agent Langflow thì kiểm tra đúng flow của nó, agent native thì kiểm tra model và khóa đã lưu (không gọi thử model). Không còn agent nào chạy Langflow thì thẻ không báo lỗi Langflow nữa. Xem [cách chuyển sang native](../admin/langflow-to-native.md). | Owner bấm **Kiểm tra kết nối**. Kết quả kiểm tra cả flow khách và flow nội bộ. |
| **Prompt cho các tác vụ AI** | Sửa cách hệ thống phân loại, trả lời và xử lý từng nghiệp vụ, và [lời dặn bot về từng công cụ](#loi-dan-ve-cong-cu). Các prompt được chia theo nhóm để dễ tìm. | Mở đúng prompt, đọc phần mô tả, lưu rồi thử bằng màn hình tương ứng. **Khôi phục mặc định** chỉ đổi bản đang soạn, cần bấm **Lưu** để áp dụng. |
| **Trình duyệt MCP** | Nhà cung cấp trình duyệt ([Steel hoặc Kitesurf của Cloudflare](../admin/browser-tasks.md#chon-nha-cung-cap-trinh-duyet)) và key, website agent được mở, đăng nhập website đã lưu, công tắc bật và giới hạn mỗi tác vụ. Dùng chung cho mọi agent. Quyền của từng agent nằm ở **Agents AI**. | Trang ghi **Đã thiết lập xong** khi đủ bước. Xem [Tác vụ trình duyệt](../admin/browser-tasks.md). |

Để chọn model mặc định và thứ tự nhà cung cấp dự phòng, mở **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ** hoặc **Agents AI → Model tác vụ**. Cả hai đều dùng quyền [Cấu hình AI](./ai-settings.md). Công tắc bật chatbot và model riêng của từng agent Native nằm ở [Agents AI](../admin/agents.md).

#### Lời dặn về công cụ của bot {#loi-dan-ve-cong-cu}

Nhóm **Công cụ của bot** có lời dặn của các công cụ mà CQA đưa cho bot: khi nào gọi, trả lời ra sao. Các mục xếp theo loại công cụ (sản phẩm, đơn hàng, công nợ, việc nội bộ, SePay...). Tìm được bằng tên, nội dung hoặc mã công cụ, ví dụ `lookup_order`.

- **Lưu là có hiệu lực** từ lượt chat kế tiếp, ở mọi kênh: Zalo OA, Zalo cá nhân, Internbot, Hỏi CQA (trong app và Telegram), việc giao cho agent và Chat thử. Chỉ công ty đang mở đổi theo. Riêng flow Langflow cũ chạy không theo agent vẫn dùng bảng công cụ lưu trong flow, nên cần làm mới danh sách trên node MCP Tools.
- **Quy tắc và lời dặn**: tra sản phẩm, đơn hàng, công nợ có thêm các mục **Quy tắc chung khi tra...** và quy tắc theo người hỏi (khách, nhân viên, Internbot, việc được giao). Khi quy tắc và lời dặn của một công cụ trái nhau thì bot theo quy tắc, nên hãy sửa cả hai nếu bạn đổi cách làm.
- **Quy tắc nằm trong prompt khác**: tư vấn sản phẩm, khách hỏi qua ảnh, tra không ra hàng, đặt hàng khi chưa chốt được mã, gom hàng và chốt giỏ, báo tin nội bộ. Mở prompt chứa quy tắc đó, dưới **Phần cố định** có nút dẫn tới đúng mục để sửa.
- **Ô trong ngoặc nhọn** như `{gioi_han_ngay}` là phần hệ thống tự điền: tham số, giới hạn, quy tắc an toàn mà công cụ đang chạy theo. Đặt ô ở đâu trong câu cũng được, nhưng phải giữ đủ các ô thì mới lưu được. Phần **Bot sẽ đọc** hiện câu hoàn chỉnh; phần hệ thống điền có thể khác theo người hỏi, kênh và quyền của lượt chat.
- Vài công cụ có nhiều lời dặn: cho khách, cho nhân viên, cho chat Zalo, cho Hỏi CQA hoặc cho việc được giao. Tên mục hoặc dòng mô tả ghi rõ dùng ở đâu.
- Lời dặn của công cụ giao hàng, vận chuyển, tìm tài liệu, gợi ý sản phẩm, lịch sử nhập hàng, số tài khoản nhận tiền, cách viết mail cho khách và cách tra khuyến mãi vẫn ở nhóm cũ. Nhóm **Công cụ của bot** có dòng dẫn tới từng mục đó.
- Công cụ của [trình duyệt MCP](../admin/browser-tasks.md) do bên cung cấp trình duyệt mô tả, nên không sửa ở đây. Cổng MCP cho [AI bên ngoài](../admin/mcp.md) dùng mô tả riêng.
- Sau khi bạn sửa một lời dặn, AI [tự gắn lại công cụ](../admin/agents.md#ai-tu-gan-cong-cu-cho-chu-đe) cho các hướng dẫn nghiệp vụ có liên quan ở **Agents AI**, chạy nền ở lượt chat kế tiếp. Chủ đề bạn đã tự chọn công cụ thì giữ nguyên.
- Lời dặn chỉ thay đổi cách bot dùng công cụ, không mở thêm quyền: bot vẫn chỉ đọc được dữ liệu mà lượt chat được phép.

#### Khi có bản mặc định mới {#ban-mac-dinh-moi}

Prompt bạn đã chỉnh luôn được giữ nguyên khi app cập nhật. Nếu bản cập nhật đổi bản mặc định của prompt đó, trang hiện thông báo và nhãn **Có bản mặc định mới**. Mở prompt để xem câu nào đã đổi, rồi chọn:

- **Giữ bản của tôi**: hệ thống tiếp tục dùng bản của bạn, thông báo tắt cho tới lần đổi sau.
- **Dùng bản mặc định mới**: đưa bản mặc định mới vào ô soạn, bấm **Lưu** để áp dụng. Đổi ý thì bấm **Quay lại bản của tôi**.

Bạn chưa chọn thì hệ thống vẫn dùng bản của bạn. Bản mặc định mới có thêm phần hệ thống tự điền thì bot đọc phần đó ở cuối bản của bạn, cho tới khi bạn chèn ô vào chỗ mong muốn. Riêng prompt có mã bắt buộc, như mã chuyển nhân viên: bản của bạn thiếu mã mới thì hệ thống đọc bản mặc định, cho tới khi bạn chèn mã rồi lưu. Trang ghi rõ mã còn thiếu.

Prompt chỉnh từ trước ngày 29/12/2026 được so với bản mặc định của ngày đó trở đi, nên không báo các thay đổi cũ hơn. Hai prompt hệ thống của CRM chưa có thông báo này.

### Dữ liệu

| Mục | Dùng để làm gì | Lưu ý |
| --- | --- | --- |
| **Astra DB** | Cấu hình kho lịch sử chat cũ gồm API Endpoint, token, keyspace và collection. | Khóa kết nối chỉ Owner sửa. Đây không phải màn quản lý Trí nhớ AI hay việc nội bộ. |
| **Đọc tài liệu** | Kết nối dịch vụ chuyển PDF, Word và các tệp khác thành nội dung để nạp vào Knowledge. | Thử bằng một tệp không chứa dữ liệu nhạy cảm trước khi dùng rộng. |
| **Đọc trang web (Firecrawl)** | Kết nối Firecrawl để nhập một trang công khai vào Knowledge, và cho agent, trợ lý riêng [tìm trên web](../admin/my-assistants.md#tim-tren-web) khi làm việc được giao hoặc [Hỏi CQA tra web](../admin/app-chat.md#tra-web) khi Owner bật từng công tắc. | Xem quy trình và chi phí gọi dịch vụ tại [Knowledge Base](../admin/knowledge-base.md#nhap-tu-link-firecrawl). |

Tài liệu chatbot, Google Drive và quyền đọc tài liệu được quản lý ở trang **Tài liệu chatbot**, không nằm trong AI Engines.

### Tích hợp nghiệp vụ

| Mục | Dùng để làm gì | Tài liệu chi tiết |
| --- | --- | --- |
| **Cloudify ERP** | Kết nối cơ sở dữ liệu ERP, token cho bot khách và bot nhân viên, bật từng phạm vi đọc và giới hạn theo nhóm khách. | [Bot nhân viên và bot khách](../admin/private-bot-overview.md), [Tra sản phẩm](../admin/product-query-flow.md), [Tra tồn kho](../admin/inventory-query-flow.md), [Tra đơn](../admin/order-query-flow.md), [Tra công nợ](../admin/debt-query-flow.md) |
| **Báo đơn qua Zalo** | Chọn sự kiện đơn hàng, nhóm nhận, mẫu tin và quy tắc gửi thông báo. | [Báo đơn hàng Cloudify qua Zalo](../admin/cloudify-order-notify.md) |
| **KiotViet** | Kết nối và kiểm tra nguồn dữ liệu KiotViet cho công ty. | Mục này chỉ hiện cho Owner hoặc Admin có quyền phù hợp. |
| **SePay** | Kết nối tài khoản SePay dùng cho tra cứu và các luồng chuyển khoản. | [Thông báo chuyển khoản SePay](../admin/sepay-transfer-notify.md) |

## Cách sửa an toàn

1. Mở đúng công ty và đúng mục trong menu bên trái. Trên màn hình hẹp, dùng ô chọn **Phần của trang** ở đầu nội dung.
2. Ghi lại giá trị đang chạy trước khi đổi prompt hoặc phạm vi ERP.
3. Chỉ đổi một nhóm cấu hình trong mỗi lần lưu.
4. Dùng nút kiểm tra của chính thẻ nếu có. Kiểm tra kết nối chỉ chứng minh thông tin kết nối dùng được, chưa chứng minh mọi hội thoại nghiệp vụ trả lời đúng.
5. Chạy thử ở màn phù hợp. Bấm robot nhỏ ở góc màn hình (điện thoại: trên thanh trên cùng) để mở **Chat thử**, rồi chọn **Sales agent**, **Tài liệu** hoặc **Bộ điều phối**.
6. Kiểm tra **Nhật ký chi phí**, **Phiên agent** hoặc lịch sử của tính năng vừa thử nếu cần xem model, công cụ và lỗi.

## Khi một mục không xuất hiện

- Kiểm tra đang ở đúng công ty.
- Kiểm tra quyền **AI Engines** và vai trò Owner/Admin trong **Người dùng**.
- **Trình duyệt MCP** chỉ hiện cho Owner và Admin có quyền xem AI Engines.
- KiotViet và SePay không hiện cho thành viên thường.
- Nút mở **Agents AI** chỉ hiện khi người dùng có quyền xem AI Agents.

Nếu lưu được nhưng bot chưa dùng cấu hình mới, kiểm tra tiếp công tắc Agents AI, agent hoặc Bộ điều phối đang gắn với kênh, runtime của agent, và quyền công cụ trong lượt chat.
