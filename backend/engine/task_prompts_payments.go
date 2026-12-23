package engine

// PromptSePayTransferAlert is the notice a "Báo tiền chuyển khoản (SePay)"
// job sends to its outputs for each bank transaction.
const PromptSePayTransferAlert = "sepay_transfer_alert"

// PromptPaymentAccountTool is the description of the lookup_payment_account
// MCP tool: the company's bank account(s) customers transfer to. Editable in
// AI Engine like the other tool descriptions.
const PromptPaymentAccountTool = "chatbot_payment_account_tool"

// paymentTaskPrompts are about money paid to the company's bank accounts:
// the transfer notice template and the payment account tool description.
var paymentTaskPrompts = []TaskPrompt{
	{
		Key:         PromptPaymentAccountTool,
		Group:       "chatbot",
		Title:       "Tra số tài khoản nhận chuyển khoản",
		Description: "Mô tả công cụ lookup_payment_account mà trợ lý đọc: khi nào đưa số tài khoản công ty cho khách và cách ghi số tiền. Tài khoản lấy từ cài đặt VietQR của phiếu xác nhận đơn Cloudify. Công cụ chỉ hiện với trợ lý được gán lookup_payment_account.",
		Instructions: `Lấy tài khoản ngân hàng công ty đã cài để khách chuyển khoản, đúng tài khoản in trên phiếu xác nhận đơn. Mỗi tài khoản có ten, mo_ta (dùng khi nào), ngan_hang, so_tai_khoan, chu_tai_khoan và dung_cho_don_hang (tài khoản của phiếu xác nhận đơn).

Khi nào gọi:
- Khách xin số tài khoản, STK, thông tin chuyển khoản hoặc hỏi chuyển tiền vào đâu.
- Khách hỏi số tiền cần chuyển của một đơn: xác định đơn từ đoạn chat hoặc lookup_order để lấy tổng tiền, rồi gọi công cụ này để lấy tài khoản.

Cách trả lời:
- Ghi đúng ngân hàng, số tài khoản và chủ tài khoản như kết quả. Không sửa, không thêm tài khoản nào khác.
- Có nhiều tài khoản thì chọn theo mo_ta. Chưa rõ thì dùng tài khoản dung_cho_don_hang.
- Số tiền chỉ lấy từ kết quả tra đơn hoặc chứng từ trong đoạn chat, không tự tính hay đoán. Kết quả tra đơn ẩn giá thì không nêu số tiền.
- Gợi ý khách ghi mã đơn vào nội dung chuyển khoản.
- Không có tài khoản nào: nói sẽ nhờ nhân viên gửi thông tin chuyển khoản.`,
	},
	{
		Key:         PromptSePayTransferAlert,
		Group:       "alerts",
		Kind:        TaskKindMessage,
		Title:       "Báo tiền vào tài khoản (SePay)",
		Description: "Tin gửi vào nhóm Zalo / Telegram / email của tác vụ \"Báo tiền chuyển khoản (SePay)\" mỗi khi SePay báo có giao dịch trên tài khoản ngân hàng của công ty. Dùng chung cho mọi tác vụ loại này. Đây là tin gửi cho nhân viên, không phải prompt cho AI.",
		Instructions: `💰 {chieu} {so_tien}
Tài khoản: {tai_khoan}
Nội dung CK: {noi_dung}
{neu_ma}Mã thanh toán: {ma_thanh_toan}
{neu_khach}Khách: {khach}
{neu_nhieu_khach}⚠️ Khách cần xác nhận (trùng nhiều mã): {cac_khach}
{neu_so_du}Số dư sau GD: {so_du}
Thời gian: {gio}
{neu_tham_chieu}Mã tham chiếu: {ma_tham_chieu}`,
		Placeholders: []TaskPlaceholder{
			{Name: "chieu", Description: "\"Tiền vào\" hoặc \"Tiền ra\"", Example: "Tiền vào"},
			{Name: "so_tien", Description: "Số tiền giao dịch, có dấu chấm ngăn cách", Example: "5.000.000đ"},
			{Name: "tai_khoan", Description: "Tên tài khoản đặt trong tác vụ, hoặc ngân hàng + 4 số cuối", Example: "TK công ty VCB (••8888)"},
			{Name: "ngan_hang", Description: "Tên ngân hàng SePay gửi", Example: "Vietcombank"},
			{Name: "noi_dung", Description: "Nội dung chuyển khoản do người chuyển gõ (tối đa 300 ký tự)", Example: "KH0123 thanh toan don hang"},
			{Name: "neu_ma", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi SePay nhận ra mã thanh toán (mã này không in ra)", Line: true},
			{Name: "ma_thanh_toan", Description: "Mã thanh toán SePay tách từ nội dung (theo Cấu trúc mã thanh toán trên my.sepay.vn)", Example: "DH1001"},
			{Name: "neu_khach", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi tìm được đúng một khách theo mã KH (bật trong tác vụ)", Line: true},
			{Name: "khach", Description: "Tên và mã KH tìm được từ mã thanh toán hoặc nội dung chuyển khoản", Example: "Cửa hàng An Phát (KH0123)"},
			{Name: "neu_nhieu_khach", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi mã trong giao dịch trùng nhiều mã KH, bot không tự chọn", Line: true},
			{Name: "cac_khach", Description: "Các mã KH có thể đúng, cách nhau bằng dấu chấm phẩy (tối đa 5 mã)", Example: "S052 - Đen Helmets; S052 - Đen Helmets ký gửi"},
			{Name: "neu_so_du", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi ngân hàng có gửi số dư", Line: true},
			{Name: "so_du", Description: "Số dư tài khoản sau giao dịch", Example: "105.000.000đ"},
			{Name: "gio", Description: "Giờ ngân hàng ghi nhận giao dịch (giờ Việt Nam)", Example: "11:08 02/07/2026"},
			{Name: "neu_tham_chieu", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi có mã tham chiếu", Line: true},
			{Name: "ma_tham_chieu", Description: "Mã tham chiếu của ngân hàng (dùng khi đối chiếu sao kê)", Example: "FT24012345678"},
		},
	},
}
