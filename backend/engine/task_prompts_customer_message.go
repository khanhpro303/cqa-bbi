package engine

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// PromptCustomerMessageReadBack is how the app shows a chat message that
	// waits for the yes of the staff member who asked the bot to send it, and
	// PromptCustomerMessageCancelReadBack a scheduled one waiting to be
	// cancelled (the message_customer tool).
	PromptCustomerMessageReadBack       = "customer_message_read_back"
	PromptCustomerMessageCancelReadBack = "customer_message_cancel_read_back"
	// PromptCustomerMessageLong stands for the words of a message too long to
	// show whole, PromptCustomerMessageSame for those shown under another one.
	PromptCustomerMessageLong = "customer_message_long_text"
	PromptCustomerMessageSame = "customer_message_same_text"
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
		Description: "App tự gắn đoạn này dưới câu trả lời của bot khi nhân viên nhờ bot Zalo gửi hoặc hẹn giờ gửi một tin nhắn, để không tin nào được gửi mà nhân viên chưa thấy. Tin bot soạn hiện đủ nguyên văn; tin gốc có sẵn mà quá dài thì hiện theo mẫu Tin chờ duyệt quá dài. Đây là chữ nhân viên nhận được, không phải prompt cho AI.",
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
	{
		Key:         PromptCustomerMessageLong,
		Group:       "crm",
		Kind:        TaskKindMessage,
		Title:       "Tin chờ duyệt quá dài: phần nội dung rút gọn",
		Description: "Nhân viên trích dẫn một tin dài và nhờ bot Zalo gửi tiếp: khung duyệt không chứa hết thì app thay phần nội dung bằng đoạn này. Người nhận vẫn nhận đủ nguyên văn. Đây là chữ nhân viên nhận được, không phải prompt cho AI.",
		Instructions: `📄 Tin dài {so_ky_tu} ký tự, khi gửi vẫn đủ nguyên văn. Ở đây chỉ hiện đoạn đầu và đoạn cuối:

{doan_dau}

[… lược {so_luoc} ký tự …]

{doan_cuoi}`,
		Required: []string{"{so_ky_tu}", "{doan_dau}", "{so_luoc}", "{doan_cuoi}"},
		Placeholders: []TaskPlaceholder{
			{Name: "so_ky_tu", Description: "Độ dài của cả tin", Example: "1843"},
			{Name: "doan_dau", Description: "Đoạn đầu của tin", Example: "Dạ em gửi anh tiêu chuẩn mũ bảo hiểm"},
			{Name: "so_luoc", Description: "Số ký tự không hiện ở đây", Example: "543"},
			{Name: "doan_cuoi", Description: "Đoạn cuối của tin", Example: "Anh cần thêm gì cứ nhắn em ạ."},
		},
	},
	{
		Key:          PromptCustomerMessageSame,
		Group:        "crm",
		Kind:         TaskKindMessage,
		Title:        "Tin chờ duyệt giống tin khác: phần nội dung rút gọn",
		Description:  "Nhân viên nhờ bot Zalo gửi cùng một tin dài cho nhiều nơi: nội dung hiện ở bản đầu, các bản sau thay bằng đoạn này. Đây là chữ nhân viên nhận được, không phải prompt cho AI.",
		Instructions: `📄 Nội dung giống hệt tin tới {tin_kia} trong lần duyệt này ({so_ky_tu} ký tự).`,
		Required:     []string{"{tin_kia}", "{so_ky_tu}"},
		Placeholders: []TaskPlaceholder{
			{Name: "tin_kia", Description: "Nơi nhận của tin đã hiện nội dung", Example: "Lê Tuấn Anh"},
			{Name: "so_ky_tu", Description: "Độ dài của cả tin", Example: "1843"},
		},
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

// ReadBackHeads are the first lines of what the app itself shows for a yes: a
// chat message with one of them is not meant for anybody else.
func ReadBackHeads(tenantID string) (heads []string) {
	for _, key := range []string{PromptCustomerMessageReadBack, PromptCustomerMessageCancelReadBack, PromptCustomerEmailReadBack, PromptStaffActionReadBack} {
		head, _, _ := strings.Cut(strings.TrimSpace(TaskPromptText(tenantID, key)), "\n")
		if head = strings.TrimSpace(head); len(head) >= 12 && !strings.Contains(head, "{") {
			heads = append(heads, head)
		}
	}
	return heads
}

// customerMessageLeast is how much of a long message must show, in UTF-16
// units: with less nobody can tell what they agree to.
const customerMessageLeast = 300

// CustomerMessageLongText stands for a message too long for room, in UTF-16
// units: its start, its end, how long it is and how much is not shown. "" when
// too little of it would show.
func CustomerMessageLongText(tenantID, text string, room int) string {
	fill := func(start, end string, left int) string {
		return FillMessageTemplate(TaskPromptText(tenantID, PromptCustomerMessageLong), map[string]string{"so_ky_tu": strconv.Itoa(utf8.RuneCountInString(text)),
			"doan_dau": start, "so_luoc": strconv.Itoa(left), "doan_cuoi": end}, nil)
	}
	runes := []rune(text)
	room -= len(utf16.Encode([]rune(fill("x", "x", len(runes)))))
	if room < customerMessageLeast {
		return ""
	}
	start, end, taken := 0, len(runes), 0
	for ; start < end && taken+utf16.RuneLen(runes[start]) <= room*2/3; start++ {
		taken += utf16.RuneLen(runes[start])
	}
	for ; end > start && taken+utf16.RuneLen(runes[end-1]) <= room; end-- {
		taken += utf16.RuneLen(runes[end-1])
	}
	// Cut between words, when there is a space near.
	for i := start; i > max(start-40, 0); i-- {
		if unicode.IsSpace(runes[i-1]) {
			start = i - 1
			break
		}
	}
	for i := end; i < min(end+40, len(runes)); i++ {
		if unicode.IsSpace(runes[i]) {
			end = i
			break
		}
	}
	if start >= end {
		return "" // all of it fits
	}
	return fill(strings.TrimSpace(string(runes[:start])), strings.TrimSpace(string(runes[end:])), end-start)
}

// CustomerMessageSameText stands for a message whose words are shown under the
// one to other.
func CustomerMessageSameText(tenantID, other, text string) string {
	return FillMessageTemplate(TaskPromptText(tenantID, PromptCustomerMessageSame),
		map[string]string{"tin_kia": other, "so_ky_tu": strconv.Itoa(utf8.RuneCountInString(text))}, nil)
}

// CustomerMessageReadBack shows a waiting message to the person who must agree
// to it. Nothing it is given is ever left out.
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
