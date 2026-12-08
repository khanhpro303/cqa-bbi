package workers

import (
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestMySQLZaloOAS062ReplyProduct(t *testing.T) {
	database := chatMemoryScopeTestDB(t)
	ctx := t.Context()
	tenant, groupID, senderID := uuid.NewString(), "S062-"+uuid.NewString()[:8], "dealer"
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "zalo_oa",
		ExternalID: "oa-" + uuid.NewString()[:8], Metadata: "{}", CredentialsEncrypted: []byte("fixture")}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "S062 replay", Slug: tenant, Settings: "{}"}, &channel} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	creds := channels.ZaloOACredentials{AppID: "app", OAId: channel.ExternalID}
	at := time.Date(2026, 12, 8, 6, 2, 34, 0, time.UTC)
	record := func(thread, who, id, parentID, text string, sentAt time.Time, staff bool) {
		t.Helper()
		if err := chatmemory.RecordZaloOALine(ctx, chatmemory.GroupLine{
			TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: thread, SenderID: who, Staff: staff,
			Inbound: chatmemory.Inbound{MessageID: id, SentAt: sentAt, ReplyMessageID: parentID, Text: text},
		}); err != nil {
			t.Fatal(err)
		}
	}
	record(groupID, senderID, "orig", "", "lấy thêm giúp em 5 kính đen E71 nhé", at.Add(-82*time.Minute), false)
	record(groupID, "mia", "question", "orig", "10c E71 màu nào í?", at.Add(-20*time.Second), true)
	record(groupID, "peer", "peer-msg", "", "em lấy kính FF901", at.Add(-19*time.Second), false)
	record(groupID, "mia", "peer-question", "peer-msg", "FF901 màu nào?", at.Add(-18*time.Second), true)
	record(groupID+"-other", "mia", "wrong-group", "orig", "FF901 màu nào?", at.Add(-10*time.Second), true)
	record(groupID, "mia", "future", "orig", "FF901 màu nào?", at.Add(time.Second), true)
	payload := zaloTurnTestPayload("user_send_group_text", senderID, "answer", "màu đen ạ", true)
	payload.AppID, payload.OAID, payload.Recipient.ID = creds.AppID, creds.OAId, groupID
	payload.Timestamp = strconv.FormatInt(at.UnixMilli(), 10)

	if got := zaloOACartReplyModel(ctx, channel, creds, groupID, payload.Message.Text, payload); got != "E71" {
		t.Fatalf("implicit staff question: %q", got)
	}
	noon := payload
	noon.Timestamp = strconv.FormatInt(at.Add(-61*time.Minute).UnixMilli(), 10)
	noon.Message.MsgID, noon.Message.QuoteMsgID, noon.Message.Text = "noon", "orig", "10 cái ạ"
	attachZaloOAReplyContext(ctx, channel, creds, groupID, &noon)
	if got := zaloOACartReplyModel(ctx, channel, creds, groupID, noon.Message.Text, noon); got != "E71" {
		t.Fatalf("native quote quantity correction: %q", got)
	}
	for _, untrusted := range []ZaloWebhookPayload{
		func() ZaloWebhookPayload { p := payload; p.SignatureVerified = false; return p }(),
		func() ZaloWebhookPayload { p := payload; p.Recipient.ID = "wrong"; return p }(),
		func() ZaloWebhookPayload { p := payload; p.Message.QuoteMsgID = "deleted"; return p }(),
		func() ZaloWebhookPayload {
			p := payload
			p.ResolvedReplies = []engine.ZaloReply{{ReplyMessageID: "different-bubble", Text: "FF901"}}
			p.Recipient.ID = "different-chat"
			return p
		}(),
	} {
		if got := zaloOACartReplyModel(ctx, channel, creds, groupID, untrusted.Message.Text, untrusted); got != "" {
			t.Fatalf("untrusted input became focus: %q", got)
		}
	}
}
