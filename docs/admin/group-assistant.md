# Trợ lý trong nhóm khách

Trong danh sách **Kênh chat**, bấm nút bút chì trên thẻ kênh Zalo OA. Mở tab
**Nhóm Zalo**, bật **Bot là trợ lý trong nhóm Zalo của khách** và bấm **Lưu cài đặt**.
Chế độ này mặc định tắt.
Chỉ áp dụng cho nhóm khách có mã KH trong CRM. Trên cả Zalo OA và Zalo cá nhân,
nhóm chưa phân loại luôn im lặng. Trong **Nhóm nội bộ**, chỉ nhân viên có whitelist
mới được gọi bot. Xem [quyền theo nhóm và người gửi](chatbot-security.md).

## Bot làm gì khi bật

- **Không cần từ khoá.** Tin đầu tiên trong nhóm mở phiên mà không gửi lời chào.
  Hết thời gian chờ thì phiên đóng mà không nhắn gì. Từ khoá vẫn dùng được: gõ từ
  khoá mở phiên khi chưa có phiên thì bot gửi lời chào như cũ; gõ từ khoá kết thúc
  thì bot chào tạm biệt, đóng phiên và quên cuộc hội thoại chung, tin kế tiếp mở
  phiên mới.
- **Chỉ lên tiếng khi cần.** Tin đủ điều kiện đi qua bộ lọc
  "Trợ lý nhóm: khi nào bot lên tiếng" kèm khoảng 12 tin gần nhất. Mọi người nói
  chuyện với nhau thì bot im. Bot có thể trả lời về sản phẩm, tồn kho và đơn
  theo quyền của nhóm. Công nợ và hồ sơ khách chỉ tra qua chat riêng. Khiếu nại thì chuyển nhân viên
  như trước.
- **Một cuộc hội thoại chung cho cả nhóm.** Bot nhớ các câu đã trả lời trong nhóm,
  không còn tách theo từng người. Các tin bot không trả lời được gửi kèm ở đầu câu
  hỏi kế tiếp trong thẻ `<tin_nhom>`, mỗi dòng ghi giờ, tên và vai trò:
  `[10:31] Minh (khách): đơn hôm qua chưa về`. Câu hỏi có dạng
  `[Hùng (khách)]: còn đơn kia thì sao?`, nên bot biết ai đang hỏi và gọi đúng tên.
- Vai trò: `nhân viên` (nhân viên trong whitelist được phân công vào nhóm; trên
  Zalo cá nhân cũng tính nhân viên là thành viên đã đồng bộ của nhóm) hoặc `khách`
  (mọi người còn lại, kể cả người chưa liên kết tài khoản Zalo). Bot phục
  vụ `khách` theo mã KH của nhóm, không theo mã riêng của người gửi.

## Nhân viên trong nhóm khách

Công tắc **Nhân viên trong nhóm khách: bot chỉ trả lời khi được gọi** (tab
**Nhóm Zalo**, mặc định bật) áp dụng cho nhóm khách (nhóm CRM có mã KH), cả khi
bật chế độ trợ lý nhóm lẫn khi dùng phiên có từ khoá.

- **Nhân viên nói với khách thì bot im.** Tin của nhân viên (người trong
  whitelist) không qua bộ lọc AI, nên không tốn lượt gọi AI. Ở chế độ trợ lý nhóm,
  tin đó vẫn được ghi vào `<tin_nhom>`, nên câu trả lời sau của bot biết nhân viên
  đã nói gì với khách.
- **Gọi bot bằng tên.** Tin có tên gọi bot đứng riêng thành một từ thì bot trả
  lời ngay: `Bull ơi FF399 còn không`, `@Bull tra đơn hôm qua`, `nhờ bot tra sản phẩm`. Tên gọi đặt ở ô **Tên gọi bot trong nhóm**, cách nhau bằng `;` (để trống thì
  dùng `bot`). Gõ đúng từ khoá mở phiên (`Chào Bull`) cũng tính là gọi bot.
- **Hỏi tiếp không cần gọi lại.** Sau khi bot trả lời một nhân viên, trong 5
  phút tin tiếp của chính nhân viên đó đi qua bộ lọc như bình thường, nên trả lời
  câu bot vừa hỏi ("kho HCM", "lấy 10 cái") vẫn được. Nhân viên đang có menu số
  hoặc giỏ hàng dở cũng vậy. Nhân viên khác trong nhóm vẫn phải gọi bot.
- **Từ khoá kết thúc** (`Bye Bull`) vẫn đóng phiên của cả nhóm như cũ.
- Công tắc này không mở quyền cho nhân viên chưa phân công vào nhóm hoặc nhóm chưa phân loại.
- Tắt công tắc để quay lại cách cũ: tin nhân viên đi qua bộ lọc như tin khách.

## Nhiều bot của công ty trong cùng một nhóm

Một nhóm Zalo có thể có nhiều tài khoản Zalo cá nhân của công ty. Mỗi nhóm chỉ có
**một bot phụ trách**, là tài khoản của nhóm CRM. Các bot còn lại vẫn nhận tin nhưng
im lặng.

- **Chọn bot khi gắn nhóm.** Danh sách nhóm chưa gắn mã hiện mỗi nhóm một lần, kèm
  các bot đang ở trong nhóm. Có từ hai bot trở lên thì phải chọn bot phụ trách rồi
  mới lưu được. Bot chưa được duyệt cho nhóm thì không chọn được, có liên kết mở màn
  hình duyệt.
- **Đổi bot phụ trách.** Mở nhóm trong CRM và bấm **Đổi bot phụ trách**. Mã khách,
  thành viên đã gắn, lịch sử chat và đơn hàng được giữ. Trước khi đổi, CQA liệt kê
  những thứ sẽ dừng: chiến dịch gửi qua bot cũ, giỏ hàng và đơn đang chờ xác nhận,
  lời nhắc việc trong nhóm, và nhân viên mà bot mới chưa nhận ra. Khiếu nại và việc
  đang mở, tin báo giao hàng và tin báo đơn đang chờ khách trả lời đi theo nhóm sang
  bot mới. Với nhóm nội bộ, bot mới chỉ gửi được việc và cảnh báo sau khi nhóm được
  chọn và xác nhận trong Kênh chat của bot đó. Chỉ giao được nhóm cho bot mà CQA vừa
  đọc thấy đang ở trong nhóm.
- **Cảnh báo.** Nếu một nhóm Zalo từng được gắn cho hai bot, phần Nhóm CRM hiện cảnh
  báo để chọn bot muốn giữ. CQA cũng báo khi bot phụ trách đã rời nhóm, chưa được
  duyệt hoặc đang tắt kênh.
- **Bot khác của công ty không phải là khách.** Tin gửi từ một tài khoản bot khác,
  kể cả khi nhân viên gõ tay trên tài khoản đó, không được trả lời, không tạo đơn,
  khiếu nại hay việc nội bộ. Nếu tài khoản đó đã được liên kết là nhân viên trong Kênh
  chat thì vẫn dùng bot như nhân viên. Tin giao việc và nhắc việc vẫn gửi được vào nhóm
  có bot khác của công ty, miễn là bot đó đang kết nối.

- **Zalo riêng của nhân viên cũng không phải là khách.** Nhân viên nhắn trong nhóm bằng
  [Zalo của chính họ](/usage/personal-zalo#zalo-nay-cua-ai) đã nối vào CQA thì bot nhận ra
  họ là ai và áp dụng quyền của nhân viên đó. Zalo chưa có chủ thì bot im lặng.

Zalo cấp cho mỗi tài khoản một mã riêng cho cùng một nhóm và cùng một người. CQA nhận
ra nhóm và bot nhờ mã chung mà Zalo gửi kèm. Mã chung được đọc dần theo từng đợt danh
sách nhóm, nên sau khi cập nhật phiên bản, một nhóm có thể hiện hai lần cho đến khi
đọc xong. Zalo OA dùng loại mã khác nên không nhận ra tài khoản Zalo cá nhân. Trong
nhóm của OA, hãy liên kết tài khoản đó là nhân viên.

## Không đổi

- Quyền tra cứu vẫn ký riêng cho từng người gửi, trong mã KH của nhóm.
- Menu số, câu hỏi kỳ công nợ, giỏ hàng, đơn nháp vẫn của riêng từng người. Đơn nháp
  chỉ người tạo chốt được bằng "1".
- Người có giỏ hàng đang dở: tin của họ vẫn được coi là đang đặt hàng và bot trả lời.

## Prompt sửa được trong AI Engines

- **Trợ lý nhóm: khi nào bot lên tiếng**: quyết định trả lời hay im lặng. Mặc
  định có quy tắc: tin của nhân viên chỉ IN_SCOPE khi họ đang nói với bot. Tenant
  đã sửa prompt này trong AI Engines thì cần thêm quy tắc đó hoặc bấm khôi phục mặc
  định.
- **Trợ lý nhóm: cách trả lời trong nhóm**: nối vào system prompt của agent.
  Agent chạy Langflow mà để trống system prompt thì flow dùng prompt riêng của nó và
  phần này không được nối.

## Chi phí và lưu ý

- Chỉ tin đi tới bước phân loại bằng AI mới tốn lượt gọi cho bước đó. Tin của nhân viên bị chặn vì không gọi bot sẽ dừng từ trước.
- Nếu bộ phân loại lỗi, trả kết quả trống hoặc không đọc được kết quả, bot giữ im lặng ở bước này. Tin gọi đích danh, chọn menu hoặc tiếp tục luồng đang chờ được xử lý riêng.
- Tin nhắn bot tự gửi ngoài câu trả lời của AI (menu, giỏ hàng, bản xác nhận đơn)
  chưa được đưa vào ngữ cảnh chung.
- Nên báo khách rằng trợ lý đọc tin trong nhóm.
- Thử trên một kênh hoặc một nhóm trước rồi mới bật rộng.
