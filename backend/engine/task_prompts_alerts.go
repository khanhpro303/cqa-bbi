package engine

// PromptAIFailureAlert is the staff alert sent when an AI call fails (see
// ReportAIFailure).
const PromptAIFailureAlert = "ai_failure_alert"

// alertTaskPrompts are messages the app sends to staff about the system.
var alertTaskPrompts = []TaskPrompt{
	{
		Key:         PromptAIFailureAlert,
		Group:       "alerts",
		Kind:        TaskKindMessage,
		Title:       "Cảnh báo AI đang lỗi",
		Description: "Tin gửi nhóm nhận cảnh báo chuyển nhân viên của kênh (và Telegram/email nếu kênh có cài) khi bot trả lời khách hoặc một tác vụ AI phụ bị lỗi. Bot trả lời khách lỗi thì báo ngay; tác vụ phụ (phân loại, đọc ảnh, khiếu nại…) báo khi lỗi từ 3 lần, hoặc ngay khi key/model bị từ chối. Mỗi tác vụ trên một kênh báo tối đa một tin mỗi 15 phút. Việc chạy nền không gắn kênh nào (phân tích, tìm kiếm theo nghĩa, đặt tên…) chỉ báo lỗi cần người xử lý như hết hạn mức hay sai khóa API, mỗi lỗi tối đa một tin mỗi 6 giờ, qua kênh đầu tiên đang bật cảnh báo này. Đây là tin gửi cho nhân viên, không phải prompt cho AI.",
		Instructions: `⚠️ AI đang gặp trục trặc · {kenh}
Phần bị lỗi: {tac_vu}
Ảnh hưởng: {anh_huong}
{neu_khach}Người đang chờ: {khach}
Nguyên nhân: {nguyen_nhan}.
Cần làm: {can_lam}

{neu_nhieu_lan}Số lần lỗi gần đây: {so_lan}
Thời điểm: {gio}
Mã cho kỹ thuật: {ma_loi}`,
		Placeholders: []TaskPlaceholder{
			{Name: "kenh", Description: "Tên kênh bị lỗi", Example: "Zalo OA CQA"},
			{Name: "tac_vu", Description: "Tác vụ bị lỗi (bot trả lời khách, phân loại ý định, đọc ảnh…)", Example: "Bot trả lời khách"},
			{Name: "anh_huong", Description: "Điều nhân viên có thể thấy khi tác vụ này lỗi", Example: "Bot chưa trả lời được tin nhắn này."},
			{Name: "nguyen_nhan", Description: "Nguyên nhân viết bằng lời dễ hiểu, gồm cả model dự phòng (không có dấu chấm cuối)", Example: "9Router từ chối kết nối, có thể do khóa API hoặc quyền truy cập; Gemini (dự phòng) đã hết hạn mức sử dụng"},
			{Name: "can_lam", Description: "Việc nhân viên và quản trị viên nên làm", Example: "Nhờ quản trị viên kiểm tra khóa API và quyền truy cập của 9Router, kiểm tra gói cước và hạn mức của Gemini."},
			{Name: "ma_loi", Description: "Mã ngắn để bộ phận kỹ thuật tra: nhà cung cấp, model và mã lỗi", Example: "9router / cx/gpt-6-luna: HTTP 403 client_not_allowed; gemini / gemini-3.8-flash: HTTP 429"},
			{Name: "model", Description: "Nhà cung cấp / model của lần lỗi. Tin mặc định không dùng vì {ma_loi} đã có", Example: "openai / gpt-4.1-mini"},
			{Name: "loi", Description: "Nguyên văn lỗi kỹ thuật (đã ẩn key, tối đa 300 ký tự). Tin mặc định không dùng", Example: "langflow returned 500: upstream timeout"},
			{Name: "neu_khach", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi có người đang chờ câu trả lời (mã này không in ra)", Line: true},
			{Name: "khach", Description: "Tên hoặc Zalo ID của người gặp lỗi gần nhất", Example: "Nguyễn Văn An"},
			{Name: "neu_nhieu_lan", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi tác vụ đã lỗi từ 2 lần (mã này không in ra)", Line: true},
			{Name: "so_lan", Description: "Số lần lỗi của tác vụ này từ lần báo trước", Example: "4"},
			{Name: "phut", Description: "Khoảng cách tối thiểu giữa hai tin cảnh báo (phút)", Example: "15"},
			{Name: "gio", Description: "Thời điểm gửi cảnh báo (giờ của tenant)", Example: "09:30 29/11/2026"},
		},
	},
}
