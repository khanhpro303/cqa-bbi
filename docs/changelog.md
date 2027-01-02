# Lịch sử cập nhật

## 03/01/2027 · Đề xuất hôm nay: AI tự xem cả app rồi đề xuất

- **Một AI xem chung cả app, không chia theo từng loại việc.** Trước đây AI chỉ đọc nhóm Zalo nội bộ được chọn. Nay mỗi ngày AI tự tra khiếu nại, hội thoại với khách, phiên chat, đơn, chiến dịch, tác vụ, chi phí, nhật ký hệ thống và các trang khác, rồi [đề xuất việc nên làm để nhân viên đỡ việc](/usage/work-suggestions), kèm đúng chỗ nó đã thấy.
- **Đúng quyền từng người.** Owner và Admin nhận chung một danh sách. Người được cấp quyền **Đề xuất hôm nay** có danh sách riêng, AI chỉ xem những gì người đó được xem. Quyền này không còn đòi thêm Xem Hội thoại; riêng tin trong nhóm nội bộ thì vẫn cần.
- **Không đọc** Zalo riêng của nhân viên, chat giữa đồng nghiệp hay nhóm Zalo chưa phân loại trong CRM. Đề xuất dựa vào điều khách viết có ghi **Có lời khách**.
- **Nhiều việc app làm thay được hơn**: ngoài giao việc nội bộ, đề xuất nêu được vài nút trên trang như đồng bộ kênh, sửa tác vụ, cập nhật vận đơn. Vẫn phải bấm xác nhận.
- **Công cụ đọc mới ở mọi kênh**: hỏi được nhật ký hệ thống (không có tên người) và phiên chat của khách ở Hỏi CQA, Telegram, nhắn riêng bot Zalo và MCP bên ngoài, theo quyền **Nhật ký** và **Hội thoại**.
- **Công ty đã bật từ trước**: nhóm, giờ và đề xuất giữ nguyên, AI vẫn chỉ đọc nhóm cho tới khi Owner hoặc Admin bấm **Cho AI xem cả app**. Người đã được cấp quyền nay có lượt xem riêng, nên tốn thêm một ít. Nơi chưa bật thì vẫn tắt.
- Chatbot trả lời khách không đổi.

## 03/01/2027 · Cách bot nhận tin chạy một kiểu ở mọi kênh

- **Bỏ thẻ Cách bot nhận tin** trong Agents AI › Kênh. Hai phần của nó nay luôn chạy cho cả nhân viên và khách: [gõ từ khóa kèm câu hỏi](/admin/chat-intake#tu-khoa-kem-cau-hoi) và [đọc đủ tin cũ](/admin/chat-intake#doc-du-tin-cu). Không còn mức Tắt hay Nhân viên.
- **Zalo OA để trống từ khóa mở phiên thì không cần từ khóa**, như Zalo cá nhân. Nơi nào chưa chọn **Mọi người** thì app điền sẵn từ khóa mặc định vào các OA còn để trống, nên bot không tự trả lời người lạ.
- Không đổi: [Nhường nhân viên vừa trả lời tay](/admin/chat-intake#nhuong-nhan-vien) vẫn bật riêng từng kênh, cách bot chạy trong nhóm, hồ sơ khách và tóm tắt phiên. Không có quyền mới.

## 03/01/2027 · Bot nhường nhân viên vừa trả lời tay

- **Trong chat riêng, nhân viên vừa gõ tay thì bot chờ 3 phút 30** cho nhân viên trả lời tiếp. Không ai trả lời thì bot trả lời hết các tin khách vừa gửi, nên không sót khách.
- **Zalo OA nay cũng dừng bot khi nhân viên trả lời**, cả lúc bot đang soạn. Trước đây chỉ Zalo cá nhân làm được.
- **Mặc định tắt, bật riêng từng kênh** ở [Cài đặt kênh › Chatbot & Session](/admin/chat-intake#nhuong-nhan-vien), kèm ô chỉnh số phút coi là “vừa trả lời” (mặc định 30).
- **Khách báo hàng lỗi thì vẫn luôn được ghi**, kể cả khi nhân viên đã trả lời. Chỉ lời xác nhận gửi khách là chờ.
- **Thông báo đơn do app gửi vào chat riêng trên Zalo cá nhân** không còn bị hiểu nhầm là nhân viên gõ tay, nên không làm bot bỏ câu đang soạn. Phần này chạy ngay, không cần bật.
- Không đổi: trong nhóm, khách gọi tên bot hoặc xin gặp nhân viên, Internbot, Telegram, Hỏi CQA. Không có quyền mới.

## 03/01/2027 · Bot đọc đủ tin cũ trước khi trả lời

- **Một mức chung cho chat riêng ở mọi kênh**: 20 tin gần nhất trong 24 giờ, mỗi tin tới 4.000 ký tự. Trước đây Zalo OA cắt còn 1.200 ký tự, Zalo cá nhân còn 500.
- **Mở lại phiên thì bot nhớ câu đang nói dở.** Bot hỏi màu, phiên đóng, khách gõ “chào bull, màu đen nha” thì bot làm tiếp đúng sản phẩm đó. Trước đây Zalo OA quên tin của phiên trước.
- **Bot đọc được tin nhân viên trả lời tay**, trên cả Zalo OA và Zalo cá nhân, và biết đó không phải lời mình.
- **Mặc định tắt.** Bật ở [Agents AI › Kênh › Cách bot nhận tin](/admin/chat-intake#doc-du-tin-cu): chọn **Nhân viên** trước, xem tiền AI tăng bao nhiêu rồi chọn **Mọi người**.
- Không đổi: đóng phiên là đóng hẳn, hồ sơ khách, tóm tắt phiên, quyền xem dữ liệu. Hỏi CQA và Telegram đã đọc ở mức này từ trước. Không có quyền mới.

## 02/01/2027 · Lỗi nhà cung cấp AI được báo rõ ngay trong app

- **[Tình trạng nhà cung cấp AI](/usage/ai-settings#tinh-trang-nha-cung-cap)** ở Cài đặt › Cấu hình AI: nhà cung cấp nào đang lỗi, vì sao, cần làm gì, lỗi từ lúc nào. Tính cả việc chạy nền. Khi có lỗi, người có quyền **Cấu hình AI** thấy một dòng báo trên mọi trang, trên điện thoại là biểu tượng ở thanh trên cùng.
- **[Phiên agent](/admin/agent-sessions), Hỏi CQA, Telegram và nút kiểm tra khóa** nói đúng lý do: hết hạn mức hoặc chưa kích hoạt thanh toán, sai khóa API, sai model, quá tải. Trước đây lỗi thanh toán bị ghi thành “Agent trả lời quá lâu”.
- **Lỗi cần người xử lý không còn bị gọi lại** nhiều lần: khách nhận câu xin lỗi hoặc được chuyển nhân viên sớm hơn.
- **[Model dự phòng cho agent](/usage/ai-settings#model-du-phong-agent)**: model của agent lỗi thì nhà cung cấp khác trả lời thay. Mặc định tắt.
- **[Tin báo nhân viên](/admin/staff-alerts)** có thêm lỗi của việc chạy nền, mỗi lỗi tối đa một tin mỗi 6 giờ.
- Khách không bao giờ thấy lý do lỗi. Không có quyền mới.

## 02/01/2027 · Mở phiên chat theo một luật chung cho mọi kênh Zalo

- **Gõ từ khóa kèm câu hỏi trong một tin**: “chào bull ơi, còn size L không” mở phiên và được trả lời luôn. Trước đây phải gửi đúng y “chào bull” rồi mới hỏi. Dùng cho chat riêng trên Zalo OA và Zalo cá nhân, cả nhân viên lẫn khách.
- **Mặc định tắt.** Bật ở [Agents AI › Kênh › Cách bot nhận tin](/admin/chat-intake): chọn **Nhân viên** trước, ổn rồi chọn **Mọi người**. Tắt là về như cũ từ tin nhắn tiếp theo.
- **Ô từ khóa mở để trống nay có một nghĩa**: khi chọn Mọi người, Zalo OA để trống cũng không cần từ khóa, như Zalo cá nhân. App điền sẵn từ khóa mặc định vào các Zalo OA đang để trống nên không kênh nào tự đổi cách trả lời.
- **Nhận cả chữ có dấu gõ kiểu tách rời** của vài bàn phím: nhìn đúng “chào bull” hay “tạm biệt” là bot nhận. Trước đây có máy gõ đúng mà bot không nhận. Phần này chạy ngay, không cần bật.
- Không đổi: kênh có từ khóa thì ai cũng phải gõ, từ khóa đóng, cách gọi bot trong nhóm, tóm tắt phiên và hồ sơ khách. Không có quyền mới.

## 02/01/2027 · Đề xuất hôm nay: AI đọc nhóm nội bộ và gợi ý việc nên làm

- **[Đề xuất hôm nay](/usage/work-suggestions) nằm ngay trong Hỏi CQA**: mỗi ngày AI đọc tin mới trong các nhóm Zalo nội bộ được chọn, kể cả thẻ nhắc hẹn của Zalo, rồi gợi ý việc nên làm kèm tin gốc, ví dụ giao việc theo một nhắc hẹn chưa ai nhận.
- **Bấm một đề xuất là Hỏi CQA soạn sẵn thẻ giao việc**; bạn xác nhận thì app mới làm. Không cần thì bỏ qua, AI rút kinh nghiệm. Việc app chưa làm thay được thì đề xuất nói rõ.
- **Mặc định tắt.** Owner hoặc Admin chọn nhóm, giờ đọc và mức chi mỗi ngày ở **⋮ → Đề xuất hôm nay**. Chỉ chọn được nhóm toàn nhân viên đã liên kết. AI không đọc chat với khách và Zalo riêng của nhân viên.
- **Quyền mới Đề xuất hôm nay**: Owner và Admin có sẵn, người khác do Owner cấp và chỉ thấy đề xuất từ nhóm mình là thành viên.
- Hỏi được ở Telegram và nhắn riêng bot Zalo; [MCP bên ngoài](/admin/mcp) chỉ xem. Cách các bot trả lời khách và nhóm không đổi.

## 02/01/2027 · Nhắc hẹn Zalo hiện đủ tên việc và giờ

- **Thẻ Nhắc hẹn trong [Tin nhắn](/usage/messages#doc-mot-hoi-thoai)** nay hiện việc cần nhắc và giờ hẹn. Trước đây chỉ hiện giờ. Danh sách hội thoại, tin trích dẫn và nút **Tải hội thoại** cũng vậy, trên cả web và điện thoại.
- **Dòng Zalo tự ghi trong nhóm** (tạo, xóa nhắc hẹn, ghim tin...) hiện đúng câu Zalo viết. Trước đây có dòng hiện ra mã thô. Khung tin nhắn trong kết quả tác vụ QC cũng đọc như vậy.
- Áp dụng cho cả tin đã lưu từ trước. Bot và AI đọc tin như cũ. Không có quyền mới.

## 01/01/2027 · Trích dẫn một tin rồi nhờ bot gửi nguyên văn tin đó

- **Trích dẫn tin trong chat riêng với bot Zalo rồi nhắn “16h10 gửi tin này cho Lê Tuấn Anh”**: app [lấy đủ tin gốc và gửi nguyên văn](/admin/dong-nghiep#nho-gui-tin), bot không chép lại. Trước đây bot chỉ thấy 500 ký tự đầu của tin dài nên hỏi lại nội dung.
- Tin gốc dài quá một tin Zalo thì phần duyệt hiện đoạn đầu, đoạn cuối và số ký tự; khi gửi vẫn đủ. Cùng một tin gửi cho vài người thì duyệt được trong một lượt. Đổi giờ và hủy tin hẹn dài cũng làm được trong Zalo.
- **[Hỏi CQA](/admin/app-chat#hen-gio-gui-khach) và Telegram cũng vậy**: “gửi câu trên cho anh Huy”, hoặc trả lời, chuyển tiếp một tin trên Telegram rồi nhờ gửi.
- **Bot đọc đủ tin nhân viên trích dẫn** trong chat riêng, nên nhờ soạn mail, báo nhóm, giao việc hay ghi chú theo “tin này” không còn thiếu phần sau. Telegram đọc đủ tin được trả lời, trước đây 600 ký tự.
- Không gửi tiếp được ảnh, file, tin đã thu hồi, tin có mã hay mật khẩu: bot nói rõ lý do. Tin Zalo OA gửi đi nay được lưu đúng xuống dòng như lúc gửi. Cách bot trả lời khách và nhóm không đổi, không có quyền mới.

## 01/01/2027 · Phiên agent có tên ngắn theo chủ đề

- **Mỗi phiên trong [Phiên agent](/admin/agent-sessions#ten-phien)** nay hiện tên ngắn do AI đặt, ví dụ **Tồn kho FF800 size L**, thay cho dòng đầu của tin nhắn. Tin nối tiếp như “còn màu đen không” được đặt tên theo phiên liền trước.
- Có ở mọi nguồn: Zalo OA, Zalo cá nhân, Internbot, console thử, việc giao và việc trình duyệt. Việc giao đã có tên thì dùng đúng tên đó. Trước đây phiên việc giao hiện mã việc.
- **Ô tìm kiếm** tìm được cả trong tên và trong lời người nhắn. **Xóa theo bộ lọc** lọc giống vậy.
- Dùng chung model **Đặt tên** với cuộc chat, việc nội bộ và khiếu nại, mỗi phiên thêm một lần gọi model ngắn. Sửa cách đặt tên ở AI Engines, mục **Đặt tên phiên agent**.
- Bot trả lời không đổi và không chậm đi. Phiên cũ giữ tên cũ. Không có quyền mới.

## 01/01/2027 · Nhờ bot Zalo làm việc trong ứng dụng như Hỏi CQA

- **Nhắn riêng bot Zalo** để [tìm và thao tác trên các trang](/admin/dong-nghiep#nho-lam-tren-app) (chiến dịch, nhóm, khách, kênh, tác vụ, khiếu nại, tài liệu...) và giao việc cho agent của công ty. Trước đây chỉ làm được ở Hỏi CQA.
- App hiện từng thay đổi để bạn đọc; đồng ý ở tin nhắn sau thì bot mới làm. Quyền giữ nguyên như trên từng trang, không có quyền mới và không cần tick công cụ.
- **Xóa và gửi hàng loạt** vẫn chỉ làm trong ứng dụng. Kết quả việc giao cho agent báo ở Hỏi CQA.
- Việc bot chưa làm được thì bot được dặn nói rõ và chỉ chỗ làm, không đổi sang giao việc nội bộ.

## 01/01/2027 · Nhờ bot Zalo gửi và hẹn tin cho từng người

- **Nhắn riêng bot Zalo**, ví dụ “10h30 gửi tin này cho Lê Tuấn Anh”, bot nay [soạn tin và hẹn gửi](/admin/dong-nghiep#nho-gui-tin) như Hỏi CQA. Trước đây bot hiểu nhầm thành giao việc nội bộ và chỉ tìm trong danh sách nhân viên.
- Bot hiện nguyên văn tin, nơi nhận và giờ gửi; bạn đồng ý ở tin nhắn sau thì tin mới đi. Đổi giờ và hủy tin đã hẹn cũng nhắn ở đó.
- Có ở Zalo OA, Chatbot Zalo cá nhân và Internbot, với mọi agent Nhân viên, không cần tick công cụ. Không có quyền mới: ai được trả lời khách ở trang Tin nhắn thì nhờ bot gửi được, Zalo công ty vẫn cần **Nhắn bằng Zalo công ty**.

## 01/01/2027 · Token Pancake sai được báo ngay khi lưu

- **[Lưu Page access token của Fanpage](/usage/pancake)** nay thử với Pancake trước. Token sai thì báo lỗi ngay dưới ô nhập và token cũ vẫn giữ nguyên. Trước đây token nào cũng báo đã lưu, tới lúc trả lời khách mới biết hỏng. Instagram và Shopee vốn đã thử khi lưu.
- **Câu báo chưa gửi được chỉ đúng chỗ cần sửa**: Messenger là **Chất lượng CSKH › Phân loại › Pancake**, Instagram và Shopee là cài đặt kênh ở trang **Kênh chat**. Tin báo của agent và tin hẹn giờ cũng ghi như vậy.
- Fanpage đã lưu token sai từ trước cần Owner lưu lại. Bot trả lời khách không đổi. Không có quyền mới.

## 01/01/2027 · Mở hội thoại nguồn từ bảng Kanban việc nội bộ

- **Nút [Mở hội thoại nguồn](/usage/internal-work)** trong chi tiết việc nay bấm được cả khi mở việc từ bảng Kanban. Trước đây chỉ bấm được khi mở từ **Danh sách**.
- Người không có quyền xem Tin nhắn không còn thấy nút này trên bảng Kanban, giống bên Danh sách. Không có quyền mới.

## 01/01/2027 · AI tự đặt hạn cho việc nội bộ

- **Việc không ai nói hạn vẫn có hạn**: AI chọn mức gấp, hệ thống tính giờ theo [lịch làm việc](/usage/general-settings#lich-lam-viec). Áp dụng cho việc bot ghi từ chat, việc giao qua Đồng nghiệp, Hỏi CQA, Telegram và nút **Gợi ý hạn** ở form Tạo việc. Hạn có nhãn **AI đề xuất** kèm lý do.
- **[Đổi hạn sau khi tạo](/usage/internal-work#han-ai-de-xuat)** ngay trên thẻ, trong chi tiết việc hoặc nhắn qua chat. Lịch nhắc và tin báo tới hạn dời theo. Hạn nhân viên đã sửa thì AI không đổi lại.
- **[Nhắc hạn việc bot ghi từ chat](/admin/staff-alerts#nhac-han-viec)**: trước 30 phút, đúng hạn, rồi tối đa 3 đầu ngày làm việc, chỉ trong giờ làm việc.
- **Mặc định tắt**. Bật ở từng kênh: **Việc nội bộ → AI tự đặt hạn cho việc nội bộ**. Sửa thời lượng từng mức ở **Công ty → Lịch làm việc**. Riêng đổi hạn bằng tay dùng được ngay, không cần bật.
- Đơn vị đã sửa prompt hay mô tả công cụ việc nội bộ thì bản đang dùng giữ nguyên. Mở AI Engines để xem phần mặc định vừa đổi.
- Bot trả lời khách không đổi, khách không thấy hạn nội bộ. Không có quyền mới.

## 01/01/2027 · Tin bot gửi qua Zalo không còn dấu `**`

- **Tin AI viết gửi qua Zalo OA và Zalo cá nhân** (trả lời khách và nhân viên, chào hàng, đối soát, báo việc) nay là chữ thường: bỏ dấu in đậm, in nghiêng, tiêu đề, bảng và khung code mà Zalo không hiển thị được. Nội dung, giá, mã hàng và đường dẫn giữ nguyên.
- Chat trong app, Telegram và các kênh khác không đổi. Tóm tắt đơn, thư nháp và ghi chú nháp chờ duyệt vẫn giữ đúng từng chữ.

## 01/01/2027 · Bot không còn chào tạm biệt khi bạn vừa nhắn tiếp

- **Nhắn sát giờ đóng phiên vẫn được trả lời**: bot thường chờ tối đa 7 phút để gom đủ các tin bạn gửi liên tiếp rồi mới trả lời một lần. Trước đây phiên có thể đóng ngay trong lúc chờ, bot chào tạm biệt và bỏ qua câu hỏi. Nay phiên được giữ cho tới khi bot trả lời xong.
- **Thời gian đóng phiên tính từ lúc bot xử lý xong tin cuối**, không phải từ lúc tin đến. Việc bot làm lâu không còn bị đóng phiên giữa chừng. Tin bot chỉ ghi nhận, như báo chuyển khoản, báo hàng lỗi hay trả lời về công việc, cũng tính là bạn vừa nhắn.
- Áp dụng cho Zalo OA (tin chữ, ảnh, file, video, cả khách chưa định danh), Zalo cá nhân và Internbot, trong chat riêng và trong nhóm.
- **Trong nhóm Zalo cá nhân**, một người đang nhắn không làm mất lời tạm biệt gửi cho người khác.
- Im lặng đủ thời gian thì phiên vẫn đóng và chào như cũ. Từ khóa đóng phiên và chuyển nhân viên không đổi. Không có quyền mới, không cần cài đặt lại.

## 01/01/2027 · Đối chiếu việc trùng ngay trên thẻ, module Quản trị

- **[Mã việc có thể trùng](/usage/internal-work)** nay bấm được. Rê chuột để xem nhanh việc kia, bấm để mở. Trên điện thoại thì chạm vào mã rồi bấm **Mở việc này**. Có ở cả thẻ trên bảng Kanban và trong chi tiết việc.
- **Tag hiện kèm ảnh đại diện** trong **Yêu cầu gốc** và **Nhật ký xử lý** của việc nội bộ và khiếu nại từ nhóm Zalo cá nhân, giống trang [Tin nhắn](/usage/messages).
- **Insights khách đổi tên thành [Quản trị](/usage/customer-insights)**. Các tab, đường dẫn và quyền giữ nguyên.
- Bot trả lời khách không đổi.

## 31/12/2026 · Trí nhớ AI giữ đúng lời dặn ở mọi kênh

- **Lời dặn chặn được nhiều loại tin tự động hơn**: ngoài chiến dịch, [lời chào hàng trước, đối soát định kỳ, chăm sóc sau đơn, phí dropship và nhắc nợ khi khách xác nhận đơn](/admin/agent-memory-permissions#ai-da-chan) cũng hỏi AI trước khi gửi. Báo đơn, giao hàng, vận đơn vẫn gửi như cũ.
- **Nhận đúng khách khi mã có kèm tên**: “S084 - Chợ Bảo Hộ” được hiểu là khách S084. Trước đây lời dặn cho khách này bị bỏ qua. Tin chào hàng và thư đối soát do AI viết cũng đọc được hồ sơ của khách này.
- **Khách bị giữ không mất lượt**: chiến dịch lịch một lần và lượt đối soát hiện [AI đang giữ … khách · Gửi lại](/usage/campaigns#ai-dang-giu) để bạn quyết. Vận đơn dropship có nút **Vẫn gửi VietQR**.
- **Báo ngay khi lời dặn chưa có tác dụng**: mã khách sai dạng, hoặc bạn không phụ trách khách đó trên CRM.
- **Hỏi CQA nhớ như trên Zalo**: đọc hội thoại, khiếu nại, việc của khách nào thì được nhắc điều đã dạy về khách đó. Tìm ghi nhớ không cần gõ dấu.
- **[Internbot](/admin/dong-nghiep#internbot)**: nhân viên đã liên kết nhắn riêng dạy, hỏi lại và bỏ ghi nhớ được.
- **Sửa ghi nhớ qua chat giữ nguyên phạm vi cũ**. Quy định công ty không còn vô tình thành ghi nhớ cá nhân.
- **Đổi người dùng một Zalo** thì người mới không thấy ghi nhớ của người cũ. App [hỏi lại khi chưa rõ](/admin/users#lien-ket-zalo-da-day-bot).
- Bot trả lời khách không đổi. Không có quyền mới.

## 31/12/2026 · Bot báo đúng trạng thái thẻ khi nhân viên nói đã xong

- Nhân viên trả lời tin việc bằng «Đã xong» thì bot phải cập nhật thẻ rồi mới được nói việc đã đóng. Trước đây bot có lúc nhầm lời nhắn «Đã xong» với trạng thái **Đã xong** nên bỏ qua bước cập nhật.
- Lượt nào thẻ chưa đổi thì câu trả lời kèm [trạng thái thật của thẻ](/admin/dong-nghiep#trang-thai-that), áp dụng cho Zalo OA, Zalo cá nhân và nhóm nội bộ.
- Đơn vị đã sửa prompt **Đồng nghiệp: nhân viên trả lời tin về một việc** hoặc **Đồng nghiệp: nhân viên báo tiến độ trong nhóm nội bộ** thì bản đang dùng giữ nguyên. Mở AI Engines để xem phần mặc định vừa đổi và chọn.

## 31/12/2026 · Hẹn giờ gửi tin cho khách từ Hỏi CQA

- Nhắn [Hỏi CQA](/admin/app-chat#hen-gio-gui-khach) “9h sáng mai gửi tin chào anh Huy”, bấm xác nhận một lần, đến giờ ứng dụng tự gửi đúng nguyên văn. Dùng được cả ở Hỏi CQA trên Telegram.
- **Thẻ gửi tin luôn ghi rõ giờ đi**: **Gửi lúc 09:00 dd/mm/yyyy** hoặc **Ngay khi bạn xác nhận**. Trước đây nêu giờ thì trợ lý bỏ qua và tin đi ngay.
- Tin đang hẹn hiện trong hội thoại ở trang [Tin nhắn](/usage/messages#tra-loi-khach), kèm nút **Hủy** cho người hẹn. Đổi giờ, đổi nội dung hay hủy cũng nhắn được cho Hỏi CQA.
- Tin hẹn không gửi được thì báo lý do trong hội thoại và trong cuộc chat đã hẹn. Trễ quá 10 phút thì không gửi nữa.
- Quyền gửi tin không đổi. Tin gửi ngay và tin agent soạn chờ duyệt vẫn chạy như trước.

## 31/12/2026 · Nói thay vì gõ với Hỏi CQA

- **[Nút micro trong Hỏi CQA](/admin/app-chat#noi-voi-tro-ly)**: nói tiếng Việt, tối đa 2 phút mỗi lần. Lời nói thành chữ trong ô soạn tin để bạn đọc lại rồi tự gửi. Dùng được trên máy tính, điện thoại và trong luồng cạnh hội thoại khách.
- **[Tin thoại trên Telegram](/admin/app-chat#telegram)**: bot riêng của bạn nhắn lại câu nghe được rồi trả lời. Trước đây bot báo không đọc được.
- Máy chủ của công ty tự chép lời nói, không gửi ra ngoài, không lưu đoạn ghi âm và không tốn chi phí AI.
- Tên hãng và mã hàng như LS2, KiotViet hay bị chép sai, nên đọc lại trước khi gửi.
- Bot trả lời khách, tin thoại của khách trên Zalo và ô trả lời khách không đổi.

## 31/12/2026 · Bot và báo cáo không còn nhầm nhân viên với khách

**Số liệu thay đổi:** Trang chủ, Báo cáo vận hành, tác vụ chấm hội thoại và danh sách chờ trả lời nay chỉ tính chat với khách. Số mới thường **thấp hơn** số trước ngày cập nhật, không phải do ít khách hơn. Báo cáo đã lưu không tự tính lại.

- **[Trang chủ](/usage/dashboard)** và câu trả lời của bot về [số liệu trong app](/admin/app-read): không tính chat của nhân viên với bot và nhóm nội bộ.
- **[Báo cáo vận hành](/usage/ops-reports#doc-bao-cao-zalo)**: trong nhóm khách, tin của nhân viên tính là tin nhân viên. Khiếu nại và đơn nhân viên ghi hộ khách vẫn có. Một cuộc chat trên Zalo cá nhân có phiên bot hoặc khiếu nại không còn bị liệt kê thành hai dòng, và nhóm có tên, mã khách theo CRM.
- **Tác vụ chấm hội thoại**: không chấm chat nội bộ, và đọc đúng tin nào là của nhân viên. Kết quả đã chấm trước đây vẫn giữ.
- **[Nhật ký chi phí](/usage/cost-logs)**: gộp đúng về từng nhân viên, kể cả khi họ nhắn từ Zalo đã liên kết trên từng bot hoặc Zalo riêng.
- **[Zalo riêng của nhân viên](/usage/personal-zalo#zalo-nay-cua-ai)**: bot trên Zalo cá nhân tự nhận ra, trong nhóm lẫn chat riêng, và áp dụng đúng quyền của nhân viên đó. Trước đây bot xem họ là khách của nhóm hoặc người lạ.
- **Người vừa là nhân viên vừa là khách đã duyệt** trên Zalo OA: khi nhắn với vai nhân viên, bot không còn lấy tên và mã khách của họ. Nhân viên có phạm vi ERP "của mình" vì vậy không còn xem được dữ liệu qua mã khách riêng.
- **Nhân viên gọi bot trong nhóm khách**: lời, ảnh và video của họ không còn được ghi là của khách, không bị chọn làm ảnh khiếu nại của khách. Nhãn ảnh trong khiếu nại và việc nội bộ đổi thành tên trung tính.
- **Gán vận đơn qua Zalo**: ghi đúng tên người gán, kể cả khi họ chưa có tài khoản CQA. Các dòng cũ vẫn ghi là AI.
- **Khung mới [Chưa liên kết trên bot này](/usage/personal-zalo#nhan-vien-chua-lien-ket)** ở tab **Nhân viên và khách** cho biết ai còn bị bot xem là người lạ. Bấm tên để liên kết.
- **[Internbot](/admin/dong-nghiep#internbot)**: nhân viên nhắn riêng tra được việc và báo tiến độ, **ghi thật** vào Việc nội bộ. Lời dặn cho bot viết riêng cho đồng nghiệp, không còn như soạn cho khách. Giao việc mới, đơn hàng và khiếu nại không đổi.
- **[Gửi mail cho khách](/admin/customer-email) qua Internbot** chạy lại trên kênh đang bật ghi khiếu nại. Trước đây bị từ chối nhầm.

## 31/12/2026 · Gỡ Langflow khỏi giao diện, chuyển agent bằng một nút

- [Agents AI](/admin/agents#chuyen-agent-khoi-langflow) có thẻ liệt kê agent còn chạy Langflow, gợi ý model cho từng agent và chuyển từng agent hoặc tất cả. App gọi thử model trước; model không trả lời thì agent giữ nguyên.
- **Không agent nào tự chuyển khi cập nhật.** Agent còn chạy Langflow vẫn trả lời như cũ cho tới khi quản trị viên bấm chuyển.
- Prompt, công cụ, kênh, Bộ điều phối và quyền trình duyệt giữ nguyên khi chuyển. Agent phục vụ nhân viên chuyển xong thì nhận được việc ở tab [Giao việc](/admin/agent-tasks).
- Cửa sổ sửa agent còn một mục **[Model AI](/admin/agents#cua-so-cau-hinh-agent)** để chọn nhà cung cấp và model, không còn lựa chọn Langflow.
- Bỏ các ô cấu hình Langflow ở AI Engines, Model tác vụ và cửa sổ sửa kênh. [AI Engines](/usage/ai-engines) mở vào **Sức khoẻ chatbot**.
- Bật Agents AI lần đầu mà nhà cung cấp mặc định chưa có khóa API thì app báo còn thiếu gì, thay vì bật xong bot vẫn im lặng.
- Người vận hành máy chủ: hướng dẫn [chuyển sang native](/admin/langflow-to-native) có thêm phần gỡ Langflow khỏi máy chủ.

## 31/12/2026 · Giao diện mới cho Phiên agent

- [Agents AI → Phiên agent](/admin/agent-sessions#man-hinh) chia hai cột kín màn hình: danh sách bên trái, nội dung phiên bên phải, mỗi bên cuộn riêng.
- **Danh sách có ảnh**: phiên trong nhóm hiện ảnh nhóm, phiên nhắn riêng hiện ảnh người yêu cầu, kèm logo kênh. Phiên xếp theo ngày, kéo gần hết thì tự tải tiếp.
- **Lời gọi công cụ liền nhau gom thành một dòng**, bấm vào để xem từng lời gọi. Phiên đang chạy tự chạy theo bước mới nhất, kéo lên đọc lại thì đứng yên.
- Kế hoạch và nút **Duyệt và chạy** của tác vụ trình duyệt nằm cố định ở dưới, không bị trôi khi đọc.
- Trên điện thoại, phiên mở thành một màn hình riêng; quay lại thì danh sách ở đúng chỗ cũ.
- Quyền xem, dữ liệu đã lưu và cách chatbot trả lời không đổi.

## 31/12/2026 · Việc nội bộ ít thẻ trùng hơn

- Nhân viên hoặc khách trích dẫn một tin đã có thẻ việc rồi nói tiếp chuyện đó thì bot [ghi chú vào thẻ cũ](/admin/staff-alerts#tin-noi-tiep), không tạo thẻ mới chỉ vì AI chép lệch một chữ.
- AI đọc được cả tin được trích dẫn và vài tin gần đó, trên nhóm Zalo OA, Zalo cá nhân và Internbot.
- Không trích dẫn mà AI đọc hiểu và chắc là chuyện của một việc đang mở thì cũng ghi vào thẻ đó. Nhân viên trao đổi với nhau thì không phát sinh tin báo.
- Không chắc là việc cũ thì bot vẫn tạo thẻ và ghi **Có thể trùng với #mã việc** ở đầu phần chi tiết, nên không sót việc.
- Quyền, người nhận tin báo và cách chatbot trả lời không đổi.

## 31/12/2026 · Tin báo lỗi dễ hiểu hơn

- [Tin báo AI gặp trục trặc và tác vụ chạy lỗi](/admin/staff-alerts#tin-bao-loi) ghi **nguyên nhân**, **việc cần làm** và một **mã ngắn cho kỹ thuật**, thay cho nguyên văn lỗi tiếng Anh.
- Tin báo chiến dịch gửi lỗi, tin chủ nhóm chưa nhận được, bot chưa mở lời được và trợ lý riêng chưa làm được việc, cùng phần lưu ý của báo cáo vận hành và báo cáo gửi đối soát, ghi lý do bằng lời thường.
- Tin kết quả đánh giá chat ghi **Nghiêm trọng**, **Cần cải thiện** thay cho mã.
- Ai nhận tin, khi nào gửi và cách bot trả lời không đổi.

## 30/12/2026 · Agent mới chạy thẳng AI, không cần Langflow

- **Agent mới** và hai trợ lý tạo sẵn khi bật [Agents AI](/admin/agents) lần đầu chạy native bằng model mặc định của công ty. Công ty chưa lưu khóa AI mà có flow Langflow thì vẫn bắt đầu ở Langflow.
- **Agent đang có không đổi**: cách chạy, prompt, công cụ và quyền giữ nguyên.
- Thẻ **Sức khoẻ AI chatbot Zalo** ở [AI Engines](/usage/ai-engines) kiểm tra theo cách agent của từng kênh đang chạy. Kênh chỉ có agent native không còn báo lỗi Langflow. Agent có flow riêng thì kiểm tra đúng flow đó. Thiếu khóa của nhà cung cấp thì báo rõ thiếu khóa nào.
- Trên Zalo OA, agent native trả lời lâu hơn 90 giây không còn bị tin kế tiếp của cùng người chạy chồng lên.
- Có hướng dẫn [chuyển từng agent từ Langflow sang native](/admin/langflow-to-native) và cách quay lại.

## 30/12/2026 · Cửa sổ Agent AI mới, agent không còn thiếu công cụ

- **[Cửa sổ tạo và sửa agent](/admin/agents#cua-so-cau-hinh-agent)** chia thành từng mục có danh mục bên trái, trên điện thoại là một ô chọn. Có tên mục còn lỗi hay chưa lưu.
- **Danh sách công cụ thu gọn theo nhóm**, ở cả agent và [trợ lý riêng](/admin/my-assistants): mỗi nhóm một dòng ghi số công cụ đang chọn, bấm vào mới mở. Cửa sổ agent có thêm ô tìm và bộ lọc đang chọn.
- Agent của công ty chọn được thêm công cụ mà trước đây chỉ trợ lý riêng có: soạn đơn hàng, soạn khiếu nại, soạn tin cho khách, tìm trên web. Các công cụ này chỉ chạy khi [làm việc được giao](/admin/agent-tasks#tool), theo quyền của người giao, và bản nháp vẫn chờ người giao duyệt.
- **Tìm trong kho Google Drive** cũng chạy khi agent của công ty làm việc được giao, trong đúng phần người giao được đọc.
- Khi làm việc được giao, agent và trợ lý riêng dùng thêm được: khuyến mãi B2B, tài khoản nhận tiền, soạn vận đơn, soạn nhắc nợ. Gợi ý sản phẩm và lịch sử mua của khách cần người giao là chủ hoặc quản trị viên.
- [Phiên agent](/admin/agent-sessions) của việc giao theo đúng quyền xem của việc đó: admin không có quyền với dữ liệu mà agent đã đọc thì không thấy phiên.
- Mọi việc được giao đọc được [số liệu các trang trong app](/admin/app-read) mà người giao được xem.
- Công cụ tự có được liệt kê trong cửa sổ, kèm lúc nào agent có. Đặt được chi phí tối đa một việc cho từng agent.
- Công tắc web của trợ lý riêng ở thẻ Firecrawl nay tính cả agent của công ty có chọn **Tìm trên web**.
- Giao việc cạnh một hội thoại cho agent có **Tìm trên web** thì Hỏi CQA chỉ gắn hội thoại khi việc cần, như với trợ lý riêng, vì việc gắn hội thoại khách không ra web được.
- Agent đang có không tự nhận thêm công cụ phải chọn. Chatbot trả lời khách và nhân viên trên Zalo không đổi.

## 30/12/2026 · Giao diện mới cho Bộ điều phối

- Thẻ ở [Agents AI → Bộ điều phối](/admin/agents) vẽ đường nối từ người nhắn tới agent trả lời. Nhiều agent cùng phục vụ một người nhắn thì thẻ ghi rõ bộ chọn theo nội dung tin và ai trả lời khi tin chưa rõ. Chỗ bot im lặng hiện màu hổ phách.
- Cửa sổ sửa chia thành **Chung**, **Agent** và **Cách chọn agent** thay cho một trang cuộn dài. Bộ bán hàng có **Người phụ trách** và **Hồ sơ khách**.
- Kéo bằng chuột để đổi thứ tự agent; nút mũi tên vẫn còn.
- Cạnh nút **Lưu** ghi phần nào chưa lưu. Lỗi khi lưu mở đúng phần cần sửa.
- Áp dụng cả máy tính lẫn điện thoại, nền sáng và nền tối. Cách bot chọn agent, dữ liệu đã lưu và quyền không đổi.

## 30/12/2026 · Bot nội bộ trên Zalo tra được second brain

- Agent nội bộ có thêm công cụ **Tìm trong kho Google Drive**. Tick một lần ở [Agents AI](/admin/drive-knowledge#hoi-tren-zalo), nhân viên nhắn riêng cho bot trên Zalo OA, Zalo cá nhân hoặc Internbot là hỏi được kho ghi chú như ở Hỏi CQA.
- **Chỉ nhân viên đã xác minh, chỉ trong chat riêng, chỉ ghi chú mở cho mọi nhân viên.** Khách, người chưa xác minh và nhóm Zalo không dùng được. Bot trả lời khách không đổi.
- [Tin báo cần người hỗ trợ](/admin/staff-alerts#ten-nguoi-nhan) ghi đúng người nhắn: nhân viên thì ghi **Nhân viên: tên**, khách đã xác minh thì ghi tên khách, trên mọi kênh Zalo. **Khách: (chưa xác minh)** chỉ còn dành cho người app thật sự chưa biết.
- [Phiên agent](/admin/agent-sessions) hiện ảnh Zalo của người yêu cầu, trên máy tính và điện thoại.

## 30/12/2026 · Hướng dẫn cho người dùng mới khớp với app hiện tại

- [Hướng dẫn lần đầu đăng nhập](/usage/new-user-guide) có phần cho mọi trang trên menu, thêm AI Engines, Gợi ý sản phẩm, Nhật ký hệ thống, Lịch sử thông báo và Kết nối MCP. Người mới vẫn chỉ xem tối đa năm phần chính.
- Mỗi bước chỉ nói điều người xem làm được: gõ **@** để giao agent, bật **Agents AI**, tab Google Drive theo đúng quyền.
- Thêm Instagram, Shopee, Nhật ký thu chi, trả lời tin việc trên Zalo, Hỏi CQA qua Telegram và train second brain. Tên nhà cung cấp trong hướng dẫn có logo đi kèm.
- Dải **[Thiết lập công ty](/guide/initial-setup)** mở đúng trang của từng bước, chỉ hiện bước mình làm được và có bản tiếng Anh. Bước **Lưu khóa AI** có dấu tích cả khi khóa đầu tiên là Claude.
- Quyền, chatbot và dữ liệu không đổi. Ai đã xem hướng dẫn thì không bị mở lại.

## 30/12/2026 · Bảng tag quyền tự chép sang second brain

- Thêm, sửa hoặc bỏ tag ở **Ai được đọc** thì app [tự chép bảng tag vào `MEMORY.md`](/admin/drive-knowledge#chep-bang-tag), không phải sửa hai nơi. Phần khác của file giữ nguyên.
- Mỗi tag có thêm ô **Dùng cho**, giúp người và bot chọn đúng tag. Chữ đang có trong bảng cũ được giữ lại.
- Tag `cho-duyet` không chia quyền được nữa. Nơi nào đã lỡ chia thì app cảnh báo để bỏ.
- Cần tài khoản dịch vụ là **Người chỉnh sửa** của thư mục. Chưa chép được thì quyền trong app vẫn có hiệu lực, và app ghi rõ lý do.

## 30/12/2026 · Danh sách phòng ban không còn mất khi MEMORY.md sai định dạng

- Phần đầu file `MEMORY.md` trên Google Drive bị viết sai thì ô **Bộ phận** ở **Cấu hình giao việc** vẫn cho chọn từ [danh sách đọc được gần nhất](/admin/drive-knowledge), kèm cảnh báo để sửa file. Trước đây ô này lặng lẽ chuyển sang gõ tay.
- Chưa đọc được danh sách nào thì ô vẫn gõ tay, kèm cảnh báo.
- Quyền đọc tài liệu Drive và chatbot không đổi.

## 30/12/2026 · Quyền riêng cho Giao hàng Dropship

- **[Giao hàng Dropship](/admin/users#giao-dropship-cho-truong-kho)** là một quyền riêng trong bảng phân quyền, có mức Xem và Sửa, không còn đi chung với **Đơn hàng**.
- Thêm mẫu **Trưởng kho**: chỉ làm vận đơn.
- Ai đang có quyền Đơn hàng được giữ đúng mức đó ở Dropship. Muốn thu lại của ai thì chỉnh trong **Người dùng → Phân quyền**.
- Hỏi CQA và trợ lý cá nhân tra, soạn và gán vận đơn theo quyền mới. Bot Zalo không đổi.
- Áp dụng cả máy tính lẫn điện thoại.

## 30/12/2026 · Báo tiến độ việc ngay trong nhóm nội bộ

- Nhân viên trích dẫn tin việc của bot, hoặc gọi bot kèm mã việc, ngay trong nhóm nội bộ: bot [cập nhật đúng việc](/admin/dong-nghiep#trong-nhom) và nhắn lại trạng thái. Có trên Zalo OA và Zalo cá nhân.
- **Mặc định tắt.** Chủ đơn vị hoặc quản trị viên bật từng nhóm ở **CRM → Sửa nhóm**, trên máy tính, điện thoại hoặc qua Hỏi CQA. Nhóm khách không bật được.
- Chỉ người phụ trách, người giao, quản lý trực tiếp, chủ đơn vị và quản trị viên được ghi. Người khác báo hộ thì bot nói rõ ai phụ trách.
- Trong nhóm bot chỉ thấy việc của nhóm đó. Giao việc mới, hủy, mở lại, đổi lịch nhắc vẫn làm ở chat riêng, app hoặc web.
- Tin nhắc trong nhóm đã bật ghi «trả lời (trích dẫn) ngay tin này». Nhóm chưa bật và nhóm khách giữ nguyên như cũ.

## 30/12/2026 · Trả lời tin giao việc, tin nhắc việc là bảng việc đổi ngay

- Nhân viên trích dẫn (Trả lời) tin giao việc, tin nhắc hoặc tin báo việc trong chat riêng với bot rồi nhắn «xong rồi»: bot [cập nhật đúng việc đó](/admin/staff-alerts#tra-loi-tin-bao-viec) và nhắn lại trạng thái. Không cần từ khóa, không cần mã việc, kể cả khi có nhiều việc đang mở. Có trên Zalo cá nhân và Zalo OA.
- Cần kênh có agent [Đồng nghiệp](/admin/dong-nghiep). Kênh không có thì nội dung vẫn được ghi chú vào việc như trước.
- Tin giao việc và tin nhắc gửi riêng nay ghi «trả lời (trích dẫn) ngay tin này». Đơn vị đã tự sửa mẫu tin thì giữ mẫu của mình.
- Chỉ áp dụng cho tin gửi từ khi cập nhật. Quyền trên việc và cách bot trả lời khách không đổi.

## 30/12/2026 · Báo tiến độ việc bot tự ghi ngay trong chat

- Hỏi bot «tôi có việc gì» thì thấy cả việc được giao lẫn [việc bot tự ghi từ chat](/usage/internal-work#viec-do-bot-ghi-nhan). Trước đây loại sau chỉ có trên web.
- Báo đang làm, xong hoặc ghi chú cho việc bot tự ghi qua Zalo OA, Zalo cá nhân, Hỏi CQA và Telegram. Trạng thái ghi thẳng vào bảng Việc nội bộ.
- Việc bot tự ghi không có hạn, giờ dự kiến và lịch nhắc. Bot nói rõ và ghi giờ hẹn vào ghi chú.
- Quyền như trên web: người phụ trách, chủ đơn vị và quản trị viên. Người không liên quan không thấy việc.

## 30/12/2026 · Trình duyệt MCP: thêm Kitesurf của Cloudflare

- Ngoài Steel, agent mở được website bằng [Kitesurf (Cloudflare)](/admin/browser-tasks#chon-nha-cung-cap-trinh-duyet). Kitesurf đang thử nghiệm và chưa tính phí, có hạn mức theo tài khoản Cloudflare.
- **AI Engines → Trình duyệt MCP** có bước **Nhà cung cấp trình duyệt**: Owner thêm key, người có quyền sửa AI Engines chọn nơi mở website không cần đăng nhập. Có cả trên điện thoại.
- Website có đăng nhập đã lưu vẫn luôn chạy ở Steel. Công ty đang dùng Steel không cần làm gì, mọi thứ chạy như cũ.
- Quyền của agent, danh sách website, bước duyệt và chatbot trả lời khách không đổi.

## 30/12/2026 · Second brain: nhờ thêm phòng ban được chỉ đúng cách

- Bot không sửa được `AGENTS.md` và `MEMORY.md`. Nay bot biết điều này ngay từ đầu: nhờ [thêm phòng ban](/admin/drive-knowledge#danh-sach-phong-ban) thì bot chỉ các bước làm, không hỏi quyền đọc rồi mới báo không sửa được. Có ở Hỏi CQA, Telegram và Zalo.
- Bot mở nhầm file nguyên tắc hoặc mục lục như ghi chú thường thì được chỉ cách đọc đúng, thay vì báo là không có ghi chú.
- Bước báo **không được** ở Hỏi CQA nay để lại tên công cụ và mã lỗi trong log của app, không kèm nội dung chat.
- Quyền đọc, quyền ghi và chatbot trả lời khách không đổi.

## 30/12/2026 · Trả lời tin báo việc ngay trên Zalo

- Người phụ trách trích dẫn tin báo việc trong chat riêng với bot rồi nhắn: bot [ghi vào đúng việc](/admin/staff-alerts#tra-loi-tin-bao-viec), báo người giao và xác nhận lại. Không cần từ khóa. Có trên Zalo cá nhân và Zalo OA.
- Cần tài khoản CQA đã gắn Zalo và là người phụ trách việc. Chưa đủ thì bot nói rõ lý do.
- Trong nhóm, nhân viên trích dẫn tin của một việc để báo tiến độ thì hệ thống ghi vào việc đó, bot không nhắn gì.
- Chỉ áp dụng cho tin báo gửi từ khi cập nhật. Cách bot trả lời khách không đổi.

## 30/12/2026 · Tin nhắn: lọc theo từng fanpage, “Chờ trả lời” đếm đúng hơn

- **[Lọc theo từng Page](/usage/messages#tim-va-loc)**: rê chuột vào **Messenger** (hoặc nguồn nào có nhiều tài khoản) để chọn đúng một Page, kèm ảnh đại diện. Trên điện thoại thì chạm vào nút.
- Hàng nguồn nằm trên một dòng, cuộn ngang được. Có thêm **Instagram** và **Shopee** (chưa kết nối thì bấm để sang Kênh chat), **TikTok** ghi **Sắp có**.
- **[Chờ trả lời](/usage/messages#cho-tra-loi)** không còn đếm hội thoại khách chỉ gửi sticker, “ok”, “cảm ơn” ngay sau câu trả lời, hội thoại đã đánh dấu xử lý và chat nội bộ. Số này có thể giảm ngay khi cập nhật. Agent và Hỏi CQA lọc theo cùng cách.
- Nút **Tất cả / Chưa đọc / Chờ trả lời** đang chọn có màu đỏ, không còn bị lệch khi số đếm dài.
- Áp dụng cả máy tính lẫn điện thoại. Quyền và chatbot trả lời khách không đổi.

## 30/12/2026 · Ảnh đại diện thật trong tin nhắn và biểu đồ chi phí

- **[Tin nhắn](/usage/messages#anh-dai-dien)**: mỗi tin hiện ảnh của người nhắn, kể cả khách và người lạ trong nhóm, trên Messenger, Zalo OA và Zalo cá nhân. Trước đây chỉ nhân viên đã gắn Zalo có ảnh. Instagram và Shopee chưa cho CQA lấy ảnh nên vẫn hiện chữ cái đầu của tên.
- Ảnh này cũng hiện ở các chỗ xem lại tin nhắn: Đánh giá, Bộ nhớ chat, Chất lượng dịch vụ, kết quả tác vụ.
- **Biểu đồ chi phí AI** ở Trang chủ và [Nhật ký chi phí](/usage/cost-logs) hiện ảnh của người dùng và ảnh của kênh.
- Kênh chưa có ảnh hiện **logo thật** của Zalo, Messenger, Instagram, Shopee thay cho biểu tượng chung, ở mọi trang.
- Biểu đồ ở Trang chủ [tự chuyển cách chia sau mỗi 3 giây](/usage/dashboard#bieu-do-va-chi-phi), có nút dừng. Đang rê chuột, chạm hay xem sâu một khoản thì biểu đồ đứng yên.
- Áp dụng cả máy tính lẫn điện thoại. Quyền và chatbot không đổi.

## 29/12/2026 · Giao việc cho AI trên mọi kênh

- Agent công ty, trợ lý riêng và agent được chia việc con [đọc được hội thoại và file của mọi kênh](/admin/agent-tasks#hoi-thoai-moi-kenh): Zalo OA, Zalo cá nhân, Messenger, Instagram, Shopee. Lọc được khách đang chờ trả lời.
- Agent soạn tin trả lời tối đa 10 hội thoại một lần. Bạn sửa lời, bỏ bớt rồi bấm **Duyệt và gửi** một lần. Khách vừa nhắn thêm thì app cho xem tin mới trước khi gửi.
- Agent hỏi hay chờ duyệt thì trả lời ngay trong **Hỏi CQA**, trên web và điện thoại, không phải mở trang khác.
- Giao việc từ Hỏi CQA cạnh một hội thoại thì việc gắn sẵn với hội thoại đó.
- Quyền: theo quyền **Hội thoại** của người giao (xem để đọc, sửa để trả lời; tin từ Zalo công ty cần thêm **Nhắn bằng Zalo công ty**). Chỉ người giao duyệt được tin, vì tin đi dưới tên họ.
- Để dùng: tick **Đọc hội thoại mọi kênh** và **Soạn tin trả lời mọi kênh** ở agent hoặc trợ lý. Chưa tick thì agent chỉ đọc và soạn trả lời được hội thoại gắn với việc. Chatbot trên các kênh không đổi.

## 29/12/2026 · Chi phí AI: biết tiền đi vào việc gì

- **[Nhật ký chi phí](/usage/cost-logs)** có thêm cột **Dùng cho**: mỗi lượt gọi AI ghi rõ tác vụ và nhóm việc.
- Biểu đồ **Chi phí AI theo ngày** ở Trang chủ chỉ tách 5 khoản lớn nhất và **Khác**, nên vẫn gọn khi có hàng trăm nhân viên hay tác vụ. Bấm một khoản hoặc một cột để xem sâu dần, bấm **✕** để trở ra.
- Trang Nhật ký chi phí có cùng biểu đồ ở dạng đầy đủ, kèm danh sách tìm được mọi mục. Bảng bên dưới liệt kê đúng các lượt gọi của phần đang xem.
- Hỏi CQA trả lời thêm chi phí theo nhóm việc.
- Khác ngay khi cập nhật:
  - Biểu đồ ở Trang chủ theo khoảng ngày đang chọn và không còn tự chuyển khung. Bộ lọc nguồn chatbot, tác vụ chạy nền nằm ở trang Nhật ký chi phí.
  - Nhật ký chi phí mở ra với 28 ngày gần nhất thay vì toàn bộ. Chọn khoảng ngày để xem cũ hơn.
- Quyền xem vẫn là **Nhật ký**. Cách ghi chi phí và chatbot không đổi.

## 29/12/2026 · Nạp file vào second brain qua chat

- Gửi file rồi nhắn “nạp vào tri thức”: bot hiểu là ghi vào second brain, ở Hỏi CQA, Telegram và Zalo. Xem [Nạp từ file](/admin/drive-knowledge#train-file).
- Trên **Zalo OA** và **Zalo cá nhân**, bot đọc được cả phần sau của file mà người có quyền **Train second brain** vừa gửi. Trước đây bot chỉ thấy khoảng 8.000 ký tự đầu và 2 trang scan.
- File dài được chia thành nhiều ghi chú, mỗi ghi chú xác nhận một lần. Quyền và cách xác nhận không đổi, bot trả lời khách không đổi.

## 29/12/2026 · Trang Tin nhắn: chuyển nhanh giữa các loại nhóm, dòng thời gian dễ đọc

- Đầu danh sách có thêm **[Mọi chat, Nội bộ, Khách CRM, Khác](/usage/messages#tim-va-loc)** kèm số chưa đọc, dựa theo cách nhóm được phân loại trong CRM. Hỏi CQA cũng tìm hội thoại theo các loại nhóm này.
- **Đánh giá** và **Phân loại** trình bày thành dòng thời gian theo ngày. Sửa lỗi nội dung bị ép dẹt, không cuộn được khi xem chi tiết vấn đề.
- **Hành trình khách hàng** làm lại: nguồn và nhãn ở một chỗ, diễn biến theo thứ tự thời gian, không còn bị cắt.
- Lần chấm bị bỏ qua không còn hiện nhầm là Không đạt.
- Áp dụng cả máy tính lẫn điện thoại. Quyền và chatbot trả lời khách không đổi.

## 29/12/2026 · Trạng thái dịch vụ kiểm tra thật

- Thẻ **[Trạng thái dịch vụ](/usage/dashboard#trang-thai-dich-vu)** ở Trang chủ trước đây luôn báo "Bình thường" mà không kiểm tra gì. Giờ thẻ kiểm tra database, hàng đợi tin nhắn, bộ xử lý, lịch chạy và lần đồng bộ gần nhất của các kênh chat.
- Thêm nút làm mới, giờ kiểm tra và liên kết tới trang xử lý khi có lỗi.
- Chatbot và quyền không đổi.

## 29/12/2026 · Xem video và ảnh được trích dẫn trong Tin nhắn

- Video khách gửi phát ngay trong khung chat, kể cả video gửi dạng file trên Zalo cá nhân. Trước đây tin hiện một đoạn mã và một nút file.
- Tin trả lời hiện ảnh nhỏ của ảnh được trích dẫn, biểu tượng cho video và file, giống ứng dụng Zalo. Trích dẫn chỉ có trên Zalo cá nhân và Zalo OA.
- Chỉ đổi phần hiển thị. Quyền và chatbot không đổi.

## 29/12/2026 · Sửa lời dặn về công cụ của bot ngay trong app

- **[Công cụ của bot](/usage/ai-engines#loi-dan-ve-cong-cu)** là nhóm mới ở **AI Engines → Prompt tác vụ**: lời dặn khi nào dùng công cụ và trả lời ra sao, trước đây nằm trong code. Bạn lưu là bot đọc bản mới từ lượt chat kế tiếp.
- Quy tắc tra sản phẩm, đơn hàng, công nợ, tư vấn qua ảnh, đặt hàng khi chưa chốt được mã và chốt giỏ trước đây bị khóa giờ cũng sửa được ở nhóm này.
- Phần kỹ thuật như tham số, giới hạn và quy tắc an toàn do hệ thống tự điền vào các ô trong ngoặc nhọn, nên lời dặn không lệch với cách công cụ chạy.
- **[Báo khi có bản mặc định mới](/usage/ai-engines#ban-mac-dinh-moi)**: prompt bạn đã chỉnh vẫn giữ nguyên. Khi app đổi bản mặc định, trang cho xem câu nào đã đổi để bạn giữ bản của mình hoặc dùng bản mới.
- Chữ mặc định giữ nguyên từng chữ, nên bot trả lời như trước. Quyền không đổi: cần **AI Engines — Sửa** để lưu.

## 29/12/2026 · Nhân viên nhắn khách bằng Zalo của chính mình

- Trang **Tin nhắn**: mỗi nhân viên nhắn được bằng [Zalo của mình](/usage/messages#nhan-bang-zalo-nao) đã nối vào CQA. Nhãn trên ô soạn cho biết đang gửi bằng Zalo nào, và trong nhóm có nhiều Zalo bạn được phép nhắn thì bấm nhãn để chuyển.
- Owner hoặc Admin gắn Zalo với nhân viên ở **Kênh chat → Nhân viên và khách → [Zalo này của ai?](/usage/personal-zalo#zalo-nay-cua-ai)**. Zalo riêng của ai thì chỉ người đó nhắn được, và không bật bot được trên đó.
- Quyền mới **[Nhắn bằng Zalo công ty](/admin/users)**: tự nhắn khách bằng bot Zalo và Zalo OA của công ty. Ai đang trả lời được khách thì giữ quyền này, Owner hoặc Admin bỏ của từng người ở trang **Người dùng**.
- Hỏi CQA và Telegram theo cùng quyền, thẻ gửi tin có thêm dòng **Gửi bằng**.
- Chưa gắn Zalo nào thì bot, tin nhắn và báo cáo vẫn như cũ. Cách bot trả lời không đổi.
- Khác ngay khi cập nhật:
  - Chỉ Owner và Admin đổi được chủ của Zalo cá nhân. Trước đây ai có quyền Sửa **Kênh chat** cũng đổi được.
  - Thẻ này chỉ còn chọn chủ cho Zalo đang nối ở kênh, không nhập tay mã Zalo khác. Các dòng đã lưu trước đây vẫn giữ.
  - Kênh có chủ đã rời workspace nhập tin lại bình thường. Trước đây bị dừng.

## 29/12/2026 · Gọn giao diện điện thoại, avatar và thanh cuộn

- Trên điện thoại, hai dải báo chờ duyệt (khách Zalo OA và bạn bè, nhóm Zalo cá nhân) gom thành một biểu tượng có số trên thanh đầu. Máy tính vẫn giữ hai dải.
- Mục **Ai được train** ở tab Google Drive hiện ảnh đại diện từng người.
- Các khung cuộn còn dùng thanh cuộn của trình duyệt đã chuyển sang thanh cuộn của app.
- Chỉ đổi giao diện. Quyền và chatbot không đổi.

## 29/12/2026 · Zalo OA báo sớm khi AI lỗi

- Khách nhắn nhiều tin liền nhau (hệ thống gộp thành một lượt) mà AI lỗi kéo dài: bot thử lại 3 lần, khoảng 1 đến 4 phút cộng thời gian AI chạy, rồi xin lỗi khách và chuyển nhân viên nếu kênh có bật. Trước đây lượt gộp thử lại tới 25 lần nên khách có thể không nhận được phản hồi nào.
- Tin lẻ vốn đã thử lại 3 lần, không đổi. Cách bot trả lời, quyền và cấu hình không đổi.


## 29/12/2026 · Train second brain trên Zalo gần như trong app

- **[Xem và lưu bằng liên kết](/admin/drive-knowledge#train-lien-ket)**: ghi chú dài (tới 8.000 ký tự), ghi chú cho khách đọc hoặc đổi quyền đọc giờ làm được từ Zalo. Bot gửi liên kết, bạn đăng nhập, xem lại rồi bấm lưu trên trình duyệt. Ghi chú riêng của bộ phận vẫn làm ở Hỏi CQA.
- Bot không còn mất chữ khi bạn gửi nội dung dài rồi mới trả lời câu bot hỏi.
- Tin `LƯU` kèm mã được làm ngay, không phải chờ. Nói “bỏ bản đó đi” thì bot bỏ bản đang chờ.
- Bot chạy quá giờ hoặc AI lỗi thì vẫn gửi bản đã soạn kịp, hoặc báo để bạn nhắn lại, thay vì im lặng.
- Zalo OA không còn cần mã ERP nội bộ để train.
- Trả lời "ok" khi nhiều việc cùng chờ (duyệt giá, gửi mail cho khách, lưu ghi chú) chỉ tính cho đúng việc bạn trả lời.
- Quyền **Train second brain** không đổi. Chatbot trả lời khách không đổi.

## 29/12/2026 · Thiết lập trình duyệt Steel gom về một chỗ

- **[Trình duyệt MCP (Steel)](/admin/browser-tasks#chuan-bi-va-theo-doi)** nằm hẳn ở **AI Engines**, xếp theo từng bước: API key Steel, website, bật dịch vụ, cấp quyền cho agent. Trang ghi rõ bước nào còn thiếu.
- Một nút **Lưu** cho cả key lẫn cấu hình, bên cạnh ghi phần nào chưa lưu.
- Trong **Agents AI**, sửa agent chỉ còn quyền của riêng agent đó và lưu cùng nút **Lưu** của agent.
- Chỉ đổi giao diện. Cấu hình đã lưu, quyền từng người, bước duyệt thao tác và chatbot không đổi.

## 29/12/2026 · Cấu hình báo đơn qua Zalo chia mục rõ hơn

- **[Cấu hình chi tiết](/admin/cloudify-order-notify#cac-muc-trong-cau-hinh-chi-tiet)** của Báo đơn qua Zalo chia thành 7 mục có danh sách bên cạnh, thay cho một bảng hẹp phải cuộn dài. Trên điện thoại, chọn mục ở ô đầu bảng.
- Mỗi mốc gửi tin (Đơn mới, TB1, TB2, TB3.1, TB3.2, TB4…) nằm trên một dòng, có công tắc và mẫu tin đi cùng. Cuối bảng ghi rõ mục nào chưa lưu.
- Chỉ đổi giao diện. Thiết lập đã lưu, quyền và tin gửi khách không đổi.

## 28/12/2026 · Khách chốt đơn mới là bot tạo đơn mới

- Bot tạo tiếp đơn mới trong ngày với mã kế tiếp, ví dụ `DH0001-2`, dù đơn trước đang chờ duyệt, đã duyệt, đã huỷ hay đã xoá trên Cloudify. Trước đây đơn trước chưa duyệt thì bot chưa ghi đơn mới, và đơn đã huỷ có lúc cũng làm bot báo "chưa ghi được đơn". Xem [cách cấp mã đơn](/admin/order-drafts).
- Áp dụng cho mọi kênh, Hỏi CQA, trợ lý riêng và nhiệm vụ bán hàng. Bước xác nhận đơn, giữ đơn khi nợ quá hạn và quyền không đổi.

## 28/12/2026 · Công cụ soạn và gửi mail cho khách

- Agent nội bộ và trợ lý riêng gắn thêm được công cụ **[Soạn và gửi mail cho khách](/admin/customer-email)**: AI viết mail, app gửi tới email của khách trên Cloudify. Mặc định tắt, chỉ agent được tick mới có.
- Kèm được tối đa 5 file (tổng 10 MB): file nhân viên gửi bot trong chat Zalo riêng 24 giờ qua, hoặc file của việc giao.
- File kèm lấy được từ Google Drive: bot tự tìm trong thư mục công ty đã kết nối, hoặc tải từ link nhân viên gửi đã mở cho người có link xem.
- Mail luôn là bản nháp: app hiện nguyên văn mail trong chat Zalo riêng (OA, Zalo cá nhân, Internbot) và chỉ gửi khi nhân viên đồng ý ở tin nhắn sau, hoặc bấm duyệt trên trang việc. Người nhờ gửi cần quyền **CRM: sửa**.
- Cách viết và phần ký tên sửa ở **AI Engines**. Bot trả lời khách không đổi.

## 28/12/2026 · Train second brain bằng chat

- **[Train bằng chat](/admin/drive-knowledge#train-bang-chat)**: nhắn điều cần nhớ cho Hỏi CQA (trong app, Telegram) hoặc chatbot Zalo, bot soạn ghi chú theo `AGENTS.md` của kho Google Drive rồi ghi thẳng vào đó, kèm INDEX và LOG. Không cần nạp file hay mở Obsidian.
- Bot chỉ ghi khi bạn xác nhận: bấm thẻ trong Hỏi CQA, hoặc nhắn `LƯU` kèm mã trên Zalo. Bản xem trước nói rõ chỗ sửa nằm dưới tiêu đề nào. Bot không xoá, đổi tên hay chuyển ghi chú.
- Quyền mới **Train second brain**, mặc định tắt, trừ Owner. Owner cấp cho từng người ở trang **Người dùng**.
- Trên Zalo, mỗi người xác nhận một lần trong app rằng Zalo đó là của mình rồi mới dùng được. Ai đã xác nhận cho trợ lý riêng thì không phải làm lại.
- Tài khoản dịch vụ đang nối sửa được ghi chú có sẵn. Muốn tạo ghi chú mới thì [nối thêm một tài khoản Google](/admin/drive-knowledge#train-chuan-bi) một lần ở tab Google Drive.
- Chatbot trả lời khách không đổi.

## 29/12/2026 · Agent điều khiển trình duyệt qua Steel

- **[Tác vụ trình duyệt](/admin/browser-tasks#chay-trinh-duyet-o-steel)** chạy được trên trình duyệt thuê của Steel, máy chủ không cần cài Chromium. Owner dán API key Steel ở **AI Engines → Trình duyệt MCP (Steel)**.
- **Website cần đăng nhập**: người quản lý tự đăng nhập một lần trong cửa sổ Steel, rồi chọn agent nào được dùng lại. CQA và agent không thấy mật khẩu. Mỗi lần bấm hoặc gõ vẫn phải có người duyệt.
- Chưa có API key thì tính năng này chưa chạy. Chatbot trả lời khách và Hỏi CQA không đổi.

## 29/12/2026 · Trả lời khách Messenger, Instagram và Shopee trong trang Tin nhắn

- **[Tin nhắn](/usage/messages#messenger-qua-pancake)** gửi được chữ, ảnh và file cho khách Messenger, đi qua Pancake của công ty. Tin gửi từ CQA có trong Pancake và Messenger, và ngược lại.
- **Cần có**: Page access token Pancake của từng Fanpage, chủ workspace lưu ở **Chất lượng CSKH → Phân loại → Pancake**. Fanpage nào đã lưu token để đọc tag thì dùng được ngay.
- **Quyền**: ai có quyền Sửa **Hội thoại** thì trả lời được, giống Zalo.
- Tin mới của Fanpage có token hiện sau khoảng 15 giây, không phải chờ lần đồng bộ kế tiếp.
- **Instagram và Shopee** là hai loại kênh mới, đọc và trả lời khách qua Pancake. [Kết nối ở Kênh chat](/usage/channels#pancake) bằng Page ID và Page access token của trang.
- Báo cáo, phân loại tag và chatbot không đổi.

## 28/12/2026 · Trả lời khách ngay trong trang Tin nhắn

- **[Tin nhắn](/usage/messages)** thành hộp chat chung của các kênh: tin mới tự hiện, có mục **Chưa đọc** và **Chờ trả lời**, và [trả lời khách](/usage/messages#tra-loi-khach) trên Zalo cá nhân và Zalo OA, cả nhóm, bằng chữ, ảnh hoặc file.
- **[Luồng việc](/usage/messages#luong-tro-ly)** mở từ một hội thoại hay một tin nhắn: nhờ Hỏi CQA hoặc tag agent làm song song trong lúc vẫn chat với khách. Agent không tự nhắn khách, bạn luôn là người bấm gửi.
- **Quyền**: ai có quyền Sửa **Hội thoại** thì trả lời được khách. Trước đây quyền này chỉ để xuất hội thoại, nên Owner và Admin hãy xem lại ai đang có. Mẫu **Nhân viên CS** và **Trưởng phòng Sales/CS** có sẵn quyền này.
- Tin Zalo cá nhân vào CQA ngay khi có, không phải chờ lần đồng bộ kế tiếp. Vì vậy bot biết sớm hơn khi nhân viên đã trả lời, và không gửi thêm câu xin khách chờ.
- Messenger vẫn chỉ đọc.

## 28/12/2026 · Chat thử nằm ở robot góc màn hình

- **Robot nhỏ** phía trên linh vật của [Hỏi CQA](/admin/app-chat) là lối vào chung của **Chat thử** ở mọi trang. Trên điện thoại, robot nằm trên thanh trên cùng. Ai có quyền thử ít nhất một loại bot thì thấy robot, quyền giữ nguyên.
- Mục **Chat thử** trong menu bên trái, nút **Thử Sales agent** ở **Agents AI** và **Nhiệm vụ bán hàng**, nút **Chat thử** ở **Tài liệu chatbot** được gom vào robot. Mở từ trang nào thì khung chọn sẵn loại bot của trang đó.
- Nút **Thử** trên thẻ từng Bộ điều phối vẫn còn, để mở đúng bộ đó.

## 28/12/2026 · Sửa lỗi AI phân loại việc Zalo hết giờ

- Tác vụ AI có hạn giờ ngắn và nhiều provider không còn ngắt model đang trả lời dở để chuyển sang model dự phòng. App hỏi thêm model dự phòng và dùng câu trả lời về trước, nên nhóm Zalo ít bị sót việc hơn. Thời gian chờ tối đa giữ nguyên. Xem [cách xếp model dự phòng](/usage/ai-settings).
- 9router hoặc OpenRouter nhận lệnh rồi treo giữa chừng thì app chuyển sang provider dự phòng, thay vì báo lỗi ngay.
- Nội dung hướng dẫn cho chatbot, thứ tự model đã chọn và quyền không đổi.

## 28/12/2026 · Hỏi CQA tìm được trong kho Google Drive

- **[Hỏi CQA](/admin/app-chat#kho-google-drive)**, trong ứng dụng và qua Telegram, tìm được cả ghi chú trong [kho Google Drive](/admin/drive-knowledge), kèm tên và link. Trước đây chỉ trợ lý riêng tìm được kho này, nên file **Đã nạp** mà hỏi trong khung chat vẫn báo là chưa có.
- Mỗi người chỉ nhận câu trả lời từ ghi chú mình được đọc. Chatbot trả lời khách không đổi.

## 28/12/2026 · Giao diện mới cho tab Google Drive

- **[Google Drive](/admin/drive-knowledge)** trong **Tài liệu chatbot**: thẻ thư mục ở trên cùng, quyền đọc và danh sách file bên trái, **Tìm thử nội dung** bên phải, đứng yên khi cuộn nếu màn hình đủ rộng.
- **Lớp quyền Google** hiện từng nhân viên kèm ảnh đại diện và đã liên kết Google hay chưa. Ô chọn **Người hỏi** và **Xem như** cũng có ảnh đại diện.
- Danh sách file lọc nhanh theo trạng thái, ngày sửa gọn trong một tờ lịch nhỏ. Quyền đọc và kết quả tìm không đổi.

## 28/12/2026 · Hiệu ứng ASCII cho câu trả lời của bot và thẻ số liệu

- **Bot trả lời**: chữ hiện dần từ các ký tự ASCII ở [Hỏi CQA](/admin/app-chat), các khung chat thử, nhiệm vụ của Sales Agent, tin Chatbot AI trong **Tin nhắn**, kết quả việc giao cho agent và các đoạn AI tóm tắt, nhận xét. Trong lúc đợi có dải chấm sáng chạy.
- **Thẻ số liệu**: áp dụng cho [Trang chủ](/usage/dashboard), **Chất lượng CSKH**, **Báo cáo vận hành**, CRM, Dropship và trang chi tiết tác vụ AI. Số nào đổi thì chỉ số đó chạy lại.
- Chỉ thay đổi cách hiển thị. Nội dung, số liệu và quyền giữ nguyên. Máy bật chế độ giảm chuyển động thì chữ hiện ngay, chấm đứng yên.

## 28/12/2026 · Sửa lỗi không lập được đơn cho khách và mẫu có thật

- **[Hỏi CQA](/admin/app-chat#viec-lam-thay-đoi-du-lieu)**: có mã khách, mã SKU và số lượng thì trợ lý soạn thẻ đơn luôn. Vừa được mở quyền thì trợ lý làm lại được ngay trong cuộc chat đó.
- **Hỏi CQA, bot nội bộ trên Zalo và trợ lý được giao việc**: tìm thấy cả khách có trong danh sách khách hàng của ứng dụng mà Cloudify tìm không ra; tra màu, size được bằng mã SKU, không chỉ mã cha. Bot trả lời khách không đổi.

## 28/12/2026 · Hỏi CQA trên Telegram

**[Dùng qua Telegram](/admin/app-chat#telegram)**: tự tạo bot Telegram của riêng bạn, dán token vào Hỏi CQA là chat được như trong ứng dụng, kể cả gửi file, bấm xác nhận thẻ và nhận báo cáo của trợ lý. Owner cấp quyền **Hỏi CQA qua Telegram** cho từng người ở trang **Người dùng**.

## 27/12/2026 · Chat thử với bot ở một chỗ

- Mục **Chat thử** trong menu bên trái mở khung chat bên phải ở mọi trang. Chọn thử [Sales agent](/usage/sales-missions#thu-sales-agent-truoc-khi-dung-that), [Tài liệu](/admin/knowledge-base) hoặc [Bộ điều phối](/admin/agents#thu-bo-đieu-phoi) theo quyền của bạn.
- Khung có giao diện **Zalo** hoặc **Messenger**. Giao diện chỉ đổi hình thức, bot trả lời như nhau.
- Khi Sales agent xin ý kiến, khung Zalo của người phụ trách tự mở và nhận câu hỏi. Trả lời ở đó, bot nhắn tiếp cho khách.
- Trang **Tài liệu chatbot** giữ khung **Tra nhanh đoạn tài liệu** cạnh danh sách.

## 27/12/2026 · Hỏi CQA thao tác thay bạn trong ứng dụng

- **[Lập đơn](/admin/app-chat#viec-lam-thay-đoi-du-lieu)** ngay trong khung chat, bên cạnh sửa và hủy đơn. Đơn bị khóa thì mục **Trợ lý làm được gì** ghi rõ lý do và nơi mở.
- **[Thao tác trên các trang](/admin/app-chat#thao-tac-tren-cac-trang)**: chiến dịch, nhóm, khách, kênh, tác vụ AI, khiếu nại, giao dịch, tài liệu và nhiều trang khác. Trợ lý chỉ làm sau khi bạn bấm xác nhận, theo đúng quyền của bạn trên trang đó.

## 27/12/2026 · Chatbot Zalo đọc file người nhắn gửi

Bot trên Zalo OA, Zalo cá nhân và Internbot đọc file PDF, Word, Excel, CSV, TXT và ảnh mà người nhắn gửi trong 6 giờ gần nhất, không cần trích dẫn tin có file. Trên Zalo OA, file của khách chưa xác thực mặc định không được tự đọc, bật trong **Cài đặt kênh chat**. Xem [cách hoạt động và giới hạn](/usage/personal-zalo#bot-doc-file).

## 27/12/2026 · Hỏi CQA: gửi file, tra web, giao việc cho agent

- **[Gửi file](/admin/app-chat#gui-file)** trong khung chat để trợ lý đọc: PDF, Word, Excel, CSV, ảnh. Có sẵn cho mọi người dùng được chat.
- **[Tra web](/admin/app-chat#tra-web)** khi Owner bật ở thẻ Firecrawl. Cuộc chat đã đọc dữ liệu khách hàng thì không ra web nữa.
- **[Gõ @ để giao việc](/admin/app-chat#giao-viec-cho-agent)** cho trợ lý riêng hoặc agent của công ty. Agent xong việc hoặc cần hỏi thì tự báo vào đúng cuộc chat đó, kèm thông báo ở linh vật.

## 26/12/2026 · Tổng hợp thay đổi từ bản hướng dẫn tháng 3

Bản tổng hợp đối chiếu với mã nguồn đến [PR #471](https://github.com/khanhpro303/cqa-bbi/pull/471). Các mục dưới đây giúp tìm hướng dẫn mới theo công việc. Tính năng hiển thị còn phụ thuộc vào phiên bản, kết nối và quyền tại từng công ty.

### Những thay đổi dễ thấy

- **Trang chủ và hồ sơ** có ảnh công ty, chọn khoảng ngày, ảnh đại diện và [hướng dẫn theo quyền](/usage/new-user-guide). Bạn có thể mở [Hỏi CQA](/admin/app-chat) ngay trên màn hình đang xem.
- **Chất lượng CSKH** có thanh chuyển nhanh giữa các phần, hàng chờ Messenger và cảnh báo nhãn. Chọn [Meta](/usage/meta-inbox-labels) hoặc [Pancake](/usage/pancake) theo Fanpage. [Xem cách đọc báo cáo](/usage/service-quality).
- **Nhật ký thu chi** cho phép ghi nhận khoản không phải tiền khách, lọc và sửa lại khi cần. Xem [Báo cáo vận hành](/usage/ops-reports) và [xác nhận qua nhóm Zalo](/admin/sepay-transfer-notify).
- **Cấu hình AI** tập trung kết nối và ưu tiên nhà cung cấp theo tác vụ. Model riêng của agent Native vẫn chỉnh trong agent. [Xem cách chọn model](/usage/ai-settings).

### Hướng dẫn theo nhóm nghiệp vụ

| Nhóm | Nội dung đã bổ sung |
| --- | --- |
| Kênh và khách hàng | [Zalo cá nhân](/usage/personal-zalo), [Tin nhắn](/usage/messages), [Quản trị](/usage/customer-insights), [khiếu nại](/admin/complaint-cases) và [việc nội bộ](/usage/internal-work) |
| Bán hàng | [CRM](/usage/crm), [chiến dịch](/usage/campaigns), [khuyến mãi](/admin/b2b-promotions), [gợi ý sản phẩm](/admin/recommendations) và [nhiệm vụ bán hàng](/usage/sales-missions) |
| Đơn và giao nhận | [Theo dõi đơn đã báo](/usage/orders), [Dropship](/usage/dropship), [Goship](/admin/goship-shipping) và [đối soát định kỳ](/usage/reconciliation) |
| Trợ lý | [Trợ lý của tôi](/admin/my-assistants), [Trí nhớ AI](/admin/agent-memory-permissions), [Google Drive](/admin/drive-knowledge), [Đồng nghiệp](/admin/dong-nghiep) và [tra số liệu trong app](/admin/app-read) |
| Quản lý bot | [Agents AI](/admin/agents), [AI Engines](/usage/ai-engines), [tài liệu chatbot](/admin/knowledge-base), [giao việc](/admin/agent-tasks) và [phiên agent](/admin/agent-sessions) |
| Quản trị | [Quyền theo từng tính năng](/admin/users), [thông báo](/usage/notifications), [nhật ký hệ thống](/usage/activity-logs) và [chi phí](/usage/cost-logs) |
| Tích hợp | [Kết nối MCP chỉ đọc](/admin/mcp), [REST API](/reference/api), [API chiến dịch](/api/crm-campaigns), [Redis](/admin/redis) và [cấu hình máy chủ](/reference/env-vars) |

::: info Ghi chú các phiên bản cũ
Các mục tháng 3 dưới đây mô tả hành vi tại thời điểm phát hành. Khi thiết lập hôm nay, hãy dùng [Tìm theo công việc](/guide/introduction) và [Cập nhật phiên bản](/guide/updates).
:::

## v2026.03.30

### Tính năng mới
- **MCP Redirect URIs & Scopes**: Tạo MCP client có thể cấu hình Redirect URIs và phân quyền (read/write) — bắt buộc để kết nối Claude Web

### Sửa lỗi
- **MCP OAuth**: Fix lỗi `invalid_redirect_uri` khi Claude.ai bấm Connect — do chưa cấu hình Redirect URI lúc tạo client
- **Cron timezone**: Job chạy sai giờ (lệch 7 tiếng) do container dùng UTC — đã fix bằng cách prefix `TZ=<tenant_timezone>` vào cron expression và thêm `TZ=Asia/Ho_Chi_Minh` vào Docker

## v2026.03.26

### Tính năng mới
- **Thông báo cập nhật**: Banner thông báo khi có phiên bản mới + changelog + hướng dẫn update
- **Nút Dừng job**: Có thể dừng job đang chạy từ giao diện (#7)
- **Docs + Version**: Hiển thị ở sidebar, truy cập nhanh tài liệu và changelog
- **URL ứng dụng**: Cấu hình URL trong Cài đặt để link thông báo Telegram/Email chính xác (#43)
- **Lịch chạy "Sau mỗi lần đồng bộ"**: Tự động chạy phân tích sau khi đồng bộ kênh thành công (#7, #45)
- **Cron hot-reload**: Tạo/sửa/xóa job "Theo lịch" không cần restart app

### Sửa lỗi
- **Job bị treo**: Fix infinite loop khi batchSize=0, thêm context cancellation check, check lỗi DB query (#7)
- **Facebook token**: Fix lỗi "must be called with Page Access Token" — tự động exchange User Token thành Page Token (#12, #13, #14)
- **Gemini models**: Thay gemini-2.0-flash (deprecated) bằng gemini-2.5-flash/pro
- **Lịch chạy**: Không lưu được "Lịch chạy" khi sửa công việc (#9)
- **AI model**: Job detail hiện đúng AI model từ Settings global thay vì giá trị cũ (#33)
- **Tỷ giá**: Dashboard dùng tỷ giá từ tenant settings thay vì hardcode 26000 VND (#23)
- **Install script**: Fix bị treo trên Ubuntu do interactive prompt (#35)
- **Ảnh trong đánh giá**: Hiển thị ảnh/sticker/file trong "Diễn biến cuộc chat" + lightbox zoom (#39)
- **Link Telegram**: Link thông báo dùng domain thực thay vì localhost (#43)
- **Job polling**: Spinner/progress bar dùng server status, không timeout cứng — F5 tự resume polling
- **Badge tab**: Đánh giá/Phân loại badge màu nổi hơn
- **Mobile sidebar**: Không tự mở sidebar trên điện thoại sau khi login

### Bảo mật
- Thêm security log khi từ chối truy cập file (IDOR fix)
- IDOR: Kiểm tra tenant ownership khi serve file (#22)
- Token refresh: Fix race condition gây logout bất ngờ (#26)
- OAuth state URL-encoded (#29)
- Goroutine timeout cho TriggerJob và TestRunJob (#30, #31)
- Giới hạn per_page max 100 tránh DB exhaustion (#32)
- Infinite polling: Frontend tự dừng poll sau timeout (#27, #28)
- **RBAC**: Phân quyền Member đầy đủ — backend middleware + frontend ẩn menu/nút + router guard (#42)
- **Export**: Member không có quyền ghi không được export tin nhắn
- **Tạo/xóa công ty**: Chỉ admin/owner mới được tạo và xóa công ty

### Tài liệu
- Sửa hướng dẫn lấy Telegram Group ID — dùng Telegram Web (#36)
- Thêm hướng dẫn chạy localhost (Zalo OA hỗ trợ callback localhost) (#34)
- Sửa docs Zalo OA: localhost không cần SSL (#37)
- Đơn giản hóa cài đặt Watchtower — 1 lệnh curl thay vì sửa YAML thủ công

---

## v2026.03.24

### Bug Fixes
- **Timezone**: Sửa lệch giờ 7 tiếng giữa Zalo OA và CQA — giờ hiển thị đúng GMT+7 (#5)
- **Sửa công việc**: Không lưu được "Quy tắc cho AI" khi sửa công việc phân tích (#2)
- **Đồng bộ kênh**: Chuyển sang async để tránh lỗi 504 timeout khi đồng bộ
- **Rate limit**: Tăng giới hạn mặc định lên 500/IP và 1000/user mỗi phút
- **Hiển thị ảnh**: Sửa lỗi không hiển thị ảnh từ Facebook trong tin nhắn
- **Auto-reload**: Tự tải lại khi JS chunks cũ sau deploy

### Mobile UI
- Onboarding bar: scroll ngang mượt, nút X luôn hiện
- Dashboard: ẩn tiêu đề trên mobile, date filter responsive
- Tin nhắn: toggle list/detail trên mobile thay vì xếp chồng
- Tạo công việc: stepper không còn đè chữ
- Chi tiết công việc: header compact, buttons responsive
- Bảng dữ liệu: thêm scroll ngang cho các bảng bị tràn

### CI/CD
- Tự động build + push Docker image lên Docker Hub khi push main
- Versioning theo ngày: v2026.03.24, v2026.03.24.2...
- Tự động tạo GitHub Release với changelog

### Documentation
- Thêm yêu cầu hệ thống vào hướng dẫn cài đặt
- Ảnh trong docs có thể click zoom
- Hỗ trợ macOS và Windows (Docker Desktop)

---

## [1.0.0] - 2026-03-23

### Ra mắt phiên bản đầu tiên

- Đồng bộ tin nhắn từ Zalo OA và Facebook Messenger
- Đánh giá chất lượng CSKH bằng AI (Claude / Gemini)
- Phân loại chat theo chủ đề tùy chỉnh
- Cảnh báo tự động qua Telegram và Email
- Batch AI mode — tiết kiệm chi phí gọi AI
- Dashboard với biểu đồ và thống kê
- Multi-tenant với phân quyền Owner > Admin > Member
- Tích hợp MCP cho Claude Web/Desktop
- Nginx reverse proxy + SSL tự động (Let's Encrypt)
- Docker Compose deployment
- Hỗ trợ Docker Hub images
