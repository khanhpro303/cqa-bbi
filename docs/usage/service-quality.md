# Chất lượng CSKH Messenger

Trang **Chất lượng CSKH** dùng dữ liệu tin nhắn Facebook đã đồng bộ để theo dõi phản hồi, khách đang chờ, nhu cầu mua hàng, sản phẩm được hỏi, feedback và quality mess.

## Bắt đầu

1. Kết nối và đồng bộ Fanpage trong **Kênh chat**. Kiểm tra thời điểm và trạng thái đồng bộ ở mục **Nguồn dữ liệu Messenger**.
2. Mở **Chất lượng CSKH**. Thời gian phản hồi và hàng chờ hoạt động ngay với lịch sử đã đồng bộ, không cần chạy AI.
3. Bấm **Ngưỡng phản hồi** để chỉnh giờ trực và mục tiêu. Mặc định **08:00–22:00 hằng ngày**, múi giờ **Asia/Ho_Chi_Minh**, mục tiêu **5 phút**, quá hạn **15 phút**. Cấu hình áp dụng chung cho các Fanpage trong công ty đang chọn.
4. Bấm **Tạo phân tích nội dung**. Mẫu Messenger điền sẵn loại tác vụ phân loại, nhóm nhu cầu, feedback, quality mess và lịch chạy sau đồng bộ. Chọn Fanpage, cấu hình AI theo tác vụ hiện có, kiểm tra rồi lưu tác vụ. Có thể chạy ngay để phân tích lịch sử hiện có.

Tác vụ QC và phân loại cũ tiếp tục hoạt động. Với tác vụ phân loại có sẵn, bật **Trích xuất insight có cấu trúc (sản phẩm, feedback, chất lượng khách hàng)** tại bước quy tắc để bổ sung dữ liệu cho trang này. Chỉ những lần phân tích sau khi bật mới có các trường bổ sung.

## Đi lại trong trang

Trang xếp từ con số tới hội thoại: bộ lọc và chỉ số, nguồn dữ liệu cạnh biểu đồ, nội dung trao đổi, hội thoại, cuối cùng là nhãn hội thoại. Khi số liệu đã tải, thanh nổi **Tổng quan · Biểu đồ · Nội dung trao đổi · Hội thoại · Nhãn hội thoại** luôn ở trên cùng khi cuộn: nó sáng ở phần đang xem, bấm để tới phần khác. Trên điện thoại, chỉ phần đang xem hiện tên, các phần còn lại hiện biểu tượng. Chấm cam trên **Nhãn hội thoại** nghĩa là phần nhãn có cảnh báo cần xem.

## Cách tính thời gian

- Một lượt chờ bắt đầu ở tin nhắn đầu tiên của khách chưa được Fanpage trả lời. Khách nhắn nhiều tin liên tiếp không làm đặt lại đồng hồ.
- Phản hồi đầu tiên từ Fanpage kết thúc lượt chờ. Chỉ thời gian trong ca trực được cộng. Ví dụ khách nhắn 21:58, Fanpage trả lời 08:03 hôm sau thì thời gian phản hồi là **5 phút**.
- Tỷ lệ đúng hạn = số lượt đã phản hồi trong mục tiêu / tổng số lượt đã phản hồi. Khách còn chờ được hiển thị riêng; không được xem tỷ lệ này là tỷ lệ xử lý toàn bộ khách.
- Bộ lọc ngày lấy những lượt có thời điểm khách bắt đầu chờ trong khoảng đã chọn. Phản hồi sau ngày cuối vẫn kết thúc lượt đó. Hàng chờ hiện tại luôn hiển thị cả yêu cầu cũ ngoài khoảng ngày.
- “Lượt đầu quan sát được” dựa trên tin nhắn có trong hệ thống; không khẳng định đó là lần đầu khách liên hệ trong toàn bộ lịch sử Facebook.
- Tin nhắn không có thời gian hợp lệ hoặc nằm trong tương lai bị loại và có cảnh báo. Tin hệ thống không kết thúc lượt chờ. Một số câu kết thúc ngắn như “cảm ơn”, “ok” hoặc sticker trong 30 phút sau phản hồi được bỏ qua; nếu câu đó nối tiếp một yêu cầu đang chờ, yêu cầu vẫn còn chờ.

Mặc định trang hiển thị **7 ngày gần nhất**. Để xem khoảng dài hơn 90 ngày, nhập ngày bắt đầu và kết thúc như bình thường. Để xem toàn bộ lịch sử đã đồng bộ, bật **Toàn thời gian** rồi bấm **Áp dụng**. Có thể để **Tất cả Fanpage**.

Trang tải lần lượt từng đợt, hiển thị tiến độ và chỉ cập nhật KPI khi nhận đủ dữ liệu. Giữ trang mở trong lúc tải. Đổi bộ lọc rồi bấm **Áp dụng** sẽ hủy lượt tải trước. Mở chi tiết một hội thoại để tải các lượt chờ trong kỳ của hội thoại đó.

Báo cáo nhỏ tự làm mới mỗi 60 giây khi trang đang hiển thị, bộ lọc không thay đổi và hộp thoại chi tiết đang đóng. Nút **Làm mới** giữ bộ lọc đã áp dụng. Dùng nút này cho báo cáo toàn thời gian, trên 31 ngày, có nhiều đợt hoặc đọc từ 100.000 tin nhắn. Thời gian chờ được tính tại thời điểm bắt đầu tải. Dữ liệu vẫn phụ thuộc lịch đồng bộ Fanpage.

Bảng hội thoại hiển thị 20, 50 hoặc 100 dòng mỗi trang. Trong đám mây từ khóa, danh sách từ khóa, hội thoại và tin nhắn được chia trang để hạn chế bộ nhớ khi xem lịch sử dài.

## Khách bị bỏ sót

Chọn **Quá hạn** hoặc **Đang chờ**, mở chi tiết để xem lượt chờ và chuyển sang hội thoại. Nếu đã xử lý qua điện thoại hoặc không cần phản hồi, bấm **Đánh dấu đã xử lý** và ghi lý do.

Đánh dấu xử lý không tạo tin nhắn và không được tính là một phản hồi đúng hạn. Khi khách nhắn tiếp, hội thoại trở lại hàng chờ. Nếu có tin mới được đồng bộ trong lúc thao tác, hệ thống yêu cầu tải lại trước khi ghi nhận. Hành động được ghi vào nhật ký hệ thống.

## Nội dung, feedback và quality mess

Mẫu AI trích xuất nhu cầu, tên sản phẩm/SKU được khách đề cập, feedback theo chủ đề và cảm xúc, cùng mức tiềm năng mua: cao, vừa, thấp, spam hoặc chưa rõ. Chi tiết có trích dẫn và lý do để kiểm tra; kết quả AI có thể cần người dùng đối chiếu với hội thoại. Khiếu nại không đồng nghĩa với khách tiềm năng thấp.

Mỗi hội thoại được tính một lần cho mỗi nhãn hoặc sản phẩm. Chỉ tổng hợp kết quả mới nhất, còn khớp thời điểm tin nhắn nguồn và được tạo trong khoảng ngày đã chọn, trong các hội thoại xuất hiện ở báo cáo. Hội thoại có tin mới sau khi phân tích được đánh dấu kết quả cũ và tạm loại khỏi tổng hợp cho đến lần phân tích tiếp theo.

## Biểu đồ tiềm năng và sản phẩm

Trong **Tác vụ AI**, admin/owner bấm **Thêm tác vụ tổng hợp sản phẩm** để bật treemap. Hệ thống tạo tác vụ cố định **Tổng hợp sản phẩm CSKH** ngay, không qua wizard hay cấu hình đầu vào, lịch chạy và đầu ra. Mỗi công ty có tối đa một tác vụ này. Tác vụ dùng AI của công ty và ghi lịch sử chạy/chi phí khi gọi AI; đọc cache không tạo lượt chạy mới.

Mở tác vụ và chọn tab **Prompt hệ thống** để xem đầy đủ prompt thực tế đang dùng. Admin/owner có thể chỉnh nội dung rồi bấm **Lưu prompt**. Prompt mới áp dụng cho lần tổng hợp tiếp theo; cache cũ không được dùng cho prompt mới. Thành viên được phép đọc tác vụ chỉ xem prompt, kể cả có quyền sửa/xóa tác vụ thông thường.

Chỉ admin/owner được thêm hoặc xóa tác vụ tổng hợp. Khi chưa thêm hoặc đã xóa, card treemap chỉ hiện **“Đã tắt tính năng tổng hợp sản phẩm, để bật vui lòng đến Tác vụ AI”**, với liên kết đến danh sách tác vụ. Pie chart vẫn hoạt động. Hệ thống không tự tạo lại tác vụ đã xóa.

Khối **Nguồn dữ liệu Messenger** chiếm nửa chiều ngang trên desktop; carousel biểu đồ nằm ở nửa còn lại. Trên điện thoại, hai khối xếp dọc.

- **Phân bố tiềm năng**: biểu đồ vòng gồm đã chuyển đổi, cao, vừa, thấp từ phân tích AI mới trong kỳ; số ở giữa là tổng hội thoại, trỏ vào một mức để xem tỷ lệ của mức đó. Spam và chưa rõ được loại khỏi tỷ lệ. Bấm một mức trong chú thích để xem sản phẩm tương ứng.
- **Sản phẩm được hỏi nhiều nhất**: treemap Top 20, lọc theo đã chuyển đổi, cao, vừa, thấp hoặc tất cả. Mỗi hội thoại chỉ được tính một lần cho mỗi sản phẩm, kể cả khách hỏi lại hoặc có nhiều SKU cùng mẫu. Ô càng to và càng đậm thì càng được hỏi nhiều. Tên sản phẩm luôn hiện đủ; sản phẩm có ô quá nhỏ để đọc nằm trong nút **+n khác**, mở ra danh sách đầy đủ kèm số hội thoại.

AI gom các tên sản phẩm hiện có trong báo cáo về nhóm thống nhất trước khi đếm: bỏ brand **EGO, LS2, BULLDOG, YOHE, ZEUS**, viết mã liền như **FF818**, gộp **Mũ bảo hiểm E-24 / Mũ E-24 / E-24** thành **E-24**. Prompt của tác vụ Messenger Insights cũng áp dụng các yêu cầu này cho phân tích mới. Nội dung trích dẫn gốc được giữ nguyên.

Treemap dùng nhà cung cấp/model AI trong cấu hình AI của công ty. Kết quả gom được cache riêng theo công ty, tác vụ, prompt và danh sách tên nguồn; thay đổi bộ lọc tiềm năng không gọi lại AI. Nếu AI lỗi hoặc trả thiếu tên, giao diện có nút **Thử lại**. Với hơn 500 tên sản phẩm hoặc dữ liệu tên vượt 64 KiB, chọn khoảng ngày ngắn hơn hoặc một Fanpage để gom đầy đủ.

Các mục này là kết quả AI. Chúng không phản ánh việc nhân viên đã chọn giai đoạn “phù hợp”, “chưa phù hợp”, “tiềm năng” trong Meta Business Suite. Hiện chưa xác minh được API công khai đọc mục giai đoạn đó; vì vậy không dùng kết quả AI còn thiếu để đếm nhân viên quên phân loại trên Meta. Xem [nghiên cứu về giai đoạn khách hàng Meta](../research/meta-native-lead-stages.md).

## Phạm vi và phân quyền

Trong **Phân loại**, chọn **Meta** để xem bộ đếm theo nhãn tự tạo trên Meta. Không dùng kết quả AI và không phụ thuộc bộ lọc ngày của KPI phản hồi. Xem [quy trình nhãn Meta](./meta-inbox-labels.md).

**Nguồn phân loại mặc định (Meta hoặc Pancake)** theo cấu hình công ty, giống nhau cho mọi thành viên: hệ thống mở nguồn đang được bật trên nhiều Fanpage hoạt động hơn. Bằng nhau hoặc chưa bật nguồn nào thì mở Meta. Mỗi người vẫn đổi nguồn được trong nút **Phân loại**; lựa chọn đó chỉ giữ trong tab trình duyệt đang mở.

Xem cách thiết lập từng nguồn tại [Nhãn Meta Inbox](./meta-inbox-labels.md) và [Tag Pancake](./pancake.md).

- Dữ liệu hiện nhận diện bên trả lời là **Fanpage**, chưa xác định được nhân viên cụ thể hoặc phân biệt chắc chắn bot với người trực. Dùng số liệu để đánh giá vận hành Fanpage; việc chấm từng nhân viên cần bổ sung dữ liệu phân công/người gửi từ nguồn hỗ trợ.
- Cảnh báo đang nằm trong giao diện. Tính năng này không tự gửi Messenger, email hoặc thông báo ra bên ngoài.
- Mở báo cáo cần **Chất lượng CSKH · Xem**. Đánh dấu đã xử lý và yêu cầu đồng bộ nhãn cần **Chất lượng CSKH · Sửa**. Đổi giờ trực, ngưỡng hoặc cấu hình nhãn cần thêm **Cài đặt hệ thống · Sửa**. Phân tích lại cần **Công việc · Sửa** (Tác vụ AI). Để mở tin nhắn gốc, cần **Hội thoại · Xem**.
- Mỗi đợt kiểm tra tối đa 250 hội thoại có tin khách trong kỳ hoặc có thể còn chờ. Hệ thống đọc lịch sử các hội thoại này để xác định đúng lượt bắt đầu trước kỳ và phản hồi sau kỳ. Số hội thoại đã quét và cảnh báo thời gian không hợp lệ chỉ tính trên các hội thoại được kiểm tra. Trung vị và P90 dùng toàn bộ mẫu phản hồi trong kỳ.
- Backend tự tạo bảng lưu sự kiện xử lý qua cơ chế AutoMigrate hiện có khi khởi động phiên bản mới. Không cần nhập lại tin nhắn; cần chạy tác vụ Messenger để có phân tích nội dung có cấu trúc.
