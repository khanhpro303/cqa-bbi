package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestPersonalZaloS062ReplyProduct(t *testing.T) {
	old := isInternbotGroupStaff
	isInternbotGroupStaff = func(_ context.Context, _ models.Channel, id string) (bool, error) {
		return id == "mia", nil
	}
	t.Cleanup(func() { isInternbotGroupStaff = old })

	at := time.Date(2026, 12, 8, 6, 2, 34, 0, time.UTC)
	req := personalZaloChatbotRequest{ThreadType: personalZaloThreadGroup, ThreadID: "S062", SenderID: "222", AccountExternalID: "bot",
		Text: "màu đen ạ", MessageID: "123", SentAt: at}
	mia := personalZaloRecentMessage{SenderID: "mia", Text: "@Đại lý LS Hai Trần Khát Chân 10c E71 màu nào í?",
		MessageID: "122", SentAt: at.Add(-20 * time.Second), Mentions: []engine.InternalWorkMention{{UserID: req.SenderID}}}
	for _, tt := range []struct {
		name string
		edit func(*personalZaloChatbotRequest)
		want string
	}{
		{"verified staff asks E71", func(*personalZaloChatbotRequest) {}, "E71"},
		{"staff message after customer", func(r *personalZaloChatbotRequest) { r.RecentMessages[0].SentAt = at.Add(time.Second) }, ""},
		{"question for another customer", func(r *personalZaloChatbotRequest) { r.RecentMessages[0].Mentions = nil }, ""},
		{"unverified staff", func(r *personalZaloChatbotRequest) { r.RecentMessages[0].SenderID = "impostor" }, ""},
		{"staff confirmation is not a question", func(r *personalZaloChatbotRequest) {
			r.RecentMessages[0].Text = "chị đã thêm kính màu đỏ FF901"
		}, ""},
		{"noon native quote", func(r *personalZaloChatbotRequest) {
			r.Text = "10 cái ạ"
			r.ZaloReply = &engine.ZaloReply{MessageID: "119"}
			r.ResolvedQuoteSources = []personalZaloResolvedQuote{{ZaloReply: engine.ZaloReply{MessageID: "119", ReplyMessageID: r.MessageID, Text: "lấy thêm giúp em 5 kính đen E71 nhé"},
				SentAt: at.Add(-82 * time.Minute)}}
		}, "E71"},
		{"explicit quote takes precedence", func(r *personalZaloChatbotRequest) {
			r.ResolvedQuoteSources = []personalZaloResolvedQuote{{ZaloReply: engine.ZaloReply{MessageID: "121", ReplyMessageID: r.MessageID, Text: "màu nào cho kính FF901?"},
				SentAt: at.Add(-time.Minute)}}
		}, "FF901"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			turn := req
			turn.RecentMessages = []personalZaloRecentMessage{mia}
			tt.edit(&turn)
			if got := personalZaloCartReplyModel(t.Context(), models.Channel{}, turn); got != tt.want {
				t.Fatalf("cart reply code = %q, want %q", got, tt.want)
			}
		})
	}
}
