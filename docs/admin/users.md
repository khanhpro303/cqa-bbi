# Người dùng và phân quyền

| Vai trò | Phạm vi trong workspace |
|---------|--------------------------|
| **Owner** | Toàn quyền trong workspace. Quản lý vai trò và cấp quyền AI cho từng người dùng. |
| **Admin** | Quản trị vận hành. Có thể mời Member và chỉnh quyền vận hành của Member. Các quyền quản trị AI cần được Owner cấp riêng. |
| **Member** | Truy cập từng tính năng theo quyền được cấp. |

## Tạo hoặc chỉnh quyền tài khoản

Vào **Người dùng** → **Thêm người dùng** để nhập tên, email, mật khẩu và vai trò. Để chỉnh tài khoản đang có, bấm biểu tượng **Phân quyền** trên dòng người dùng.

Bảng quyền chia theo nhóm việc. Mỗi mục có ba mức **Không**, **Xem**, **Sửa**; chân bảng cho biết đã đổi bao nhiêu mục trước khi bấm **Lưu**.

- **Xem** cho phép mở tính năng và đọc dữ liệu trong phạm vi được cấp.
- **Sửa** bao gồm quyền Xem. Các thao tác yêu cầu Owner hoặc Admin vẫn kiểm tra vai trò.
- Mẫu công việc của Member điền các quyền vận hành. Owner chọn quyền AI cho từng người.
- Quyền **Trợ lý cá nhân** (trang [Trợ lý của tôi](./my-assistants.md)) mặc định tắt và không nằm trong mẫu nào. Cấp cho từng người.
- [Chat trong app](./app-chat.md) đi theo đúng các quyền ở đây. Ai dùng được chat cũng [nói thay vì gõ](./app-chat.md#noi-voi-tro-ly) và gửi được file cho trợ lý đọc; tra web theo công tắc của Owner; tag agent để giao việc cần quyền sửa **Trợ lý cá nhân** (trợ lý riêng) hoặc **AI Agents** (agent của công ty).
- Quyền **Hỏi CQA qua Telegram** mặc định tắt và không nằm trong mẫu nào. Owner cấp Sửa cho từng người, kể cả Admin; người đó tự nối bot của mình, xem [Dùng qua Telegram](./app-chat.md#telegram).
- Quyền **Train second brain** cũng mặc định tắt, trừ Owner, và không nằm trong mẫu nào. Owner cấp Sửa cho từng người, kể cả Admin, xem [Train bằng chat](./drive-knowledge.md#train-bang-chat).
- Quyền **Nhắn bằng Zalo công ty** cho người có Sửa **Hội thoại** tự nhắn khách bằng bot Zalo và Zalo OA của công ty, ở trang **Tin nhắn**, qua Hỏi CQA và khi [nhờ bot Zalo gửi](./dong-nghiep.md#nho-gui-tin). Owner, Admin luôn có. Chiến dịch và nhiệm vụ bán hàng theo quyền **CRM** và quyền nhiệm vụ như trước. Member đang trả lời được khách khi tính năng này ra mắt thì được giữ quyền; bỏ của ai thì chỉnh ở đây. Nhắn bằng [Zalo của chính mình](/usage/messages#nhan-bang-zalo-nao) không cần quyền này.
- Nhân viên [nhờ bot Zalo làm việc trong ứng dụng](./dong-nghiep.md#nho-lam-tren-app) thì bot làm theo đúng quyền của họ ở đây, không có quyền riêng. Bỏ quyền của ai thì bot cũng thôi làm cho người đó ngay.
- Khi đổi vai trò, quyền AI của vai trò trước được thu hồi. Owner có thể cấp lại quyền sau khi đổi.

## Tìm đúng quyền theo tên trên menu

Tên trong bảng phân quyền có thể khác tên ngoài menu. Mẫu **Trưởng phòng Sales/CS**, **Nhân viên CS**, **Nhân viên Sales** và **Trưởng kho** là điểm bắt đầu để cấp quyền Member. Kiểm tra từng mục sau khi chọn mẫu.

| Màn hình | Quyền cần xem lại |
| --- | --- |
| [Tin nhắn](/usage/messages), Hồ sơ khách và Phiên chat trong [Quản trị](/usage/customer-insights) | **Hội thoại**. Xem: đọc hội thoại. Sửa: [trả lời khách](/usage/messages#tra-loi-khach) từ CQA và xuất nhiều hội thoại. Trả lời bằng bot Zalo, Zalo OA cần thêm **Nhắn bằng Zalo công ty**. |
| [Chất lượng CSKH](/usage/service-quality) | **Chất lượng CSKH**. Xem tin gốc cần thêm Hội thoại. |
| [Tác vụ AI](/usage/jobs) và kết quả | **Công việc**. Một số tác vụ cần thêm quyền đối với nguồn dữ liệu. |
| [CRM Khách hàng](/usage/crm) | **CRM** cho danh bạ và chiến dịch, **Đơn hàng** cho tab theo dõi đơn |
| [Giao hàng Dropship](/usage/dropship) | **Giao hàng Dropship**. Xem: theo dõi vận đơn. Sửa: tạo vận đơn, xem giá, gán khách. Kết nối hãng và thu phí cần Owner hoặc Admin. |
| [Tài liệu chatbot](/admin/knowledge-base) | **Knowledge** |
| [Báo cáo vận hành](/usage/ops-reports) | **Báo cáo vận hành** |
| Nhật ký hệ thống, Nhật ký chi phí | **Nhật ký**. Lịch sử thông báo chấp nhận cả quyền xem Công việc. |
| [Cài đặt](/usage/general-settings) | **Cài đặt hệ thống** hoặc **Cấu hình AI**, mỗi quyền mở các mục riêng |

Mọi thành viên có thể vào **Quản trị → Việc nội bộ**. Phạm vi việc được xem và ai được giao việc cho ai còn phụ thuộc quan hệ quản lý. Xem [Việc nội bộ](/usage/internal-work).

### Giao Dropship cho trưởng kho {#giao-dropship-cho-truong-kho}

Quyền **Giao hàng Dropship** tách khỏi quyền **Đơn hàng**. Chọn mẫu **Trưởng kho** để người đó chỉ làm vận đơn, không thấy tab theo dõi đơn trong CRM.

Khi tách quyền, ai đang có **Đơn hàng** được giữ đúng mức đó ở **Giao hàng Dropship**. Muốn chỉ trưởng kho tạo được vận đơn thì hạ mục này về **Xem** hoặc **Không** ở những người khác. Owner và Admin luôn có quyền này. Các mẫu Sales/CS vẫn kèm quyền này như trước, nên chỉnh lại sau khi chọn mẫu.

Kết quả việc giao cho trợ lý có tra vận đơn từ trước khi tách quyền vẫn theo quyền **Đơn hàng** cũ. Việc giao từ nay theo quyền **Giao hàng Dropship**.

## Phòng ban và cấp giao việc

Owner và Admin đổi cách xem ngay trên danh sách **Người dùng hệ thống**:

- **Cấp giao việc**: sơ đồ ai quản lý trực tiếp ai. Người chưa có quản lý và chưa quản lý ai nằm ở cuối sơ đồ.
- **Phòng ban**: mọi người xếp theo bộ phận.

Bấm vào một người để xem họ giao được việc cho ai: đường liền là cấp dưới trực tiếp, đường chấm là người được thêm riêng. Trên máy tính, kéo một người thả lên quản lý hoặc phòng ban mới, đọc câu mô tả ở chân sơ đồ rồi bấm **Lưu**. Chưa bấm **Lưu** thì chưa có gì thay đổi. Nút **Cấu hình giao việc** trên từng người sửa được chức vụ, bộ phận, quản lý trực tiếp và người được giao thêm.

**Bộ phận** cũng quyết định tài liệu Drive mà nhân viên được đọc, xem [Tài liệu từ Google Drive](./drive-knowledge.md).

## Các quyền AI do Owner cấp

| Quyền | Phạm vi |
|-------|---------|
| **AI Engines** | Sức khoẻ chatbot, prompt hệ thống, tích hợp ERP, cảnh báo đơn Cloudify, KiotViet, SePay MCP, cấu hình parser và Firecrawl. |
| **AI Agents** | Agent, bộ điều phối, gán kênh và công cụ của bot. Bật/tắt Agents AI và tạo hai agent đầu tiên cần vai trò Owner hoặc Admin, quyền Sửa AI Agents và quyền Xem AI Engines. Riêng tắt ở trang Tổng quan chỉ cần quyền Sửa AI Engines. |
| **Cấu hình AI** | Kết nối nhà cung cấp, [tình trạng nhà cung cấp](/usage/ai-settings#tinh-trang-nha-cung-cap) và dòng cảnh báo khi đang lỗi, model mặc định và model theo tác vụ, thứ tự dự phòng, model của flow và tuỳ chọn phân tích. |
| **Trợ lý cá nhân** | Xem [Trợ lý của tôi](./my-assistants.md). Quyền Sửa cho phép tự tạo trợ lý, giao việc và gửi tệp, có thể phát sinh chi phí AI. |
| **Đề xuất hôm nay** | Mỗi ngày AI xem app bằng đúng quyền của người đó rồi [đề xuất việc nên làm](/usage/work-suggestions) cho riêng họ. Sửa cho phép nhờ app làm và đánh dấu. Tin trong nhóm nội bộ chỉ được đọc khi có thêm Xem Hội thoại. Mỗi người được cấp là thêm một lượt AI xem, tính vào mức chi chung mỗi ngày. Owner và Admin luôn có và nhận chung một danh sách; cài đặt chỉ Owner, Admin làm được. |
| **Hỏi CQA qua Telegram** | Cần Sửa. Tự nối bot Telegram riêng để chat với [Hỏi CQA](./app-chat.md#telegram) theo đúng quyền của mình. Nội dung đi qua máy chủ Telegram. |
| **Train second brain** | Cần Sửa. Nhắn Hỏi CQA hoặc chatbot Zalo để thêm, sửa ghi chú trong [kho Google Drive](./drive-knowledge.md#train-bang-chat), kể cả [nạp từ file](./drive-knowledge.md#train-file). Bot chỉ ghi khi người đó xác nhận. |
| **Sales agent** | Agent và bộ điều phối bán hàng. Quyền **Nhiệm vụ bán hàng** tiếp tục dùng để vận hành nhiệm vụ. |

Owner quản lý khóa nhà cung cấp AI, thông tin kết nối Astra DB, Cloudify ERP, parser và Firecrawl. Cấu hình KiotViet, kết nối SePay MCP và sửa phạm vi ERP của bot theo nhóm CRM yêu cầu Owner hoặc Admin có quyền Sửa AI Engines.

Admin và Member hiện hữu cần được Owner cấp quyền trước khi vào các khu vực trên. Cấu hình đã lưu và các bot đang chạy tiếp tục được sử dụng. Quyền **Gợi ý sản phẩm** phục vụ riêng cho cấu hình và vận hành gợi ý.

## Liên kết Zalo đã từng dạy bot {#lien-ket-zalo-da-day-bot}

Khi bạn gắn một Zalo của nhân viên vào tài khoản khác mà Zalo đó từng dùng để dạy bot ghi nhớ cá nhân, app hỏi ai đang dùng Zalo này.

- **Vẫn là một người**: ghi nhớ đi theo tài khoản mới.
- **Đã đổi người dùng**: người mới bắt đầu với trí nhớ trống. Ghi nhớ cũ ở lại với người đã dạy và không hiện cho người mới, người có quyền **Cấu hình AI (ghi)** vẫn gỡ được ở [Trí nhớ AI](./agent-memory-permissions.md).

## Mật khẩu và nhật ký

Owner có thể đặt lại mật khẩu cho tài khoản thuộc một workspace. Admin có thể đặt lại mật khẩu cho Member cùng workspace chưa được cấp quyền AI. Người dùng tham gia nhiều workspace đổi mật khẩu từ hồ sơ của chính mình. Đổi hoặc đặt lại mật khẩu cũng ngắt các [kết nối AI bên ngoài](./mcp.md) của người đó.

Thay đổi quyền được ghi vào [Nhật ký hệ thống](/usage/activity-logs). Chỉ Owner có thể xóa nhật ký hệ thống hoặc [đặt lại dữ liệu công ty demo](/admin/demo-data).
