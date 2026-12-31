# Nhiệm vụ bán hàng

**Nhiệm vụ bán hàng** giao cho Sales agent thương lượng một lô hàng với đúng một khách. Người quản lý đặt sản phẩm, số lượng, giá chào, giá sàn và cách chốt. Bot chỉ tham gia những cuộc chat của mã khách đó và trong phạm vi chat đã chọn.

## Chuẩn bị

Cần đủ các điều kiện sau:

- Người vận hành có quyền **Nhiệm vụ bán hàng — Xem**. Tạo, sửa, đổi trạng thái hoặc chạy thử cần quyền **Sửa**.
- **Agents AI** đang bật.
- Có ít nhất một agent loại **Sales agent** đang hoạt động. Agent cần các công cụ nhiệm vụ bán hàng và các công cụ tra cứu cần dùng.
- Nếu dùng Bộ điều phối Sales, bộ đó đang hoạt động.
- Dữ liệu sản phẩm và khách đã được đồng bộ. Các cuộc chat thật còn cần mã khách được xác thực và phạm vi ERP phù hợp.

Quyền **Sales agent** dùng để cấu hình agent và Bộ điều phối bán hàng. Quyền **Nhiệm vụ bán hàng** dùng để vận hành nhiệm vụ. Hai quyền này độc lập.

## Giao một nhiệm vụ

Vào **Nhiệm vụ bán hàng → Danh sách nhiệm vụ**, bấm **Giao nhiệm vụ**.

### 1. Chọn khách và lô hàng

- Chọn đúng **mã khách hàng**.
- Chọn một SKU, hoặc chọn cả dòng sản phẩm rồi lọc màu, size và kho.
- Với lô theo dòng, kiểm tra lại từng SKU và số lượng. Tổng số lượng của nhiệm vụ được tính từ các dòng đã chọn.
- Bật **Bán cả lô** khi khách phải lấy đủ số lượng. Khi tắt, bot có thể chốt số lượng thấp hơn theo quy tắc của nhiệm vụ.

Thẻ thông tin sản phẩm cho biết giá bán ERP, tồn khả dụng, giá mua nội bộ và lần gần nhất khách đã mua. Tồn hiển thị theo các kho được chọn. Bản sao SKU `_DK` không được chọn làm SKU bán riêng.

### 2. Đặt giá

- **Giá bán thông thường** lấy từ ERP. Chỉ bật **Dùng giá khác** khi cần nhập tay.
- **Giá chào** là mức bot bắt đầu thương lượng.
- **Giá sàn** là mức thấp nhất hệ thống tự cho phép.
- **Mức giảm tối đa mỗi lần** giới hạn một lần nhượng giá. Để 0 nếu không cần giới hạn riêng.

Giá chào phải bằng hoặc cao hơn giá sàn. Không ghi giá sàn vào tên hay ghi chú, vì hai phần đó được đưa cho AI đọc. Giá sàn được giữ ở backend. Khi bot muốn giảm giá, backend chỉ trả lời mức đó được phép hay bị từ chối.

### 3. Chọn thời gian và nơi tư vấn

- Để trống giờ bắt đầu nếu muốn chạy ngay, hoặc chọn một giờ trong tương lai để lên lịch.
- Hạn chót phải sau giờ bắt đầu. Qua hạn mà chưa chốt, nhiệm vụ chuyển sang **Hết hạn**.
- Chọn **Mọi cuộc chat**, **Chỉ chat riêng** hoặc **Chỉ nhóm khách**. Nhiệm vụ không xuất hiện ngoài phạm vi này.
- Bật **Bot nhắn chào hàng trước** nếu muốn bot chủ động mở lời. Chọn cuộc chat đích khi có nhiều nơi liên hệ. Nếu cuộc chat đang bận, hệ thống chờ và thử lại trong giới hạn của nhiệm vụ. Lời chào trái với [điều đã dạy AI](/admin/agent-memory-permissions#ai-da-chan) về khách thì bot không tự gửi mà hỏi người phụ trách.

### 4. Chọn cách chốt và người phụ trách

- **Khách xác nhận**. Bot gửi bản xác nhận đơn. Khi khách nhắn `XÁC NHẬN`, hệ thống ghi đơn theo luồng đơn hàng.
- **Người phụ trách lên đơn**. Bot báo kết quả để nhân viên tự tạo đơn.
- Chọn Sales agent, người phụ trách và nhóm nội bộ nhận cảnh báo.
- Ghi chú cho bot nên nêu mục tiêu bán, điểm cần tư vấn và điều kiện thương lượng. Dùng **Dùng mẫu** nếu công ty đã chỉnh mẫu trong AI Engines.

Người phụ trách nhận câu hỏi khi bot gặp điều kiện không được tự quyết. Khi có nhiều câu hỏi đang chờ, câu trả lời cần kèm mã ngắn của câu hỏi để tránh một chữ “ok” bị hiểu nhầm cho việc khác.

## Theo dõi và xử lý

Danh sách hiển thị giá chào ban đầu, giá bot đang chào, giá sàn, số lượt chào, trạng thái và kết quả. Mở một dòng để xem lịch sử sự kiện và các câu hỏi cho người phụ trách.

| Trạng thái | Ý nghĩa |
| --- | --- |
| **Đã lên lịch** | Chưa tới giờ bắt đầu. |
| **Đang đàm phán** | Sales agent có thể tiếp tục xử lý tin của khách. |
| **Tạm dừng** | Bot không còn thấy nhiệm vụ cho tới khi được tiếp tục. |
| **Chờ khách XÁC NHẬN đơn** | Đã thống nhất điều kiện và đang chờ khách xác nhận bản đơn. |
| **Cần quản lý** | Bot đã chuyển quyết định cho người phụ trách. |
| **Đã chốt** | Nhiệm vụ kết thúc thành công. |
| **Khách từ chối**, **Đã hủy**, **Hết hạn** | Nhiệm vụ đã kết thúc và không tiếp tục thương lượng. |

Tùy trạng thái, người có quyền Sửa có thể tạm dừng, tiếp tục, hủy, đóng nhiệm vụ, sửa thông tin, hoặc yêu cầu gửi lại lời mở đầu. Mỗi lần thay đổi được ghi vào lịch sử nhiệm vụ.

## Thử Sales agent trước khi dùng thật

Bấm robot nhỏ ở góc màn hình (điện thoại: trên thanh trên cùng) để mở **Chat thử**, rồi chọn **Sales agent**. Mở từ trang **Nhiệm vụ bán hàng** thì khung chọn sẵn **Sales agent**. Khung chat mở bên phải, tạo một nhiệm vụ ảo và cho bạn đóng hai vai:

1. Chọn Sales agent, mã khách, chat 1:1 hoặc một nhóm khách, lô hàng, giá và ghi chú.
2. Bấm **Bắt đầu phiên thử** rồi nhắn như khách. Chọn giao diện **Zalo** hoặc **Messenger** ở đầu khung; đổi giao diện không đổi cách bot trả lời.
3. Khi bot cần hỏi người phụ trách, khung Zalo của người đó tự mở bên cạnh và câu hỏi được đẩy vào. Trên điện thoại, một thông báo hiện ở đầu khung, chạm vào để chuyển vai. Trả lời ngay trong khung đó, bot nhắn tiếp cho khách.
4. Khi bot gửi bản xác nhận, nhắn `XÁC NHẬN` để thử bước chốt.
5. Bấm trạng thái ở đầu khung để xem giá, lô hàng và dữ liệu đã nạp. Bấm **Kết thúc, thử lại** để xóa nhiệm vụ ảo.

Phiên thử dùng prompt, runtime, công cụ và quyền ERP đọc của khách hoặc nhóm đã chọn. Màn hình hiển thị dữ liệu nào đã được nạp sẵn và chi phí ước tính của lượt. Công cụ đọc ERP có thể đọc dữ liệu thật theo đúng quyền đã chọn. Mọi thao tác ghi khác bị chặn. Phiên thử không gửi Zalo, không ghi đơn Cloudify, không xuất hiện trong danh sách nhiệm vụ thật, báo cáo hay tin của người phụ trách.

Nếu chọn chat 1:1 nhưng chưa có khách Zalo nào xác thực mã đó, bot vẫn có thể thử thương lượng nhưng không đọc được dữ liệu riêng như lịch sử mua hoặc công nợ. Chọn một nhóm đang giữ mã khách để thử đúng quyền của nhóm.

## Dữ liệu nạp sẵn cho Sales agent

Trong phần sửa Sales agent có thể bật các mục hồ sơ khách như lịch sử nhập hàng, gợi ý sản phẩm và công nợ. Hệ thống chỉ nạp mục mà agent có công cụ tương ứng và cuộc chat có quyền ERP tương ứng. Kết quả được giữ ngắn hạn theo khách để tránh tra lại mỗi tin.

Phần nạp sẵn giúp tư vấn đúng ngay từ đầu, nhưng làm prompt dài hơn và tăng token. Hướng dẫn cách dùng dữ liệu này nằm ở **AI Engines → Bán hàng → Hồ sơ khách nạp sẵn cho Sales agent**.

## Xử lý lỗi thường gặp

- **Agents AI đang tắt**. Bật công tắc ở trang Agents AI nếu bạn có đủ quyền.
- **Chưa có Sales agent**. Tạo agent loại Sales agent và bật agent đó.
- **Bộ điều phối Sales đang tắt**. Mở trang Agents AI và bật đúng bộ.
- **Không tìm thấy khách hoặc sản phẩm**. Kiểm tra dữ liệu cache đã đồng bộ và tìm bằng mã chính xác.
- **Bot không tra được dữ liệu khách trong màn thử**. Đọc dòng **Dùng quyền của...**, kiểm tra token ERP của bot khách và phạm vi ERP của nhóm.
- **Không nhắn chào hàng trước được**. Mở chi tiết nhiệm vụ để xem trạng thái gửi và lý do, rồi chọn lại cuộc chat hoặc gửi lại khi điều kiện đã đúng.
- **Agent chưa chạy thử được**. Kiểm tra model của agent và khóa của nhà cung cấp đó còn hoạt động.
- **Bot hỏi quản lý quá nhiều**. Kiểm tra giá sàn, mức giảm mỗi lần, ghi chú nhiệm vụ và prompt Sales. Không đưa giá sàn vào prompt để “giúp bot quyết định”.

## Liên quan

- [Agent chuyên môn và Bộ điều phối](../admin/agents.md)
- [AI Engines](./ai-engines.md)
- [Cấu hình AI](./ai-settings.md)
- [Đơn nháp qua chatbot](../admin/order-drafts.md)
- [Bảo mật chatbot Zalo](../admin/chatbot-security.md)
