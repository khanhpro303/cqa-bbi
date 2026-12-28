package engine

import "strings"

const (
	// PromptCustomerEmailTool is how the email_customer MCP tool writes to a
	// customer; what the tool does with it (draft, approval, sending) is fixed.
	PromptCustomerEmailTool = "chatbot_customer_email_tool"
	// PromptCustomerEmailFrame is the email around the text the AI wrote.
	PromptCustomerEmailFrame = "customer_email_frame"
)

var customerEmailTaskPrompts = []TaskPrompt{
	{
		Key:         PromptCustomerEmailTool,
		Group:       "chatbot",
		Title:       "Soạn mail cho khách",
		Description: "Cách AI viết mail khi dùng công cụ email_customer. Chỉ có với agent hoặc trợ lý riêng được tick \"Soạn và gửi mail cho khách\". Việc chờ người duyệt rồi mới gửi là cố định, không đổi được ở đây.",
		Instructions: `Cách viết mail cho khách:
- Chỉ soạn khi người dùng nhờ gửi mail cho khách. Chưa rõ khách nào hay mail về việc gì thì hỏi trước, không đoán.
- Tiêu đề ngắn, nói đúng việc. Nội dung mở đầu bằng lời chào có tên khách, nêu việc chính ngay, mỗi ý một đoạn ngắn, kết bằng điều cần khách làm hoặc phản hồi.
- Giọng lịch sự, rõ ràng, xưng hô như công ty nói với khách. Viết tiếng Việt, trừ khi được nhờ viết ngôn ngữ khác.
- Số liệu, mã đơn, giá, công nợ, ngày giao, khuyến mãi chỉ lấy từ người dùng hoặc từ công cụ đã tra; không bịa, không hứa thay công ty. Còn thiếu thì hỏi, không để chỗ trống kiểu [điền sau].
- Mail có kèm file thì nói ngắn gọn file đó là gì. Không viết "đính kèm" khi không kèm file nào. Nhân viên nhắc tới file mà chưa thấy file thì nhờ họ gửi, không soạn thiếu file.
- Không đưa thông tin của khách khác, giá vốn hay ghi chú nội bộ vào mail.
- Không tự viết phần ký tên: hệ thống tự thêm.`,
	},
	{
		Key:         PromptCustomerEmailFrame,
		Group:       "crm",
		Kind:        TaskKindMessage,
		Title:       "Mail cho khách: phần ký tên",
		Description: "Khung của mail do AI soạn bằng công cụ \"Soạn và gửi mail cho khách\": nội dung AI viết và phần ký tên. Đây là chữ khách nhận được, không phải prompt cho AI. Phải giữ {noi_dung}.",
		Instructions: `{noi_dung}

Trân trọng,
{neu_nguoi_gui}{nguoi_gui}
{cong_ty}`,
		Required: []string{"{noi_dung}"},
		Placeholders: []TaskPlaceholder{
			{Name: "noi_dung", Description: "Nội dung mail AI viết, người gửi đã duyệt", Example: "Kính gửi Cửa hàng An Phát,\n\nCông ty xin thông báo lịch nghỉ Tết từ ngày 05/02."},
			{Name: "neu_nguoi_gui", Description: "Đặt đầu dòng: dòng chỉ hiện khi tài khoản của người nhờ gửi có tên", Line: true},
			{Name: "nguoi_gui", Description: "Tên người nhờ gửi mail", Example: "Nguyễn Minh"},
			{Name: "cong_ty", Description: "Tên công ty trong ứng dụng", Example: "BBI"},
		},
	},
}

// CustomerEmailText is the email as the customer reads it: what was written,
// signed; the text is never dropped.
func CustomerEmailText(tenantID, sender, company, body string) string {
	text := strings.TrimSpace(FillMessageTemplate(TaskPromptText(tenantID, PromptCustomerEmailFrame),
		map[string]string{"noi_dung": body, "nguoi_gui": sender, "cong_ty": company}, map[string]bool{"neu_nguoi_gui": sender != ""}))
	if !strings.Contains(text, body) {
		text = strings.TrimSpace(body + "\n\n" + text)
	}
	return text
}
