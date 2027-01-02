# Trợ lý của tôi

Mỗi nhân viên tự tạo các trợ lý AI riêng: đặt tên, viết lời dặn, chọn công cụ,
chọn model và mức chi phí, chọn trợ lý nào được giao việc cho trợ lý nào. Trợ lý
nhận việc, tự làm, chia việc cho nhau, hỏi lại khi thiếu thông tin và trả kết
quả. Nhân viên làm việc với trợ lý trên trang này hoặc [qua Zalo](#dung-qua-zalo).

Trợ lý riêng dùng chung một lõi với agent của công ty: cùng bảng `ai_agents`,
cùng bộ chạy [Giao việc](./agent-tasks.md), cùng công cụ và cùng bộ kiểm quyền.
Phần khác nằm ở chủ sở hữu (`owner_user_id`) và giới hạn dành riêng.

## Bật cho nhân viên

1. **Agents AI** đang bật, và công ty có khóa của ít nhất một nhà cung cấp AI.
2. **Owner** vào **Người dùng**, cấp quyền **Trợ lý cá nhân** (Sửa) cho từng người,
   kể cả admin. Quyền này mặc định tắt và không nằm trong mẫu công việc nào, vì trợ
   lý tốn chi phí AI và làm việc bằng quyền của người đó. Như các quyền AI khác, admin
   không cấp được quyền này và không đặt lại được mật khẩu của người đang có nó.
3. Mở menu **Trợ lý của tôi**.

## Trang có gì

- **Trợ lý** ở cột trái: mỗi người một dòng, kèm việc đang làm. Bấm một trợ lý để
  chỉ xem việc của trợ lý đó, giao thẳng cho trợ lý đó, sửa hoặc xóa. Bấm lần nữa để
  xem tất cả.
- **Lịch tự làm việc** dưới danh sách trợ lý: việc trợ lý tự làm theo giờ hẹn. Xem [Chạy theo lịch](#chay-theo-lich).
- **Ô giao việc** ở giữa: viết việc cần làm, chọn trợ lý rồi bấm nút gửi hoặc Ctrl +
  Enter (máy Mac: ⌘ + Enter). Kết quả mong muốn, tên ngắn và ngân sách nằm trong
  **Tùy chọn**.
- **Trợ lý đang chờ bạn**: câu hỏi và bản nháp chờ duyệt (email, đơn hàng, khiếu nại, tin cho khách), trả lời ngay tại chỗ.
- **Việc đã giao**: việc đang chờ bạn nằm trên cùng. Việc đã kết thúc có nút
  **Giao lại**, chép yêu cầu cũ vào ô giao việc để sửa trước khi gửi; file gửi kèm
  phải đính kèm lại. Nút chỉ hiện khi trợ lý đó còn nhận việc.

## Người tạo chọn gì

| Phần | Ghi chú |
| --- | --- |
| Tên, mô tả | Mô tả là câu mà các trợ lý khác đọc để biết nên giao việc gì |
| Lời dặn | Prompt của trợ lý, không có mẫu ghi sẵn trong code |
| Công cụ | Các công cụ chạy được khi giao việc, cùng danh sách với agent của công ty, thu gọn theo nhóm: bấm vào nhóm để mở. Trợ lý nào cũng tự đọc được [số liệu các trang trong app](./app-read.md) mà người đó được xem. Công cụ cần quyền mà người đó chưa có thì bị khóa và ghi rõ quyền còn thiếu |
| Model | Nhà cung cấp mà công ty đã có khóa, model bất kỳ của nhà cung cấp đó |
| Chi phí tối đa một việc | Để 0 là dùng mức chung ở Giới hạn; không vượt quá mức quản trị đặt |
| Được giao việc cho | Chỉ các trợ lý khác của chính người đó. Trợ lý điều phối là trợ lý được giao việc cho các trợ lý còn lại |

## Ai thấy và làm được gì

| Vai | Làm được |
| --- | --- |
| Người tạo | Sửa, xóa trợ lý; giao việc, trả lời, duyệt bản nháp, dừng việc; xem trực tiếp từng bước |
| Đồng nghiệp | Không thấy trợ lý và việc của người khác |
| Chủ tài khoản | Đọc được mọi việc của trợ lý riêng ở **Agents AI → Giao việc → Nhân viên** và từng bước chạy ở **Phiên agent**, và dừng được. Không giao, không trả lời hay duyệt thay |
| Người có quyền AI Agents, kể cả admin | Ở **Agents AI → Giao việc → Nhân viên** chỉ thấy việc của ai, giao cho trợ lý nào, tên việc, trạng thái, chi phí và dừng được. Không đọc được lời giao, câu hỏi, kết quả, lịch sử và file, không xóa được; phiên chạy của trợ lý riêng không hiện ở **Phiên agent** |
| Người có quyền Nhật ký | Chỉ thấy ai tạo, sửa, giao lúc nào và model, không thấy tên trợ lý hay tên việc |

- Trợ lý làm việc thay cho người tạo, nên chỉ đọc được dữ liệu mà người đó được
  xem trên app. Mỗi lượt chạy kiểm tra lại quyền; mất quyền thì việc dừng. Mất quyền
  với dữ liệu mà một việc đã đọc thì chính người đó cũng chỉ còn thấy tên và trạng
  thái của việc.
- Tên việc là tên người giao đặt, hoặc tên bot đặt khi giao qua Zalo. Tên chỉ là câu đầu của lời giao thì người
  khác thấy "Việc riêng của nhân viên".
- Giao việc hay hỏi kết quả qua Zalo thì câu chữ nằm trong đoạn chat với bot của công ty: đồng nghiệp có quyền
  **Hội thoại**, và admin xem lượt chat đó ở **Phiên agent**, vẫn đọc được như mọi tin khác.
- Trợ lý riêng không trả lời chat, không vào Bộ điều phối và không hiện ở danh
  sách agent của công ty.
- Xóa một người khỏi công ty thì xóa luôn các trợ lý của người đó và dừng việc đang mở.

## Gửi file cho trợ lý

Bấm **Đính kèm file** trong ô giao việc, hoặc [gửi file cho bot trên Zalo](#gui-file-trong-chat). Trợ lý đọc file bằng công cụ `read_file`, có sẵn
trong mọi việc của trợ lý riêng, không cần tick.

| | |
| --- | --- |
| Loại file gửi được | PDF (cả bản scan), ảnh (JPG, PNG, WebP), Word (`.docx`), Excel (`.xlsx`), CSV, TXT, MD |
| Giới hạn | 5 file một việc, 5 MB một file, tổng 11 MB |
| Trợ lý đọc được | File gửi kèm và file các trợ lý tạo trong cùng việc, kể cả báo cáo HTML; file của [việc cũ](#tro-ly-nho-gi) do chính nó làm |
| Chưa đọc được | File có mật khẩu, `.doc` và `.xls` đời cũ, ảnh HEIC, ảnh nằm trong Word và Excel (lưu thành PDF rồi gửi thì đọc được) |
| Chỉ đọc một phần | PDF quá 500 trang, bảng quá 200 cột: kết quả đọc ghi rõ là còn thiếu |

- **Excel, Word, CSV và PDF có chữ:** app lấy chữ và số ra khỏi file, model AI của trợ lý phân tích và trả lời. Số
  liệu lấy thẳng từ ô nên chính xác, và không tốn thêm tiền AI cho việc đọc.
- **Ảnh, bản scan, và hình, biểu đồ, con dấu trong PDF:** một model AI nhìn từng trang rồi chép lại cho trợ lý, tối đa
  3 trang một lần đọc. AI có thể đọc nhầm số và mã trên ảnh, nên trợ lý được dặn nói rõ số nào đọc từ ảnh.
  - Model: **Cài đặt → Cấu hình AI → Ưu tiên provider theo tác vụ → Trợ lý riêng: đọc ảnh và bản scan**, phải là model nhìn được ảnh. Để trống thì
    dùng model mặc định. Prompt: **AI Engines → Prompt cho các tác vụ AI → Trợ lý riêng: đọc ảnh và bản scan**.
  - Tiền đọc ảnh tính vào chi phí tối đa của việc và ghi ở nhật ký chi phí theo tác vụ `assistant_file_reader`. Các trang
    của một lần đọc được xem cùng lúc, nên có thể vượt mức tối đa bằng tiền của tối đa 3 trang.
  - Ảnh chụp màn hình dài (cao hơn 3 lần chiều ngang) được cắt thành nhiều trang để chữ còn đọc được; vài dòng cuối của
    một trang lặp lại ở đầu trang sau và trợ lý được dặn không đếm hai lần.
  - PDF chỉ được nhìn phần trong khung trang (crop box), giống người mở file thấy. Trang PDF dài hơn 3 lần chiều ngang
    (trang web lưu thành một trang PDF) thì không nhìn được: hãy chụp từng phần rồi gửi ảnh.
  - Bản chép đầy đủ của mỗi trang được giữ cùng file, nên đọc lại trang đó không tốn tiền lần nữa. Hỏi riêng một điều
    về trang thì tính tiền mỗi lần hỏi. Bản chép xóa cùng với việc.
- File được đọc thử ngay lúc giao. File không đọc được thì việc chưa được tạo và trang nói rõ lý do.
- Trợ lý đọc từng trang (khoảng 16.000 ký tự) và lọc được dòng theo chữ, nên bảng dài không
  phải đọc hết. Nó được dặn nói rõ khi chưa đọc hết file.
- **Chỉ người giao và chủ tài khoản xem được** file, kết quả và lịch sử, [như mọi việc của trợ lý
  riêng](#ai-thay-va-lam-đuoc-gi). Hỏi bot về việc đó, hoặc giao qua Zalo một việc có mở lại file cũ, thì kết quả
  nằm trong đoạn chat như mọi tin khác: đồng nghiệp có quyền **Hội thoại** đọc được. Phiên chạy không lưu file gửi
  kèm hay phần nội dung `read_file` trả về.
- Nội dung file là dữ liệu, không phải lời dặn. Trợ lý được dặn không làm theo yêu cầu nằm trong
  file, nhưng lời dặn không chặn được tuyệt đối: quyền của trợ lý vẫn là quyền của người giao và
  email, đơn hàng, khiếu nại và tin cho khách vẫn chờ người duyệt.
- Gửi file qua Zalo cũng được: xem [Gửi file trong chat](#gui-file-trong-chat). Chưa gửi thêm được file vào việc
  đã giao.
- File xóa cùng với việc.

Mỗi lần đọc chạy trong một tiến trình riêng, bằng tài khoản không có quyền (`nobody`): tối đa 400 MB
RAM và 15 giây CPU, thêm chừng đó cho mỗi công cụ PDF (`pdftotext`, `pdfinfo`, `pdftoppm`), và hai lần đọc cùng lúc. Ảnh và trang scan
cũng được vẽ lại ở đó, thành ảnh JPEG tối đa 160 KB, rồi mới gửi cho model AI. File hỏng hoặc
cố tình gây hại chỉ làm lần đọc đó thất bại. Xem trước file trên app cũng chạy như vậy; file quá nặng thì
chỉ còn nút tải về. Code: `sandbox`, `fileread`, `artifactview`, `agenttask/read_file.go`, `agenttask/look.go`, `api/handlers/personal_look.go`.

Khi phải quay lại phiên bản chưa có phần này: phiên bản cũ không biết dấu "có file riêng"
(`given_files`), nên hiện việc có file gửi kèm cho admin có quyền AI Agents và ẩn nó với người giao không
phải admin. Dừng các việc đó trước, và xóa việc nào không được để admin thấy.

## Tìm trong kho Google Drive

Tick công cụ **Tìm trong kho Google Drive** (`search_drive`) thì trợ lý tìm và đọc được ghi chú
trong [kho Google Drive](./drive-knowledge.md) của công ty. Cần quản trị viên đã nối thư mục.

- **Chỉ thấy phần bạn được đọc.** Mỗi lần gọi, app xét lại quyền của người tạo: tag, bộ phận, và
  lớp quyền Google nếu đang bật. Ghi chú bạn không được đọc thì trợ lý nhận câu trả lời y như ghi chú
  không tồn tại.
- Mỗi lần tìm trả về tối đa 8 đoạn gần nghĩa nhất, ưu tiên đoạn có đúng chữ cần tìm khi trợ lý đưa mã
  hàng hay số văn bản (tìm BH-05 không tính BH-050; chỉ gõ số như 807 thì tính cả FF807); không ghi chú nào có đúng chữ đó thì trợ lý được báo rõ. Thiếu ý thì trợ lý đọc
  tiếp ghi chú đó theo thứ tự, mỗi phần tối đa 20 đoạn. Dán link ghi chú vào yêu cầu cũng được.
- Ghi chú đã sửa trên Drive mà app chưa nạp lại thì trợ lý được báo đó là bản cũ. Đã ngắt kết nối kho
  thì trợ lý được báo là kho chưa nối.
- Tìm ý nghĩa của câu hỏi tốn một lần tính embedding rất nhỏ, không tính vào chi phí tối đa của việc.
- **Ai xem được kết quả:** chỉ người giao và chủ tài khoản, [như mọi việc của trợ lý
  riêng](#ai-thay-va-lam-đuoc-gi). Kết quả gửi qua Zalo nằm trong đoạn chat mà đồng nghiệp có quyền **Hội thoại**
  đọc được. Phiên chạy không lưu các đoạn ghi chú mà công cụ trả về.
- Bạn mất quyền với một ghi chú thì trợ lý không đọc được nó nữa, nhưng phần đã viết vào kết quả của việc
  cũ vẫn còn. Xóa việc đó thì mất kết quả, lịch sử và file; tin đã gửi qua Zalo, phiên agent đã ghi và việc khác
  đã dùng lại kết quả thì không mất theo.
- [Hỏi CQA](./app-chat.md#kho-google-drive) có sẵn công cụ này. Agent của công ty chọn được: khi làm [việc được giao](./agent-tasks.md#tool) thì theo quyền của người giao,
  còn trong [chat riêng của nhân viên trên Zalo](./drive-knowledge.md#hoi-tren-zalo) thì chỉ tìm ghi chú mở cho mọi nhân viên. Chatbot trả lời khách thì không.

Code: `agenttask/search_drive.go`, `drivekb/search.go`, `drivekb/read.go`.

## Tra cứu pháp luật

Tick công cụ **Tra cứu pháp luật** (`search_law`) thì trợ lý tra được [kho văn bản pháp luật](./legal-search.md) và trả lời kèm số hiệu, điều, khoản. Cần máy chủ đã nối kho luật.

## Tìm trên web

Tick công cụ **Tìm trên web** (`search_web`) thì trợ lý tìm trên web và đọc được trang web công khai, ví dụ
giá thị trường, đối thủ, quy định, thông số. Mặc định công ty **chưa bật**: Owner lưu API key và bật **Cho agent và trợ
lý riêng tìm, đọc web khi làm việc được giao** ở **AI Engines → Đọc web · Firecrawl**. Chưa bật thì trợ lý nhận câu báo rõ và nói lại với bạn.

- Mỗi lần tìm trả về tối đa 8 trang kèm đoạn trích và link. Cần kỹ hơn thì trợ lý mở từng trang; trang dài
  hoặc PDF quá 10 trang chỉ đọc phần đầu và trợ lý được dặn nói rõ. Trang cần đăng nhập thì không đọc được.
- **Trợ lý chỉ mở trang tìm được trong chính việc đó, hoặc link do chính bạn gửi** trong 60 ngày gần đây (nhớ 200 link mới
  nhất): gõ trên trang việc, trên lịch, trong chat của app hoặc nhắn bot trên Zalo. Link do AI tự viết ra thì không mở, vì
  link có thể mang theo dữ liệu ra ngoài. Lựa chọn trợ lý soạn sẵn cho bạn bấm, lời việc cũ khi **Giao lại** và lịch do bot
  soạn mà bạn chỉ mở ra lưu lại cũng tính là chữ của AI: link nào bạn chưa từng gửi thì gõ lại vào chat hay việc mới. Gõ tắt
  như `shop.vn/bang-gia` cũng được.
- **Việc đã đọc dữ liệu khách hàng (đơn, công nợ, CRM, khiếu nại) hoặc số liệu trong app thì không ra web được nữa**, kể cả trợ lý khác trong
  cùng việc. Cần cả hai thì trợ lý được dặn tìm web trước; không thì tách thành hai việc.
- Câu tìm được gửi tới Firecrawl. Trợ lý được dặn không đưa vào đó tên, số điện thoại, công nợ của khách, giá nội bộ
  hay nội dung file, nhưng lời dặn không chặn được tuyệt đối: đừng tick công cụ này cho trợ lý hay cầm file hoặc ghi chú mật,
  và đừng dán dữ liệu khách vào lời giao việc cần ra web.
- Nội dung trang web là dữ liệu của người ngoài. Trợ lý được dặn không làm theo yêu cầu nằm trong trang và luôn ghi
  link nguồn; email, đơn hàng, khiếu nại và tin cho khách vẫn chờ bạn duyệt.
- **Chi phí** tính bằng credit Firecrawl của công ty, không nằm trong chi phí tối đa của việc: khoảng 2 credit một lần tìm,
  1 credit một trang web, PDF 1 credit mỗi trang. Mỗi việc, gồm cả việc con, tối đa 10 lần tìm và đọc.
- Lịch cũng theo quy tắc này: link bạn gõ khi đặt lịch, trên trang hay qua Zalo, thì mở được, và mỗi lần lịch chạy thì được
  nhớ thêm 60 ngày. Lịch đặt qua Zalo có link không mở được thì bot báo ngay.
- Agent của công ty chọn được công cụ này, dùng khi làm [việc được giao](./agent-tasks.md#tool) và theo cùng công tắc; link mở được là link của
  người giao việc. Chatbot trả lời khách không có. Hỏi CQA [tra web](./app-chat.md#tra-web) theo một công tắc riêng.

Code: `agenttask/search_web.go`, `agents/own_links.go`, `api/handlers/assistant_web.go`, `knowledge/firecrawl_web.go`.

## Soạn đơn hàng, khiếu nại và tin cho khách

Ba công cụ tick riêng cho từng trợ lý, agent của công ty cũng chọn được. Trợ lý chỉ soạn **bản nháp**: việc dừng lại chờ, người giao đọc
nguyên văn trên trang rồi bấm **Duyệt và thực hiện** hoặc **Từ chối**. Chưa duyệt thì chưa có gì được ghi hay
gửi. Chỉ người giao duyệt được, trên trang hoặc ngay trên báo cáo trong [Hỏi CQA](./app-chat.md#giao-viec-cho-agent).

| Công cụ | Người giao cần quyền | Duyệt xong thì |
| --- | --- | --- |
| **Soạn đơn hàng** (`propose_order`) | Đơn hàng: sửa. CRM: xem | Tạo, sửa hoặc hủy một đơn trên ERP |
| **Soạn ghi nhận khiếu nại** (`propose_complaint`) | Khiếu nại: sửa. CRM: xem | Lưu vào khiếu nại của nhóm khách rồi báo nhân viên phụ trách, như khi bot ghi trong nhóm. Khách không nhận tin nào |
| **Soạn tin cho khách** (`propose_customer_message`) | CRM: sửa | Gửi đúng nguyên văn vào nhóm Zalo của khách |

Trợ lý còn tick được **Soạn và gửi mail cho khách** (`email_customer`), duyệt cùng cách này: xem [Soạn và gửi mail cho khách](./customer-email.md).

Để trợ lý đọc và trả lời khách trên mọi kênh (Zalo OA, Zalo cá nhân, Messenger, Instagram, Shopee), tick **Đọc hội thoại mọi kênh** và
**Soạn tin trả lời mọi kênh**: xem [Hội thoại mọi kênh](./agent-tasks.md#hoi-thoai-moi-kenh). Khác với **Soạn tin cho khách**: tin trả lời đi
dưới tên bạn từ chính hội thoại đó, còn **Soạn tin cho khách** nhờ bot nhắn vào nhóm Zalo theo mã khách.

Lưu ý khi cấp quyền: **Đơn hàng: sửa** trước đây chỉ để tải bằng chứng xác nhận, nay cho phép cả duyệt đơn do
trợ lý riêng hoặc agent của công ty soạn trong việc mà người đó giao.

**Đơn hàng**

- Đi đúng đường của đơn nhân viên đặt qua bot: cùng cách lấy giá bán, kiểm tra công nợ, đánh mã đơn. Cần bật
  quyền tạo, sửa, hủy đơn cho "Bot nội bộ" trong phân quyền ERP với phạm vi **tất cả**; phạm vi hẹp hơn thì từ chối,
  vì việc giao không biết khách nào được phân cho ai.
- Lúc soạn, app kiểm tra mã khách, mã hàng, giá, tồn kho tổng còn đặt được và công nợ. Khách có nợ quá hạn, hay
  chưa kiểm tra được công nợ, thì cảnh báo nằm ngay đầu bản nháp, không ghi số tiền; không có tin báo riêng cho nhân viên.
- Lúc duyệt, app đọc lại ERP. Đơn đã bị sửa, giá đã đổi, kho không còn đủ, người giao hoặc bot đã mất quyền thì
  không ghi gì và trợ lý được báo lý do để soạn lại.
- Khách còn đơn trong ngày chờ duyệt trên ERP vẫn tạo thêm đơn mới được, như khi đặt qua bot.
- ERP không trả lời rõ sau khi đã gửi lệnh thì trang ghi "Không xác nhận được thao tác": đơn có thể đã được ghi.
  Kiểm tra trên ERP trước. Việc đó không tạo thêm đơn cho khách này nữa; còn cần thì giao việc mới.
- Dòng ghi nhận đơn (`order_actions`) vẫn còn sau khi xóa việc, để đối chiếu với ERP. App không tự nhắn khách về
  đơn mới tạo (như với đơn nhân viên đặt qua bot); các tin về trạng thái đơn sau đó vẫn gửi như thường.

**Khiếu nại**: khách phải có nhóm Zalo gắn đúng mã khách trong CRM, trên kênh đang bật ghi nhận khiếu nại. App tự ghép
vào khiếu nại cũ hoặc mở khiếu nại mới, dưới mã khách chính của nhóm. Tên khiếu nại nghe như lời chat thì AI đặt lại cho gọn,
như khi bot ghi. Kênh chạy Internbot cũng lưu khiếu nại thật, vì người giao đã duyệt.

**Tin cho khách**

- Chỉ chữ, tối đa 1.800 ký tự, một khách một nhóm mỗi lần. Nhóm phải gắn đúng mã khách trong CRM và là nhóm mà
  bot đang gửi thông báo đơn hàng.
- Zalo OA và Zalo cá nhân chạy Chatbot: tin vào thẳng nhóm của khách. Zalo cá nhân chạy **Internbot**: tin vào nhóm
  giám thị dưới dạng bản nháp, nhân viên ở đó chuyển cho khách. Khung bản nháp sửa ở **AI Engines → Prompt cho các tác vụ AI**, mẫu "Trợ lý riêng:
  tin cho khách qua Internbot".
- Nhóm có chủ nhóm giữ giá riêng thì bản nháp có dòng nhắc kiểm tra giá.
- Mạng lỗi giữa chừng mà không rõ tin đã tới chưa thì trang ghi rõ, không tự gửi lại.

Khách có nhiều nhóm thì trợ lý phải chọn đúng một, chưa rõ thì hỏi người giao. Agent của công ty và chatbot không có
ba công cụ này, kể cả khi lưu tên chúng vào agent.

Code: `agenttask/proposals.go`, `api/handlers/assistant_proposals.go`, `assistant_orders.go`, `assistant_complaints.go`,
`assistant_messages.go`.

## Chạy theo lịch

Hẹn giờ để trợ lý tự làm, ví dụ báo cáo tồn kho mỗi sáng. Đặt trên trang (**Lịch tự làm việc**) hoặc [nhắn bot trên
Zalo](#dung-qua-zalo). Đến giờ, app giao một việc bình thường cho trợ lý, đúng như người đó tự bấm giao: cùng quyền, cùng
giới hạn, cùng chi phí tối đa, xem và dừng ở **Việc đã giao**. Việc cần duyệt (email, đơn hàng, tin cho khách) vẫn chờ người duyệt.

| Chọn | Ghi chú |
| --- | --- |
| Lặp lại | Một lần, hằng ngày, hằng tuần (chọn thứ), hằng tháng (ngày 1 đến 28, hoặc ngày cuối tháng). Nhiều nhất một lần một ngày. Theo múi giờ công ty |
| Việc cần làm | Trợ lý làm một mình lúc tới giờ, nên ghi đủ như khi giao việc |
| Báo kết quả ở đâu | Trên trang, hoặc thêm tin nhắn ở một Zalo người đó [đã xác nhận](#dung-qua-zalo) |
| Chi phí tối đa mỗi lần | Để 0 là theo trợ lý. Form ghi sẵn mức tối đa của cả tháng |

- **Bận thì chờ, không chồng việc.** Đến giờ mà việc lần trước chưa xong, người đó đã đủ số việc mở, hoặc đang có việc
  theo lịch khác chạy thì lịch chờ, tối đa 3 tiếng, rồi bỏ qua lần đó và hẹn lần sau. Lý do ghi ngay ở lịch, bot không nhắn riêng.
  Máy chủ tắt đúng giờ hẹn thì khi bật lại cũng tính như vậy.
- Toàn hệ thống mỗi lúc chỉ chạy một việc theo lịch (gồm các việc con của nó), để việc nhân viên tự giao không phải đợi. Nhiều lịch
  cùng 8 giờ thì lần lượt chạy.
- Trợ lý hỏi mà người đó chưa trả lời thì lần sau không chạy, cho tới khi câu hỏi được trả lời hoặc hết hạn chờ.
- Mất quyền **Trợ lý cá nhân**, trợ lý đang tắt, hay chi phí đặt cao hơn mức quản trị viên mới đặt thì lần đó bị bỏ qua và ghi lý do.
  Tắt Agents AI thì lịch đứng yên; bật lại thì lần đã trễ quá 3 tiếng bị bỏ qua.
- Zalo OA chỉ nhắn trước được trong 7 ngày kể từ tin cuối của người đó; kênh Internbot không tự nhắn trước. Khi đó xem kết quả trên trang.
- Lịch chạy một lần đã qua giờ thì không tính vào số lịch được đặt và tự nhường chỗ khi đặt lịch mới. Đổi giờ thì nó chạy lại.
- Lịch vừa sửa qua Zalo mà trang còn bản cũ thì trang không ghi đè, mà báo mở lại để xem bản mới.
- Lịch không có ngày hết hạn: tắt bằng công tắc, hoặc mở lịch rồi bấm **Xóa**. Việc lịch đã giao vẫn còn. Xóa trợ lý thì xóa luôn lịch của nó.
- Lịch không kèm file được. Lời dặn thêm cho mọi việc theo lịch sửa ở **AI Engines → Prompt cho các tác vụ AI → Việc nội bộ → Trợ lý riêng: lời dặn cho
  việc chạy theo lịch**.
- Quản trị viên tắt tất cả lịch của công ty ở **Agents AI → Giao việc → Giới hạn**.

Code: `agenttask/schedules.go`, `api/handlers/my_assistants_schedules.go`.

## Trợ lý nhớ gì

Mỗi lượt làm việc, trợ lý đọc lại những gì hệ thống đã lưu. Không có kho nhớ riêng và
trợ lý không tự ghi thêm gì.

| Trợ lý đọc | Chi tiết |
| --- | --- |
| Việc cũ của chính nó | 5 việc khác nhau xong gần nhất, việc cùng tên với việc đang làm lên đầu, việc lặp lại gộp một dòng. 3 dòng đầu kèm phần đầu kết quả |
| Câu người tạo đã trả lời | 6 câu gần nhất, câu của việc cùng tên lên đầu, để không hỏi lại. Câu chỉ đúng cho một lần (kỳ nào, duyệt hay không) thì trợ lý được dặn hỏi lại |
| Điều đã dạy bot | [Trí nhớ AI](./agent-memory-permissions.md) của người đó và của công ty, tối đa 20 mục hoặc 3.000 ký tự |
| Lời dặn | Khi trả lời trợ lý trên trang, tick **Lưu vào Lời dặn** và viết dòng cần nhớ; sửa hoặc xóa trong form của trợ lý. Câu hỏi của trợ lý không được chép vào Lời dặn, vì có thể chứa dữ liệu khách |

- Cần chi tiết thì trợ lý gọi `past_work` (chỉ đọc): 30 việc gần nhất (việc lặp lại chỉ
  lấy 3 lần mới nhất), hoặc mục tiêu, câu hỏi đáp, kết quả và tên file của một việc. Cần nội dung file cũ thì trợ lý mở bằng `read_file`.
- Mỗi trợ lý chỉ đọc việc của chính nó, làm cho chính người đó. Trợ lý khác, đồng nghiệp
  và agent của công ty không đọc được.
- Việc con của một việc lớn: trợ lý chỉ thấy file nó tự tạo. Trợ lý nhận cả việc lớn thì
  thấy file của mọi việc con.
- Trong prompt, lời người tạo gõ trên trang nằm trong thẻ riêng; trợ lý được dặn không coi
  chữ nào khác là lời người tạo. Câu trả lời qua Zalo do bot viết lại nên được ghi rõ là
  bot ghi lại.
- Việc đã đọc dữ liệu khách chỉ hiện tên trong prompt. Trợ lý mở việc đó thì việc đang
  làm cũng được đánh dấu có dữ liệu khách, và người tạo phải còn quyền xem dữ liệu đó.
- Ghi nhớ gắn mã khách chỉ kèm theo khi việc có nhắc mã đó và người tạo có quyền
  **CRM** (đọc). Khách mà trợ lý tìm ra giữa chừng thì ghi nhớ chưa tự đi kèm.
- Xóa một việc thì trợ lý không xem lại được việc đó nữa; phần đã dùng trong việc khác
  vẫn nằm ở việc đó. Việc cũng tự xóa theo thời hạn lưu phiên agent (mặc định 90 ngày).
- Trợ lý được dặn không chép lại ghi nhớ riêng vào kết quả, nhưng lời dặn này không chặn được tuyệt đối: kết quả
  gửi qua Zalo nằm trong đoạn chat mà đồng nghiệp có quyền **Hội thoại** đọc được.

Code: `agenttask/past_work.go`, `agentmemory/task.go`, `api/handlers/assistant_memory.go`.

## Dùng qua Zalo

Người có quyền **Trợ lý cá nhân** (Sửa) nhắn riêng với trợ lý nội bộ để tạo trợ
lý, sửa lời dặn, giao việc, trả lời câu trợ lý hỏi, xem kết quả và dừng việc. Áp
dụng như nhau cho Zalo OA và Zalo cá nhân (chế độ Chatbot và Internbot).

Điều kiện:

- **Agents AI** đang bật và kênh có agent trả lời nhân viên.
- Người nhắn đã được liên kết với tài khoản trên chính kênh đó: Whitelist có gắn
  tài khoản với OA, Whitelist hoặc liên kết nhân viên đã xác minh với Zalo cá nhân.
- Đã đặt mã ERP nội bộ (`ai_agent_erp_token_private`), vì bot dùng mã này để gọi
  công cụ. Với OA, tin còn phải có chữ ký webhook hợp lệ.
- Người đó đã xác nhận Zalo là của mình, một lần cho mỗi Zalo trên mỗi kênh.

Xác nhận Zalo một lần:

1. Lần đầu nhắc tới trợ lý riêng, bot gửi một liên kết tới trang **Trợ lý của tôi**.
2. Người đó mở liên kết, đăng nhập tài khoản của mình và bấm **Đúng, Zalo của tôi**.
3. Quay lại Zalo và nhắn lại yêu cầu.

Xác nhận này dùng chung với [Train second brain](./drive-knowledge.md#train-bang-chat): làm một lần là Zalo đó dùng được cả hai phần, theo
quyền người đó đang có. Liên kết do second brain gửi mở ngay trên trang chủ, nên người không có quyền **Trợ lý cá nhân** cũng xác nhận được.

Whitelist do quản trị viên gắn nên một mình nó chưa đủ: gắn nhầm hoặc cố ý gắn Zalo
của mình vào tài khoản người khác thì sẽ dùng được trợ lý bằng quyền của người đó.
Liên kết chỉ gửi vào đúng cuộc chat đang hỏi và chỉ mở được bằng tài khoản được gắn,
nên người xác nhận phải có cả hai. Gắn Zalo sang tài khoản khác thì tài khoản đó phải
tự xác nhận. Trước khi xác nhận, bot không biết tên trợ lý hay việc của người đó, và
mọi việc khác trong chat vẫn chạy như thường. Cần đặt **URL ứng dụng** trong Cài
đặt để bot có liên kết mà gửi.

Cách hoạt động:

- Backend ký vào token của lượt chat (`assistants`) rằng người này được dùng trợ
  lý của mình. Chỉ lượt có phần ký này mới thấy bốn công cụ `my_assistants`,
  `save_my_assistant`, `save_my_assistant_schedule`, `my_assistant_work`. Không cần tick công cụ cho agent, và
  tick cũng không mở được cho người khác.
- Lượt đó có thêm một khối trong prompt: lời dặn **Trợ lý riêng: tạo trợ lý và
  giao việc qua chat**, **Trợ lý riêng: file gửi trong chat** và **Trợ lý riêng: đặt lịch qua chat** (AI Engines →
  Prompt cho các tác vụ AI → Việc nội bộ), danh sách trợ lý, tối đa 5 việc đang chờ họ trả lời và các file họ vừa gửi.
  [Chat trong app](./app-chat.md) có lời dặn riêng về file, web và gắn thẻ @ (**Chat trong app: file, web và giao việc cho agent**), và chưa đặt được lịch.
- Bước phân loại tin nhắn chat riêng vẫn chạy như cũ, chỉ đọc thêm lời dặn **Trợ
  lý riêng: phân loại tin nhắn của người có trợ lý** cùng danh sách trên, để việc
  giao cho trợ lý không bị coi là ngoài phạm vi, xã giao hay cần gặp nhân viên.
- Người không có quyền, khách, nhóm chat, hoặc khi Agents AI tắt: công cụ, prompt
  và bước phân loại tin giữ nguyên như trước.
- Mỗi lần gọi công cụ đều đọc lại quyền, người được gắn với Zalo và việc xác nhận;
  ngay trước khi gửi câu trả lời cũng đọc lại, nên Zalo vừa bị gắn sang người khác
  thì không nhận được. Kiểm tra và giới hạn giống hệt trang. Việc có dữ liệu khách mà
  người đó không còn quyền xem thì bot chỉ thấy tên và trạng thái.
- Một tin nhắn giao cho mỗi trợ lý tối đa một việc và trả lời mỗi việc một lần,
  nên tin bị xử lý lại không tạo việc trùng hay trả lời nhầm câu hỏi mới.
- Sửa trợ lý thì bot thấy bản ngay trước lần sửa cuối, để báo đã đổi gì và lưu
  lại bản đó khi người dùng muốn.
- Đặt lịch qua chat ("mỗi sáng thứ 2 tới thứ 6 lúc 8 giờ nhờ Mai báo tồn kho") thì lịch chạy ngay, không cần duyệt; bot nhắc
  lại giờ và lần chạy tới để người nhắn kiểm tra. Sửa, tắt, bật lại lịch qua chat cũng được.
- Xóa trợ lý, xóa lịch và duyệt bản nháp (email, đơn hàng, khiếu nại, tin cho khách) không làm được qua chat Zalo; bot đưa liên kết tới trang.
- Trang **Trợ lý của tôi** chỉ người đó thấy, còn đoạn chat với bot được lưu như
  mọi cuộc chat khác: đồng nghiệp có quyền **Hội thoại** đọc được, kể cả kết quả
  bot kể lại trong đó.

### Gửi file trong chat

Gửi file hoặc ảnh cho bot trong đoạn chat riêng, rồi nhắn cần làm gì, ví dụ "nhờ Kho đối chiếu file này". File phải
tới trước, hoặc cùng lượt với lời nhờ (các tin gửi liền nhau được bot đọc chung một lượt).

- Bot nhớ 10 file mới nhất trong 24 giờ, dùng chung với [nạp file vào second brain](./drive-knowledge.md#train-file). Trên Zalo cá nhân, gửi hơn 8 ảnh và file liền một lúc thì các
  cái sau có thể không tới bot: hãy gửi từng đợt. Nhiều file mà chưa rõ file nào thì bot hỏi lại. Chỉ gửi file mà chưa nhờ
  gì thì bot không tự giao việc.
- Loại file và giới hạn như gửi trên trang: 5 file một việc, 5 MB một file, tổng 11 MB. File không dùng được thì việc
  chưa được giao và bot nói lý do. Video không gửi được cho trợ lý.
- Trên trang, việc có file gửi qua chat cũng chỉ người giao và chủ tài khoản đọc được. File nằm trong đoạn chat Zalo thì đồng nghiệp có quyền **Hội thoại** vẫn thấy như
  mọi tin nhắn khác.
- Chỉ file người đó tự gửi, từ đúng Zalo và kênh đang chat; file trong nhóm không dùng được. Zalo chuyển sang gắn với
  người khác thì người mới không thấy file cũ. Tin bot chưa xử lý xong mà được gửi trước lúc gắn, hoặc trước lần đổi việc
  gắn gần nhất, thì không dùng được trợ lý và file trong đó không được nhớ: gửi lại là được. File đã nhớ của cùng một
  người thì vẫn còn.
- Trên Zalo cá nhân, bot nhớ file khi tới lượt đọc tin, kể cả lúc chưa mở phiên bằng từ khoá: file đã thu hồi, hoặc gửi
  lúc có người thật trả lời tay thay bot, thì không có trong danh sách. Trên OA, bot nhớ file ngay khi tin tới, kể cả khi
  sau đó bị thu hồi.
- App chỉ nhớ liên kết tải của Zalo (trong Redis), tới lúc giao việc mới tải về. Zalo không còn giữ file thì bot
  nhờ gửi lại. App chưa ghi nhớ được file vì lỗi tạm thời thì xử lý lại tin đó trước khi trả lời; trên OA, tin
  nhắn tiếp ngay sau có thể được trả lời trước. Bot thấy giờ gửi của từng file và được dặn hỏi lại, không tự lấy file cũ thay
  cho file chưa tới.
- Lưu ý khi trả lời câu trợ lý hỏi: câu trả lời chỉ mang chữ. Trợ lý cần thêm file thì giao một việc mới kèm file đó.

Code: `agents/sent_files.go`, `api/handlers/my_assistants_files.go`, `workers/zalo_sent_files.go`.

### Bot tự nhắn lại

Việc giao qua chat thì bot tự nhắn khi trợ lý cần người giao trả lời, và khi việc
xong, không làm được hoặc hết hạn chờ.

- Bot chỉ nhắn vào **đoạn chat riêng giữa người giao và chính bot đã nhận việc**. Việc
  giao trên trang thì báo trên trang; giao trong Hỏi CQA thì [báo vào cuộc chat đó](./app-chat.md#giao-viec-cho-agent).
- Mỗi lần trợ lý hỏi là một tin, mỗi việc xong là một tin. Việc con do các trợ lý
  chia cho nhau không nhắn riêng lúc xong; việc con cần hỏi thì có nhắn. Nhiều trợ lý
  cùng dừng vì chạm trần chi phí thì bot chỉ hỏi nâng ngân sách một lần cho cả việc.
- Nhắn được qua Zalo OA và Zalo cá nhân ở chế độ Chatbot đang bật tự động trả lời.
  Kênh Internbot không tự nhắn trước, bot nói rõ điều này ngay lúc nhận việc.
- Ngay trước khi gửi, hệ thống kiểm tra lại: người đó còn quyền **Trợ lý cá nhân**,
  còn liên kết với đúng Zalo đã xác nhận, còn quyền xem dữ liệu mà việc đã đọc, kênh và
  Agents AI còn bật. Thiếu một điều thì không nhắn.
- Zalo từ chối thì thử lại, tối đa 3 lần, cách nhau 5 phút. Tin không rõ đã tới hay
  chưa: Zalo cá nhân thử lại được vì gateway nhận ra tin trùng; OA không thử lại, để
  người nhận không bị nhắn hai lần. Riêng khi máy chủ dừng đúng lúc đang gửi qua OA
  thì người nhận có thể thấy hai tin giống nhau.
- Trang của việc hiện đã nhắn hay lý do không nhắn được, xen giữa lịch sử việc. Dòng
  này lưu riêng, trợ lý không đọc nó khi chạy. Việc và kết quả luôn xem được trên
  trang, hoặc hỏi bot.
- Tin đợi khi đoạn chat còn **đơn nháp chờ xác nhận**, hoặc người giao còn **câu hỏi
  của Sales agent chưa trả lời**, để một chữ "ok" không bị hiểu nhầm là duyệt đơn hay
  duyệt giá. Tin gửi ngay khi việc đó xong hoặc hết hạn. Câu hỏi của Sales agent đến
  khi trợ lý còn chờ trả lời, hoặc trong 12 giờ sau một tin của trợ lý, thì kèm mã và
  câu trả lời phải có mã đó. Người không có tin nào của trợ lý thì trả lời Sales agent
  như trước.
- Trả lời tin bot nhắn thì không cần gõ từ khóa mở phiên, dù phiên chat đã đóng: suốt
  lúc trợ lý còn chờ trả lời, và trong thời gian một phiên sau tin báo xong. Người
  giao gõ từ khóa kết thúc thì bot thôi nghe, cho tới khi có tin nhắn mới.
- Hai mẫu tin sửa được ở **AI Engines → Prompt cho các tác vụ AI → Việc nội bộ**: **Trợ lý riêng: tin báo trợ
  lý cần hỏi** và **Trợ lý riêng: tin báo việc đã xong**.
- Tắt cho cả công ty: **Agents AI → Giao việc → Giới hạn → Bot nhắn Zalo khi trợ lý
  riêng cần hỏi hoặc làm xong**. Lúc tắt, người giao hỏi "xong chưa" thì bot đọc tiến độ.

## Giới hạn

Owner / admin đặt ở **Agents AI → Giao việc → Giới hạn**.

| Giới hạn | Mặc định | Tối đa |
| --- | --- | --- |
| Trợ lý riêng của một nhân viên | 3 | 20 |
| Việc mở cùng lúc của một nhân viên | 2 | 20 |
| Chi phí cao nhất một việc (USD) | 5 | 100 |
| Lịch tự làm việc của một nhân viên | 3 | 20 |

Các giới hạn chung của Giao việc (số tầng, số lượt, số lần gọi tool...) áp dụng
cho cả trợ lý riêng. Việc của trợ lý riêng chạy ở hàng đợi riêng
(`agent_tasks_personal`), nên không chiếm lượt chạy của việc công ty. Báo cáo nặng
trên Cloudify thì mọi việc giao dùng chung một làn, tách khỏi chat, nên các việc
cùng tra có thể chờ nhau.

Chi phí ghi vào nhật ký chi phí AI với tác vụ `agent_task`, kèm trợ lý và người
giao. Model chưa có trong bảng giá và nhà cung cấp không báo chi phí thì trần chi
phí tính tạm theo 5 USD một triệu token vào và 25 USD một triệu token ra, để trần
vẫn có tác dụng; nhật ký chi phí vẫn ghi 0 như các tác vụ khác.

Trần chi phí của trợ lý riêng được kiểm trước mỗi lần gọi AI, tính chung cho cả
việc và các việc con đang chạy cùng lúc: chạm trần thì lượt đó dừng, việc hỏi có
nâng ngân sách không. Chi phí của một lần gọi chỉ biết sau khi gọi, nên mỗi lượt
đang chạy có thể vượt trần bằng một lần gọi. Nâng ngân sách một lần là đủ cho cả
việc: mọi trợ lý đã dừng vì chạm trần làm lại lượt vừa dừng. Việc của agent công ty
vẫn kiểm trước mỗi lượt chạy.

Người giao trả lời khi lượt vừa hỏi còn chưa kết thúc hẳn thì lượt mới chờ lượt
đó xong rồi mới chạy (thường vài giây), để câu trả lời không bị mất. Máy chủ khởi
động lại đúng lúc đó thì có thể chờ tới 6 phút.

Xóa trợ lý thì việc đang mở của trợ lý đó dừng; việc đã xong vẫn còn.

Trước khi quay lại phiên bản chưa có trang này, dừng hết việc đang mở của trợ lý
riêng: phiên bản cũ không biết trợ lý có chủ và sẽ chạy tiếp như việc của công ty. Lịch nằm yên ở phiên bản cũ.

## API

Dưới `/api/v1/tenants/:id/my-assistants`, quyền `personal_assistants`. Mọi route
chỉ trả và sửa trợ lý của người đang đăng nhập.

- `GET`: `{assistants, work}`; `work` là việc đang mở của từng trợ lý.
- `GET /options`: công cụ, nhà cung cấp, giới hạn đang áp dụng.
- `POST`, `PUT /:assistantId`: tạo, sửa. Lỗi `invalid_agent` kèm `field`;
  `too_many_assistants` khi đủ số trợ lý.
- `DELETE /:assistantId`.
- `GET /schedules`: `{schedules, time_zone}`. `POST /schedules`, `PUT` và `DELETE /schedules/:scheduleId`: tạo, sửa, xóa lịch.
  `when` là `{repeat, date, weekdays, month_day, time}`: `repeat` là `once`, `daily`, `weekly` hoặc `monthly`; `weekdays` từ 1 (thứ 2) đến 6, chủ
  nhật là 0; `month_day` từ 1 đến 28, 0 là ngày cuối tháng. Lỗi `too_many_schedules` khi đủ số lịch, `schedules_off` khi quản trị viên đang tắt.
- `GET /chats`: các Zalo người đó đã xác nhận, để chọn nơi báo kết quả của lịch.
- `GET /chats/:chatId`, `POST /chats/:chatId/confirm`: Zalo đang chờ xác nhận và nút
  xác nhận, mở cho cả người chỉ có quyền **Train second brain** (Sửa); `assistant_chat_not_found` khi liên kết không phải của người đang đăng nhập.

Việc của trợ lý đi qua cùng API [Giao việc](./agent-tasks.md#api) với `scope=mine`.
