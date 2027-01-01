package engine

import "strings"

const (
	// PromptCustomerMessageReadBack is how the app shows a chat message that
	// waits for the yes of the staff member who asked the bot to send it, and
	// PromptCustomerMessageCancelReadBack a scheduled one waiting to be
	// cancelled (the message_customer tool).
	PromptCustomerMessageReadBack       = "customer_message_read_back"
	PromptCustomerMessageCancelReadBack = "customer_message_cancel_read_back"
)

var customerMessagePlaceholders = []TaskPlaceholder{
	{Name: "nguoi_nhan", Description: "Tên khách hoặc nhóm của hội thoại", Example: "Lê Tuấn Anh"},
	{Name: "kenh", Description: "Kênh và tài khoản mà người nhận thấy tin gửi từ đó", Example: "OA Bbi (Zalo công ty)"},
	{Name: "gio_gui", Description: "Giờ gửi", Example: "10:30 05/01/2027"},
	{Name: "noi_dung", Description: "Nguyên văn tin nhắn", Example: "Anh nhớ mang hợp đồng theo giúp em nhé."},
}

var customerMessageTaskPrompts = []TaskPrompt{
	{
		Key:         PromptCustomerMessageReadBack,
		Group:       "crm",
		Kind:        TaskKindMessage,
		Title:       "Tin nhờ bot gửi: hỏi nhân viên duyệt trong chat",
		Description: "App tự gắn đoạn này dưới câu trả lời của bot khi nhân viên nhờ bot Zalo gửi hoặc hẹn giờ gửi một tin nhắn, để không tin nào được gửi mà nhân viên chưa thấy nguyên văn. Đây là chữ nhân viên nhận được, không phải prompt cho AI.",
		Instructions: `💬 TIN CHỜ DUYỆT, CHƯA GỬI
Tới: {nguoi_nhan}
Gửi từ: {kenh}
Giờ gửi: {gio_gui}
{neu_thay}Thay cho tin đã hẹn: {tin_cu}
{neu_da_hen}Tin khác đang hẹn ở hội thoại này:
{neu_da_hen}{da_hen}
{neu_co_the_chan}Lưu ý: khách im lặng quá lâu thì kênh này có thể không cho gửi, khi đó ứng dụng sẽ báo anh/chị.

{noi_dung}

Anh/chị đồng ý gửi tin này không? Cần sửa gì cứ nhắn em.`,
		Required: []string{"{nguoi_nhan}", "{kenh}", "{gio_gui}", "{neu_thay}", "{tin_cu}", "{neu_da_hen}", "{da_hen}", "{noi_dung}"},
		Placeholders: append([]TaskPlaceholder{
			{Name: "neu_thay", Description: "Đặt đầu dòng: dòng chỉ hiện khi tin này thay cho một tin đã hẹn", Line: true},
			{Name: "tin_cu", Description: "Tin đã hẹn sẽ được thay", Example: "10:00 05/01/2027, Lê Tuấn Anh: Anh nhớ mang hợp đồng"},
			{Name: "neu_da_hen", Description: "Đặt đầu dòng: dòng chỉ hiện khi hội thoại đang có tin hẹn khác", Line: true},
			{Name: "da_hen", Description: "Các tin khác đang hẹn, mỗi tin một dòng", Example: "15:00 05/01/2027 (Mia): Dạ em gửi báo giá ạ"},
			{Name: "neu_co_the_chan", Description: "Đặt đầu dòng: dòng chỉ hiện khi hẹn giờ trên kênh có thể chặn tin vì khách im lặng lâu", Line: true},
		}, customerMessagePlaceholders...),
	},
	{
		Key:         PromptCustomerMessageCancelReadBack,
		Group:       "crm",
		Kind:        TaskKindMessage,
		Title:       "Tin đã hẹn: hỏi nhân viên trước khi hủy",
		Description: "App tự gắn đoạn này dưới câu trả lời của bot khi nhân viên nhờ bot Zalo hủy một tin đã hẹn giờ. Đây là chữ nhân viên nhận được, không phải prompt cho AI.",
		Instructions: `🗑 HỦY TIN ĐÃ HẸN, CHƯA HỦY
Tới: {nguoi_nhan}
Gửi từ: {kenh}
Giờ gửi: {gio_gui}

{noi_dung}

Anh/chị đồng ý hủy tin này không?`,
		Required:     []string{"{nguoi_nhan}", "{kenh}", "{gio_gui}", "{noi_dung}"},
		Placeholders: customerMessagePlaceholders,
	},
}

// CustomerMessage is what a staff member agrees to.
type CustomerMessage struct {
	To, From, At, Text string
	// Replaces is the scheduled message this one takes the place of, Others
	// what else is scheduled in the conversation.
	Replaces, Others string
	// MayBeRefused: the channel does not let the company write to a customer
	// who has long been silent.
	MayBeRefused, Cancels bool
}

// CustomerMessageReadBack shows a waiting message to the person who must agree
// to it. Nothing of it is ever left out.
func CustomerMessageReadBack(tenantID string, m CustomerMessage) string {
	key := PromptCustomerMessageReadBack
	if m.Cancels {
		key = PromptCustomerMessageCancelReadBack
	}
	text := strings.TrimSpace(FillMessageTemplate(TaskPromptText(tenantID, key),
		map[string]string{"nguoi_nhan": m.To, "kenh": m.From, "gio_gui": m.At, "tin_cu": m.Replaces, "da_hen": m.Others, "noi_dung": m.Text},
		map[string]bool{"neu_thay": m.Replaces != "", "neu_da_hen": m.Others != "", "neu_co_the_chan": m.MayBeRefused}))
	for _, part := range []string{m.To, m.At, m.Text} {
		if !strings.Contains(text, part) {
			text += "\n\n" + part
		}
	}
	return text
}
