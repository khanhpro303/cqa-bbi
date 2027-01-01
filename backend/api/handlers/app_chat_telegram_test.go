package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/telegrambot"
)

func TestTelegramCommand(t *testing.T) {
	for text, want := range map[string]string{"/moi": "new", "/MOI@cqa_bot": "new", " /dung ": "stop", "/start abc": "start", "/duong di": "", "moi": "", "/": ""} {
		if got, _ := telegramCommand(text); got != want {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
}

func TestTelegramGather(t *testing.T) {
	items := func(messages ...telegrambot.Message) (out []models.AppChatTelegramItem) {
		for i, m := range messages {
			raw, _ := json.Marshal(m)
			out = append(out, models.AppChatTelegramItem{ID: uint64(i + 1), Message: raw})
		}
		return out
	}
	photo := telegrambot.Message{ID: 4, Photo: []telegrambot.File{{ID: "small"}, {ID: "large", Size: 1 << 20}}}
	album := telegramGather(items(photo, photo, photo, photo, photo, photo))
	if len(album.items) != 5 || len(album.files) != 5 || album.files[0].ID != "large" || album.files[0].Name != "anh_4.jpg" {
		t.Errorf("an album of six = %+v", album)
	}
	if q := telegramGather(items(telegrambot.Message{Text: "a"}, telegrambot.Message{Text: "/moi"}, telegrambot.Message{Text: "b"})); len(q.items) != 1 || q.text != "a" || q.command != "" {
		t.Errorf("up to a command = %+v", q)
	}
	if q := telegramGather(items(telegrambot.Message{Text: "/moi"}, telegrambot.Message{Text: "b"})); len(q.items) != 1 || q.command != "new" {
		t.Errorf("a command = %+v", q)
	}
	if q := telegramGather(items(telegrambot.Message{Text: strings.Repeat("a", 4096)}, telegrambot.Message{Text: strings.Repeat("b", 4096)})); len(q.items) != 1 {
		t.Errorf("more than one question holds = %d", len(q.items))
	}
}

// What others wrote never counts as the member's own words.
func TestTelegramOwnText(t *testing.T) {
	text := telegramWords(telegrambot.Message{Text: "xem link này", ReplyTo: &telegrambot.Message{Text: "https://a.vn\u2028https://b.vn\rhttps://c.vn\u0085d"}})
	if own := telegramOwnText(text); strings.TrimSpace(own) != "xem link này" {
		t.Errorf("own words = %q of %q", own, text)
	}
	if text := telegramWords(telegrambot.Message{Text: "a", ReplyTo: &telegrambot.Message{Text: "dài"}, Quote: &telegrambot.TextQuote{Text: "phần", Manual: true}}); text != "> Trả lời tin:\n> phần\n\na" {
		t.Errorf("a quote = %q", text)
	}
}

func TestTelegramTagged(t *testing.T) {
	agent := func(id, name string) appChatAgent { return appChatAgent{Mention: appchat.Mention{ID: id, Name: name}} }
	agents := []appChatAgent{agent("lan", "Lan"), agent("lan-anh", "Lan Anh"), agent("bao", "Bao")}
	for text, want := range map[string]string{
		"@lan anh làm báo cáo": "lan-anh", "nhờ @Lan, @Bao và @lan": "lan bao", "gửi x@baoviet.vn": "", "@Baoviet": "", "x@bao": "", "@Lan": "lan",
	} {
		if got := strings.Join(telegramTagged(text, agents), " "); got != want {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
}

// Parts already sent keep their numbers when a table is refused.
func TestTelegramPlainFrom(t *testing.T) {
	parts := []telegramPart{{rich: "r1", plain: []string{"a", "b"}}, {rich: "r2", plain: []string{"c", "d"}}, {html: "e"}}
	var got []string
	for _, p := range telegramPlainFrom(parts, 2) {
		got = append(got, p.rich+p.html)
	}
	if strings.Join(got, " ") != "r1 c d e" || len(telegramPlainFrom(parts, 0)) != 3 {
		t.Errorf("parts = %v", got)
	}
}

func TestTelegramChart(t *testing.T) {
	v := func(f float64) *float64 { return &f }
	got := telegramChart(appchat.Chart{Type: "column", Title: "Doanh thu", Unit: "đ", Note: "Tháng 12", XTitle: "Vùng", Labels: []string{"Bắc|Trung", "Nam"},
		Series: []appchat.ChartSeries{{Name: "2025", Values: []*float64{v(1234567.5), nil}}, {Name: "2026", Values: []*float64{v(-1000), v(0)}}}})
	want := "### Doanh thu (đ)\n\n| Vùng | 2025 | 2026 |\n| --- | --- | --- |\n| Bắc\\|Trung | 1.234.567,5 | -1.000 |\n| Nam |  | 0 |\n\n*Tháng 12*\n"
	if got != want {
		t.Errorf("chart = %q", got)
	}
	if got := telegramChart(appchat.Chart{Type: "scatter", Title: "Điểm", Series: []appchat.ChartSeries{{Points: []appchat.ChartPoint{{X: v(1), Y: v(2), Label: "An"}}}}}); !strings.Contains(got, "| An | 1 | 2 |  |") {
		t.Errorf("points = %q", got)
	}
}

func TestAppChatWords(t *testing.T) {
	for key, want := range map[string]string{"apc_err_daily_limit": "Bạn đã hỏi", "apc_act_pending": "Chờ bạn", "apc_f_mention": "(@)"} {
		if !strings.Contains(appChatWord(key), want) {
			t.Errorf("%s = %q", key, appChatWord(key))
		}
	}
	if got := appChatToolWord("draft_order_create"); got != appChatWord("apc_do_draft_order_create") {
		t.Errorf("a tool = %q", got)
	}
}
