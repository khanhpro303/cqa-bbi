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
		Description: "Tin gửi nhóm nhận cảnh báo chuyển nhân viên của kênh (và Telegram/email nếu kênh có cài) khi bot trả lời khách hoặc một tác vụ AI phụ bị lỗi. Bot trả lời khách lỗi thì báo ngay; tác vụ phụ (phân loại, đọc ảnh, khiếu nại…) báo khi lỗi từ 3 lần, hoặc ngay khi key/model bị từ chối. Mỗi tác vụ trên một kênh báo tối đa một tin mỗi 15 phút. Đây là tin gửi cho nhân viên, không phải prompt cho AI.",
		Instructions: `⚠️ AI đang lỗi · {kenh}
Tác vụ: {tac_vu}
Model: {model}
Lỗi: {loi}
{neu_khach}Khách đang chờ: {khach}
Số lần lỗi từ lần báo trước: {so_lan}
Thời điểm: {gio}`,
		Placeholders: []TaskPlaceholder{
			{Name: "kenh", Description: "Tên kênh bị lỗi", Example: "Zalo OA CQA"},
			{Name: "tac_vu", Description: "Tác vụ bị lỗi (bot trả lời khách, phân loại ý định, đọc ảnh…)", Example: "Bot trả lời khách"},
			{Name: "model", Description: "Nhà cung cấp / model của lần lỗi", Example: "openai / gpt-4.1-mini"},
			{Name: "loi", Description: "Nội dung lỗi (đã ẩn key, tối đa 300 ký tự)", Example: "langflow returned 500: upstream timeout"},
			{Name: "neu_khach", Description: "Đặt ở đầu một dòng: dòng đó chỉ hiện khi có khách đang chờ câu trả lời (mã này không in ra)", Line: true},
			{Name: "khach", Description: "Tên hoặc Zalo ID của khách gặp lỗi gần nhất", Example: "Nguyễn Văn An"},
			{Name: "so_lan", Description: "Số lần lỗi của tác vụ này từ lần báo trước", Example: "4"},
			{Name: "phut", Description: "Khoảng cách tối thiểu giữa hai tin cảnh báo (phút)", Example: "15"},
			{Name: "gio", Description: "Thời điểm gửi cảnh báo (giờ của tenant)", Example: "09:30 29/11/2026"},
		},
	},
}
