package engine

// PromptSePayTransferAlert is the notice a "Báo tiền chuyển khoản (SePay)"
// job sends to its outputs for each bank transaction.
const PromptSePayTransferAlert = "sepay_transfer_alert"

// paymentTaskPrompts are messages about money arriving on the company's bank
// accounts. They are message templates, not prompts for an AI.
var paymentTaskPrompts = []TaskPrompt{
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
			{Name: "neu_khach", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi tìm được khách theo mã thanh toán (bật trong tác vụ)", Line: true},
			{Name: "khach", Description: "Tên và mã KH tìm được theo mã thanh toán", Example: "Cửa hàng An Phát (KH0123)"},
			{Name: "neu_so_du", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi ngân hàng có gửi số dư", Line: true},
			{Name: "so_du", Description: "Số dư tài khoản sau giao dịch", Example: "105.000.000đ"},
			{Name: "gio", Description: "Giờ ngân hàng ghi nhận giao dịch (giờ Việt Nam)", Example: "11:08 02/07/2026"},
			{Name: "neu_tham_chieu", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi có mã tham chiếu", Line: true},
			{Name: "ma_tham_chieu", Description: "Mã tham chiếu của ngân hàng (dùng khi đối chiếu sao kê)", Example: "FT24012345678"},
		},
	},
}
