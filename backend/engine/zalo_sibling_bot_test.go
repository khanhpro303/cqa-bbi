package engine

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Two of the workspace's personal Zalo accounts, A and B, share a group. Only
// the account in charge serves it, and it never takes the other one for the
// customer. A sees B under another number than B's own, as on real Zalo.
func TestZaloGroupAccessWithSiblingBotMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	real := db.DB
	tx := real.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	db.DB = tx
	defer func() { tx.Rollback(); db.DB = real }()
	create := func(row any) {
		t.Helper()
		if err := tx.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	other := pkg.NewUUID()
	create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"})
	create(&models.Tenant{ID: other, Name: "Other", Slug: other, Settings: "{}"})
	channel := func(tenantID, kind, name, metadata string, autoReply bool) models.Channel {
		t.Helper()
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenantID, ChannelType: kind, ExternalID: pkg.NewUUID(), IsActive: true,
			Name: name, Metadata: metadata, PersonalZaloAutoReplyEnabled: autoReply, CredentialsEncrypted: []byte("test")}
		create(&ch)
		return ch
	}
	const personal = "personal_zalo_import"
	a := channel(tenant, personal, "Bot A", `{"chatbot_mode":"chatbot"}`, true)
	b := channel(tenant, personal, "Bot B", `{"chatbot_mode":"chatbot"}`, true)
	oa := channel(tenant, "zalo_oa", "OA", "{}", true)
	now := time.Now()
	seenAs := func(viewer, sibling models.Channel) string {
		t.Helper()
		sender := pkg.NewUUID()
		create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: viewer.TenantID, ChannelID: viewer.ID, AccountExternalID: viewer.ExternalID,
			SenderID: &sender, Kind: models.PersonalZaloSiblingIdentity, TargetID: sibling.ID, VerifiedAt: &now, ExpiresAt: now})
		return sender
	}
	bSeenByA := seenAs(a, b)
	senders := map[string]string{
		"customer":             "customer",
		"other chatbot":        bSeenByA,
		"internbot":            seenAs(a, channel(tenant, personal, "Internbot", `{"chatbot_mode":"internbot","internbot_enabled":true}`, false)),
		"paused chatbot":       seenAs(a, channel(tenant, personal, "Paused", `{"chatbot_mode":"chatbot"}`, false)),
		"account that imports": seenAs(a, channel(tenant, personal, "Import", "{}", false)),
		"another workspace":    seenAs(a, channel(other, personal, "Foreign", `{"chatbot_mode":"chatbot"}`, true)),
	}
	disconnected := channel(tenant, personal, "Off", `{"chatbot_mode":"chatbot"}`, true)
	if err := tx.Model(&disconnected).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	senders["channel turned off"] = seenAs(a, disconnected)

	group := func(ch models.Channel, internal bool, code string) models.CRMGroup {
		t.Helper()
		g := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, Name: "Group", ZaloGroupID: pkg.NewUUID(), BotInternal: internal, CustomerCode: code}
		create(&g)
		return g
	}
	customers, internal, onOA := group(a, false, "S001"), group(a, true, ""), group(oa, false, "S002")
	check := func(what string, ch models.Channel, groupID, sender string, allowed, staff bool) {
		t.Helper()
		got, err := ResolveZaloGroupAccess(t.Context(), ch, groupID, sender)
		if err != nil || got.Allowed != allowed || (allowed && got.Staff != staff) {
			t.Errorf("%s: got %+v, error %v, want allowed=%v staff=%v", what, got, err, allowed, staff)
		}
	}

	// The customer group in charge of A.
	for who, allowed := range map[string]bool{
		"customer": true, "other chatbot": false, "internbot": false, "paused chatbot": false,
		"account that imports": true, "another workspace": true, "channel turned off": true,
	} {
		check("customer group, A hears "+who, a, customers.ZaloGroupID, senders[who], allowed, false)
		// B is in the group too, but not in charge.
		check("customer group, B hears "+who, b, customers.ZaloGroupID, senders[who], false, false)
	}
	for who, ours := range map[string]bool{"customer": false, "other chatbot": true, "internbot": true, "account that imports": false} {
		if got, err := IsCompanyZaloSender(t.Context(), a, senders[who]); err != nil || got != ours {
			t.Errorf("history label of %s: company=%v, error %v, want %v", who, got, err, ours)
		}
	}
	// Internal group, OA group, and a group nobody linked.
	check("internal group, A hears B", a, internal.ZaloGroupID, bSeenByA, false, false)
	for _, ch := range []models.Channel{a, b} {
		check("OA group, "+ch.Name, ch, onOA.ZaloGroupID, "customer", false, false)
		check("unlinked group, "+ch.Name, ch, "nobody-linked", "customer", false, false)
	}
	check("OA group, OA hears the customer", oa, onOA.ZaloGroupID, "customer", true, false)

	// Someone linked B as staff on A: B is that person now, with their rights.
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: a.ID, ZaloUserID: pkg.NewUUID(), Status: "active"}
	create(&staff)
	create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: a.ID, AccountExternalID: a.ExternalID,
		SenderID: &bSeenByA, Kind: "staff", TargetID: staff.ID, VerifiedAt: &now, ExpiresAt: now})
	check("customer group, B linked as staff but not in the group", a, customers.ZaloGroupID, bSeenByA, false, false)
	create(&models.CRMGroupEmployee{GroupID: customers.ID, ZaloWhitelistID: staff.ID})
	check("customer group, B linked as staff of the group", a, customers.ZaloGroupID, bSeenByA, true, true)
	check("internal group, B linked as staff", a, internal.ZaloGroupID, bSeenByA, true, true)
}
