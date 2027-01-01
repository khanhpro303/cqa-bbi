package handlers

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/telegrambot"
)

// The original goes as it is: what the agent writes is only added before it,
// and the original written again is not.
func TestWithOriginal(t *testing.T) {
	original := "Dạ em gửi anh tiêu chuẩn mũ bảo hiểm ECE 22.06.\n\n1. Va đập ở nhiều tốc độ\n2. Kính chắn gió"
	for more, want := range map[string]string{
		"":                       original,
		"  ":                     original,
		"Em gửi anh xem trước ạ": "Em gửi anh xem trước ạ\n\n" + original,
		original:                 original,
		"Dạ em gửi anh tiêu chuẩn mũ bảo hiểm ECE 22.06. 1. Va…":                              original,
		"Dạ em gửi anh tiêu chuẩn mũ bảo hiểm ECE 22.06. 1. Va đập ở nhiều tốc độ":            "",
		"Dạ em gửi anh tiêu chuẩn mũ bảo hiểm ECE 22.06. 1. Va đập ở nhiều tốc độ, còn nữa ạ": "",
		"Gửi anh: Dạ em gửi anh tiêu chuẩn mũ bảo hiểm ECE 22.06.\n1. Va đập ở nhiều nơi ạ":   "",
		"Anh xem tiêu chuẩn mũ bảo hiểm ECE 22.06 nhé":                                        "Anh xem tiêu chuẩn mũ bảo hiểm ECE 22.06 nhé\n\n" + original,
	} {
		if got, why := withOriginal(more, original); got != want || (why == "") != (want != "") {
			t.Errorf("%q = %q, %q", more, got, why)
		}
	}
	if got, why := withOriginal("Anh ơi: 1.650.000 đồng nhé", "1.650.000 đồng"); got != "" || why == "" {
		t.Errorf("a short one twice: %q, %q", got, why)
	}
	if got, why := withOriginal("Ok anh", "Ok"); got != "Ok anh\n\nOk" || why != "" {
		t.Errorf("short ones share words: %q, %q", got, why)
	}
}

func TestZaloSourceText(t *testing.T) {
	for name, c := range map[string]struct {
		row       models.Message
		text, why string
	}{
		"text":      {models.Message{ContentType: "text", Content: " a\nb "}, "a\nb", ""},
		"formatted": {models.Message{ContentType: "rich", Content: `{"title":"Bảng giá\nFF901","params":"{\"styles\":[]}"}`}, "Bảng giá\nFF901", ""},
		"a link":    {models.Message{ContentType: "link", Content: `{"title":"Xem ở đây","href":"https://bbi.example/ff901"}`}, "Xem ở đây\nhttps://bbi.example/ff901", ""},
		"its words": {models.Message{ContentType: "link", Content: `{"title":"Xem https://bbi.example nhé","href":"https://bbi.example"}`}, "Xem https://bbi.example nhé", ""},
		"a photo":   {models.Message{ContentType: "image", Content: `{"title":"Mũ đen"}`}, "", messageSourceNoun},
		"recalled":  {models.Message{ContentType: "recall", Content: "a"}, "", messageSourceTaken},
		"deleted":   {models.Message{ContentType: "text", Content: "a", RawData: `{"deleted":true}`}, "", messageSourceTaken},
		"figures":   {models.Message{ContentType: "text", Content: zaloDebtSummary}, "", messageSourceKept},
		"a secret":  {models.Message{ContentType: "text", Content: "Mật khẩu: abc123"}, "", messageSourceKept},
		"a hidden":  {models.Message{ContentType: "text", Content: "Mật khẩu: " + engine.PersonalZaloSecretHidden}, "", messageSourceKept},
	} {
		if text, why := zaloSourceText(c.row); text != c.text || why != c.why {
			t.Errorf("%s = %q, %q", name, text, why)
		}
	}
}

// A message quoted on Telegram reaches the assistant whole and comes back out of
// the question as it was.
func TestTelegramQuotes(t *testing.T) {
	long := "Tiêu chuẩn mũ:\n\n> đã trích\n" + strings.Repeat("Mũ đạt chuẩn va đập. ", 180) + "hết."
	asked := telegramWords(telegrambot.Message{Text: "gửi tin này cho Huy", ReplyTo: &telegrambot.Message{Text: long}})
	forwarded := telegramWords(telegrambot.Message{Text: "Giao ngay:\nhôm nay", Origin: &telegrambot.Origin{Hidden: "Lan"}})
	blocks := telegramQuotes(asked + "\n\n" + forwarded)
	if len(blocks) != 2 || blocks[0].text != long || blocks[1] != (telegramBlock{"Tin chuyển tiếp từ Lan", "Giao ngay:\nhôm nay"}) {
		t.Fatalf("blocks = %+v", blocks)
	}
	if text, why := blocks[0].source(); text != long || why != "" {
		t.Errorf("source = %q, %q", text, why)
	}
	if own := telegramOwnText(asked); strings.TrimSpace(own) != "gửi tin này cho Huy" {
		t.Errorf("own words = %q", own)
	}

	// One question cannot hold both: it says so, and a part is never sent on.
	reply := strings.Repeat("b", 4096)
	cut := telegramWords(telegrambot.Message{Text: reply, ReplyTo: &telegrambot.Message{Text: strings.Repeat("a\n", 2048)}})
	if size := utf8.RuneCountInString(cut); size > appchat.MaxText || !strings.HasSuffix(cut, "\n\n"+reply) {
		t.Errorf("%d runes, %q", size, cut[:80])
	}
	if _, why := telegramQuotes(cut)[0].source(); why != messageSourceCut {
		t.Errorf("a cut quote = %q", why)
	}

	// What has no words says what it is.
	for want, to := range map[string]telegrambot.Message{
		"(ảnh)": {Photo: []telegrambot.File{{ID: "p"}}}, "(file gia.pdf)": {Document: &telegrambot.File{Name: "gia.pdf"}}, "(tin thoại)": {Voice: &telegrambot.Voice{}},
	} {
		text := telegramWords(telegrambot.Message{Text: "gửi cái này cho Huy", ReplyTo: &to})
		if blocks := telegramQuotes(text); len(blocks) != 1 || blocks[0].text != want {
			t.Errorf("%s = %q", want, text)
		} else if _, why := blocks[0].source(); why != messageSourceNoun {
			t.Errorf("%s is sent on: %q", want, why)
		}
	}

	// What comes with a photo or a file is not all there without it, and a card of
	// the app is not for others.
	for want, text := range map[string]string{
		messageSourceNoun:  telegramWords(telegrambot.Message{Text: "gửi cái này", ReplyTo: &telegrambot.Message{Caption: "Giá mới", Photo: []telegrambot.File{{ID: "p"}}}}),
		messageSourceFrame: telegramWords(telegrambot.Message{Text: "gửi cái này", ReplyTo: &telegrambot.Message{Text: "Gửi tin · " + appChatWord("apc_act_"+appchat.Pending) + "\nHuy"}}),
		messageSourceKept:  telegramWords(telegrambot.Message{Text: "Mật khẩu: abc123", Origin: &telegrambot.Origin{Hidden: "Lan"}}),
	} {
		if _, why := telegramQuotes(text)[0].source(); why != want {
			t.Errorf("%q is sent on: %q", text, why)
		}
	}

	video := telegrambot.Message{Text: "gửi cái này", ReplyTo: &telegrambot.Message{Caption: "Xem mũ", Video: &telegrambot.File{ID: "v"}}}
	if _, why := telegramQuotes(telegramWords(video))[0].source(); why != messageSourceNoun {
		t.Errorf("a video is sent on by its caption: %q", why)
	}

	// A part the member picked is what they mean; one Telegram adds is not.
	picked := telegramWords(telegrambot.Message{Text: "a", ReplyTo: &telegrambot.Message{Text: "cả tin dài"}, Quote: &telegrambot.TextQuote{Text: "cả tin", Manual: true}})
	added := telegramWords(telegrambot.Message{Text: "a", ReplyTo: &telegrambot.Message{Text: "cả tin dài"}, Quote: &telegrambot.TextQuote{Text: "cả tin"}})
	if telegramQuotes(picked)[0].text != "cả tin" || telegramQuotes(added)[0].text != "cả tin dài" {
		t.Errorf("picked = %q, added = %q", picked, added)
	}
}

// In their own chat staff ask for things to be done with what they quote, so
// the bot reads all of it. Nobody else's quote gets longer.
func TestStaffQuoteIsReadWhole(t *testing.T) {
	long := strings.Repeat("Mũ đạt chuẩn va đập. ", 95) + "Hết tin."
	req := personalZaloChatbotRequest{ThreadType: personalZaloThreadUser, MessageID: "82", Text: "gửi tin này cho Huy",
		ResolvedQuoteSources: []personalZaloResolvedQuote{
			{ZaloReply: engine.ZaloReply{MessageID: "71", ReplyMessageID: "82", Text: long}},
			{ZaloReply: engine.ZaloReply{MessageID: "60", ReplyMessageID: "71", Text: strings.Replace(long, "Hết tin", "Hết tin trước", 1)}},
		}}
	if got := personalZaloQuotedContext(req); strings.Contains(got, "Hết tin") {
		t.Errorf("a customer's quote = %s", got)
	}
	req.staffSender = true
	if got := personalZaloQuotedContext(req); !strings.Contains(got, "Hết tin.") || strings.Contains(got, "Hết tin trước") {
		t.Errorf("a staff member's quote = %s", got)
	}
	req.ThreadType = personalZaloThreadGroup
	if got := personalZaloQuotedContext(req); strings.Contains(got, "Hết tin") {
		t.Errorf("a quote in a group = %s", got)
	}
}
