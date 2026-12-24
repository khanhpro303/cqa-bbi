package workers

import (
	"strconv"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// A staff member runs their assistants from their own chat with the OA, in a
// message that came alone or was collected from several; nobody else does,
// and nothing unsigned.
func TestZaloOAAssistantsMySQL(t *testing.T) {
	testDB := chatMemoryScopeTestDB(t)
	if err := testDB.AutoMigrate(&models.User{}, &models.UserTenant{}, &models.ZaloWhitelist{}, &models.AssistantChat{}); err != nil {
		t.Fatal(err)
	}
	tenant, channel := pkg.NewUUID(), models.Channel{ID: pkg.NewUUID(), ChannelType: "zalo_oa", ExternalID: "16500", Name: "OA", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("x")}
	channel.TenantID = tenant
	staff, clerk := pkg.NewUUID(), pkg.NewUUID()
	rows := []any{
		&models.Tenant{ID: tenant, Name: "assistants", Slug: "assistants-" + tenant[:8], Settings: "{}"}, &channel,
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_agent_erp_token_private", ValuePlain: "fixture"},
	}
	for user, c := range map[string]struct{ zalo, permissions string }{staff: {"10001", `{"personal_assistants":"rw"}`}, clerk: {"10002", `{"ai_agents":"rw"}`}} {
		rows = append(rows, &models.User{ID: user, Email: user + "@example.test", PasswordHash: "x", Name: "x"},
			&models.UserTenant{UserID: user, TenantID: tenant, Role: "member", Permissions: c.permissions},
			&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, UserID: user, ZaloUserID: c.zalo, Status: "active"})
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.AssistantChat{}, &models.ZaloWhitelist{}, &models.UserTenant{}, &models.AppSetting{}, &models.Channel{}} {
			testDB.Where("tenant_id = ?", tenant).Delete(m)
		}
		testDB.Where("id IN ?", []string{staff, clerk}).Delete(&models.User{})
		testDB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	for _, row := range rows {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := agents.SetEnabled(t.Context(), tenant, staff, true); err != nil {
		t.Fatal(err)
	}
	credentials := channels.ZaloOACredentials{AppID: "app", OAId: "16500"}
	message := func(id, sender string) ZaloWebhookPayload {
		p := ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
		p.Sender.ID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = sender, "16500", id, "giao Kho đếm đơn"
		return p
	}
	collected := func(sender string, messages ...ZaloWebhookPayload) ZaloWebhookPayload {
		merged, ok := mergeZaloTurn(zaloTurnState{SessionID: "active", Messages: messages})
		if !ok {
			t.Fatal("could not collect the turn")
		}
		return merged
	}

	grant := zaloOAAssistants(t.Context(), message("m1", "10001"), channel, credentials, "active", staff)
	if grant == nil || grant.UserID != staff || grant.TurnID == "" {
		t.Fatalf("grant = %+v", grant)
	}
	if again := zaloOAAssistants(t.Context(), message("m1", "10001"), channel, credentials, "active", staff); again.TurnID != grant.TurnID {
		t.Error("the message processed again is another turn")
	}
	turn := collected("10001", message("m1", "10001"), message("m2", "10001"))
	if grant = zaloOAAssistants(t.Context(), turn, channel, credentials, "active", ""); grant == nil || grant.UserID != staff {
		t.Fatalf("collected turn: grant = %+v", grant)
	}

	// Before a reply goes out: it is still for the person who confirmed.
	id, err := (agents.PersonalChat{TenantID: tenant, ChannelID: channel.ID, SenderID: "10001", UserID: staff}).AskToConfirm(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := testDB.Model(&models.AssistantChat{}).Where("id = ?", id).Update("confirmed_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if grant = zaloOAAssistants(t.Context(), turn, channel, credentials, "active", ""); grant == nil || !grant.Confirmed {
		t.Fatalf("after confirming: grant = %+v", grant)
	}
	link := testDB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", tenant, "10001")
	for _, c := range []struct {
		user string
		want bool
	}{{staff, true}, {clerk, false}, {staff, true}} {
		if err := link.Session(&gorm.Session{}).Update("user_id", c.user).Error; err != nil {
			t.Fatal(err)
		}
		if ok, err := zaloOAAssistantsStill(t.Context(), channel, "10001", grant); err != nil || ok != c.want {
			t.Errorf("linked to %s: the reply may go out = %v (%v), want %v", c.user, ok, err, c.want)
		}
		if ok, err := zaloOAAssistantsStill(t.Context(), channel, "10001", nil); err != nil || !ok {
			t.Errorf("a turn without assistants was held back (%v)", err)
		}
	}

	unsigned := turn
	unsigned.SignatureVerified = false
	for name, c := range map[string]struct {
		payload       ZaloWebhookPayload
		session, user string
	}{
		"alone and not verified":      {message("m3", "10001"), "active", ""},
		"collected, unsigned":         {unsigned, "active", ""},
		"collected, another session":  {turn, "closed", ""},
		"collected, a colleague":      {collected("10002", message("m4", "10002")), "active", ""},
		"a colleague without a right": {message("m5", "10002"), "active", clerk},
		"collected, a stranger":       {collected("10003", message("m6", "10003")), "active", ""},
	} {
		if grant := zaloOAAssistants(t.Context(), c.payload, channel, credentials, c.session, c.user); grant != nil {
			t.Errorf("%s: grant = %+v", name, grant)
		}
	}

	// The tools need the staff tier's ERP credential, and working agents.
	if err := testDB.Where("tenant_id = ? AND setting_key = ?", tenant, "ai_agent_erp_token_private").Delete(&models.AppSetting{}).Error; err != nil {
		t.Fatal(err)
	}
	if grant := zaloOAAssistants(t.Context(), turn, channel, credentials, "active", ""); grant != nil {
		t.Errorf("without the ERP credential: grant = %+v", grant)
	}
}
