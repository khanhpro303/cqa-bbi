package chatmemory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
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

func TestMySQLRecordZaloOALinePreservesDirectOutboundQuoteAndFile(t *testing.T) {
	connectTestMySQL(t)
	enabled := Enabled()
	SetEnabled(true)
	t.Cleanup(func() { SetEnabled(enabled) })
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	peerID := "peer-" + pkg.NewUUID()
	if err := db.DB.Create(&models.Tenant{ID: tenantID, Slug: tenantID, Name: "Quote fixture", Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Channel{
		ID: channelID, TenantID: tenantID, ChannelType: "zalo_oa", Name: "Test OA", Metadata: "{}", CredentialsEncrypted: []byte("fixture"),
	}).Error; err != nil {
		t.Fatal(err)
	}
	line := GroupLine{
		TenantID: tenantID, ChannelID: channelID, ZaloUserID: peerID, SenderID: "oa-fixture", Outbound: true,
		Inbound: Inbound{
			MessageID: "quote-fixture", ReplyMessageID: "original-fixture", ContentType: "file",
			Attachments: []channels.Attachment{{Type: "file", Name: "fixture.pdf", URL: "https://file.zalo.me/fixture.pdf"}},
		},
	}
	if err := RecordZaloOALine(t.Context(), line); err != nil {
		t.Fatal(err)
	}
	var conv models.Conversation
	if err := db.DB.Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?", tenantID, channelID, peerID).First(&conv).Error; err != nil {
		t.Fatal(err)
	}
	var message models.Message
	if err := db.DB.Where("conversation_id = ? AND external_message_id = ?", conv.ID, line.MessageID).First(&message).Error; err != nil {
		t.Fatal(err)
	}
	// MySQL JSON columns rewrite the stored text ({"a": true}), so read the flag.
	var raw struct {
		NoSession bool `json:"cqa_no_session"`
	}
	if err := json.Unmarshal([]byte(message.RawData), &raw); err != nil {
		t.Fatal(err)
	}
	if message.SenderType != "agent" || engine.ZaloReplyFromRaw(message.RawData) != line.ReplyMessageID ||
		!strings.Contains(message.Attachments, "fixture.pdf") || !raw.NoSession {
		t.Fatalf("incomplete archived outbound quote: %+v", message)
	}
	var sessions int64
	if err := db.DB.Model(&models.ChatSession{}).Where("tenant_id = ?", tenantID).Count(&sessions).Error; err != nil || sessions != 0 {
		t.Fatalf("archiving a quote started a session: %d (%v)", sessions, err)
	}
}
