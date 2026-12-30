# Kho Google Drive

Tab **Google Drive** trên trang Tài liệu chatbot giữ một bản sao tìm kiếm được
của các ghi chú Markdown trong **một thư mục Drive** của công ty, kèm quyền đọc
của từng ghi chú. Chỉ chủ đơn vị và quản trị viên thấy tab này.

Trên cùng là thẻ thư mục đang nối, kèm nút đồng bộ và cài đặt. Bên dưới, cột trái có
**Ai được đọc**, **Lớp quyền Google**, **Train bằng chat** và **File trong thư mục**; cột phải là **Tìm thử nội
dung**. Màn hình hẹp và điện thoại xếp các phần thành một cột.

> Nhân viên hỏi kho này ở bốn nơi, đều theo đúng [quyền đọc](#ai-đuoc-đoc) của người hỏi:
>
> - [Hỏi CQA](./app-chat.md#kho-google-drive), trong ứng dụng và qua Telegram: có sẵn khi đã nối thư mục.
> - [Trợ lý riêng](./my-assistants.md#tim-trong-kho-google-drive): khi chủ của nó tick công cụ
>   **Tìm trong kho Google Drive**.
> - [Agent của công ty](./agent-tasks.md#tool): khi được chọn công cụ đó và đang làm việc nhân viên giao.
> - [Chat riêng với bot trên Zalo](#hoi-tren-zalo): khi agent nội bộ được tick công cụ đó, chỉ trong ghi chú mở cho mọi nhân viên.
>
> Các file khác trong thư mục (PDF, Word, Excel...) không nằm trong kho, nhưng nhân viên có thể nhờ bot
> [kèm vào mail gửi khách](./customer-email.md#file-tren-google-drive), theo quyền chia sẻ trên Google Drive.
>
> Chatbot trả lời khách và bot trong nhóm Zalo **không** đọc kho này.
>
> Người có quyền **Train second brain** còn thêm và sửa được ghi chú bằng chat, xem [Train bằng chat](#train-bang-chat).

Nếu cần gửi tệp đối soát định kỳ, hãy kiểm tra [nguồn Drive dành cho đối soát](/reference/env-vars#drive-doi-soat). Thư mục ghi chú ở đây phục vụ Hỏi CQA, trợ lý riêng, việc giao cho agent của công ty và agent nội bộ trên Zalo.

## Kết nối

1. Trên Google Cloud, tạo một tài khoản dịch vụ (service account), bật
   **Google Drive API**, tải file khoá JSON.
2. Chia sẻ thư mục cho email của tài khoản đó với quyền **Người xem** (cần
   **Người chỉnh sửa** nếu bật [lớp quyền Google](#lop-quyen-google), dùng
   [train bằng chat](#train-bang-chat) hoặc để app [chép bảng tag](#chep-bang-tag)).
3. Mở tab Google Drive, chọn file khoá và dán link thư mục.

Khoá được mã hoá trong MySQL bằng `ENCRYPTION_KEY` và không bao giờ trả về trình
duyệt. Khi soát và nạp, app chỉ xin quyền đọc (`drive.readonly`). Quyền ghi (`drive`) chỉ được xin
lúc lưu một ghi chú đã có người xác nhận, lúc [chép bảng tag](#chep-bang-tag) sau khi quản trị viên đổi quyền, và lúc app kiểm tra thư mục có sửa được không (ở tab này, khi bot mở kho và khi soạn).

## File nào được đọc

- Chỉ file `.md` trong thư mục đã chọn và các thư mục con. Tên bắt đầu bằng dấu
  chấm (`.obsidian`, `.trash`) bị bỏ qua.
- File phải có **tag quyền** ở đầu file:

  ```yaml
  ---
  tags: [quyen/mua-hang, bbi-hr]
  ---
  ```

  Tag bắt đầu bằng `quyen/` quyết định ai được đọc. Các tag khác chỉ là chủ đề và
  không bao giờ mở quyền.
- Không có tag quyền, tag viết sai, hoặc tag chưa khai trong bảng quyền: không ai
  đọc được và nội dung không được nạp.

## Ai được đọc

Admin khai mỗi tag một lần ở mục **Ai được đọc**:

| Loại | Ai đọc được |
| --- | --- |
| Phòng ban | Nhân viên có **Bộ phận** (trang Người dùng, nút Cấu hình giao việc) nằm trong danh sách đã chọn |
| Nội bộ | Mọi thành viên của công ty trong ứng dụng, không gồm khách |
| Ngoại bộ | Khách, và nhân viên cũng xem được |

File có nhiều tag quyền thì ai thuộc một trong các tag đó đều đọc được. Ô **Xem
như** cho xem trước danh sách file của từng nhóm người đọc, hoặc của từng người.

Bấm các ô số trên danh sách để lọc file theo trạng thái. Cột **Sửa trên Drive** là tờ lịch
nhỏ kèm giờ, hoặc kèm năm nếu file sửa từ năm khác; rê chuột để xem đủ ngày giờ.

**Dùng cho** là ô ghi chú ngắn của mỗi tag, ví dụ "Quy trình kho, giao hàng". Bot đọc ô này để gợi ý đúng tag khi
[train bằng chat](#train-bang-chat). Ô này không đổi ai được đọc.

**Tag `cho-duyet`** dành cho ghi chú chưa chọn quyền, nên app không cho chia quyền tag này. Đã lỡ chia từ trước thì app
cảnh báo và chỉ cho bỏ.

### App tự chép bảng vào MEMORY.md {#chep-bang-tag}

Mỗi lần thêm, sửa hoặc bỏ một tag, app chép lại bảng tag trong `MEMORY.md` ở thư mục gốc. Phần khác của file giữ nguyên,
trừ ngày `updated` ở đầu file nếu có. Bảng phải có sẵn, đúng 3 cột theo thứ tự dưới đây, liền nhau không có dòng trống:

```md
| Tag trong ghi chú | Ai được đọc | Dùng cho |
| --- | --- | --- |
| `quyen/noi-bo` | Mọi nhân viên | Quy trình chung |
```

- **Chỉ một chiều, từ app sang file.** Sửa tay cột Ai được đọc trong file không đổi quyền thật, và bị ghi lại ở lần chép sau.
- **Dùng cho** trong file được giữ và đưa vào app ở lần chép đầu, nếu ô này trong app chưa từng điền. Từ đó về sau sửa ở app.
- Tag có trong bảng nhưng chưa khai trong app thì dòng vẫn còn, ghi rõ **Không ai (chưa khai trong app)**.
- Bỏ một tag trong app thì dòng của nó cũng được bỏ, trừ `cho-duyet`. Tag ghi trong từng ghi chú không đổi.
- Tài khoản dịch vụ phải là **Người chỉnh sửa** của thư mục. Chưa chép được thì quyền trong app vẫn có hiệu lực ngay, và mục
  này ghi rõ lý do. Lỗi tạm thời thì app tự thử lại; lỗi khác thì sửa xong bấm **Đồng bộ ngay**.
- Vừa đổi sang thư mục khác, hoặc tag đã khai từ trước khi có tính năng này: bảng được chép ở lần lưu tag kế tiếp.
- Lỡ mất chữ thì lấy lại trong **Lịch sử phiên bản** của Google Drive.

## Danh sách phòng ban {#danh-sach-phong-ban}

Ô **Bộ phận** (trang Người dùng, nút Cấu hình giao việc) lấy tên phòng từ file `MEMORY.md`
nằm ngay trong thư mục đã kết nối, để không ai phải gõ tay. Ghi ở đầu file, mỗi dòng một phòng:

```yaml
---
phong-ban:
  - Sales
  - Kho vận & Bảo hành
---
```

- App không sửa danh sách này, kể cả khi [train bằng chat](#train-bang-chat). Trong `MEMORY.md`, app chỉ
  [chép bảng tag](#chep-bang-tag). Muốn thêm phòng thì sửa file đó; app thấy ở lần
  soát kế tiếp (mỗi giờ) hoặc khi bấm **Đồng bộ ngay**.
- Danh sách này **không mở quyền đọc** cho ai. Ai được đọc vẫn do bảng **Ai được đọc** quyết định,
  nên phòng mới còn phải được chọn cho tag của nó ở bảng đó. Bảng chỉ hiện những phòng đã có ít
  nhất một nhân viên.
- `MEMORY.md` không cần tag quyền. Tên có dấu `:` hoặc `#` phải để trong ngoặc kép.
- Không có file, hoặc không có mục `phong-ban`: ô Bộ phận trở lại gõ tay. Bộ phận đã lưu của nhân viên không đổi.
- Phần đầu file viết sai: app giữ danh sách đọc được gần nhất và form **Cấu hình giao việc** hiện cảnh báo, đến khi file
  được sửa đúng và app soát lại. Chưa đọc được danh sách nào thì ô Bộ phận gõ tay, kèm cảnh báo. Sửa file bằng Obsidian
  hoặc trình soạn văn bản thuần: trình soạn thảo tự định dạng Markdown có thể dồn các dòng ở phần đầu file làm hỏng nó.
- Nhân viên có Bộ phận không nằm trong danh sách vẫn giữ tên cũ, và ô chọn báo để sửa.
- **Đổi tên phòng:** quyền đi theo tên đã lưu ở nhân viên. Sửa tên trong `MEMORY.md`, chọn tên mới
  cho một nhân viên, thêm tên mới vào tag ở **Ai được đọc**, rồi mới đổi những người còn lại và
  bỏ tên cũ khỏi tag.

## Lớp quyền Google

Mặc định tắt. Khi bật, app kiểm tra thêm file được chia sẻ cho ai trên Google Drive.
Tag vẫn xét trước, lớp này chỉ bớt người đọc:

| Người đọc | Điều kiện |
| --- | --- |
| Nhân viên đã liên kết Google | Đúng tag **và** file được chia sẻ cho tài khoản Google đó |
| Nhân viên chưa liên kết Google | Đúng tag |
| File có tag **Ngoại bộ** | Đúng tag, vì khách cũng đọc được |

- Nhân viên liên kết Google trong Hồ sơ cá nhân. Tài khoản đó cũng dùng để
  [đăng nhập](../reference/env-vars.md#đang-nhap-facebook-va-google). Mục này hiện
  từng nhân viên kèm ảnh đại diện, ai chưa liên kết xếp trước. Người tự hủy liên kết sẽ trở lại chỉ xét tag.
- Tài khoản dịch vụ phải là **Người chỉnh sửa** của thư mục, vì Google chỉ cho người có
  quyền chia sẻ xem danh sách này. Thư mục cũng phải cho phép người chỉnh sửa chia sẻ
  (mặc định của Google Drive). Ai lấy được file khoá JSON thì sửa được thư mục, nên hãy giữ kỹ file đó.
- Quyền thừa hưởng từ thư mục cũng được tính. Chia sẻ cho Google Group hoặc cả tên
  miền công ty không được tính, vì app không biết ai trong đó. File mở cho bất kỳ ai có link thì ai đã liên kết cũng qua.
- Google không cho xem danh sách chia sẻ của một file: người đã liên kết không đọc được
  file đó. Không bật được với Shared Drive, vì Google không trả danh sách này.
- Khi bật, mỗi lần soát sẽ liệt kê lại cả thư mục, nên thay đổi chia sẻ thường có hiệu
  lực trong khoảng một giờ, hoặc khi bấm **Đồng bộ ngay**. Google báo lỗi thì danh sách
  cũ được giữ tới lần soát thành công kế tiếp.
- File vừa sửa mà bản mới chưa nạp: **bớt** người được chia sẻ có hiệu lực ngay, còn người
  được **thêm** chờ tới lần soát sau khi bản mới được nạp, để không đọc được chữ của bản cũ.
- Vừa bật, đổi khoá hoặc đổi thư mục: người đã liên kết chỉ đọc được file ngoại bộ cho tới
  khi soát xong.
- Tắt đi thì danh sách chia sẻ đã lưu bị xoá. Ngắt kết nối thì không tắt lớp này, để lần
  nối lại không âm thầm mở rộng quyền đọc. Vẫn tắt được trong lúc đã ngắt.

## Tìm thử nội dung

Ô **Tìm thử nội dung** cho xem kho đưa ra những đoạn nào (tối đa 5) khi một người đặt câu
hỏi. Ô này chỉ để kiểm tra: người đó đọc được gì thì Hỏi CQA, trợ lý riêng và agent làm việc họ giao tìm được đúng phần đó.
Trên Zalo thì chỉ tìm được phần mở cho mọi nhân viên, xem [Hỏi trên Zalo](#hoi-tren-zalo).

- Kho vector đề xuất 50 đoạn gần nghĩa nhất cho mỗi tag mà người hỏi đọc được. App đọc lại
  bản hiện hành, tag và lớp quyền Google trong MySQL rồi mới trả kết quả, nên vector cũ
  còn sót không làm lộ bản cũ hay file đã bớt quyền.
- Tìm theo nghĩa luôn đưa ra các đoạn gần nhất, kể cả khi không đoạn nào có câu trả lời.
- Chưa đủ 5 đoạn thì app tìm thêm theo từ khóa và ghi rõ **Theo từ khóa**. Kho vector hoặc
  embedding lỗi, hoặc chưa cấu hình, thì chỉ còn cách tìm này.
- Quản trị viên chỉ thấy **chữ** của ghi chú mà chính tài khoản của họ cũng đọc được theo
  mục [Ai được đọc](#ai-đuoc-đoc). Ghi chú khác chỉ hiện tên, xếp theo tên và không kèm độ
  khớp, vì thứ hạng gợi ra nội dung. Các ghi chú đó cũng không được tìm theo từ khóa, vì
  chỉ cần biết từ nào khớp là dò ra được chữ bên trong.
- Đoạn đúng có thể bị sót khi 50 đoạn được đề xuất phần lớn đã bị thay, bị gỡ, hoặc bị lớp
  quyền Google chặn. Phần tìm theo từ khóa chỉ bù được một phần.

## Hỏi trên Zalo {#hoi-tren-zalo}

Nhân viên nhắn riêng cho bot trên Zalo OA, Zalo cá nhân hoặc Internbot thì bot tìm được trong kho này. Quản trị viên bật một lần:
**Agents AI → Agent chuyên môn → agent nội bộ (đối tượng Nhân viên) → mục Công cụ → nhóm Tài liệu chatbot**, tick **Tìm trong kho Google Drive** rồi lưu.

- **Chỉ ghi chú mở cho mọi nhân viên.** Đoạn chat Zalo thì đồng nghiệp có quyền **Hội thoại** đọc được, nên ghi chú dành cho một bộ phận
  hay một số người không hiện ở đây, kể cả với người được đọc nó. Bot mời hỏi ở [Hỏi CQA](./app-chat.md#kho-google-drive).
  Khi bật [lớp quyền Google](#lop-quyen-google), trên Zalo chỉ còn ghi chú **Ngoại bộ** và file mở cho bất kỳ ai có link.
- **Chỉ nhân viên đã xác minh, trong chat riêng.** Mỗi lần tìm, app xét lại danh sách nhân viên của kênh. Khách, người chưa xác minh, người
  đã thu hồi quyền và mọi nhóm Zalo đều không có công cụ này. Kênh Zalo OA phải cấu hình xác minh chữ ký webhook.
- Không cần quyền **Train second brain** và không phải xác nhận Zalo. Hai điều đó dành cho [train bằng chat](#train-bang-chat): ai có quyền này
  thì hỏi được trên Zalo cả khi agent chưa tick, sau khi xác nhận Zalo đó là của mình một lần.
- Chỉ agent phục vụ **Nhân viên** tick được. Agent có phục vụ khách thì ô này khóa, và máy chủ cũng từ chối lưu.
- Bot được dặn tìm ở đây trước khi nói chưa có nguồn hoặc chuyển cho người khác. Lời dặn sửa được ở **AI Engines → Prompt cho các tác vụ AI**,
  nhóm **Công cụ của bot**, mục **Tìm trong kho Google Drive (chat riêng của nhân viên trên Zalo)**.
- Trên Zalo OA, bộ phân loại tin cũng được dặn để câu hỏi về công ty tới được bot, sửa ở mục **Tìm trong kho Google Drive: nhận ra câu hỏi về công ty**.
- Thử trước ở **Chat thử → Bộ điều phối**: chọn bộ có agent đó, người nhắn là **Nhân viên**, bật **Cho agent trả lời thử** (chỉ chủ tài khoản và
  quản trị viên). Kết quả cũng chỉ gồm ghi chú mở cho mọi nhân viên. Chế độ **Tài liệu** không có công cụ này.

## Train bằng chat {#train-bang-chat}

Nhắn cho bot điều cần nhớ, bot ghi thẳng vào thư mục này theo đúng nguyên tắc của thư mục, không
cần mở Obsidian. Có sẵn văn bản thì [gửi file](#train-file) cho bot. Ví dụ: “ghi nhớ quy trình đổi trả mới: …”, “bổ sung vào ghi chú Đổi trả:
hàng khuyến mãi không đổi”, “trong kho đang có gì về bảo hành, gom lại giúp tôi”. Nhờ “ghi nhớ”, “lưu lại” một quy định hay
quy trình của công ty thì bot ghi vào kho. Cách làm việc riêng của bạn, điều về
một khách, giới hạn việc tự gửi tin, hoặc khi bạn nói rõ muốn bot nhớ cho cả công ty thì bot giữ ở
[trí nhớ AI](./agent-memory-permissions.md).

| Nhắn ở đâu | Xác nhận bằng cách |
| --- | --- |
| [Hỏi CQA](./app-chat.md#train-second-brain) trong app hoặc Telegram | Bấm **Lưu vào second brain** trên thẻ |
| Chat riêng với agent Nhân viên trên Zalo OA hoặc Zalo cá nhân | Nhắn `LƯU` kèm mã 4 số ở cuối bản soạn, hoặc mở [liên kết](#train-lien-ket) bot gửi rồi bấm **Lưu vào second brain** |

**Bot làm gì**

1. Đọc `AGENTS.md`, `MEMORY.md` và `INDEX.md` ở thư mục gốc ngay lúc đó, kèm cách viết Markdown của
   Obsidian. Không có `AGENTS.md` thì bot không ghi. Quy ước cho bot phải viết trong `AGENTS.md`: dòng không có liên kết trong
   `INDEX.md`, `MOC.md` thì bot không thấy.
2. Tìm ghi chú liên quan để bổ sung vào chỗ có sẵn, thay vì tạo trùng.
3. Hỏi ai được đọc nếu người nhắn chưa nói và `AGENTS.md` yêu cầu hỏi.
4. Soạn bản ghi, app cho xem nguyên văn đúng phần sẽ lưu. Khi sửa ghi chú, bản xem trước ghi rõ chỗ sửa nằm dưới tiêu đề nào,
   dòng + là thêm, dòng - là bỏ. Bản chờ xác nhận khoảng 30 phút, mỗi ghi chú một bản: soạn lại thì bản sau thay bản trước.
5. Được xác nhận thì ghi lên Drive, thêm dòng vào `LOG.md`; ghi chú mới còn được thêm vào `INDEX.md`, và
   `MOC.md` khi cần. Ghi chú được nạp để tra cứu ngay, không chờ tới đêm. `INDEX.md` chỉ có bảng hoặc không có mục nào thì app
   không tự thêm được: bản xem trước và kết quả lưu đều đưa dòng cần thêm tay. Ba file này phải là văn bản UTF-8, không thì app
   để nguyên và báo lại.

**Nạp từ file** {#train-file}

Gửi file cho bot rồi nhắn “nạp vào tri thức”, “train file này” hay “ghi file này vào kho”. Nhắn kèm file hoặc ở tin sau đều được.

| | Hỏi CQA, Telegram | Zalo OA, Zalo cá nhân |
| --- | --- | --- |
| File | PDF, Word (docx), Excel (xlsx), CSV, TXT, MD, ảnh JPG, PNG, WEBP, tối đa 5 MB một file | Như bên trái, thêm HTML |
| Dùng được file nào | File trong cuộc chat đó | 10 file mới nhất người đó gửi trong chat riêng, 24 giờ gần nhất |
| Ảnh và bản scan | Tối đa 9 trang mỗi câu trả lời | Như bên trái |

- Bot đọc phần cần ghi rồi mới soạn. Phần nào chưa đọc được thì bot nói rõ.
- Kho lưu **ghi chú** soạn từ file, không lưu file gốc.
- Chatbot trả lời khách không đọc kho này. Muốn chatbot dùng nội dung file thì tải file lên trang **Tài liệu chatbot**.
- File dài thì bot đọc từng đoạn: nói đã đọc tới đâu, đưa bảng chia thành nhiều ghi chú để bạn chốt, rồi soạn từng ghi chú. Nhắn “đọc tiếp” để bot đọc đoạn sau. Mỗi ghi chú xác nhận một lần.
- File nhiều trang hoặc bản scan dài nên gửi ở Hỏi CQA: trên Zalo mỗi câu trả lời có ít thời gian hơn.
- Ảnh và bản scan do model của mục **Trợ lý riêng: đọc ảnh và bản scan** ở **AI Engines** đọc, chi phí tính cho cuộc chat đó.
- Số đọc từ ảnh hoặc bản scan có thể nhầm, hãy soát lại trước khi lưu.
- Trên Zalo, app nhớ liên kết tải file 24 giờ và phần chữ đọc từ ảnh, bản scan trong 2 giờ. Chỉ chính người đó, trong chính cuộc chat đó, dùng được. File trong đoạn chat Zalo thì đồng nghiệp có quyền **Hội thoại** vẫn thấy như mọi tin nhắn khác.

**Trên Zalo**

- Mỗi tin trả lời kèm một bản soạn; không còn thấy mã thì nhờ bot gửi lại bản đó. Nhắn mã khi phiên chat đã đóng vẫn được, miễn
  là còn trong giờ ghi ở cuối bản soạn.
- Tin chỉ có `LƯU` kèm mã được làm ngay. Bot đang chờ bạn nhắn tiếp thì nhắn đúng như dòng cuối bản soạn, thêm “ok”, “nhé” cũng được. Tin khác thì bot chờ khoảng 20 giây xem bạn còn nhắn tiếp không; tin dừng ở
  dấu hai chấm, dấu ba chấm, hoặc đang nhắn dở nhiều tin liền nhau thì chờ tới 3 phút rưỡi.
- Đổi ý thì nói “bỏ bản đó đi” hoặc “không lưu nữa”: bot bỏ bản đang chờ, kho không thay đổi.
- Gửi nội dung dài trước rồi mới trả lời câu bot hỏi (ai được đọc, đặt ở đâu) vẫn được: app giữ nguyên văn các tin dài bạn nhắn trong 2 giờ gần
  nhất để bot soạn đủ. Chỉ chính người đó, trong chính cuộc chat đó, dùng được phần này.
- Mỗi tin trên Zalo cá nhân tối đa 2.000 ký tự. Dài hơn thì bot nhắc chia ra. Nội dung nhiều tin thì gửi hết rồi nhắn “soạn giúp em”,
  bot lấy đủ các tin dài vừa gửi.
- Bot chạy quá giờ hoặc AI lỗi thì bot báo để bạn nhắn lại thay vì im lặng, còn bản đã soạn kịp thì vẫn gửi. Nội dung bạn dạy không chuyển cho người nhận
  bàn giao của kênh.
- Nhắn `LƯU` và mã số, có thể thêm “ok”, “nhé”, “giúp mình”, hoặc nhiều mã: “Lưu 4821 và 5932”. Trong cùng tin mà dòng sau có “khoan”, “đừng”,
  “chờ”, “thôi”, “huỷ”, “sửa”, “đổi”, “nhầm”, “không” hay “chưa” thì app không lưu. Nhắn ở tin sau thì thường không kịp nữa, vì
  `LƯU` được làm ngay: nhờ bot sửa lại ghi chú.
- Bot đang chờ người nhắn duyệt giá một nhiệm vụ bán hàng thì tin có `LƯU` kèm mã số không tính là duyệt. Muốn duyệt trong cùng tin thì
  ghi mã câu hỏi (`NV...`) ở dòng khác, rồi nhắn riêng dòng `LƯU` để lưu ghi chú.
- Tin vừa lên đơn vừa ghi chú: Zalo cá nhân gửi bản xác nhận đơn trước và báo bản ghi chú đang chờ, nhắn “xem bản ghi chú” để xem.
  Zalo OA gửi bản ghi chú thành tin riêng.
- Ghi chú chỉ dành cho một số người không hiện trên Zalo, kể cả khi tìm. Cần thì hỏi ở Hỏi CQA. Bản đang soạn trong app cũng không
  sửa tiếp trên Zalo được.

**Bot không làm**

- Không xoá, đổi tên, chuyển thư mục hay đưa vào lưu trữ. Không sửa ghi chú đã lưu trữ.
- Không sửa `AGENTS.md`, `MEMORY.md`. Nhờ việc cần đổi hai file này, như thêm phòng ban, thì bot chỉ [cách làm](#danh-sach-phong-ban) thay vì soạn. Bảng tag trong `MEMORY.md` do app chép khi quản trị viên [đổi quyền](#chep-bang-tag). Với `INDEX.md`, `MOC.md`, `LOG.md`, bot chỉ thêm dòng khi lưu.
- Không ghi chồng: sát lúc ghi, app xem lại ghi chú có bị sửa trên Drive sau khi soạn không. Có thì bỏ bản soạn và báo lại.
  Google Drive không có lệnh ghi kèm điều kiện, nên chỗ người khác lưu đúng trong khoảnh khắc app đang ghi vẫn có thể
  bị đè. Khi đó lấy lại trong **Lịch sử phiên bản** của Google Drive.
- Không lưu khác với bản đã cho xem: nếu sau khi soạn, thư mục bị chuyển ra ngoài kho hay vào lưu trữ (`999-...`), hoặc thẻ quyền của ghi chú được đổi người đọc
  thì app bỏ bản soạn và báo lại. Soạn lại để xem đúng ai đọc được.
- Không ghi khoá bí mật (API key, token, private key).
- Không ghi ký tự ẩn mà người xem không thấy được (ký tự rỗng, ký tự đảo chiều chữ). Ký tự ẩn đã có sẵn trong ghi chú thì giữ nguyên.
- Trên Zalo chỉ ghi được ghi chú mà mọi nhân viên đọc được. Ghi chú cho riêng bộ phận hoặc chưa chốt quyền thì nhắn ở Hỏi CQA. Mỗi lần xác
  nhận tối đa 8.000 ký tự ở mọi nơi.

**Xem và lưu bằng liên kết** {#train-lien-ket}

Trên Zalo, bot gửi liên kết thay cho mã khi bản soạn dài hơn khoảng 1.500 ký tự (tính cả dòng thêm vào INDEX, MOC, LOG), khi ghi chú cho khách
đọc, hoặc khi đổi quyền đọc. Mở liên kết, đăng nhập bằng tài khoản của mình, xem trọn nội dung, ai đọc được và các lưu ý, rồi bấm
**Lưu vào second brain** hoặc **Bỏ qua**.

- Chỉ người nhờ soạn mở được, và phải còn quyền **Train second brain**. Mở liên kết không lưu gì, chỉ nút bấm mới lưu.
- Muốn sửa thì nhắn lại cho bot trên Zalo, bot gửi liên kết mới cho bản mới. Bản soạn này không lưu bằng tin `LƯU` được.
- Cần đặt **URL ứng dụng** trong Cài đặt. Chưa đặt thì bot mời nhắn ở Hỏi CQA như trước.

**Ai được train:** người có quyền **Train second brain** (mức Sửa), mặc định tắt, trừ Owner. Chỉ Owner cấp được, ở trang
[Người dùng](./users.md). Họ đọc được `AGENTS.md`, `MEMORY.md`, tên mọi thư mục (để chọn chỗ đặt), tên các mục và chỉ những dòng
`INDEX.md` trỏ tới ghi chú mình được đọc. Bản ghi chỉ dùng được các ghi chú người đó đọc được; trên Zalo chỉ dùng ghi chú mở cho mọi nhân viên.

**Trên Zalo còn cần:** **Agents AI** đang bật, và Zalo của người nhắn đã gắn với tài khoản app trên đúng kênh đó (xem
[điều kiện](./my-assistants.md#dung-qua-zalo)). Không cần mã ERP. Thiếu một điều thì bot không có công cụ này.

**Xác nhận Zalo một lần:** Whitelist do quản trị viên gắn, nên gắn Zalo của mình vào tài khoản người khác vẫn chưa dùng được second brain bằng
quyền của người đó. Lần đầu dùng từ một Zalo, bot gửi một liên kết. Người nhắn mở, đăng nhập bằng tài khoản của chính mình, bấm
**Đúng, Zalo của tôi** rồi nhắn lại. Chưa xác nhận thì bot không đọc, không soạn và không lưu gì. Ai đã xác nhận Zalo đó cho
[trợ lý riêng](./my-assistants.md#dung-qua-zalo) thì không phải làm lại. Gắn Zalo sang tài khoản khác thì tài khoản đó tự xác nhận.
Cần đặt **URL ứng dụng** trong Cài đặt để bot có liên kết mà gửi; chưa đặt thì bot nói rõ điều này.

### Chuẩn bị {#train-chuan-bi}

Thẻ **Train bằng chat** trên tab này cho biết phần nào đã sẵn sàng:

- **Sửa ghi chú có sẵn**: tài khoản dịch vụ đang nối phải là **Người chỉnh sửa** của thư mục. Không cần tạo tài khoản mới.
  Chỉ là **Người xem** thì bot vẫn đọc được kho nhưng báo ngay là chưa lưu được.
- **Tạo ghi chú mới**: Google không cho tài khoản dịch vụ sở hữu file trong Drive cá nhân, nên cần nối thêm một lần một
  tài khoản Google có quyền sửa thư mục. File mới đứng tên tài khoản đó. Chưa nối thì bot vẫn sửa được ghi chú
  có sẵn. Thư mục trong Shared Drive không cần bước này. Tài khoản hết dung lượng thì không tạo được ghi chú mới, cho quyền rộng
  hơn không giúp được.
  - App dùng chung [đăng nhập Google](../reference/env-vars.md#đang-nhap-facebook-va-google), nên phải có `GOOGLE_OAUTH_CLIENT_ID` và
    `GOOGLE_OAUTH_CLIENT_SECRET`. Dự án Google Cloud của client đó phải bật **Google Drive API**.
  - Trên Google Cloud, mục **Audience** phải là **In production**. Ở chế độ **Testing**, Google tự ngắt kết nối sau 7 ngày.
  - App xin quyền hẹp nhất (`drive.file`, chỉ chạm tới file do app tạo), rồi thử tạo và xoá một file ẩn nhỏ. Thư mục
    nào Google không nhận quyền hẹp thì có nút **Cho quyền rộng hơn** (`drive`); Google có thể cảnh báo app chưa được xác minh.
  - Tài khoản này không dùng để đăng nhập app. Bấm **Gỡ**, **Ngắt kết nối** kho, đổi sang thư mục khác hoặc xoá công ty thì app xoá mã truy cập và báo Google thu hồi.
- Muốn bot làm khác đi: sửa `AGENTS.md` trong thư mục trước. Kỹ năng Markdown và cách bot dùng công cụ nằm ở
  **AI Engines → Prompt cho các tác vụ AI**, nhóm **Kho tri thức**, hai mục **Train second brain**.

Mỗi lần ghi, ghi lỗi, nối hay gỡ tài khoản đều có trong **Nhật ký hoạt động**. Nhật ký không có nội dung ghi chú, và chỉ nêu tên
ghi chú khi mọi nhân viên đều đọc được. Chat Zalo vẫn được lưu ở **Phiên agent** như mọi cuộc chat với bot, nên trên Zalo bot
chỉ làm việc với ghi chú mở cho mọi nhân viên.

## Lịch chạy

| Việc | Khi nào | Làm gì |
| --- | --- | --- |
| Soát nhẹ | Mỗi giờ | Hỏi Google từ dấu trang lần trước (`changes.list`), đọc phần đầu của file đã đổi để lấy tag |
| Đối chiếu | Mỗi đêm một lần | Liệt kê lại tên file, để bắt phần bị sót |
| Nạp nội dung | Từ 22h đến 6h (chỉnh được), hoặc khi bấm Đồng bộ ngay | Tải file đã đổi và có người đọc, cắt đoạn theo tiêu đề, tính embedding cho đoạn mới |

- Không có gì đổi thì một lần soát chỉ tốn một lần gọi Google. Khi bật
  [lớp quyền Google](#lop-quyen-google), mỗi lần soát liệt kê lại cả thư mục.
- Mỗi lượt nạp dài tối đa 20 phút, từng file một, có hàng đợi riêng, nên không
  chen vào việc index của Tài liệu chatbot.
- Đoạn có chữ không đổi thì dùng lại embedding cũ.
- **Bớt** tag quyền có hiệu lực ngay ở lần soát. **Thêm** tag quyền chờ tới khi bản
  mới được nạp, để người mới không đọc được chữ của bản cũ.
- File bị xoá hoặc chuyển ra ngoài bị ẩn ngay ở lần soát, và xoá hẳn khỏi app sau
  7 ngày.
- Google báo lỗi hoặc mất mạng: giữ nguyên dữ liệu, hiện lý do trên tab, tự thử lại.
  Đây không phải là xoá. Muốn ẩn hết ngay thì bấm **Ngắt kết nối**.
- Bỏ cả thư mục gốc vào thùng rác, hoặc đổi sang thư mục khác: ghi chú của thư mục
  cũ bị ẩn ngay ở lần soát.
- **Cỡ file tối đa** là giới hạn cho việc nạp, không phải quyền đọc: giảm số này thì
  ghi chú đã nạp vẫn dùng được cho tới khi file đổi.

## Lưu trữ

- `drive_knowledge_sources`: thư mục, khoá đã mã hoá, dấu trang, lịch.
- `drive_knowledge_files`: sổ file, tag, trạng thái. Đây là nơi quyết định ai đọc
  được gì.
- `drive_knowledge_chunks`: các đoạn và embedding.
- `knowledge_access_tags`: bảng quyền của tag.
- `knowledge_rights_copies`: lần chép bảng tag vào `MEMORY.md` gần nhất, hoặc đang chờ.
- `google_identities`: tài khoản Google mà mỗi người đã liên kết.
- `drive_note_drafts`: bản ghi chờ xác nhận hoặc đang lưu. Nội dung bị xoá khi lưu xong hoặc bỏ.
- `drive_note_authors`: tài khoản Google đứng tên ghi chú mới, mã truy cập đã mã hoá.
- Vector nằm trong collection riêng `DRIVE_KNOWLEDGE_ASTRA_COLLECTION` (mặc định
  `cqa_drive_knowledge`) hoặc index Vectorize `DRIVE_KNOWLEDGE_VECTORIZE_INDEX`
  (mặc định `cqa-drive-knowledge`, cần metadata index `tenant_id` và `acl`). Đổi
  kho vector hoặc model embedding thì các file tự nạp lại vào đêm.

File không phải ghi chú không có tag, nên không đi qua `CanRead`: `FindFiles` và `TakeFile` hỏi thẳng Google mỗi lần
gọi và chỉ dùng quyền chia sẻ trên Google Drive (`canTake`).

Mọi nơi đọc kho phải hỏi quyền qua `drivekb.Rules.CanRead`, là chỗ gộp cả hai lớp.
`Service.Search` là hàm tìm duy nhất, `ReadNote` là hàm đọc duy nhất, và cả hai đã làm việc đó
cho người đọc được truyền vào. Đoạn trả về có `Open`: mọi nhân viên có đọc được không. Nơi nào
giữ lại hoặc cho người khác xem đoạn không `Open` thì phải tự giấu nó.

Mọi thao tác ghi lên Drive đi qua `Service.SaveDraft`, chỉ với bản đã được chính người soạn xác nhận. Lưu dở dang
thì app tự làm tiếp từng bước (ghi chú, `INDEX.md`, `MOC.md`, `LOG.md`), không ghi hai lần.

Code: `backend/drivekb`, `backend/api/handlers/knowledge_drive.go`, `knowledge_drive_training.go`, `second_brain*.go`,
`frontend/src/components/KnowledgeDrive.vue`, `KnowledgeDriveTraining.vue`.
