# Kết nối và vận hành Zalo cá nhân

Kênh **Zalo cá nhân** đưa bản sao hội thoại 1:1 và nhóm vào CQA để đọc, phân tích và dùng cho các luồng được cấp quyền. Kênh nhận dữ liệu qua dịch vụ gateway riêng, vì vậy cách kết nối khác Zalo OA.

::: tip Trả lời khách ngay trong CQA
Mở **Tin nhắn** để đọc và [trả lời khách](./messages.md#tra-loi-khach), chat riêng hay nhóm, bằng chính tài khoản Zalo đã kết nối. [Zalo riêng của nhân viên](#zalo-nay-cua-ai) thì chỉ người đó nhắn được. Kênh đặt ở chế độ Chatbot, Internbot hay chỉ đồng bộ đều trả lời được. Bật chatbot hoặc Internbot là một cấu hình riêng của kênh.
:::

## Ai có thể thao tác

- Người có quyền xem **Kênh chat** mở được chi tiết và lịch sử kênh.
- Người có quyền sửa **Kênh chat** tạo kênh, đổi cài đặt, kết nối gateway và yêu cầu lấy tin mới.
- Owner hoặc admin duyệt truy cập, liên kết danh tính, đổi chế độ Chatbot/Internbot và chọn [Zalo này của ai](#zalo-nay-cua-ai).
- Xóa toàn bộ hội thoại của kênh hoặc xóa cả kênh cần quyền xóa **Kênh chat**.

Một số khối như giao nhiệm vụ Sales còn phụ thuộc quyền của module tương ứng. Nếu không thấy một tab hoặc nút, hãy kiểm tra vai trò và quyền trong workspace trước.

## Tạo và kết nối kênh

1. Vào **Kênh chat → Kết nối kênh mới**.
2. Chọn **Zalo cá nhân** và đặt tên dễ nhận biết.
3. Chọn phạm vi đồng bộ **Tất cả**, **Chat 1:1** hoặc **Nhóm**.
4. Chọn chu kỳ lấy dữ liệu và có lưu file hay không.
5. Owner/admin có thể chọn **Chatbot** hoặc **Internbot** ngay khi tạo. Có thể đổi lại trong cài đặt kênh.
6. Bấm **Tạo kênh Zalo cá nhân**. CQA mở trang chi tiết kênh.
7. Trong tab **Chung**, bấm **Bắt đầu kết nối**. Khi mã QR xuất hiện, mở Zalo trên điện thoại, quét mã và xác nhận đăng nhập.
8. Chờ trạng thái chuyển sang **Đã kết nối**, rồi bấm **Đồng bộ ngay**.
9. Mở **Danh sách chat** để kiểm tra hội thoại vừa nhập.

Nếu QR hết hạn, bấm **Lấy mã QR mới**. Nếu đã có phiên nhưng bị gián đoạn, dùng **Kết nối lại**. Nút làm mới cạnh trạng thái chỉ đọc lại trạng thái gateway.

## Đọc trang chi tiết kênh

| Tab | Nội dung chính |
| --- | --- |
| **Chung** | Trạng thái gateway, QR, tài khoản đã kết nối, phạm vi và chu kỳ đồng bộ. |
| **Nhân viên và khách** | Liên kết tài khoản Zalo với nhân viên hoặc khách trong CQA, xem [ai chưa liên kết trên bot này](#nhan-vien-chua-lien-ket), cấu hình giao nhiệm vụ và chọn [Zalo này của ai](#zalo-nay-cua-ai). |
| **Duyệt truy cập** | Owner/admin duyệt hoặc từ chối chat 1:1 và nhóm được phép dùng các luồng bot. Tab chỉ hiện khi chế độ hiện tại cần duyệt. |
| **Kỹ thuật** | Endpoint và trạng thái tích hợp dành cho người vận hành hệ thống. Không chia sẻ mã bảo mật kết nối. |
| **Lịch sử** | Các lần nhập dữ liệu thành công hoặc lỗi, có bộ lọc chỉ xem lỗi. |

Số **Tổng cuộc chat** mở thẳng trang **Tin nhắn** và lọc theo kênh hiện tại.

## Zalo này của ai {#zalo-nay-cua-ai}

Thẻ **Zalo này của ai?** trong tab **Nhân viên và khách** quyết định ai được nhắn khách bằng tài khoản này từ CQA. Owner hoặc admin chọn; người khác chỉ xem.

| Lựa chọn | Ai nhắn được từ trang **Tin nhắn** | Bot |
| --- | --- | --- |
| **Zalo công ty** (mặc định) | Người có quyền Sửa **Hội thoại** và quyền **Nhắn bằng Zalo công ty** | Bật được Chatbot hoặc Internbot |
| **Zalo riêng của nhân viên** | Chỉ người được chọn, không cần quyền **Nhắn bằng Zalo công ty** | Không bật được |

Để một nhân viên nhắn bằng Zalo của họ trong CQA:

1. [Tạo kênh Zalo cá nhân](#tao-va-ket-noi-kenh) cho họ và nhờ họ quét mã QR bằng điện thoại của mình. Mỗi Zalo là một kênh.
2. Mở tab **Nhân viên và khách**, chọn **Zalo riêng của nhân viên**, chọn tên họ rồi bấm **Lưu**.
3. Kiểm tra họ có quyền Sửa **Hội thoại**.

- Zalo đang làm việc cho công ty thì dừng việc đó trước rồi mới chọn được **Zalo riêng của nhân viên**: tắt Chatbot hoặc Internbot, tắt nhận giao việc Sales, bỏ chọn các nhóm nhận thông báo trong cài đặt kênh. Sau khi chọn, bot, giao việc Sales và nhóm nhận thông báo không bật lại được trên kênh đó.
- Người đó rời workspace hoặc kênh nối sang tài khoản Zalo khác thì không ai nhắn được bằng Zalo này cho tới khi chọn lại chủ. Kênh không tự trở thành Zalo công ty.
- **Bot trên Zalo cá nhân của công ty tự nhận ra Zalo này là của nhân viên đã chọn**, không cần liên kết thêm và không xem họ là khách. Trong nhóm khách, bot áp dụng đúng quyền của nhân viên đó. Nhắn riêng với bot thì họ cần có trong **Người dùng → Whitelist nhân viên Zalo OA**, với cột **Người dùng hệ thống** là đúng tài khoản CQA của họ; chưa có, hoặc Zalo chưa có chủ, thì bot im lặng. Tắt người đó trong whitelist thì bot thôi trả lời họ cả trong nhóm.
- Trong nhóm của Zalo OA, bot chưa tự nhận ra Zalo này vì OA dùng loại mã khác. Thêm họ vào Whitelist nhân viên Zalo OA.
- Zalo riêng của nhân viên không có trong danh sách chọn kênh của chiến dịch, nhiệm vụ bán hàng và lịch bật bot, không nhận thêm nhóm khách trong CRM. Báo cáo vận hành để mặc định lấy mọi kênh cũng bỏ qua; chọn đích danh kênh đó thì báo cáo vẫn lấy.
- Lịch bật bot đã chọn đích danh kênh này từ trước sẽ báo lỗi ở lần chạy kế tiếp, để bạn mở lịch và bỏ chọn kênh đó.
- Tin báo nội bộ gửi riêng cho một nhân viên được liên kết trên kênh này vẫn đi từ Zalo đó. Muốn đổi, chọn người nhận trên kênh khác.
- Người có quyền Xem **Hội thoại** đọc được các chat đã đồng bộ. Nếu chỉ cần chat công việc, chọn phạm vi đồng bộ **Nhóm** khi tạo kênh.
- **Mỗi lần chỉ nên thêm vài Zalo.** Mọi tài khoản dùng chung một dịch vụ gateway với bot, và gateway chậm dần theo tổng số tin đã lưu của tất cả tài khoản. Thêm xong, theo dõi vài ngày xem bot còn trả lời nhanh không rồi mới thêm tiếp.

## Liên kết nhân viên và khách

Liên kết danh tính giúp hệ thống biết một tài khoản Zalo là nhân viên hay khách trong CQA. Đây là bước quan trọng trước khi dùng các quyền đọc ERP, giao việc hoặc các hành vi dành riêng cho khách đã xác thực.

1. Mở tab **Nhân viên và khách**.
2. Chọn chat hoặc người gửi đã được đồng bộ.
3. Chọn loại **Nhân viên** hoặc **Khách hàng** và bản ghi tương ứng trong CQA.
4. Kiểm tra đúng người rồi lưu liên kết.

### Nhân viên chưa liên kết trên bot này {#nhan-vien-chua-lien-ket}

Mỗi bot nhận ra nhân viên theo liên kết của chính kênh đó, nên một người đã liên kết ở bot này vẫn có thể là người lạ ở bot khác. Khung **Chưa liên kết trên bot này** trong tab **Nhân viên và khách** liệt kê những người còn thiếu.

- Bấm tên để liên kết. Ai đã nhận mã mà chưa gửi cho bot thì hiện riêng ở dòng đang chờ.
- Ai đã liên kết, hoặc nhắn bằng [Zalo riêng](#zalo-nay-cua-ai) đã gắn cho họ, thì không nằm trong danh sách. Người vừa được gắn Zalo riêng có thể còn hiện tên cho tới tin nhắn đầu tiên của họ với bot.
- Thiếu người chưa liên kết thì kiểm tra họ đã có trong Whitelist nhân viên Zalo OA và đang bật ở mục **Người dùng**.
- Kênh đặt là **Zalo riêng của nhân viên** không có khung này vì không chạy bot.

Không liên kết chỉ dựa vào tên hiển thị. Hai tài khoản có thể trùng tên, và danh tính Zalo khác với tài khoản đăng nhập CQA.

## Duyệt chat và nhóm

Owner/admin xử lý các mục chờ trong tab **Duyệt truy cập**. Hãy kiểm tra loại hội thoại, tên và danh tính đã liên kết trước khi duyệt.

- Duyệt chat 1:1 chỉ cho phép luồng đã cấu hình xử lý đúng người đó.
- Duyệt nhóm cần xác nhận đúng mục đích và thành viên của nhóm.
- Từ chối một mục đang chờ sẽ giữ bot không xử lý mục đó.
- Chatbot thường và Internbot có chính sách, công cụ và nơi chuyển tiếp riêng. Việc duyệt không tự bật bot toàn hệ thống.

## Từ khóa mở phiên {#tu-khoa-mo-phien}

Dành cho chế độ Chatbot. Ô **Từ khóa mở session** để trống thì ai đã được duyệt chat nhắn riêng là bot trả lời. Có đặt thì nhân viên và khách đều phải gõ khi phiên đang đóng. Gõ từ khóa và câu hỏi trong cùng một tin thì bot trả lời luôn, xem [Cách bot nhận tin](/admin/chat-intake).

Nhân viên vừa gõ tay trên Zalo này thì bot có thể chờ họ trả lời tiếp thay vì chen ngang: bật **Nhường nhân viên vừa trả lời tay** trong **Cài đặt kênh chat**, tab **Chatbot & Session**. Xem [cách hoạt động](/admin/chat-intake#nhuong-nhan-vien).

## Bot đọc ảnh và file người nhắn gửi {#bot-doc-file}

Mục này áp dụng như nhau cho bot trên Zalo OA, Chatbot và Internbot trên Zalo cá nhân. Bot tự đọc file để hiểu người nhắn đang nói về việc gì, không cần trích dẫn tin có file.

| | Cách hoạt động |
| --- | --- |
| **File được đọc** | File gửi kèm tin đang trả lời và file chính người đó gửi trong 6 giờ trước, tối đa 3 file mới nhất. Trong nhóm, bot không tự đọc file của thành viên khác; muốn hỏi về file đó thì trích dẫn tin có file. |
| **Khách OA chưa xác thực** | Mặc định bot không tự đọc file của họ, để người lạ không làm tốn chi phí AI. Riêng khi họ trích dẫn tin có file, bot vẫn xem đoạn đầu ngắn của file đó như trước. Muốn cho đọc, mở **Cài đặt kênh chat** của Zalo OA, tab **Nhóm Zalo**, bật **Đọc file của khách chưa xác thực**; khi đó bot chỉ đọc file gửi lúc phiên chat đang mở. |
| **Loại file** | PDF, Word (`.docx`), Excel (`.xlsx`), CSV, TXT, MD, HTML, ảnh JPG, PNG, WebP. Mỗi file tối đa 5 MB. |
| **Đọc bao nhiêu** | Khoảng 8.000 ký tự đầu cho tất cả file trong một lượt. Bản scan và ảnh gửi dạng file: tối đa 2 trang một lượt, do model của mục **Đọc ảnh khách gửi** đọc và tính vào chi phí của tác vụ đó. Trong chat riêng, người có quyền **Train second brain** nhờ nạp file thì bot đọc được cả phần sau, xem [Nạp từ file](/admin/drive-knowledge#train-file). |
| **Khi không đọc được** | Bot biết tên file và lý do (file có mật khẩu, quá nặng, sai định dạng) để nhờ người nhắn gửi lại. |

Gửi file không làm bot trả lời khi bình thường nó im lặng: phiên chat, từ khóa và quy tắc gọi bot trong nhóm giữ nguyên. Tin đã thu hồi hoặc đã xóa thì file trong tin đó không được đọc nữa. Trên Zalo OA, bot biết các file gửi ở tin trước khi hệ thống bật trí nhớ chat. Muốn đổi cách bot dùng nội dung file, sửa mục **File khách gửi trong chat** ở [AI Engines](./ai-engines.md) → **Prompt cho các tác vụ AI**.

## Đồng bộ, tạm dừng và xử lý lỗi

Zalo cá nhân được nhập qua gateway nên nút **Đồng bộ ngay** gửi yêu cầu lấy các tin đang chờ. Trạng thái và lịch sử có thể cập nhật sau khi yêu cầu được nhận.

Khi tắt kênh, tin gửi hoặc nhận trong thời gian kênh tắt không được đưa vào CQA sau khi bật lại. Phiên đăng nhập gateway vẫn có thể còn tồn tại. Tin đã đến trước lúc tắt nhưng chưa kịp nhập có thể xuất hiện khi bật lại. Nếu gateway mất kết nối trong lúc kênh tắt, nguồn có thể phát lại một số tin gần đây khi nối lại.

Khi gặp lỗi:

1. Bật kênh nếu đang ở trạng thái tạm dừng.
2. Bấm **Kiểm tra kết nối** để phân biệt lỗi kênh với lỗi lấy dữ liệu.
3. Mở tab **Chung** và làm mới trạng thái gateway.
4. Dùng **Kết nối lại**. Nếu phiên cũ không còn dùng được, lấy QR mới.
5. Xem tab **Lịch sử**, bật bộ lọc lỗi và ghi lại thông báo gần nhất cho người vận hành.

## Xóa dữ liệu

- **Xóa cuộc chat** xóa **toàn bộ** hội thoại, tin nhắn và kết quả QC liên quan của kênh nhưng giữ kết nối. Dữ liệu nguồn còn khả dụng có thể được nhập lại.
- **Xóa kênh chat** xóa cả kênh và dữ liệu liên quan, đồng thời làm các luồng đang dùng kênh không còn nơi gửi. Thao tác không thể hoàn tác.

Xem thêm [Quản lý tin nhắn](./messages.md) và [Kết nối kênh chat](./channels.md).
