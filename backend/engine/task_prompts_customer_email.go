package engine

import "strings"

const (
	// PromptCustomerEmailTool is how the email_customer MCP tool writes to a
	// customer; what the tool does with it (draft, approval, sending) is fixed.
	PromptCustomerEmailTool = "chatbot_customer_email_tool"
	// PromptCustomerEmailFrame is the email around the text the AI wrote.
	PromptCustomerEmailFrame = "customer_email_frame"
	// PromptCustomerEmailReadBack is how the app shows a waiting email in the
	// chat of the person who asked for it, for their yes.
	PromptCustomerEmailReadBack = "customer_email_read_back"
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
- Mail có kèm file thì nói ngắn gọn file đó là gì. Không viết "đính kèm" khi không kèm file nào. Người dùng nhắc tới file mà chưa thấy file thì tìm trên Google Drive nếu là tài liệu chung của công ty (catalogue, bảng giá, chính sách), không có thì nhờ họ gửi file hoặc link Google Drive; không soạn thiếu file.
- Tìm trên Google Drive ra nhiều file gần giống nhau (khác năm, khác bản) thì hỏi người dùng lấy file nào, đưa tên, thư mục và link để họ mở xem; không tự đoán. File trông là nội bộ (giá vốn, lương, hợp đồng của khách khác) thì không kèm, hỏi lại.
- Không đưa thông tin của khách khác, giá vốn hay ghi chú nội bộ vào mail.
- Không tự viết phần ký tên: hệ thống tự thêm.`,
		DescribesTools: []string{"email_customer"},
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
	{
		Key:         PromptCustomerEmailReadBack,
		Group:       "crm",
		Kind:        TaskKindMessage,
		Title:       "Mail cho khách: hỏi nhân viên duyệt trong chat",
		Description: "App tự gắn đoạn này dưới câu trả lời của bot khi có mail chờ nhân viên đồng ý trong chat Zalo riêng, để không mail nào được gửi mà nhân viên chưa thấy nguyên văn. Đây là chữ nhân viên nhận được, không phải prompt cho AI.",
		Instructions: `📧 MAIL CHỜ DUYỆT, CHƯA GỬI
Tới: {nguoi_nhan}
Tiêu đề: {tieu_de}
{neu_file}File kèm:
{neu_file}{file_kem}

{noi_dung}

Anh/chị đồng ý gửi mail này không? Cần sửa gì cứ nhắn em.`,
		Required: []string{"{nguoi_nhan}", "{tieu_de}", "{neu_file}", "{file_kem}", "{noi_dung}"},
		Placeholders: []TaskPlaceholder{
			{Name: "nguoi_nhan", Description: "Tên khách và địa chỉ email nhận", Example: "An Phát (anphat@example.com)"},
			{Name: "tieu_de", Description: "Tiêu đề mail", Example: "Lịch nghỉ Tết"},
			{Name: "neu_file", Description: "Đặt đầu dòng: dòng chỉ hiện khi mail có file kèm", Line: true},
			{Name: "file_kem", Description: "Các file kèm, mỗi file một dòng; file trên Google Drive có link để mở xem", Example: "- Catalogue.pdf (2,3 MB)"},
			{Name: "noi_dung", Description: "Nguyên văn mail, gồm phần ký tên", Example: "Kính gửi Cửa hàng An Phát, ..."},
		},
	},
}

// CustomerEmailReadBack shows a waiting email to the person who must agree to
// it. Nothing of the email is ever left out.
func CustomerEmailReadBack(tenantID, to, subject string, files []string, body string) string {
	fileLines := strings.Join(files, "\n")
	text := strings.TrimSpace(FillMessageTemplate(TaskPromptText(tenantID, PromptCustomerEmailReadBack),
		map[string]string{"nguoi_nhan": to, "tieu_de": subject, "file_kem": fileLines, "noi_dung": body}, map[string]bool{"neu_file": len(files) > 0}))
	for _, part := range []string{to, subject, fileLines, body} {
		if !strings.Contains(text, part) {
			text += "\n\n" + part
		}
	}
	return text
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
