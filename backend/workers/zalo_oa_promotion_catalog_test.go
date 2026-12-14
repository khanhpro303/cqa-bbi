package workers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestZaloOAPromotionCatalogStaffID(t *testing.T) {
	type grant struct {
		payload     ZaloWebhookPayload
		channel     models.Channel
		credentials channels.ZaloOACredentials
		groupID     string
		staff       models.ZaloWhitelist
	}
	verified := grant{
		payload:     ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", SignatureVerified: true},
		channel:     models.Channel{ID: "channel", TenantID: "tenant", ChannelType: "zalo_oa", ExternalID: "1000", IsActive: true},
		credentials: channels.ZaloOACredentials{AppID: "app", OAId: "1000"},
		staff:       models.ZaloWhitelist{ID: "staff", TenantID: "tenant", ChannelID: "channel", ZaloUserID: "1001", Status: "active"},
	}
	verified.payload.Sender.ID = "1001"
	verified.payload.Recipient.ID = "1000"
	for _, tt := range []struct {
		name   string
		change func(g *grant)
		want   string
	}{
		{name: "verified one-to-one", want: "staff"},
		{name: "collected one-to-one", change: func(g *grant) { g.payload.CollectedTurn = true }, want: "staff"},
		{name: "tenant-wide whitelist", change: func(g *grant) { g.staff.ChannelID = "" }, want: "staff"},
		{name: "OA ID from credentials", change: func(g *grant) { g.channel.ExternalID = "" }, want: "staff"},
		{name: "OA ID from channel", change: func(g *grant) { g.credentials.OAId = "" }, want: "staff"},
		{name: "unsigned", change: func(g *grant) { g.payload.SignatureVerified = false }},
		{name: "wrong app", change: func(g *grant) { g.payload.AppID = "other-app" }},
		{name: "wrong recipient with same app", change: func(g *grant) { g.payload.Recipient.ID = "1002" }},
		{name: "wrong OA in event", change: func(g *grant) { g.payload.OAID = "1002" }},
		{name: "inconsistent channel credentials", change: func(g *grant) { g.credentials.OAId = "1002" }},
		{name: "resolved group", change: func(g *grant) { g.groupID = "group" }},
		{name: "group event without CRM group", change: func(g *grant) { g.payload.EventName = "user_send_group_text" }},
		{name: "wrong tenant", change: func(g *grant) { g.staff.TenantID = "other-tenant" }},
		{name: "wrong whitelist channel", change: func(g *grant) { g.staff.ChannelID = "other-channel" }},
		{name: "wrong sender", change: func(g *grant) { g.staff.ZaloUserID = "1002" }},
		{name: "revoked staff", change: func(g *grant) { g.staff.Status = "pending" }},
		{name: "inactive channel", change: func(g *grant) { g.channel.IsActive = false }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := verified
			if tt.change != nil {
				tt.change(&g)
			}
			if got := zaloOAPromotionCatalogStaffID(g.payload, g.channel, g.credentials, g.groupID, g.staff); got != tt.want {
				t.Fatalf("catalog staff ID = %q, want %q", got, tt.want)
			}
		})
	}
}
