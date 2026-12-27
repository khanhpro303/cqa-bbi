# Chat trong app (Hỏi CQA)

**Hỏi CQA** giúp bạn tra số liệu, tìm đơn, soạn đơn và giao việc ngay trong ứng dụng. Trợ lý chỉ dùng được các công cụ đã hỗ trợ và được phép theo quyền của bạn tại công ty đang mở. Vào **⋮ → Trợ lý làm được gì** để xem danh sách hiện có.

## Mở khung chat

- Bấm linh vật ở góc phải dưới, hoặc **Ctrl + J** (máy Mac: **⌘ + J**). Trên điện thoại, bấm avatar ở góc phải thanh trên cùng.
- Trên máy tính, khung chat nằm cố định bên phải, phần chính thu gọn lại và menu trái gập thành cột biểu tượng. Kéo mép trái để đổi độ rộng. Màn hình hẹp hơn thì khung chat nằm đè lên trang; điện thoại thì chiếm cả màn hình.
- Linh vật là con vật bạn chọn làm avatar trong hồ sơ. Dùng ảnh tự tải lên hoặc chưa chọn thì trợ lý là chú robot. Đưa chuột vào nút để linh vật 3D bước ra chào. Tắt linh vật 3D ở menu **⋮** của khung chat; máy bật chế độ giảm chuyển động thì luôn dùng hình tĩnh.

## Trong khung chat

- Dòng **Đang xem** cho biết tên trang sẽ được gửi kèm câu hỏi. Bạn có thể hỏi “Trang này dùng để làm gì?”. Bấm **×** để bỏ tên trang hoặc bấm tên trang để thêm lại.
- Từng bước tra cứu hiện ngay khi trợ lý làm. Bấm **■** để dừng. Nhắn tiếp trong lúc chờ thì câu đó được gửi ngay sau khi trả lời xong.
- Sao chép câu trả lời hoặc cả bảng (dán thẳng vào Excel), sửa lại câu hỏi cũ, yêu cầu trả lời lại.
- **Vẽ biểu đồ**: xem mục [Biểu đồ](#biểu-đồ) bên dưới.
- **Lịch sử trò chuyện**: tìm, đổi tên, xóa. AI tự đặt tên cuộc chat mới sau câu hỏi đầu tiên; tên bạn tự đổi thì được giữ nguyên. Đóng khung chat thì câu trả lời vẫn chạy tiếp; có câu trả lời mới, nút linh vật hiện chấm đỏ.
- Menu **⋮ › Trợ lý làm được gì** liệt kê đúng các công cụ của người đang xem.

## Biểu đồ

Bảo trợ lý “vẽ biểu đồ…” thì biểu đồ hiện ngay dưới câu trả lời. Năng lực này có sẵn cho mọi người dùng được chat, không phải bật.

- **Các loại**: cột, thanh ngang (cả xếp chồng và theo 100%), đường, miền, cột kèm đường, tròn, vành khuyên, cực, mạng nhện, phân tán, bong bóng, phễu, thác nước, bản đồ nhiệt. Bạn nói loại mình muốn, hoặc để trợ lý chọn. Muốn đổi loại thì nhắn tiếp, ví dụ “đổi sang biểu đồ đường”.
- Đưa chuột (hoặc chạm) vào hình để xem số; bản đồ nhiệt có nhiều cột trên điện thoại thì xem số trong bảng. Hai nút ở góc biểu đồ: **Xem bảng số** và **Tải ảnh biểu đồ**.
- Biểu đồ tròn có hơn 8 phần thì các phần nhỏ được gộp thành **Khác**; bảng số vẫn ghi đủ từng phần.
- Mỗi câu trả lời tối đa 4 biểu đồ. Biểu đồ được lưu cùng câu trả lời và bị xóa cùng cuộc trò chuyện.
- Số trên biểu đồ là số trợ lý đã tra được hoặc bạn đưa. Trợ lý chép số từ kết quả tra cứu, nên với số quan trọng hãy đối chiếu lại với trang gốc.

## Quyền

Quyền được kiểm tra lại ở **mỗi** lần gọi công cụ, và một lần nữa khi bấm xác nhận. Đổi quyền trong **Người dùng** có hiệu lực ngay, không cần cài đặt thêm.

| Việc | Cần quyền |
| --- | --- |
| Sản phẩm, giá, tồn kho, hàng sắp về | Xem một trong: Đơn hàng, CRM, Kiến thức |
| Khách hàng, khuyến mãi B2B | Xem CRM |
| Đơn hàng, giao hàng | Xem Đơn hàng và CRM |
| Vận đơn, tài khoản nhận chuyển khoản | Xem Đơn hàng |
| Lập, sửa, hủy đơn nháp | Sửa Đơn hàng, Xem CRM, và công ty cho phép bot nội bộ ghi đơn. Ngoài Owner và Admin, người đó phải là nhân viên đã liên kết Zalo |
| Gán vận đơn cho khách | Sửa Đơn hàng, Xem CRM, và công ty cho phép bot nội bộ ghi đơn |
| Công nợ của một khách | Xem Công việc và CRM; soạn lời nhắc nợ cần Sửa Công việc |
| Lịch sử mua, gợi ý sản phẩm | Owner hoặc Admin có quyền Xem AI Agents và Đơn hàng |
| Tài liệu | Xem Kiến thức, trong phạm vi tài liệu người đó được đọc |
| Việc nội bộ, trí nhớ của trợ lý | Mọi thành viên; giao được cho ai theo **Cấu hình giao việc** |
| Trợ lý của tôi | Trợ lý cá nhân |
| Vẽ biểu đồ | Mọi thành viên; công cụ này không đọc dữ liệu, chỉ vẽ số đã tra được theo quyền của từng người |
| Số liệu các trang: Chất lượng CSKH, CRM, Chiến dịch, Chi phí AI... | Quyền xem của trang đó, xem [Hỏi bot về số liệu trong app](./app-read.md) |
| Hội thoại, khiếu nại, chất lượng, tác vụ, báo cáo vận hành | Như ở [Kết nối MCP](./mcp.md), nhưng không cần quyền Cài đặt hệ thống |

Số liệu ERP còn nằm trong phạm vi công ty cho phép bot nội bộ đọc ở **AI Engines → Cloudify ERP**.

## Việc làm thay đổi dữ liệu

Trợ lý không tự làm. Nó soạn một **thẻ** ghi rõ sẽ làm gì, cho ai; chỉ khi bạn bấm nút trên thẻ thì hệ thống mới làm, đúng nội dung đã hiện. Thẻ hết hạn sau 30 phút (thẻ đơn hàng: 10 phút) và chỉ chạy một lần. Mỗi lần xác nhận được ghi vào **Nhật ký hoạt động**, mục **Chat trong app**.

Đơn lập từ đây không gửi tin báo cho khách. Duyệt và hủy duyệt đơn Cloudify vẫn làm qua chat Zalo của nhân viên được cấp quyền. Hỏi về nhóm nội bộ và báo tin cho cả nhóm cũng làm trong chat Zalo riêng với bot, xem [Đồng nghiệp](./dong-nghiep.md).

## Riêng tư, chi phí và giới hạn

- Chỉ người chat xem được các cuộc trò chuyện của mình. Chúng không hiện trong **Phiên agent**. Cuộc nào 180 ngày không dùng tới thì tự xóa.
- Model và thứ tự dự phòng: **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ → Chat trong app**. Để trống thì dùng model mặc định. Chi phí ghi vào nhật ký chi phí theo tác vụ `app_chat`.
- Tên cuộc chat do model của tác vụ **Đặt tên: việc nội bộ, khiếu nại, cuộc chat** đặt, nên chọn model nhẹ. Để trống thì dùng model mặc định. Sửa cách đặt tên ở **AI Engines → Prompt**, mục **Đặt tên cuộc chat trong app**. AI lỗi thì cuộc chat giữ đoạn đầu của câu hỏi. Chi phí ghi theo tác vụ `app_chat_title`.
- Mỗi người hỏi một câu một lúc, tối đa 12 câu mỗi phút và 300 câu trong 24 giờ. Mỗi câu trả lời tối đa 3 phút. Nếu hệ thống khởi động lại giữa chừng thì câu đang trả lời bị ngắt: bấm **■** hoặc chờ khoảng 3 phút rồi hỏi lại.
- Công tắc **Agents AI** không tắt chat này, vì đây là người trong công ty tự hỏi và tự đọc câu trả lời. Trợ lý riêng được giao việc qua chat vẫn theo công tắc. Đổi hằng số `appChatFollowsAgentSwitch` trong `backend/api/handlers/app_chat.go` thành `true` nếu muốn tắt theo.

## Dành cho người phát triển

Chat trong app không có engine hay công cụ riêng. Nó chạy trên cùng bộ chạy agent (`agents/native`), cùng danh mục công cụ (`agents.Catalog`), cùng module MCP (`backend/mcp`), cùng cẩm nang và trí nhớ với các bot. Sửa một trong các phần đó là chat này đổi theo.

- **Thêm công cụ vào danh mục**: phải thêm một dòng vào `appChatRules` (`backend/agents/app_chat.go`), chọn đọc ngay, chờ xác nhận hay không mở, và cần quyền gì. Thiếu dòng này thì test không đạt.
- **Thêm công cụ vào `backend/mcp`**: chat có ngay, theo `needs` của công cụ đó. Thêm nhãn `as_tool_<tên>` trong `frontend/src/i18n/app-chat-*.ts`.
- **Biểu đồ**: công cụ `draw_chart` (`backend/api/handlers/chart_mcp.go`) chỉ có trong chat này; kênh Zalo, Internbot và trợ lý riêng không thấy nó. Dữ liệu được kiểm tra ở `backend/appchat/chart.go`; màu, cách viết số và bảng số nằm ở `frontend/src/components/app-chat/chart.ts`, phần vẽ ở `plot.ts` cạnh đó. Thêm loại biểu đồ thì sửa cả hai nơi, thiếu một thì test không đạt.
- **Thêm linh vật**: vẽ thân 3D trong `frontend/src/components/app-chat/mascot/zoo`. Test không đạt khi một linh vật trong hồ sơ chưa có thân 3D.
