package chatmemory

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestZaloSummaryIncludesStoredReplyReference(t *testing.T) {
	at := time.Now().UTC()
	session := models.ChatSession{SubjectType: "group", SubjectID: "230"}
	parent := models.Message{ExternalMessageID: "100", ConversationID: "group-a", SenderName: "Uyên", Content: "Gửi lại hãng vào thứ Hai", SentAt: at.Add(-time.Minute)}
	reply := models.Message{ExternalMessageID: "101", ConversationID: "group-a", Content: "Nhờ Châu xử lý tiếp", SentAt: at, RawData: `{"zalo_reply":{"message_id":"100","text":"Untrusted stored preview"}}`}
	for name, raw := range map[string]string{
		"normalized metadata": reply.RawData,
		"old OA webhook":      `{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"100"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			reply.RawData = raw
			got := BuildSummaryInput(session, "", []models.Message{parent, reply}, time.UTC)
			if !strings.Contains(got, `Tin "101" trả lời tin gốc "100" của Uyên: Gửi lại hãng vào thứ Hai`) || strings.Contains(got, "Untrusted stored preview") {
				t.Fatalf("unexpected summary input: %s", got)
			}
		})
	}
	for name, entries := range map[string][]models.Message{
		"missing original": {reply},
		"other conversation": {
			{ExternalMessageID: "100", ConversationID: "group-b", SenderName: "Uyên", Content: "Tin nhóm khác", SentAt: parent.SentAt}, reply,
		},
		"later recall": {
			parent, reply, {ExternalMessageID: "recall:230:100", ConversationID: "group-a", SentAt: at.Add(time.Minute)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := BuildSummaryInput(session, "", entries, time.UTC)
			if !strings.Contains(got, `Tin "101" trả lời tin gốc "100" (chưa có nội dung tin gốc)`) {
				t.Fatalf("unexpected summary input: %s", got)
			}
		})
	}
	unverified := reply
	unverified.RawData = `{"webhook":{"message":{"quote_msg_id":"100"}}}`
	if got := BuildSummaryInput(session, "", []models.Message{parent, unverified}, time.UTC); strings.Contains(got, "trả lời tin gốc") {
		t.Fatalf("included an unverified webhook reference: %s", got)
	}
}
