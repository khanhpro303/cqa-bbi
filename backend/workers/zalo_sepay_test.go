package workers

import (
	"strconv"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func TestSePayCollectedOAInboxRequiresVerifiedActiveDirectSession(t *testing.T) {
	channel := models.Channel{ID: "channel", TenantID: "tenant", ChannelType: "zalo_oa", ExternalID: "16500", IsActive: true}
	credentials := channels.ZaloOACredentials{AppID: "app", OAId: "16500"}
	payload := ZaloWebhookPayload{
		AppID: "app", EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true,
	}
	payload.Sender.ID = "10001"
	payload.Recipient.ID = "16500"
	payload.Message.MsgID = "message-1"
	payload.Message.Text = "Hôm nay đã nhận bao nhiêu?"
	merged, ok := mergeZaloTurn(zaloTurnState{SessionID: "active", Messages: []ZaloWebhookPayload{payload}})
	if !ok {
		t.Fatal("could not create a collected turn")
	}
	ctx := withSePayCollectedOAInbox(t.Context(), merged, channel, credentials, "active")
	if !sepay.VerifiedOAInbox(ctx, channel.TenantID, channel.ID, payload.Sender.ID) || sepay.VerifiedOAInbox(ctx, channel.TenantID, channel.ID, "10002") {
		t.Fatal("collection grant not bound to the verified sender")
	}
	for _, tc := range []struct {
		name    string
		session string
		mutate  func(*ZaloWebhookPayload)
	}{
		{name: "stale session", session: "closed"},
		{name: "unsigned", session: "active", mutate: func(p *ZaloWebhookPayload) { p.SignatureVerified = false }},
		{name: "missing message IDs", session: "active", mutate: func(p *ZaloWebhookPayload) { p.CollectedMsgIDs = nil }},
		{name: "other OA", session: "active", mutate: func(p *ZaloWebhookPayload) { p.Recipient.ID = "16600" }},
		{name: "group", session: "active", mutate: func(p *ZaloWebhookPayload) { p.EventName, p.OAID = "user_send_group_text", "16500" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := merged
			if tc.mutate != nil {
				tc.mutate(&candidate)
			}
			ctx := withSePayCollectedOAInbox(t.Context(), candidate, channel, credentials, tc.session)
			if sepay.VerifiedOAInbox(ctx, channel.TenantID, channel.ID, payload.Sender.ID) {
				t.Fatal("unsafe collected turn accepted")
			}
		})
	}
}
