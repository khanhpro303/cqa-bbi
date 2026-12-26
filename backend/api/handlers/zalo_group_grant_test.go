package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// An unlinked member of a customer group reports as the group's customer on
// every surface: the case is the group's, under the group's code, and the
// tool answers with the group's case like in a 1:1 chat. The grant still
// follows the live group: approval and classification are rechecked.
func TestZaloGroupComplaintFromUnlinkedMemberMySQL(t *testing.T) {
	tx := facebookOAuthTestDatabase(t)
	if err := tx.AutoMigrate(&models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupEmployee{}, &models.CRMGroupCustomer{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{}, &models.ERPAuditLog{}, &models.AIAgent{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	tenant := pkg.NewUUID()
	createFacebookOAuthTenant(t, tx, tenant)
	if err := agentswitch.Set(tx, tenant, true); err != nil {
		t.Fatal(err)
	}
	// The answering agent reads its guides on demand: the first call of
	// search_knowledge in a turn carries this one.
	const knowledgeGuide = "GUIDE-FOR-KNOWLEDGE-CALLS"
	agentTools := []string{"search_knowledge", "complaint_record", agents.ToolReadAgentPlaybook}
	agentID := pkg.NewUUID()
	if err := tx.Create(&models.AIAgent{ID: agentID, TenantID: tenant, Key: "public", Name: "public", Audience: agents.AudienceCustomer,
		Runtime: agents.RuntimeLangflow, Tools: `["search_knowledge","complaint_record","read_agent_playbook"]`, KnowledgeTags: "[]",
		Options:  `{"playbooks":{"kien-thuc":{"description":"Kiến thức","content":"` + knowledgeGuide + `","tools":["search_knowledge"],"tools_source":"manual"}}}`,
		IsActive: true, CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	original := recordComplaint
	t.Cleanup(func() { recordComplaint = original })
	// The agent's own tenant token, as the bot calls the tools on both surfaces.
	token := "group-complaint-" + tenant
	if err := tx.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_agent_erp_token_public", ValuePlain: token}).Error; err != nil {
		t.Fatal(err)
	}
	var failGrant atomic.Bool
	const failGrantName = "test:fail-live-group-grant-read"
	if err := tx.Callback().Query().Before("gorm:query").Register(failGrantName, func(q *gorm.DB) {
		if failGrant.Load() && q.Statement.Table == "crm_groups" {
			q.AddError(errors.New("injected CRM group read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Callback().Query().Remove(failGrantName) })
	for _, kind := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(kind, func(t *testing.T) {
			ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: kind, ExternalID: "123", Name: "test", IsActive: true, AutoReplyEnabled: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("test"), Metadata: `{"complaint_cases":true,"personal_zalo_group_reply_enabled":true}`}
			group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, ZaloGroupID: "222", Name: "Shop A", CustomerCode: "S001"}
			approval := models.PersonalZaloThreadApproval{ChannelID: ch.ID, AccountExternalID: ch.ExternalID, ThreadType: "group", ThreadID: group.ZaloGroupID, Status: "approved", Present: true, FirstSeenAt: time.Now()}
			for _, row := range []any{&ch, &group, &approval} {
				if err := tx.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			p := engine.GroupPermissionContext{TenantID: tenant, ChannelID: ch.ID, ZaloGroupID: group.ZaloGroupID, GroupChat: true, PersonalZalo: kind == "personal_zalo_import", ZaloUserID: "456", AgentType: "public", AgentKey: "public", AgentGuideID: agentID, AgentTools: agentTools, Complaints: true, TurnID: "turn", ComplaintTurnID: "turn", Retry: true,
				ComplaintCRMGroupID: group.ID, ComplaintCustomerCode: "S001"}
			sign, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			recordComplaint = func(ctx context.Context, r customercases.Report) (customercases.Outcome, error) {
				calls++
				if r.SubjectType != "group" || r.SubjectID != group.ZaloGroupID || r.CustomerCode != "S001" ||
					r.CustomerName != group.Name || r.ZaloUserID != p.ZaloUserID || r.TurnID != "turn" {
					t.Fatalf("group report: %+v", r)
				}
				return customercases.Outcome{Action: customercases.ActionFollowup, StaffNotified: true,
					Case: models.CustomerCase{TenantID: tenant, Title: "Hàng lỗi", CustomerUpdate: "Thứ 5 giao kính mới"}}, nil
			}
			handler := ERPMCPHandler()
			call := func(name string) string {
				req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":{"title":"Hàng lỗi","detail":"Vỡ kính","customer_code":"S999"}}}`))
				req.Header.Set("X-Agent-Token", token)
				req.Header.Set("X-Permission-Token", sign)
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				return res.Body.String()
			}
			for _, tool := range []string{"lookup_order", "lookup_debt", "order_cart_checkout", "internal_work_commit"} {
				if out := call(tool); !strings.Contains(out, "tool_not_allowed") {
					t.Fatalf("%s: %s", tool, out)
				}
			}
			if out := call("complaint_record"); calls != 1 || !strings.Contains(out, "Thứ 5 giao kính mới") || !strings.Contains(out, "followup") {
				t.Fatalf("group receipt: %s", out)
			}
			// A database error reading the live grant answers "not available
			// yet" for every tool of the turn, never forbidden_token, and
			// that error alone: no guide rides on a tool the turn could not use.
			failGrant.Store(true)
			for _, tool := range []string{"complaint_record", "search_knowledge"} {
				if out := call(tool); calls != 1 || !strings.Contains(out, "tool_unavailable") || strings.Contains(out, "forbidden_token") ||
					strings.Contains(out, "huong_dan_nghiep_vu") {
					t.Fatalf("%s with a failed grant read: %s", tool, out)
				}
			}
			failGrant.Store(false)
			// The guide was not spent: the turn's first usable call carries it.
			if out := call("search_knowledge"); !strings.Contains(out, knowledgeGuide) {
				t.Fatalf("search_knowledge once the grant reads again: %s", out)
			}
			// The turn was answered for S001. Once S002 is the primary, the
			// complaint files nothing, even though S001 stays as a secondary
			// code and ERP reads under it still pass.
			now := time.Now()
			codes := []models.CRMGroupCustomerCode{
				{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, CustomerCode: "S002", IsPrimary: true, CreatedAt: now, UpdatedAt: now},
				{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, CustomerCode: "S001", CreatedAt: now, UpdatedAt: now},
			}
			if err := tx.Create(&codes).Error; err != nil {
				t.Fatal(err)
			}
			if out := call("complaint_record"); calls != 1 || !strings.Contains(out, zaloGroupComplaintAccessChanged) {
				t.Fatalf("new primary: %s", out)
			}
			if err := tx.Where("group_id = ?", group.ID).Delete(&models.CRMGroupCustomerCode{}).Error; err != nil {
				t.Fatal(err)
			}
			// A turn signed under a code the group has since dropped files
			// nothing, on either surface.
			if err := tx.Model(&group).Update("customer_code", "S002").Error; err != nil {
				t.Fatal(err)
			}
			if out := call("complaint_record"); calls != 1 || !strings.Contains(out, "forbidden_token") {
				t.Fatalf("relinked group: %s", out)
			}
			if err := tx.Model(&group).Update("customer_code", "S001").Error; err != nil {
				t.Fatal(err)
			}
			if p.PersonalZalo {
				if err := tx.Model(&approval).Update("present", false).Error; err != nil {
					t.Fatal(err)
				}
				if out := call("complaint_record"); calls != 1 || !strings.Contains(out, "forbidden_token") {
					t.Fatalf("revoked approval: %s", out)
				}
				if err := tx.Model(&approval).Update("present", true).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := tx.Model(&group).Updates(map[string]any{"customer_code": "", "bot_internal": true}).Error; err != nil {
				t.Fatal(err)
			}
			if out := call("complaint_record"); calls != 1 || !strings.Contains(out, "forbidden_token") {
				t.Fatalf("stale grant: %s", out)
			}
		})
	}
}

func TestLiveZaloGroupGrantRechecksERPResourceAndCatalogScopeMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.CRMGroupCustomer{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.ZaloCustomerCode{},
		&models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{}, &models.ERPEndpoint{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	for index, kind := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(kind, func(t *testing.T) {
			tenantID := pkg.NewUUID()
			createFacebookOAuthTenant(t, database, tenantID)
			if err := agentswitch.Set(database, tenantID, true); err != nil {
				t.Fatal(err)
			}
			accountID := fmt.Sprintf("123%d", index)
			senderID := fmt.Sprintf("456%d", index)
			channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenantID, ChannelType: kind, ExternalID: accountID,
				Name: kind, IsActive: true, AutoReplyEnabled: true, PersonalZaloAutoReplyEnabled: true,
				CredentialsEncrypted: []byte("test"), Metadata: `{"personal_zalo_group_reply_enabled":true}`}
			group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channel.ID,
				ZaloGroupID: fmt.Sprintf("789%d", index), Name: "Khách", CustomerCode: "S001"}
			customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenantID, ZaloUserID: senderID,
				Status: "approved", Name: "Customer", CustomerCode: "S001"}
			endpoint := models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: tenantID, GroupID: group.ID,
				Resource: "products", IsEnabled: true, ScopeType: "own", ProductGroups: "Giày, Túi", Brands: "LS2"}
			for _, row := range []any{&channel, &group, &customer, &endpoint,
				&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenantID, GroupID: group.ID, CustomerCode: "S001", IsPrimary: true},
				&models.ZaloCustomerCode{ID: pkg.NewUUID(), TenantID: tenantID, ZaloCustomerID: customer.ID, CustomerCode: "S001", IsPrimary: true},
				&models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID}} {
				if err := database.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			// GORM inserts the database default (all brands) for a zero bool.
			if err := database.Model(&endpoint).Update("all_brands", false).Error; err != nil {
				t.Fatal(err)
			}
			if kind == "personal_zalo_import" {
				now := time.Now()
				for _, row := range []any{
					&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channel.ID,
						AccountExternalID: accountID, SenderID: &senderID, Kind: "customer", TargetID: customer.ID,
						VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)},
					&models.PersonalZaloThreadApproval{ChannelID: channel.ID, AccountExternalID: accountID, ThreadType: "group",
						ThreadID: group.ZaloGroupID, Status: "approved", Present: true, FirstSeenAt: now},
				} {
					if err := database.Create(row).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			permission := engine.GroupPermissionContext{TenantID: tenantID, ChannelID: channel.ID, ZaloGroupID: group.ZaloGroupID,
				GroupChat: true, PersonalZalo: kind == "personal_zalo_import", ZaloUserID: senderID, AgentType: "public",
				CustomerCode: "S001", CustomerCodes: []string{"S001"}, Groups: []engine.GroupPermission{{GroupID: group.ID,
					Resources: []engine.ResourcePermission{{Resource: "products", IsEnabled: true, ScopeType: "own",
						ProductGroups: []string{"túi", "giày"}, Brands: []string{"ls2"}}}}}}
			if _, ok, err := liveZaloGroupGrant(t.Context(), &permission, false); err != nil || !ok {
				latest, channelOK, channelErr := engine.CurrentZaloGroupChannel(t.Context(), channel, group.ZaloGroupID)
				access, accessErr := engine.ResolveZaloGroupAccess(t.Context(), latest, group.ZaloGroupID, senderID)
				current, currentErr := engine.ResolveCRMGroupERPPermissions(t.Context(), tenantID, group.ID)
				granted, grantErr := engine.CurrentZaloGroupERPGrant(t.Context(), &permission, group.ID)
				t.Fatalf("unchanged current group ERP grant was denied: err=%v channel=%v/%v access=%+v accessErr=%v current=%+v currentErr=%v resource=%v/%v",
					err, channelOK, channelErr, access, accessErr, current, currentErr, granted, grantErr)
			}
			// Whoever is not staff writes as the group's customer: a sender
			// with no verified link or CRM membership gets the same grant.
			unverified := permission
			unverified.ZaloUserID = "unverified-" + senderID
			if _, ok, err := liveZaloGroupGrant(t.Context(), &unverified, false); err != nil || !ok {
				t.Fatal("an unverified group member lost the group's grant")
			}
			if err := database.Model(&endpoint).Update("product_groups", "Mũ").Error; err != nil {
				t.Fatal(err)
			}
			if _, ok, err := liveZaloGroupGrant(t.Context(), &permission, false); err != nil || ok {
				t.Fatal("stale product-group filter remained authorized")
			}
			if err := database.Model(&endpoint).Updates(map[string]any{"product_groups": "Giày, Túi", "brands": "Khác"}).Error; err != nil {
				t.Fatal(err)
			}
			if _, ok, err := liveZaloGroupGrant(t.Context(), &permission, false); err != nil || ok {
				t.Fatal("stale brand filter remained authorized")
			}
			if err := database.Model(&endpoint).Updates(map[string]any{"brands": "LS2", "is_enabled": false}).Error; err != nil {
				t.Fatal(err)
			}
			if _, ok, err := liveZaloGroupGrant(t.Context(), &permission, false); err != nil || ok {
				t.Fatal("disabled ERP resource remained authorized")
			}
			if err := database.Model(&endpoint).Update("is_enabled", true).Error; err != nil {
				t.Fatal(err)
			}
			if _, ok, err := liveZaloGroupGrant(t.Context(), &permission, false); err != nil || !ok {
				t.Fatal("restored grant was denied")
			}
			if kind == "personal_zalo_import" {
				if err := database.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ? AND thread_id = ?", channel.ID, group.ZaloGroupID).
					Update("present", false).Error; err != nil {
					t.Fatal(err)
				}
				if _, ok, err := liveZaloGroupGrant(t.Context(), &permission, false); err != nil || ok {
					t.Fatal("grant survived a revoked group approval")
				}
				if err := database.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ? AND thread_id = ?", channel.ID, group.ZaloGroupID).
					Update("present", true).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := database.Model(&group).Updates(map[string]any{"customer_code": "", "bot_internal": true}).Error; err != nil {
				t.Fatal(err)
			}
			if err := database.Where("group_id = ?", group.ID).Delete(&models.CRMGroupCustomerCode{}).Error; err != nil {
				t.Fatal(err)
			}
			if _, ok, err := liveZaloGroupGrant(t.Context(), &permission, false); err != nil || ok {
				t.Fatal("grant survived the group becoming internal")
			}
		})
	}
}

// Provide the current Internbot channel and verified group member for ERP previews.
func installPersonalGroupGrantFixture(t *testing.T, channelID, groupID string, codes []string) {
	t.Helper()
	err := db.DB.Callback().Query().After("fixture:warehouse").Register("fixture:personal-group", func(q *gorm.DB) {
		switch row := q.Statement.Dest.(type) {
		case *models.Channel:
			*row = models.Channel{ID: channelID, TenantID: stockFixtureTenant, ChannelType: "personal_zalo_import", ExternalID: "account", IsActive: true, Metadata: `{"chatbot_mode":"internbot","internbot_enabled":true}`}
		case *[]models.AppSetting:
			if containsFixtureVar(q.Statement.Vars, "chatbot_active") {
				*row = nil
			}
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{{ID: groupID, CustomerCode: codes[0]}}
		case *models.CRMGroup:
			*row = models.CRMGroup{ID: groupID, CustomerCode: codes[0]}
			q.RowsAffected = 1
		case *[]models.ERPEndpoint:
			*row = []models.ERPEndpoint{{Resource: "orders", IsEnabled: true, ScopeType: "own"}, {Resource: resourceOrderUpdate, IsEnabled: true, ScopeType: "own"}}
		case *[]models.PersonalZaloIdentityLink:
			*row = []models.PersonalZaloIdentityLink{{Kind: "customer", TargetID: "customer"}}
		case *[]string:
			switch q.Statement.Table {
			case "zalo_customers":
				*row = []string{"customer"}
			case "crm_group_customer_codes", "zalo_customer_codes":
				*row = codes
			}
		case *int64:
			switch q.Statement.Table {
			case "personal_zalo_thread_approvals", "crm_group_customers":
				*row, q.RowsAffected = 1, 1
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
