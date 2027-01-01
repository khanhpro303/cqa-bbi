# Chatbot Đồng nghiệp

## Thiết lập

1. Trong **Người dùng**, liên kết nhân viên với danh tính Zalo trên kênh dùng để giao và nhắc việc. Mở **Cấu hình giao việc** để đặt chức vụ, bộ phận, quản lý trực tiếp và người được phép giao. Chủ đơn vị và quản trị viên có thể giao việc trong đơn vị. Quản lý có thể giao cho cấp dưới trực tiếp. Các phạm vi bổ sung được cấp theo từng người.
2. Trong **Agents AI**, tạo một agent có đối tượng **Nhân viên** và chọn đủ 5 công cụ **Việc nội bộ**: tra việc, lập bản nháp, xác nhận giao việc, cập nhật tiến độ, quản lý hạn và lịch nhắc. Gắn agent vào Bộ điều phối của kênh Zalo cá nhân hoặc OA dùng cho Đồng nghiệp. Mỗi Bộ điều phối chỉ được có đúng một agent Nhân viên giữ công cụ **Xác nhận giao việc** (`internal_work_commit`); agent này nhận mọi tin nhắn riêng của nhân viên trên kênh. Khi một agent Nhân viên khác trong cùng Bộ điều phối đang giữ cuộc chat, tin nhắn trên OA được phân loại rồi chuyển agent như thường lệ.
3. Bật chatbot của đơn vị và trên kênh cần dùng. Với Zalo cá nhân, duyệt cuộc chat riêng và liên kết danh tính Zalo của người nhắn với tài khoản CQA cùng đơn vị. Với OA, cấu hình xác minh chữ ký webhook và liên kết UID của nhân viên với whitelist đang hoạt động trên đúng OA.

## Sử dụng

Đồng nghiệp chạy theo hướng MCP: code không đọc hay đoán chữ trong tin nhắn. AI của agent tự hiểu tin nhắn, tự hỏi lại khi thiếu thông tin và tự gọi công cụ. Cách AI làm việc nằm trong prompt **Đồng nghiệp: giao việc, theo dõi và nhắc việc qua chat** ở **AI Engines → Prompt cho các tác vụ AI → Việc nội bộ**, sửa được như mọi prompt khác, trừ phần định dạng cố định ở cuối (gồm quy tắc báo tin cho cả nhóm). Mỗi lượt, AI nhận kèm giờ hiện tại của đơn vị và tên người đang nhắn.

- **Giao việc.** Nhắn riêng Đồng nghiệp trên Zalo cá nhân hoặc trong inbox OA, ví dụ «Chào @Bbi Mia Mỹ Anh và @Bbi - Châu Châu. Hạn thông báo khách về 3 CTKM KM2702, KM2701, KM2612 (file PDF) là 15:00 hôm nay…». Tag Zalo, tên đầy đủ hay một phần tên đều được; nếu tên trùng nhiều người hoặc người đó ngoài phạm vi bạn được giao, AI hỏi lại kèm danh sách người bạn được giao. File và ảnh gửi trong 30 phút gần nhất được giữ lại để đính kèm. Để giao trong nhóm, nói tên nhóm Zalo nội bộ.
- **Xác nhận.** AI lập bản nháp bằng `internal_work_plan` và đọc lại tóm tắt: người nhận, hạn, giờ nhắc, file, nhóm. Bạn đồng ý theo cách tự nhiên («ok giao đi», «chuẩn rồi») ở tin nhắn tiếp theo thì AI mới gọi `internal_work_commit`. Hệ thống từ chối tạo việc ngay trong lượt vừa lập nháp, nên bot không thể tự giao khi chưa ai đồng ý. Bản nháp hết hạn sau 30 phút. Gọi lại commit cho cùng bản nháp không tạo thẻ trùng. Khi câu trả lời gửi lỗi và hệ thống chạy lại tin nhắn, việc đã tạo không bị tạo lại, tiến độ và lời nhắc đã ghi không bị ghi lại.
- **Hỏi về nhóm nội bộ.** Trong chat riêng, nhân viên hỏi được «công ty có những nhóm nội bộ nào», «nhóm Sales có ai». Bot đọc nhóm đang quản lý trong CRM bằng `internal_work_groups`: tên nhóm, kênh, nhân viên. Nhân viên chỉ thấy nhóm mà họ được gửi việc vào và tên người họ được giao việc, nên người không có quyền giao việc sẽ không thấy nhóm nào. Chủ đơn vị và quản trị viên thấy mọi nhóm gắn nhãn nội bộ, kèm lý do khi nhóm chưa dùng được. Khả năng này có sẵn với mọi agent Nhân viên trong chat riêng đã xác thực, không cần chọn công cụ.
- **Báo tin cho cả nhóm.** Chủ đơn vị hoặc quản trị viên nhắn riêng Đồng nghiệp, ví dụ «Hãy báo vào group Sales nhớ nhắc khách đặt hàng Lễ 1/1/2027 trước 16:00 hôm nay». Bot soạn tin, đọc lại nguyên văn và tên nhóm, rồi hỏi «gửi luôn nhé?». Bạn đồng ý ở tin nhắn sau thì bot gửi một tin vào nhóm, đầu tin ghi tên bạn. Ngay trước khi gửi, hệ thống kiểm tra lại quyền và thành viên đang ở trong nhóm Zalo; có người ngoài danh sách nhân viên của nhóm trong CRM thì không gửi và nói lý do (trên Zalo OA, nhân viên có trong CRM mà chưa vào nhóm Zalo cũng vậy). Nhờ báo nhiều nhóm trong một tin nhắn thì bot soạn riêng cho từng nhóm; soạn tin mới ở tin nhắn sau thì các bản chưa gửi trước đó bị bỏ và bot nói lại. Mỗi bản soạn chỉ gửi một lần, hết hạn sau 30 phút. Nhóm vừa nhận tin của bạn trong 30 phút gần nhất thì bot nói rõ trước khi hỏi gửi thêm. Nếu Zalo không trả lời rõ, bot nhờ bạn xem trong nhóm và không tự gửi lại. Tin chung không tạo thẻ việc và không theo dõi ai đã xong; muốn theo dõi thì giao việc cho từng người. Mỗi lần gửi được ghi trong **Nhật ký hệ thống**.
- **Nhờ gửi tin cho một người.** Nhắn riêng bot, ví dụ «10h30 gửi tin này cho Lê Tuấn Anh: …»: bot gửi hoặc hẹn giờ gửi tin, không tạo việc. Xem [Nhờ bot gửi và hẹn tin](#nho-gui-tin).
- **Nhờ làm việc trong ứng dụng.** Nhắn riêng bot, ví dụ «tạm dừng chiến dịch Tết» hoặc «giao agent Tra cứu xem tồn FF901»: bot làm theo đúng quyền của bạn, sau khi bạn đồng ý. Xem [Nhờ bot làm việc trong ứng dụng](#nho-lam-tren-app).
- **Hỏi kho ghi chú công ty.** Nhân viên nhắn riêng, ví dụ «công ty có bao nhiêu phòng ban», bot tìm trong [kho Google Drive](./drive-knowledge.md#hoi-tren-zalo) và trả lời kèm tên ghi chú. Chỉ có khi agent Nhân viên được tick **Tìm trong kho Google Drive**, và chỉ trong ghi chú mở cho mọi nhân viên.
- **Train second brain.** Nhân viên có quyền **Train second brain** nhắn riêng điều cần nhớ, ví dụ «ghi vào second brain: hàng khuyến mãi không đổi trả», hoặc gửi file rồi nhắn «nạp vào tri thức» (xem [Nạp từ file](./drive-knowledge.md#train-file)). Bot soạn ghi chú theo `AGENTS.md` của [kho Google Drive](./drive-knowledge.md#train-bang-chat), app gửi nguyên văn bản soạn kèm mã. Nhắn `LƯU 4821` (đúng mã ở cuối bản soạn, viết riêng một dòng) thì bot mới ghi lên Drive. Lần đầu dùng từ một Zalo, bot gửi liên kết để người nhắn xác nhận Zalo đó là của mình. Có sẵn với mọi agent Nhân viên, không cần chọn công cụ. Ghi chú dài, ghi chú cho khách hoặc đổi quyền đọc thì bot gửi [liên kết](./drive-knowledge.md#train-lien-ket) để xem và bấm lưu trên trình duyệt. Ghi chú cho riêng bộ phận hoặc chưa chốt quyền thì nhắn ở Hỏi CQA.
- **Hạn và lịch nhắc.** AI tự đổi «15h», «3h chiều», «thứ 6 10h»… thành giờ cụ thể. Theo prompt mặc định, AI nhắc người chưa xong 30 phút trước hạn nếu bạn không nói khác; bạn có thể dặn giờ nhắc, nhắc lặp lại hoặc không cần nhắc. Sau khi đã giao, nhắn «nhắc lại Châu lúc 14h», «đổi kênh nhắc việc KM2702 sang OA BBI», «dừng nhắc việc KM2702» hay «nhắc ngay đi» thì AI gọi `internal_work_reminder`.
- **Không nói hạn.** Kênh bật [AI tự đặt hạn](./staff-alerts.md#nhac-han-viec) thì AI chọn mức gấp, hệ thống tính hạn và đưa vào bản nháp kèm dòng nói đó là hạn đề xuất; bạn đồng ý hoặc nói hạn khác. Kênh không bật thì việc không có hạn như trước.
- **Đổi hạn sau khi giao.** Nhắn «dời hạn việc KM2702 sang 10h mai» hoặc «bỏ hạn việc KM2702». Người giao, quản lý trực tiếp của người phụ trách, chủ đơn vị và quản trị viên đổi được. Lịch nhắc một lần và tin báo tới hạn cho người giao dời theo, lịch nhắc đang trong giờ làm việc thì vẫn nằm trong giờ làm việc; lịch nhắc lặp lại giữ nguyên. Một đợt giao nhiều người mà các thẻ có hạn khác nhau thì người giao nhận tin ở từng hạn, chỉ liệt kê thẻ đã tới hạn.
- **Nhân viên báo tiến độ.** Nhân viên nhắn riêng Đồng nghiệp, ví dụ «em xong rồi ạ» hay «chưa xong, khoảng 14h50 xong». AI tra việc đang mở của người đó, hỏi lại nếu có nhiều việc, rồi gọi `internal_work_progress`. Trạng thái **Đã xong** dừng các lịch nhắc còn chờ của thẻ.
- **Trả lời ngay tin giao việc, tin nhắc việc.** Nhân viên trích dẫn (Trả lời) tin bot đã nhắn riêng rồi nhắn «xong rồi»: hệ thống tự nối tin với đúng việc, nên không cần từ khóa mở phiên, không cần mã việc, kể cả khi có nhiều việc đang mở. Bot ghi xong thì nhắn lại trạng thái. Lượt nào chưa đổi được trạng thái hay giờ hẹn thì hệ thống đọc lại thẻ và [ghi trạng thái thật dưới câu trả lời](#trang-thai-that). Có trên Zalo cá nhân và OA, cho cả tin báo việc bot tự ghi. Tin gửi trước khi có tính năng này thì không nối được; tin nằm trong nhóm thì xem mục dưới. Cách AI xử lý sửa ở prompt **Đồng nghiệp: nhân viên trả lời tin về một việc**. Xem [điều kiện và trường hợp kênh không có Đồng nghiệp](./staff-alerts.md#tra-loi-tin-bao-viec).
- **Báo tiến độ trong nhóm nội bộ.** Nhóm nào đã bật [Báo tiến độ việc ngay trong nhóm](#trong-nhom) thì nhân viên trích dẫn tin việc của bot, hoặc gọi bot kèm mã việc, để báo tiến độ ngay tại đó.
- **Việc bot tự ghi từ chat.** Việc bot ghi nhận khi đọc hội thoại với khách cũng nằm trong câu trả lời «tôi có việc gì», và người phụ trách báo tiến độ như trên. Loại việc này không có người giao và giờ dự kiến: hẹn giờ xong thì bot ghi vào ghi chú. Việc có thể có hạn, người phụ trách đổi được bằng «đổi hạn việc #mã sang 15h mai», và [chỉ được nhắc theo hạn](./staff-alerts.md#nhac-han-viec), không đặt giờ nhắc riêng được. Nói rõ là việc nào, vì khi chỉ nhắn «xong rồi» bot hiểu là việc có người giao. Quyền giống trên web: người phụ trách, chủ đơn vị và quản trị viên. Muốn xem riêng một loại thì hỏi «việc bot tự ghi» hoặc «việc được giao».
- **Quản lý hỏi tiến độ.** Hỏi tự do trong chat: «KM2702 tới đâu rồi?», «Mia còn việc gì chưa xong?». AI dùng `internal_work_find` và trả lời từng người: trạng thái, giờ dự kiến, quá hạn, chưa nhận được tin.
- **Báo lại cho người giao, không cần hỏi.** Khi người phụ trách đổi trạng thái, hẹn giờ xong hoặc ghi chú, Đồng nghiệp nhắn riêng người giao một tin tiến độ; các cập nhật trong khoảng một phút được gộp thành một tin. Đúng giờ hạn, nếu còn người chưa xong, người giao nhận thêm một tin liệt kê ai chưa xong; xong hết trước hạn thì không có tin này. Người giao tự cập nhật thì không nhận tin. Việc giao qua chat báo lại cho người giao trong cuộc chat riêng nhận lệnh. Gửi lỗi được thử lại ba lần, cách nhau 5 phút.
- **Mẫu tin.** Tin giao việc, tin nhắc, tin báo tiến độ và tin tới hạn cho người giao là các mẫu tin trong **AI Engines → Prompt cho các tác vụ AI → Việc nội bộ**, sửa được nội dung và giữ các ô `{...}`. Dòng `{neu_tra_loi}` hiện khi người nhận trả lời ngay tin đó được, dòng `{neu_nhan_rieng}` hiện khi phải nhắn riêng (tin trong nhóm chưa bật báo tiến độ, hoặc kênh chưa bật bot trả lời). Đơn vị đã sửa mẫu tin từ trước thì mẫu đang dùng giữ nguyên, tự thêm hai dòng này nếu muốn.
- Vào **Ghi nhớ hội thoại → Việc nội bộ** để xem Kanban hoặc Danh sách. Dùng nút **Tạo việc** để giao thủ công. Tại thẻ có thể chọn lịch nhắc một lần, hằng giờ, hằng ngày hoặc hằng tuần, xem trạng thái gửi, kéo thả và cập nhật giờ dự kiến.
- Bảng Kanban luôn vừa khung cửa sổ: các cột nằm ngang (kéo ngang để xem thêm cột), mỗi cột tự cuộn thẻ của nó. Kéo thẻ để đổi thứ tự hoặc chuyển sang cột khác; thứ tự này dùng chung cho mọi người. Có thể thu gọn một cột bằng nút ⇥⇤ (chỉ áp dụng cho máy của bạn).
- Chủ đơn vị và quản trị viên có thể **Thêm cột**, đổi tên (bấm vào tên cột), đổi màu, kéo tiêu đề cột để sắp xếp và xóa cột. Mỗi cột thuộc một nhóm trạng thái: Cần làm, Đang làm, Đã xong hoặc Đã hủy. Kéo thẻ vào cột nào thì việc chuyển sang trạng thái của cột đó, nên bot, lịch nhắc và báo cáo cho quản lý vẫn chạy như cũ. Đổi trạng thái và vị trí thẻ được lưu cùng một lần: nếu không lưu được, thẻ và trạng thái việc đều giữ như cũ. Trong lúc thẻ đang lưu, thẻ hiện vòng xoay và chưa kéo tiếp được. Thả thẻ ra ngoài các cột thì không có gì thay đổi. Khi bot đổi trạng thái việc, thẻ tự về cột đầu tiên của trạng thái mới; nếu sau đó việc quay lại trạng thái cũ, thẻ về lại cột người ta đã đặt. Bấm **Thêm việc** ở cuối một cột Cần làm thì việc mới nằm cuối cột đó. Mỗi trạng thái Cần làm, Đang làm, Đã xong luôn giữ ít nhất một cột; xóa cột thì các thẻ trong đó chuyển, giữ nguyên thứ tự, xuống cuối cột đầu tiên cùng trạng thái. Việc đã hủy chỉ hiện trên bảng khi có cột Đã hủy.

Lịch được lưu trong CQA và kiểm tra mỗi phút. Với việc giao qua chat, mặc định bot nhận lệnh gửi việc và nhắc riêng từng nhân viên đã liên kết trên kênh đó. Chọn **Nhắc qua** trên thẻ hoặc nói rõ tên kênh nhắc trong chat để đổi riêng kênh này. Với Zalo cá nhân, cuộc chat riêng của người nhận cần được duyệt trên tài khoản bot. Việc tạo từ Kanban dùng đường gửi OA hiện có cho tin giao việc. Người giao có thể đổi **Gửi qua** sang nhóm Zalo nội bộ khi tạo việc trên Kanban. Nhóm phải là GMF do OA quản lý, có liên kết CRM và danh sách thành viên trùng với danh sách nhân viên whitelist đang hoạt động trên OA đó. Nhân viên cần có mặt trong danh sách thành viên đã xác minh của nhóm và có quyền giao cho người nhận. Chủ đơn vị và quản trị viên có thể dùng các nhóm nội bộ hợp lệ của đơn vị. Bot kiểm tra lại quyền giao, cấu hình nhóm và thành viên Zalo trước khi gửi. Nếu các thông tin này thay đổi, CQA ghi lý do dừng trong lịch sử.

Tin giao việc gửi trực tiếp PDF tối đa 5 MB và ảnh JPG/PNG tối đa 1 MB. Nếu giao chung một đợt trong nhóm, mỗi tệp đính kèm dùng chung được gửi một lần cho cả nhóm. Khi gửi vào nhóm nội bộ, bot dùng UID whitelist trên OA của nhóm để tag người phụ trách. Bản xem trước phải được xác nhận lại nếu liên kết UID đổi. Với tệp kênh từ chối hoặc không hỗ trợ, có thể mở liên kết trên tin để xem bản gốc sau khi đăng nhập CQA. Tin nhắc định kỳ kèm liên kết thẻ. Lịch sử hiển thị kết quả từng tệp. Bot thử tối đa ba lần đối với lỗi đọc tệp có thể phục hồi hoặc khi đã biết Zalo chưa nhận tệp. Tin giao việc hoặc tin nhắc bị Zalo từ chối (ví dụ nhân viên chưa quan tâm OA) cũng chỉ được thử ba lần, cách nhau 5 phút; sau đó lịch sử thẻ ghi lý do và câu trả lời tiến độ trong chat báo «chưa gửi được tin cho người nhận». Tệp có kết quả gửi chưa xác định được giữ lại trong lịch sử để đối soát.

Các công cụ chỉ chạy trong lượt chat riêng đã xác thực (Zalo cá nhân đã duyệt, hoặc OA có chữ ký webhook hợp lệ) của nhân viên đã liên kết. Riêng tra việc và cập nhật tiến độ còn chạy trong [nhóm nội bộ đã bật](#trong-nhom) và khi [nhắn riêng với Internbot](#internbot), nơi không cần duyệt cuộc chat. Quyền giao việc, quyền xem và quyền cập nhật được kiểm tra lại trong từng công cụ, không dựa vào lời AI.

Nhân viên có trong whitelist nhưng chưa gắn tài khoản CQA thì bot vẫn nhận là nhân viên, nhưng lượt đó không có công cụ việc nội bộ. Bot nói rõ lý do và nhờ chủ đơn vị hoặc quản trị viên gắn ở **Người dùng → Whitelist nhân viên Zalo OA**, cột **Người dùng hệ thống**. Lời dặn này sửa ở prompt **Việc nội bộ: Zalo của nhân viên chưa gắn tài khoản CQA**.

## Trạng thái thật dưới câu trả lời {#trang-thai-that}

Thẻ chỉ đổi trạng thái khi AI gọi công cụ cập nhật thành công, không đổi theo lời AI. Khi nhân viên trả lời tin về một việc mà sau lượt đó thẻ vẫn như cũ, hệ thống nối thêm trạng thái đang có trên thẻ, ví dụ:

> Trạng thái trên thẻ lúc này: việc #T085781031133 đang ở Cần làm.
> Việc đã xong thì bạn trả lời (trích dẫn) lại tin báo việc, hoặc đổi trạng thái ở trang Việc nội bộ nhé.

- Có ở chat riêng trên Zalo OA, Zalo cá nhân và trong [nhóm nội bộ đã bật](#trong-nhom). Hệ thống so thẻ trước và sau lượt, không đoán theo câu chữ, nên trong chat riêng, nhắn «ok» hay hỏi về việc cũng có dòng này. Trong nhóm, tin bot không trả lời thì không có.
- Chỉ ghi chú thì trạng thái vẫn chưa đổi, nên dòng này vẫn hiện. Dòng thứ hai chỉ hiện khi thẻ còn mở và người nhắn được cập nhật việc đó.
- Sửa câu này ở mẫu tin **Đồng nghiệp: trạng thái thật của thẻ dưới câu trả lời**, phải giữ `{cac_viec}`.
- Chưa áp dụng khi nhân viên nhắn «xong rồi» mà không trích dẫn tin việc trong chat riêng, và ở Internbot.

## Nhờ bot gửi và hẹn tin {#nho-gui-tin}

Nhắn riêng bot, ví dụ «10h30 gửi tin này cho Lê Tuấn Anh: …» hoặc «nhắn anh Huy là hàng đã về». Đây không phải giao việc: không có thẻ việc và không theo dõi ai đã xong.

- **Người nhận** là hội thoại ở trang [Tin nhắn](/usage/messages), không phải danh sách nhân viên được giao việc. Trùng tên thì bot hỏi lại. Người chưa từng có hội thoại với kênh nào của công ty thì chưa gửi được.
- **Duyệt trước khi gửi.** App hiện nguyên văn tin, nơi nhận, tài khoản gửi và giờ gửi ngay dưới câu trả lời. Bạn đồng ý ở tin nhắn sau thì tin mới đi, hoặc được hẹn tới đúng giờ. Bản nháp hết hạn sau 30 phút.
- **Đổi giờ, đổi nội dung, gửi luôn hoặc hủy** tin đã hẹn cũng nhắn ở đây, và cũng chờ bạn đồng ý.
- **Quyền giống [Hỏi CQA](./app-chat.md#hen-gio-gui-khach)**: cần **Sửa** ở mục Hội thoại; gửi bằng Zalo công ty cần thêm **Nhắn bằng Zalo công ty**. Các giới hạn về giờ hẹn cũng như vậy. Chỉ gửi chữ; tin dài quá một tin Zalo thì gửi ở trang Tin nhắn.
- **Đến giờ mà không gửi được** thì app báo trong Hỏi CQA, có chấm đỏ.

Có sẵn với mọi agent Nhân viên trong chat riêng đã xác thực, trên Zalo OA, Chatbot Zalo cá nhân và Internbot, không cần chọn công cụ (`message_customer`). Đoạn app hiện để duyệt sửa được ở **AI Engines → Prompt cho các tác vụ AI → CRM**.

## Nhờ bot làm việc trong ứng dụng {#nho-lam-tren-app}

Nhắn riêng bot để tìm và thao tác trên [các trang mà Hỏi CQA làm được](./app-chat.md#thao-tac-tren-cac-trang): chiến dịch, nhóm, khách, kênh, tác vụ, khiếu nại, tài liệu, giao dịch SePay, trợ lý riêng... và để giao việc cho agent của công ty.

- **Quyền** là quyền của bạn trên chính trang đó, kiểm tra lúc soạn và lần nữa lúc làm. Giao việc cho agent cần quyền **Agents AI**.
- **Duyệt trước khi làm.** App hiện tên thao tác, mục và từng thay đổi ngay dưới câu trả lời. Bạn đồng ý ở tin nhắn sau thì bot mới làm, một lần. Bản nháp hết hạn sau 30 phút; mục đã bị người khác đổi trong lúc chờ thì bot không làm và báo soạn lại.
- **Chỉ làm trong ứng dụng:** xóa (kể cả đưa người ra khỏi nhóm, bỏ bớt chủ nhóm), gửi chiến dịch ngay, cho chiến dịch chạy, sửa nội dung, nhóm nhận hoặc lịch của chiến dịch đang chạy, gửi đối soát cho khách ngay và bật lịch gửi đối soát. Bot nói rõ và mời bạn làm trên trang hoặc qua Hỏi CQA.
- **Việc giao cho agent** chạy nền. Kết quả và câu hỏi của agent báo trong Hỏi CQA, không báo vào chat Zalo.
- **Chưa có trên Zalo:** đọc nội dung hội thoại khách, kết quả chấm từng hội thoại, nhật ký thông báo, tra web, vẽ biểu đồ. Các việc này làm ở Hỏi CQA.
- Không có công cụ cho việc bạn nhờ thì bot được dặn nói rõ là chưa làm và chỉ chỗ làm, không đổi sang giao việc nội bộ.

Có sẵn với mọi agent Nhân viên trong chat riêng đã xác thực, trên Zalo OA, Chatbot Zalo cá nhân và Internbot, không cần chọn công cụ (`app_find`, `app_do`, `give_agent_work`, `app_commit`). Đoạn app hiện để duyệt sửa được ở **AI Engines → Prompt cho các tác vụ AI → Việc nội bộ**.

## Nhắn riêng với Internbot {#internbot}

Trên kênh Zalo cá nhân ở chế độ Internbot, nhân viên đã liên kết nhắn riêng thì bot trả lời thẳng cho họ. Nếu agent Đồng nghiệp phục vụ kênh đó, họ dùng được hai việc: **tra việc** và **báo tiến độ**. Tiến độ được ghi thật vào thẻ, theo đúng quyền như trên Đồng nghiệp.

- [Thao tác trong ứng dụng](#nho-lam-tren-app) bạn đã đồng ý cũng được làm thật.
- Ngoài tin bạn [nhờ gửi hoặc hẹn](#nho-gui-tin) và đã đồng ý, Internbot không tự nhắn trước cho ai, nên giao việc mới, đặt lịch nhắc và gửi tin vào nhóm làm ở Zalo OA, Zalo cá nhân chế độ Chatbot hoặc trang **Việc nội bộ**.
- Trích dẫn tin giao hoặc nhắc việc cũ trên kênh này thì nội dung chỉ được ghi chú vào việc. Muốn đổi trạng thái thì nhắn không trích dẫn.
- Đặt đơn, sửa đơn và ghi khiếu nại mới trên Internbot vẫn chỉ giả lập.
- Nhắn “nhớ giúp anh…”, hỏi lại hoặc bỏ điều đã dạy được như chat riêng trên Zalo OA, theo đúng [quyền Trí nhớ AI](./agent-memory-permissions.md#ai-duoc-xem-va-sua).
- Hỏi về nhóm nội bộ và [đọc số liệu trong app](./app-read.md) chưa có trên Internbot.
- Cách bot trả lời sửa ở các prompt **Internbot: trả lời riêng nhân viên** và **Việc nội bộ: tra và báo tiến độ qua Internbot**.

## Báo tiến độ trong nhóm nội bộ {#trong-nhom}

Chủ đơn vị hoặc quản trị viên bật cho từng nhóm: **CRM → Nhóm CRM → Sửa nhóm → Báo tiến độ việc ngay trong nhóm**, hoặc nhờ [Hỏi CQA](./app-chat.md). Mặc định tắt. Chỉ nhóm đánh dấu **Nhóm nội bộ** mới bật được; nhóm có mã khách hay khách hàng thì không bao giờ. Bỏ đánh dấu nội bộ thì công tắc tự tắt.

| Tình huống | Bot làm gì |
|---|---|
| Trích dẫn tin việc của bot, hoặc gọi bot kèm mã việc (T và 12 số) | Ghi đang làm, đã xong, giờ dự kiến hoặc ghi chú, rồi nhắn lại trạng thái vừa ghi. Thẻ chưa đổi thì kèm [trạng thái thật](#trang-thai-that) |
| Người nhắn là người phụ trách, người giao, quản lý trực tiếp, chủ đơn vị hoặc quản trị viên | Được ghi. Với việc bot tự ghi từ chat: người phụ trách, chủ đơn vị, quản trị viên |
| Người khác báo hộ | Không ghi, nói rõ ai phụ trách |
| Hỏi về việc | Chỉ trả lời việc của nhóm đó: giao vào nhóm, bot ghi từ nhóm, hoặc đã báo trong nhóm |
| Giao việc mới, hủy, mở lại, đổi lịch nhắc, xem «việc của tôi» | Không làm trong nhóm, mời nhắn riêng hoặc làm trên app |
| Zalo chưa gắn tài khoản CQA | Không ghi, báo cần gắn tài khoản |
| Trò chuyện khác trong nhóm | Như trước. Bot không tự đoán việc từ câu chuyện |

Kênh cần bật chatbot, bật bot trả lời trong nhóm và có agent Đồng nghiệp. Chưa có agent Đồng nghiệp (hoặc agent còn chạy trên Langflow) thì bot chỉ ghi chú nội dung vào việc được trích dẫn, không đổi trạng thái.

Lượt trong nhóm chỉ có hai công cụ `internal_work_find` và `internal_work_progress`, trong phạm vi việc của nhóm, và chỉ ghi vào đúng việc mà tin nhắn trích dẫn hoặc nêu mã. Ngay lúc ghi, hệ thống kiểm tra lại nhóm còn là nội bộ, công tắc còn bật và người nhắn còn là nhân viên. Tin giao việc và tin nhắc gửi vào nhóm đã bật ghi «trả lời (trích dẫn) ngay tin này» thay cho «nhắn riêng chatbot». Cách AI xử lý sửa ở prompt **Đồng nghiệp: nhân viên báo tiến độ trong nhóm nội bộ**.
