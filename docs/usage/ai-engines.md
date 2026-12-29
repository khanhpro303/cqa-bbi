# AI Engines

Trang **AI Engines** gom các kết nối và hướng dẫn mà chatbot, agent và một số tác vụ AI dùng chung. Mỗi công ty có cấu hình riêng. Các mục hiện ra theo vai trò và quyền của người đang đăng nhập.

## Ai được xem và sửa

- Cần quyền **AI Engines — Xem** để mở trang.
- Cần quyền **AI Engines — Sửa** để lưu prompt và các cấu hình được phép.
- Chỉ **Owner** được xem hoặc đổi khóa kết nối Langflow, Astra DB, parser, Firecrawl và Steel, đồng thời chạy kiểm tra kết nối Langflow.
- **Owner** và **Admin** có quyền phù hợp mới thấy các mục KiotViet, SePay và Trình duyệt MCP (Steel).

Nếu một ô chỉ cho xem, hãy kiểm tra [quyền của bạn tại công ty đang mở](../admin/users.md) trước khi yêu cầu thay đổi.

## Các nhóm trên trang

### Vận hành AI

| Mục | Dùng để làm gì | Kiểm tra sau khi đổi |
| --- | --- | --- |
| **Langflow** | Địa chỉ Langflow, Application Token, flow cho khách và flow nội bộ. Thẻ trạng thái phía trên cho biết chatbot đang sẵn sàng hay thiếu cấu hình. | Owner bấm **Kiểm tra kết nối**. Kết quả kiểm tra cả flow khách và flow nội bộ. |
| **Prompt cho các tác vụ AI** | Sửa cách hệ thống phân loại, trả lời và xử lý từng nghiệp vụ. Các prompt được chia theo nhóm để dễ tìm. | Mở đúng prompt, đọc phần mô tả, lưu rồi thử bằng màn hình tương ứng. **Khôi phục mặc định** chỉ đổi bản đang soạn, cần bấm **Lưu** để áp dụng. |
| **Trình duyệt MCP (Steel)** | API key Steel, website agent được mở, đăng nhập website đã lưu, công tắc bật và giới hạn mỗi tác vụ. Dùng chung cho mọi agent. Quyền của từng agent nằm ở **Agents AI**. | Trang ghi **Đã thiết lập xong** khi đủ bước. Xem [Tác vụ trình duyệt](../admin/browser-tasks.md). |

Để chọn model mặc định và thứ tự nhà cung cấp dự phòng, mở **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ** hoặc **Agents AI → Model tác vụ**. Cả hai đều dùng quyền [Cấu hình AI](./ai-settings.md). Công tắc bật chatbot và model riêng của từng agent Native nằm ở [Agents AI](../admin/agents.md).

### Dữ liệu

| Mục | Dùng để làm gì | Lưu ý |
| --- | --- | --- |
| **Astra DB** | Cấu hình kho lịch sử chat cũ gồm API Endpoint, token, keyspace và collection. | Khóa kết nối chỉ Owner sửa. Đây không phải màn quản lý Trí nhớ AI hay việc nội bộ. |
| **Đọc tài liệu** | Kết nối dịch vụ chuyển PDF, Word và các tệp khác thành nội dung để nạp vào Knowledge. | Thử bằng một tệp không chứa dữ liệu nhạy cảm trước khi dùng rộng. |
| **Đọc trang web (Firecrawl)** | Kết nối Firecrawl để nhập một trang công khai vào Knowledge, và cho trợ lý riêng [tìm trên web](../admin/my-assistants.md#tim-tren-web) hoặc [Hỏi CQA tra web](../admin/app-chat.md#tra-web) khi Owner bật từng công tắc. | Xem quy trình và chi phí gọi dịch vụ tại [Knowledge Base](../admin/knowledge-base.md#nhap-tu-link-firecrawl). |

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
- **Trình duyệt MCP (Steel)** chỉ hiện cho Owner và Admin có quyền xem AI Engines.
- KiotViet và SePay không hiện cho thành viên thường.
- Nút mở **Agents AI** chỉ hiện khi người dùng có quyền xem AI Agents.

Nếu lưu được nhưng bot chưa dùng cấu hình mới, kiểm tra tiếp công tắc Agents AI, agent hoặc Bộ điều phối đang gắn với kênh, runtime của agent, và quyền công cụ trong lượt chat.
