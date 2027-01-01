package engine

import "strings"

// PromptStaffActionReadBack is how the app shows an action of its pages, or
// work for an agent, that waits for the yes of the staff member who asked the
// bot for it in their Zalo chat (the app_do and give_agent_work tools).
const PromptStaffActionReadBack = "staff_action_read_back"

// PromptStaffAppTurn goes to the personal Zalo bot with the tools of the app:
// its rules on handing over are written for customers, and turn what a tool
// cannot do into work for a colleague.
const PromptStaffAppTurn = "staff_app_turn"

var staffAppTaskPrompts = []TaskPrompt{{
	Key:          PromptStaffAppTurn,
	Group:        "personal_zalo",
	Title:        "Nhân viên nhắn riêng: việc trong ứng dụng",
	Description:  "Zalo cá nhân, Chatbot và Internbot: nối sau hướng dẫn chuyển nhân viên khi người nhắn riêng là nhân viên có tài khoản CQA. Khách không nhận đoạn này.",
	Instructions: `Người nhắn là nhân viên đã xác thực. Các công cụ của ứng dụng (app_find, app_do, app_read, message_customer, give_agent_work) có trong lượt này thì dùng được theo quyền của họ, kể cả khi phiên chưa có quyền ERP. Việc họ nhờ làm trong ứng dụng mà không có công cụ, không đủ quyền hoặc chỉ làm được trong ứng dụng thì nói rõ là chưa làm và làm ở đâu: không chuyển nhân viên, không tạo việc nội bộ cho việc đó, trừ khi họ muốn một người khác xử lý.`,
}, {
	Key:         PromptStaffActionReadBack,
	Group:       "internal_work",
	Kind:        TaskKindMessage,
	Title:       "Thao tác nhờ bot làm: hỏi nhân viên duyệt trong chat",
	Description: "App tự gắn đoạn này dưới câu trả lời của bot khi nhân viên nhờ bot Zalo làm một thao tác trong ứng dụng hoặc giao việc cho agent, để không thao tác nào chạy mà nhân viên chưa thấy. Đây là chữ nhân viên nhận được, không phải prompt cho AI.",
	Instructions: `⚙️ THAO TÁC CHỜ DUYỆT, CHƯA LÀM
Việc: {thao_tac}
{neu_muc}Mục: {muc}
{neu_chi_tiet}{chi_tiet}
{neu_luu_y}Lưu ý: {luu_y}

Anh/chị đồng ý làm việc này không? Cần sửa gì cứ nhắn em.`,
	Required: []string{"{thao_tac}", "{neu_muc}", "{muc}", "{neu_chi_tiet}", "{chi_tiet}", "{neu_luu_y}", "{luu_y}"},
	Placeholders: []TaskPlaceholder{
		{Name: "thao_tac", Description: "Tên thao tác, như trong ứng dụng", Example: "Sửa nhóm"},
		{Name: "neu_muc", Description: "Đặt đầu dòng: dòng chỉ hiện khi thao tác làm trên một mục đang có", Line: true},
		{Name: "muc", Description: "Tên mục", Example: "Nhóm BBI Hà Nội"},
		{Name: "neu_chi_tiet", Description: "Đặt đầu dòng: dòng chỉ hiện khi có chi tiết", Line: true},
		{Name: "chi_tiet", Description: "Mọi trường của thao tác, mỗi trường một dòng", Example: "Tên: BBI Hà Nội → BBI Miền Bắc"},
		{Name: "neu_luu_y", Description: "Đặt đầu dòng: dòng chỉ hiện khi thao tác có hệ quả cần biết trước", Line: true},
		{Name: "luu_y", Description: "Hệ quả", Example: "Tắt kênh thì bot của kênh cũng ngừng trả lời."},
	},
}}

// StaffAction is what a staff member agrees to.
type StaffAction struct{ Does, About, Details, Effect string }

// StaffActionReadBack shows a waiting action to the person who must agree to
// it. Nothing of it is ever left out.
func StaffActionReadBack(tenantID string, a StaffAction) string {
	text := strings.TrimSpace(FillMessageTemplate(TaskPromptText(tenantID, PromptStaffActionReadBack),
		map[string]string{"thao_tac": a.Does, "muc": a.About, "chi_tiet": a.Details, "luu_y": a.Effect},
		map[string]bool{"neu_muc": a.About != "", "neu_chi_tiet": a.Details != "", "neu_luu_y": a.Effect != ""}))
	for _, part := range []string{a.Does, a.About, a.Details, a.Effect} {
		if !strings.Contains(text, part) {
			text += "\n\n" + part
		}
	}
	return text
}
