# Câu hỏi thường gặp và xử lý lỗi

Trước khi thử lại, ghi nhận công ty đang mở, tên kênh hoặc tác vụ, thời điểm và thông báo trên màn hình. Với thao tác có thể gửi tin, tạo đơn hay vận đơn, kiểm tra kết quả lần trước để tránh làm trùng.

## Tài khoản và quyền

### Vì sao đồng nghiệp có menu mà tôi không thấy?

Kiểm tra hai người đang mở cùng công ty. Trong **Người dùng**, người quản lý đối chiếu quyền **Xem** của đúng tính năng. Quyền **Sửa** và một số thao tác chỉ dành cho Owner hoặc Admin được kiểm tra riêng. Ví dụ, có quyền xem Đơn hàng thì mở được phần theo dõi đơn trong CRM, nhưng có thể không thấy các tab nhóm và chiến dịch. Xem [bảng quyền](/admin/users).

### Không đăng nhập được bằng Google hoặc Facebook?

Nếu app báo chưa liên kết, đăng nhập bằng email rồi mở hồ sơ để nối đúng tài khoản. Nếu chưa thấy nút đăng nhập qua nhà cung cấp, nhờ quản trị viên kiểm tra [cấu hình đăng nhập](/reference/env-vars#đang-nhap-facebook-va-google). Kết nối Facebook Page để nhận tin và liên kết tài khoản cá nhân để đăng nhập là hai việc riêng.

### Quên mật khẩu thì làm thế nào?

Nếu vẫn vào được tài khoản, mở hồ sơ để đổi mật khẩu. Nếu đã mất quyền truy cập, liên hệ người quản lý công ty để kiểm tra [điều kiện đặt lại mật khẩu](/admin/users). Tài khoản thuộc nhiều công ty có giới hạn riêng. Đổi hoặc đặt lại mật khẩu cũng làm gián đoạn các [kết nối MCP cá nhân](/admin/mcp).

## Kênh chat và chăm sóc khách

### Đã nối kênh nhưng chưa thấy tin?

1. Mở **Kênh chat**, kiểm tra kênh đang bật, lần đồng bộ và lỗi gần nhất.
2. Với [Zalo OA](/usage/channels#zalo-oa) hoặc [Facebook](/usage/facebook), kiểm tra đúng OA hoặc Fanpage rồi kiểm tra kết nối. Với [Zalo cá nhân](/usage/personal-zalo), xem trạng thái đăng nhập của tài khoản và phạm vi chat riêng, nhóm.
3. Vào [Tin nhắn](/usage/messages), bỏ bộ lọc không cần thiết và đối chiếu một cuộc chat đã biết. Nếu thiếu tin cũ, kiểm tra phạm vi dữ liệu nguồn còn cung cấp trước khi đồng bộ lại. Xóa hội thoại ảnh hưởng đến cả kênh.

### Đã gắn nhãn mà hệ thống vẫn báo chưa phân loại?

Trong **Chất lượng CSKH → Phân loại**, kiểm tra Fanpage, nguồn [Meta](/usage/meta-inbox-labels) hay [Pancake](/usage/pancake), danh mục và cách ánh xạ nhãn. Đọc trạng thái đồng bộ gần nhất. **Chưa xác định** có thể do dữ liệu đang cập nhật hoặc chưa đọc được. Không tính nhóm này thành trường hợp nhân viên quên gắn nhãn.

### Tại sao khách đã được gọi điện mà vẫn ở hàng chờ Messenger?

Hàng chờ dựa vào tin nhắn và trạng thái xử lý được ghi nhận. Nếu đã xử lý ở kênh khác, đối chiếu đúng hội thoại rồi dùng chức năng đánh dấu đã xử lý khi có quyền **Chất lượng CSKH · Sửa**. [Xem cách tính thời gian chờ](/usage/service-quality).

## CRM, đơn và thông báo

### Có đơn trên Cloudify nhưng không thấy trong CRM?

[Theo dõi Đơn hàng](/usage/orders) tập hợp đơn đã đi qua luồng báo đơn của CQA. Kiểm tra mã khách của nhóm, kênh nhận, thời điểm bật [Báo đơn qua Zalo](/admin/cloudify-order-notify) và bộ lọc. Nếu cần tra một đơn ngoài danh sách này, dùng [tra cứu đơn](/admin/order-query-flow) theo quyền được cấp.

### Người được giao việc không thấy tin báo?

Mở thẻ trong [Việc nội bộ](/usage/internal-work) để kiểm tra người phụ trách và thời hạn. Tiếp theo kiểm tra liên kết nhân viên, kênh gửi và nơi nhận [tin báo nhân viên](/admin/staff-alerts). Đối chiếu [Lịch sử thông báo](/usage/notifications) với người nhận thực tế. Tin vào nhóm chung chưa chứng minh từng người đã nhận tin riêng.

### Tác vụ đã chạy nhưng khách chưa nhận được file đối soát?

Mở lịch sử chạy, kiểm tra từng khách, kỳ, mã trên tệp và lý do bỏ qua. Với Internbot, kiểm tra bản nháp ở nhóm giám thị. Nếu báo thiếu nguồn, xem [Drive của đối soát](/reference/env-vars#drive-doi-soat). Chỉ [gửi lại](/usage/reconciliation) khi đã xác định tệp, người nhận và kết quả lần trước.

## Chatbot, AI và báo cáo

### Chat thử trả lời được nhưng bot chưa trả lời khách?

Kiểm tra công tắc **Agents AI**, trạng thái kênh, bộ điều phối gắn với kênh và đối tượng khách hay nhân viên. Trong nhóm, xem thêm [điều kiện bot lên tiếng](/admin/group-assistant). Đối chiếu đúng nguồn **Chat** hoặc **Console thử** trong [Phiên agent](/admin/agent-sessions). Chat thử tài liệu chỉ kiểm tra một phần của luồng.

### Vì sao bot không tìm thấy tài liệu?

Xem tài liệu đã sẵn sàng, đang bật và đúng đối tượng chưa. Thử tìm bằng từ khóa, kiểm tra nhãn của agent rồi hỏi cùng câu trong **Chat thử** (robot nhỏ ở góc màn hình), chế độ **Tài liệu**. Xem [Tài liệu chatbot](/admin/knowledge-base). Với [kho Google Drive](/admin/drive-knowledge), kiểm tra thêm quyền đọc của nhân viên; hỏi qua trợ lý riêng thì kiểm tra cả công cụ của trợ lý, hỏi bot trên Zalo thì kiểm tra [agent nội bộ đã tick công cụ](/admin/drive-knowledge#hoi-tren-zalo) và ghi chú có mở cho mọi nhân viên không.

### Hỏi bot về pháp luật được không?

Nhân viên hỏi được ở Hỏi CQA, chat Zalo riêng với agent nội bộ có tick **Tra cứu pháp luật**, hoặc giao việc. Bot trả lời khách không có công cụ này. Xem [Tra cứu pháp luật](/admin/legal-search).

### Đổi model mặc định mà kết quả vẫn dùng model cũ?

Xem tác vụ có chọn model riêng hay dùng dự phòng. Với agent, kiểm tra mục **Model AI** trong cửa sổ sửa. Đối chiếu [Cấu hình AI](/usage/ai-settings), [Phiên agent](/admin/agent-sessions) và [Nhật ký chi phí](/usage/cost-logs) theo cùng thời điểm.

### Vì sao số liệu trên các màn hình khác nhau?

Kiểm tra khoảng ngày, múi giờ, bộ lọc và đơn vị đếm. Một hội thoại có thể có nhiều vi phạm. Tổng cuối bảng chi phí chỉ cộng trang đang xem. Xem [Trang chủ](/usage/dashboard), [Kết quả phân tích](/usage/results) và [Báo cáo vận hành](/usage/ops-reports) để đối chiếu từng loại số liệu.

## Khi cần nhờ hỗ trợ

Gửi tên màn hình, bước vừa thực hiện, kết quả mong đợi, thời điểm và mã tham chiếu tối thiểu qua kênh hỗ trợ nội bộ. Che thông tin khách, mật khẩu, mã QR, token và khóa kết nối trước khi gửi ảnh. Người phụ trách vận hành có thể đối chiếu [Nhật ký hệ thống](/usage/activity-logs), [Redis](/admin/redis) hoặc [hướng dẫn kiểm tra sau cập nhật](/guide/updates).
