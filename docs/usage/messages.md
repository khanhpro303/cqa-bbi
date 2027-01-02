# Quản lý tin nhắn

Vào **Tin nhắn** để đọc và trả lời khách từ một nơi, không phải mở từng ứng dụng chat. Trang này gom hội thoại của Zalo cá nhân, Zalo OA, Messenger, Instagram và Shopee, kể cả nhóm Zalo.

| Kênh | Đọc | Trả lời từ CQA |
| --- | --- | --- |
| **Zalo cá nhân** (chat riêng và nhóm) | Có | Có: chữ, ảnh, file |
| **Zalo OA** (chat riêng và nhóm) | Có | Có: chữ, ảnh |
| **Messenger** | Có | Có: chữ, ảnh, file, qua Pancake. [Cần lưu token Pancake](#messenger-qua-pancake) |
| **Instagram, Shopee** | Có, qua Pancake | Có: chữ, ảnh, video MP4, [qua Pancake](#instagram-shopee) |

## Giao diện hộp thư

Trên máy tính, danh sách nằm bên trái, hội thoại đang mở ở giữa, và phần nội bộ bên phải chứa **Luồng việc**, **Đánh giá**, **Phân loại** của hội thoại đó. Khách không thấy gì trong phần này. Mở hoặc đóng nó bằng ba nút trên đầu hội thoại. Khi thiếu chỗ, danh sách thu lại còn ảnh đại diện: rê chuột vào để xem lại đầy đủ.

Trên điện thoại, mỗi lần hiện một phần: chọn một hội thoại để mở, rồi dùng nút quay lại để trở về danh sách. Đầu hội thoại chỉ có một nút **Luồng việc**; bấm vào sẽ thấy cả Đánh giá và Phân loại.

Mỗi dòng cho biết tên khách hoặc nhóm, kênh nguồn, tin mới nhất, số tin bạn chưa đọc và luồng nào đang chạy hay đang chờ bạn. Tin mới tự hiện, không phải tải lại trang.

### Ảnh đại diện {#anh-dai-dien}

Ảnh đại diện trên mỗi dòng và đầu hội thoại là ảnh của khách hoặc của nhóm, lấy từ kênh nguồn (Messenger, Zalo OA, Zalo cá nhân); góc dưới là ảnh của kênh, chưa có ảnh thì là logo ứng dụng (Zalo, Messenger, Instagram, Shopee). Trong hội thoại, cạnh mỗi tin là ảnh của người nhắn tin đó, kể cả từng người trong nhóm; nhân viên đã gắn Zalo dùng ảnh CQA đang có. Ảnh hiện sau danh sách và tin nhắn một chút. Khi kênh không cho ảnh, chỗ đó hiện chữ cái đầu của tên:

- **Messenger**: Page đã lưu token Pancake lấy ảnh khách từ Pancake. Page khác lấy từ Meta, và Meta chỉ cho khi ứng dụng Facebook được duyệt quyền **Business Asset User Profile Access** (Advanced Access).
- **Zalo OA**: khách chưa quan tâm OA hoặc gói OA không cho đọc hồ sơ thì không có ảnh. Khi OA hết hạn mức API, CQA ngừng hỏi ảnh một giờ.
- **Zalo cá nhân**: cần tài khoản đang đăng nhập ở gateway.
- **Instagram, Shopee**: chưa có nguồn ảnh.

### Chưa đọc và chờ trả lời {#cho-tra-loi}

- **Chưa đọc** là của riêng từng người: bạn đọc rồi thì đồng nghiệp vẫn thấy chưa đọc. Lần đầu bạn mở trang, mọi tin cũ được coi là đã đọc.
- **Chờ trả lời** là hội thoại mà khách nhắn sau cùng và chưa ai trả lời. Bạn đã đọc rồi thì hội thoại vẫn nằm ở đây, đến khi có người trả lời. CQA bỏ qua những hội thoại không cần trả lời:
  - khách chỉ gửi sticker, “ok”, “cảm ơn” trong vòng 30 phút sau câu trả lời, hoặc từ trước tới nay chỉ gửi sticker;
  - hội thoại đã được **Đánh dấu đã xử lý** ở [Chất lượng CSKH](/usage/service-quality);
  - chat riêng của nhân viên, và nhóm nội bộ trừ khi bạn đang xem mục **Nội bộ**.
- Hai mục này chỉ tính hội thoại có tin trong 30 ngày gần nhất.

## Tìm và lọc

Hàng đầu danh sách chuyển nhanh giữa các loại nhóm Zalo, kèm số hội thoại bạn chưa đọc. Hàng này hiện khi workspace có chat nhóm.

| Mục | Gồm |
| --- | --- |
| **Mọi chat** | Mọi hội thoại của mọi kênh, kể cả chat riêng |
| **Nội bộ** | Nhóm được đánh dấu nội bộ trong CRM |
| **Khách CRM** | Nhóm đã gắn mã khách hàng trong CRM |
| **Khác** | Nhóm chưa phân loại trong CRM, có thể là nhóm nội bộ hoặc nhóm của khách. Phân loại ở **CRM → Nhóm khách hàng** thì nhóm tự sang đúng mục |

| Thao tác | Kết quả |
| --- | --- |
| Ô tìm kiếm | Tìm theo tên khách. Hệ thống chờ một nhịp ngắn sau khi gõ rồi mới tải lại. |
| **Zalo của tôi** | Chỉ xem hội thoại trên Zalo của chính bạn. Nút này hiện khi bạn [có Zalo riêng trong CQA](#nhan-bang-zalo-nao). |
| Các nút **Messenger / Zalo OA / Zalo cá nhân / Instagram / Shopee** | Chỉ xem một loại kênh. Bấm lần nữa để bỏ lọc. Hàng này cuộn ngang: vuốt, lăn chuột hoặc bấm mũi tên ở mép. |
| Rê chuột vào nút có mũi tên **⌄** | Mở danh sách Page, OA hoặc tài khoản Zalo của loại kênh đó, kèm ảnh đại diện. Bấm một cái để chỉ xem cái đó, **Tất cả** để xem lại cả loại kênh. Trên điện thoại, chạm vào nút để mở. |
| **Tất cả / Chưa đọc / Chờ trả lời** | Chọn nhóm hội thoại cần xem, kèm số đang có. |
| **Bộ lọc → Kênh** | Chọn đúng một Page, OA hoặc tài khoản Zalo. Danh sách này đi theo loại kênh đang chọn. |
| **Bộ lọc → Đánh giá** | Chọn đã/chưa đánh giá, Đạt hoặc Không đạt. |

Nút viền đứt là nguồn chưa dùng được. **Instagram** và **Shopee** chưa kết nối thì bấm vào để sang trang [Kênh chat](/usage/channels). **TikTok** ghi **Sắp có** vì CQA chưa kết nối được. Danh sách Page và nút chưa kết nối chỉ hiện với người có quyền xem **Kênh chat**.

Số nhỏ trên nút bộ lọc chỉ đếm các bộ lọc gấp gọn. Loại kênh và từ khóa vẫn áp dụng dù không nằm trong số này.

## Đọc một hội thoại {#doc-mot-hoi-thoai}

- **Tin nhắn** hiển thị nội dung, người gửi, thời gian, ảnh, video, sticker, file và link mà hệ thống đã lưu được. Video phát ngay trong khung chat khi bạn bấm vào; tin trả lời có kèm ảnh nhỏ hoặc biểu tượng của ảnh, video, file được trích dẫn (trên Zalo). Nhắc hẹn của Zalo hiện tên việc và giờ hẹn; dòng báo tạo hay xóa nhắc hẹn hiện nguyên câu Zalo viết. Giao diện đổi màu theo Messenger hoặc Zalo để dễ nhận nguồn. Cuộn lên để xem tin cũ hơn; vạch **Tin chưa đọc** cho biết bạn đọc tới đâu.
- **Luồng việc**: xem [Nhờ agent ngay cạnh hội thoại](#luong-tro-ly).
- **Đánh giá** là dòng thời gian các lần QC, mới nhất ở trên, chia theo ngày: điểm, thay đổi so với lần trước và nhận xét. Bấm **Xem chi tiết** để đọc từng vấn đề kèm gợi ý và tin nhắn dẫn chứng, **Thu gọn** để quay lại. Khi chưa có tác vụ QC, mục này trống.
- **Phân loại** là dòng thời gian tương tự, gồm nhãn và tóm tắt của từng lần phân loại.

Thanh **Hành trình khách hàng** chỉ có ở Messenger, khi hệ thống có dữ liệu hành trình của khách đó. Bấm vào thanh để xem khách đến từ quảng cáo nào, nhãn hiện tại, và diễn biến theo thứ tự từ đầu đến nay. Link từ công việc nội bộ có thể mở đúng hội thoại và lần lượt nhảy tới các tin nguồn được dẫn chứng.

## Trả lời khách {#tra-loi-khach}

Gõ vào ô dưới cùng rồi bấm **Gửi** (hoặc Enter; Shift + Enter để xuống dòng). Kéo thả, dán hoặc bấm nút ghim để thêm ảnh và file. Cần quyền Sửa **Hội thoại**; nhắn bằng Zalo công ty cần thêm quyền **Nhắn bằng Zalo công ty**. Mẫu **Nhân viên CS** và **Trưởng phòng Sales/CS** đã có cả hai.

- **Khách thấy ai gửi?** Khách thấy tên tài khoản Zalo, OA hoặc Fanpage của kênh, không thấy tên bạn. Trong CQA, đồng nghiệp thấy bạn là người đã gửi, và **Nhật ký hoạt động** ghi ai trả lời hội thoại nào (không ghi nội dung).
- **Đang gửi bằng Zalo nào?** Nhãn trên đầu hội thoại và nhãn có logo Zalo ngay trên ô soạn ghi rõ, xem [Nhắn bằng Zalo nào](#nhan-bang-zalo-nao).
- **Bot của kênh** coi đây là tin nhân viên gõ tay, giống như bạn trả lời từ chính ứng dụng Zalo. Muốn bot chờ bạn trả lời tiếp thay vì chen ngang, bật [Nhường nhân viên vừa trả lời tay](/admin/chat-intake#nhuong-nhan-vien) trong cài đặt kênh. Messenger, Instagram và Shopee không có bot trong CQA.
- Chữ và từng file được gửi thành các tin riêng, theo thứ tự bạn bấm gửi.

| | Zalo cá nhân | Zalo OA | Messenger |
| --- | --- | --- | --- |
| Chữ mỗi tin | 2.000 ký tự | 1.800 ký tự | 2.000 ký tự |
| File mỗi lần gửi | 10 file, mỗi file 10 MB, tổng 11 MB | 10 ảnh, mỗi ảnh 5 MB, tổng 11 MB | 10 file, mỗi file 10 MB, tổng 11 MB |
| Loại file | JPG, PNG, PDF, Word, Excel, CSV, PowerPoint, TXT, ZIP, RAR, MP4 | JPG, PNG | Như Zalo cá nhân. Ảnh lớn được thu nhỏ trước khi gửi; ảnh chụp màn hình quá dài thì cắt thành từng phần |

Instagram nhận 700 ký tự mỗi tin, Shopee 600 ký tự. Cả hai nhận ảnh JPG, PNG và video MP4, số lượng và dung lượng như Messenger.

Tin đang gửi nằm cuối hội thoại cho tới khi đi xong. Có ba trường hợp cần để ý. Chỉ người viết tin mới thấy nút **Gửi lại** và **Bỏ tin**.

- **Chưa gửi được**, kèm lý do: khách chắc chắn chưa nhận. Đọc lý do rồi bấm **Gửi lại** hoặc **Bỏ tin**. Kênh mất kết nối thì hệ thống tự thử lại trong 10 phút, quá 10 phút mới báo lỗi, để câu trả lời không đến quá muộn.
- **Chưa chắc khách đã nhận**: kênh mất kết nối đúng lúc gửi. Mở ứng dụng của kênh xem khách đã nhận chưa rồi mới gửi lại, tránh gửi hai lần.
- **Mất kết nối, chưa rõ tin đã đi chưa**: máy của bạn mất mạng. Có mạng lại CQA tự kiểm tra rồi báo tin đã đi hay chưa gửi được.

**Hẹn giờ gửi:** nhắn cho [Hỏi CQA](/admin/app-chat#hen-gio-gui-khach), ví dụ “9h sáng mai gửi tin chào khách này”, rồi bấm xác nhận trên thẻ. Nhắn riêng [bot Zalo của công ty](/admin/dong-nghiep#nho-gui-tin) cũng được, kèm tên người nhận; trích dẫn một tin rồi nhắn “gửi tin này cho…” thì tin đó được gửi nguyên văn. Tin hẹn nằm ở dải **Hẹn gửi lúc...** phía trên ô trả lời, tách khỏi tin đang gửi và không giữ các tin khác lại. Đồng nghiệp cũng thấy, nhưng chỉ người hẹn bấm **Hủy** được. Đến giờ tin thành tin nhắn bình thường; không gửi được thì hiện lý do ở cuối hội thoại và báo cho người hẹn.

Ô trả lời bị khóa khi kênh đang tắt, khi bạn chỉ có quyền xem, khi hội thoại nằm trên Zalo của đồng nghiệp, khi bạn chưa có quyền nhắn bằng Zalo công ty, khi loại kênh chưa hỗ trợ, hoặc khi kênh Zalo cá nhân đã đổi sang tài khoản khác với tài khoản của hội thoại cũ. Riêng Zalo OA còn theo quy định của Zalo: khách lâu không nhắn thì OA không gửi được, và nhóm có hạn mức tin. Facebook cũng giới hạn thời gian Fanpage được nhắn sau tin cuối của khách; quá hạn thì CQA báo chưa gửi được. Instagram và Shopee cũng có giới hạn tương tự.

### Nhắn bằng Zalo nào {#nhan-bang-zalo-nao}

Mỗi hội thoại Zalo thuộc về một tài khoản, và tin luôn đi bằng đúng tài khoản đó.

| Nhãn của hội thoại | Là Zalo nào | Ai nhắn được |
| --- | --- | --- |
| **Zalo của tôi** | Zalo của bạn, được Owner hoặc Admin gắn với bạn | Chỉ bạn |
| **Zalo của (tên đồng nghiệp)** | Zalo riêng của một đồng nghiệp | Chỉ người đó. Owner và Admin cũng không nhắn thay được |
| **Zalo công ty** | Bot Zalo, Zalo OA và mọi Zalo cá nhân chưa gắn là của riêng ai | Người có quyền **Nhắn bằng Zalo công ty** |

- **Đổi tài khoản trong nhóm:** nhóm có cả Zalo của bạn và Zalo công ty thì bấm vào nhãn để chuyển. CQA mở hội thoại của tài khoản kia với cùng nhóm đó, và chữ, file bạn đang soạn cho khách đi theo. Tin nhờ agent thì ở lại. Danh sách chỉ có Zalo bạn được phép nhắn và đã có hội thoại với nhóm đó.
- **Chat riêng không đổi được:** khách nhắn cho Zalo nào thì trả lời bằng Zalo đó. Muốn dùng Zalo khác, mở hội thoại của khách trên Zalo đó.
- **Bot trong nhóm không dừng** khi bạn nhắn bằng Zalo của mình: với bot, bạn là một thành viên của nhóm, giống khi bạn gõ trên điện thoại. Muốn bot nhường, nhắn bằng chính Zalo của bot. Bot trên Zalo cá nhân của công ty tự nhận ra Zalo riêng đã gắn cho bạn và không xem bạn là khách. Trong nhóm của Zalo OA hoặc khi nhắn riêng với bot, xem [Zalo này của ai](./personal-zalo.md#zalo-nay-cua-ai).
- Hỏi CQA và Telegram theo đúng các quyền này. Thẻ xác nhận gửi tin có dòng **Gửi bằng** cho biết là Zalo nào.
- Chiến dịch, nhiệm vụ bán hàng và tin tự động gửi bằng Zalo công ty đi theo quyền riêng của các trang đó.
- Quyền này chỉ nói ai **nhắn** được. Ai có quyền Xem **Hội thoại** vẫn đọc được hội thoại của mọi kênh, kể cả Zalo riêng của nhân viên.

Cách gắn Zalo với nhân viên: [Zalo này của ai](./personal-zalo.md#zalo-nay-cua-ai).

### Messenger đi qua Pancake {#messenger-qua-pancake}

CQA gửi tin Messenger qua tài khoản Pancake của công ty, bằng **Page access token** của từng Fanpage.

- Chủ workspace lưu token ở **Chất lượng CSKH → Phân loại → Pancake**, chọn từng Fanpage. Đây cũng là token dùng để [đọc tag](./pancake.md); gửi tin không cần bật phân loại theo tag. Fanpage chưa có token thì vẫn đọc được, chỉ ô trả lời bị khóa.
- Tin báo **Pancake không nhận token của Fanpage này**: token đã lưu sai hoặc hết hiệu lực. Chủ workspace lưu token mới ở đúng chỗ trên, rồi người viết tin bấm **Gửi lại**. Cách lấy token: [Xử lý lỗi nhanh](./pancake.md#xu-ly-loi-nhanh).
- Fanpage đã có token thì tin mới của khách hiện trong CQA sau khoảng 15 giây, không phải chờ lần đồng bộ kế tiếp.
- Tin bạn gửi từ CQA cũng hiện trong Pancake và Messenger. Đồng nghiệp trả lời ở Pancake thì tin đó cũng về CQA.

### Instagram và Shopee {#instagram-shopee}

Hai kênh này đi hoàn toàn qua Pancake: CQA đọc tin và gửi tin bằng Page access token của trang. [Kết nối ở trang Kênh chat](./channels.md#pancake), mỗi trang Instagram hoặc mỗi shop là một kênh.

- Tin mới hiện sau khoảng 15 giây. Tin gửi từ CQA cũng hiện trong Pancake, và ngược lại.
- Chỉ có tin nhắn riêng. Bình luận dưới bài viết và đánh giá sản phẩm không vào CQA.
- Tin báo **Pancake không nhận token của trang này**: chủ workspace dán token mới trong [cài đặt kênh](./channels.md#pancake), rồi người viết tin bấm **Gửi lại**.

Chưa làm được từ CQA: thu hồi tin, trích dẫn tin, tag thành viên nhóm.

## Nhờ agent ngay cạnh hội thoại {#luong-tro-ly}

Từ một hội thoại, hoặc từ đúng một tin nhắn, mở một **luồng** để nhờ [Hỏi CQA](/admin/app-chat) hay tag một agent làm việc, trong lúc bạn vẫn trả lời khách bình thường. Ví dụ: “Soạn báo giá FF901 cho khách này”, “@Kế toán nội bộ kiểm tra công nợ của nhóm này”.

Có ba cách mở luồng:

- Gõ **@** trong ô trả lời và chọn agent. Ô chuyển sang màu đỏ với dòng **Giao việc cho agent, khách không thấy**, nút Gửi thành **Mở luồng**.
- Đưa chuột vào một tin (trên điện thoại: chạm vào tin) rồi bấm **Nhờ agent** (biểu tượng nhánh) để giao việc về đúng tin đó.
- Bấm **Luồng việc → Mở luồng mới**.

Một đường đỏ nối tin của khách với luồng đang xử lý tin đó. Đường chuyển màu cam khi luồng đang chờ bạn.

- Agent biết bạn đang nói về hội thoại nào và tin nào, tự đọc phần còn lại theo quyền của bạn.
- Trong ô soạn của luồng có nút micro để [nói thay vì gõ](/admin/app-chat#noi-voi-tro-ly). Ô trả lời khách thì không có.
- Mở được nhiều luồng song song, tối đa 3 luồng cùng trả lời một lúc. Agent làm xong thì báo lại vào đúng luồng đó.
- Agent không tự nhắn khách. Bấm **Đưa vào ô trả lời** dưới câu soạn sẵn, đọc lại rồi gửi, hoặc bảo Hỏi CQA gửi, ngay hoặc vào giờ bạn nêu, rồi bấm xác nhận trên thẻ. Agent được giao việc thì soạn tin và chờ bạn bấm **Duyệt và gửi** ngay trong luồng; một lần duyệt gửi được cho nhiều khách ở [nhiều kênh](/admin/agent-tasks#hoi-thoai-moi-kenh).
- Luồng là cuộc chat riêng của bạn, cũng có trong lịch sử của Hỏi CQA. Đồng nghiệp chỉ thấy bạn đang có luồng ở đó, không đọc được nội dung.
- Mỗi câu hỏi tốn chi phí AI như Hỏi CQA.

## Chia sẻ và tải một hội thoại

Bấm nút **⋮** trên đầu hội thoại:

- **Chia sẻ hội thoại** sao chép đường dẫn mở đúng hội thoại trong workspace. Người nhận vẫn phải đăng nhập và có quyền xem tin nhắn.
- **Tải hội thoại** tạo file TXT của cả hội thoại đang mở. Nếu có QC, file kèm kết quả đánh giá đang hiển thị.

Hai thao tác này không gửi nội dung sang kênh chat nguồn.

## Xuất nhiều hội thoại

Người có quyền Sửa **Hội thoại** thấy nút **Xuất tin nhắn** phía trên danh sách.

| Tùy chọn | Mô tả |
| --- | --- |
| **Từ ngày / Đến ngày** | Khoảng thời gian bắt buộc của dữ liệu xuất. |
| **Loại kênh** | Tất cả, hoặc một loại: Messenger, Zalo OA, Zalo cá nhân, Instagram, Shopee. |
| **TXT** | Văn bản theo từng hội thoại, thuận tiện để người hoặc AI đọc. |
| **CSV** | Dữ liệu dạng bảng để mở bằng Excel hoặc Google Sheets. |

Xuất dữ liệu dùng phạm vi ngày và loại kênh trong hộp xuất. Các bộ lọc đang dùng ở danh sách như từ khóa, kênh cụ thể hoặc trạng thái QC không tự được chuyển vào hộp xuất.

## Khi không thấy tin mới

1. Kiểm tra đúng loại kênh, kênh cụ thể và bộ lọc đánh giá.
2. Mở **Kênh chat** để xem kênh có đang hoạt động và lần đồng bộ gần nhất có thành công không.
3. Với Zalo cá nhân, kiểm tra thêm trạng thái gateway và bấm đồng bộ trong trang chi tiết kênh.
4. Kênh Zalo cá nhân đưa tin mới vào ngay khi có, Instagram, Shopee và Messenger có token Pancake thì sau khoảng 15 giây. Riêng ảnh và file do lần đồng bộ định kỳ tải về nên có thể đến sau.
5. Nếu kênh vừa bị tạm dừng, xem quy tắc từng loại kênh tại [Kết nối kênh chat](./channels.md).
