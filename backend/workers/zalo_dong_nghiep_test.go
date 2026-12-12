package workers

import (
	"strconv"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestVerifiedZaloOAInboxTurnRequiresSignedDirectEvent(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	payload := ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", Timestamp: strconv.FormatInt(now.UnixMilli(), 10)}
	payload.SignatureVerified = true
	payload.Sender.ID = "10001"
	payload.Recipient.ID = "16500"
	payload.Message.MsgID = "message-1"
	channel := models.Channel{ChannelType: "zalo_oa", ExternalID: "16500", IsActive: true}
	credentials := channels.ZaloOACredentials{AppID: "app", OAId: "16500"}

	if _, messageID, ok := verifiedZaloOAInboxTurn(payload, channel, credentials); !ok || messageID != "message-1" {
		t.Fatalf("valid direct event rejected: ok=%v message=%q", ok, messageID)
	}
	for name, mutate := range map[string]func(*ZaloWebhookPayload){
		"unsigned":  func(p *ZaloWebhookPayload) { p.SignatureVerified = false },
		"group":     func(p *ZaloWebhookPayload) { p.EventName = "user_send_group_text"; p.OAID = "16500" },
		"wrong app": func(p *ZaloWebhookPayload) { p.AppID = "other" },
		"wrong oa":  func(p *ZaloWebhookPayload) { p.Recipient.ID = "16600" },
		"collected": func(p *ZaloWebhookPayload) { p.CollectedTurn = true },
		"no id":     func(p *ZaloWebhookPayload) { p.Message.MsgID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := payload
			mutate(&candidate)
			if _, _, ok := verifiedZaloOAInboxTurn(candidate, channel, credentials); ok {
				t.Fatal("unsafe OA event accepted")
			}
		})
	}
	badCredentials := credentials
	badCredentials.OAId = "16600"
	if _, _, ok := verifiedZaloOAInboxTurn(payload, channel, badCredentials); ok {
		t.Fatal("credential bound to another OA accepted")
	}
	channel.ExternalID = ""
	if _, _, ok := verifiedZaloOAInboxTurn(payload, channel, credentials); ok {
		t.Fatal("channel without an exact OA binding accepted")
	}
}

func TestZaloOAInboxMentionsKeepsUnknownUIDForCoreValidation(t *testing.T) {
	mentions := zaloOAInboxMentions("Giao [@10001] và [@99999], nhắc lại [@10001]")
	if len(mentions) != 2 || mentions[0].UserID != "10001" || mentions[1].UserID != "99999" || mentions[1].DisplayName != "[@99999]" {
		t.Fatalf("mentions = %+v", mentions)
	}
}
