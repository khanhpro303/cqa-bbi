package handlers

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// An Internbot draft in a personal Zalo group linked to a CRM group with a
// mã KH looks up that customer's data, as a Zalo OA group chat does: any
// non-staff sender gets the group's codes and ERP permissions, never their
// own, and archived or unlinked groups stay on documents only.
func TestInternbotCRMGroupScopeMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.ERPEndpoint{},
		&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{}, &models.UserTenant{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	const tenant, channelID, otherChannel, account = "internbot-crm-tenant", "internbot-crm-channel", "internbot-crm-other", "111"
	createFacebookOAuthTenant(t, database, tenant)
	channel := models.Channel{ID: channelID, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: account, Name: "Kho", Metadata: "{}", CredentialsEncrypted: []byte("x"), IsActive: true}
	other := models.Channel{ID: otherChannel, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "999", Name: "Khác", Metadata: "{}", CredentialsEncrypted: []byte("x")}
	for _, ch := range []models.Channel{channel, other} {
		if err := database.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	groups := []models.CRMGroup{
		{ID: "grp-linked", TenantID: tenant, Name: "Đại lý Minh Phát", ZaloGroupID: "5001", ChannelID: channelID, CustomerCode: "KH01", CreatedAt: now, UpdatedAt: now},
		{ID: "grp-nocode", TenantID: tenant, Name: "Nhóm chưa gắn mã", ZaloGroupID: "5002", ChannelID: channelID, CreatedAt: now, UpdatedAt: now},
		{ID: "grp-other", TenantID: tenant, Name: "Kênh khác", ZaloGroupID: "5003", ChannelID: otherChannel, CustomerCode: "KH09", CreatedAt: now, UpdatedAt: now},
		{ID: "grp-archived", TenantID: tenant, Name: "Đã lưu trữ", ZaloGroupID: "5004", ChannelID: channelID, CustomerCode: "KH07", CreatedAt: now, UpdatedAt: now},
	}
	for _, g := range groups {
		if err := database.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Delete(&models.CRMGroup{}, "id = ?", "grp-archived").Error; err != nil {
		t.Fatal(err)
	}
	for i, code := range []string{"KH02", "KH01"} {
		row := models.CRMGroupCustomerCode{ID: "code-" + code, TenantID: tenant, GroupID: "grp-linked", CustomerCode: code, IsPrimary: i == 1, CreatedAt: now, UpdatedAt: now}
		if err := database.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, endpoint := range []models.ERPEndpoint{
		{ID: "ep-orders", TenantID: tenant, GroupID: "grp-linked", Resource: "orders", IsEnabled: true, ScopeType: "own", AllBrands: true, CreatedAt: now, UpdatedAt: now},
		{ID: "ep-debt", TenantID: tenant, GroupID: "grp-linked", Resource: "debt", IsEnabled: true, ScopeType: "own", AllBrands: true, CreatedAt: now, UpdatedAt: now},
	} {
		if err := database.Create(&endpoint).Error; err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	// A group turn carries the access it arrived with, as the chatbot
	// handler binds it.
	groupReq := func(groupID string) personalZaloChatbotRequest {
		req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channelID, AccountExternalID: account,
			ThreadType: personalZaloThreadGroup, ThreadID: groupID, SenderID: "222"}
		access, err := engine.ResolveZaloGroupAccess(ctx, channel, groupID, req.SenderID)
		if err != nil {
			t.Fatal(err)
		}
		bindPersonalGroupHistory(&req, &access)
		return req
	}
	linked := groupReq("5001")

	identity, staff, err := personalZaloInternbotIdentity(ctx, channel, linked)
	if err != nil || staff {
		t.Fatalf("linked group: staff=%t err=%v", staff, err)
	}
	if identity.AgentType != "public" || identity.CRMGroupID != "grp-linked" || identity.ID != "crm-group:grp-linked" {
		t.Fatalf("linked group identity = %+v", identity)
	}
	perms, err := resolvePersonalZaloIdentityPermissions(ctx, linked, identity)
	if err != nil {
		t.Fatal(err)
	}
	if perms.CustomerCode != "KH01" || len(perms.CustomerCodes) != 2 || perms.CustomerCodes[1] != "KH02" {
		t.Errorf("codes = %q %v, want the group's codes with the primary first", perms.CustomerCode, perms.CustomerCodes)
	}
	if !perms.PersonalZalo || perms.ZaloGroupID != "5001" || perms.ZaloUserID != "222" || perms.ChannelID != channelID || perms.AgentType != "public" {
		t.Errorf("chat binding = %+v", perms)
	}
	if len(perms.Groups) != 1 || perms.Groups[0].GroupID != "grp-linked" || len(perms.Groups[0].Resources) != 2 {
		t.Errorf("ERP grant = %+v, want the CRM group's endpoints", perms.Groups)
	}
	if allowed, scope, _ := perms.IsResourceAllowed("orders"); !allowed || scope != "own" {
		t.Errorf("orders allowed=%t scope=%q", allowed, scope)
	}

	// The turn grant keeps only the group chat resources, for the Chatbot
	// reply and for the Internbot draft that stands in for it: the group
	// endpoint for debt is never used in a group chat.
	cfg := &config.Config{EncryptionKey: "0123456789abcdef0123456789abcdef"}
	settings := map[string]models.AppSetting{
		"erp_integration_active":    {ValuePlain: "true"},
		"ai_agent_erp_token_public": {ValuePlain: "fixture-public-erp"},
	}
	flow := engine.LangflowConfig{APIURL: "https://lf.example", APIKey: "key", FlowID: "private", PublicFlowID: "public"}
	for _, draft := range []bool{false, true} {
		grant, err := preparePersonalZaloDirectGrant(ctx, cfg, linked, identity, flow, "s", settings, agentstest.Plan(""), draft)
		if err != nil || grant.erpPermissions == nil {
			t.Fatalf("draft=%t: grant %+v err %v", draft, grant, err)
		}
		if allowed, _, _ := grant.erpPermissions.IsResourceAllowed("orders"); !allowed {
			t.Errorf("draft=%t: orders not allowed", draft)
		}
		if allowed, _, _ := grant.erpPermissions.IsResourceAllowed("debt"); allowed {
			t.Errorf("draft=%t: debt allowed in a group chat", draft)
		}
		if got := strings.HasPrefix(grant.turnID, internbotERPReadPrefix); got != draft {
			t.Errorf("draft=%t: turn %q", draft, grant.turnID)
		}
	}

	for _, groupID := range []string{"5002", "5003", "5004", "5999"} {
		identity, staff, err := personalZaloInternbotIdentity(ctx, channel, groupReq(groupID))
		if err != nil || staff || identity.AgentType != "" || identity.CRMGroupID != "" {
			t.Errorf("group %s: identity=%+v staff=%t err=%v, want an unverified sender", groupID, identity, staff, err)
		}
	}

	// A group turn's identity is the access it arrived under (a delivery
	// binds the access its signed hash proves): the group is not read again
	// to decide who the sender is, so a relink after that read cannot mix two
	// reads in one decision. Live checks compare the group with it instead.
	if err := database.Model(&models.CRMGroup{}).Where("id = ?", "grp-linked").Update("zalo_group_id", "5998").Error; err != nil {
		t.Fatal(err)
	}
	if again, staff, err := personalZaloInternbotIdentity(ctx, channel, linked); err != nil || staff || !reflect.DeepEqual(again, identity) {
		t.Errorf("Internbot identity after relink = %+v staff=%t err=%v, want the arrival identity %+v", again, staff, err, identity)
	}
	if order, err := personalZaloOrderIdentity(ctx, channel, linked); err != nil || !reflect.DeepEqual(order, identity) {
		t.Errorf("order identity after relink = %+v err=%v, want the arrival identity %+v", order, err, identity)
	}
	if allowed, err := personalZaloGroupAccessForSideEffect(ctx, channel, linked); err != nil || allowed {
		t.Errorf("side effect after relink allowed=%t err=%v, want refused", allowed, err)
	}
	if err := database.Model(&models.CRMGroup{}).Where("id = ?", "grp-linked").Update("zalo_group_id", "5001").Error; err != nil {
		t.Fatal(err)
	}
	unbound := linked
	unbound.groupAccess = nil
	if _, _, err := personalZaloInternbotIdentity(ctx, channel, unbound); !errors.Is(err, errPersonalZaloGroupAccessUnbound) {
		t.Errorf("Internbot identity without arrival access: err=%v", err)
	}
	if _, err := personalZaloOrderIdentity(ctx, channel, unbound); !errors.Is(err, errPersonalZaloGroupAccessUnbound) {
		t.Errorf("order identity without arrival access: err=%v", err)
	}

	// A token signed for the linked group stops matching once the group is
	// archived: delivery authorization resolves the permissions again.
	if err := database.Delete(&models.CRMGroup{}, "id = ?", "grp-linked").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePersonalZaloIdentityPermissions(ctx, linked, identity); err == nil {
		t.Error("archived CRM group still resolves permissions")
	}
}
