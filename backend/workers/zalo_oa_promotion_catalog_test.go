package workers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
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

// Without an ERP code for staff, only a turn that uses the vault gets a
// credential: never a customer's, nor one whose message nobody checked.
func TestVaultTurnNeedsCredential(t *testing.T) {
	plan := func(tools ...string) agents.Plan {
		return agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agents.Agent{Key: "noi-bo", Tools: tools}}}
	}
	staff := engine.GroupPermissionContext{StaffID: "lan", WebDealerPromotionOAStaffID: "lan"}
	trains := engine.GroupPermissionContext{StaffID: "lan", SecondBrain: &engine.SecondBrainGrant{UserID: "u"}}
	for name, c := range map[string]struct {
		grant          engine.GroupPermissionContext
		plan           agents.Plan
		native, tenant bool
		want           bool
	}{
		"staff who may search":          {staff, plan(agents.ToolSearchDrive), true, true, true},
		"on the company's own Langflow": {staff, plan(agents.ToolSearchDrive), false, true, true},
		"on a shared Langflow":          {staff, plan(agents.ToolSearchDrive), false, false, false},
		"without the tool":              {staff, plan(agents.ToolLookupOrder), true, true, false},
		"a customer":                    {engine.GroupPermissionContext{}, plan(agents.ToolSearchDrive), true, true, false},
		"a message nobody checked":      {engine.GroupPermissionContext{StaffID: "lan"}, plan(agents.ToolSearchDrive), true, true, false},
		"who trains the vault":          {trains, plan(), true, true, true},
		"who trains it, on Langflow":    {trains, plan(), false, true, false},
	} {
		if got := vaultTurnNeedsCredential(&c.grant, c.plan, c.native, c.tenant); got != c.want {
			t.Errorf("%s = %t", name, got)
		}
	}
	for _, url := range []string{"", "http://legal-rag:8000"} {
		t.Setenv("LEGAL_RAG_URL", url)
		t.Setenv("LEGAL_RAG_KEY", "khoa")
		if got := vaultTurnNeedsCredential(&staff, plan(agents.ToolSearchLaw), true, true); got != (url != "") {
			t.Errorf("the law, with the store at %q = %t", url, got)
		}
	}
}
