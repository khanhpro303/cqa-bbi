package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestZaloGroupGrantMySQL(t *testing.T) {
	tx := facebookOAuthTestDatabase(t)
	if err := tx.AutoMigrate(&models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupEmployee{}, &models.CRMGroupCustomer{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{}, &models.ERPAuditLog{}); err != nil {
		t.Fatal(err)
	}
	tenant := pkg.NewUUID()
	createFacebookOAuthTenant(t, tx, tenant)
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	original := recordComplaint
	t.Cleanup(func() { recordComplaint = original })
	for _, kind := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(kind, func(t *testing.T) {
			ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: kind, ExternalID: "123", Name: "test", IsActive: true, AutoReplyEnabled: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("test"), Metadata: `{"complaint_cases":true,"personal_zalo_group_reply_enabled":true}`}
			group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, ZaloGroupID: "222", Name: "test", CustomerCode: "S001"}
			approval := models.PersonalZaloThreadApproval{ChannelID: ch.ID, AccountExternalID: ch.ExternalID, ThreadType: "group", ThreadID: group.ZaloGroupID, Status: "approved", Present: true, FirstSeenAt: time.Now()}
			for _, row := range []any{&ch, &group, &approval} {
				if err := tx.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			p := engine.GroupPermissionContext{TenantID: tenant, ChannelID: ch.ID, ZaloGroupID: group.ZaloGroupID, GroupChat: true, GroupGuest: true, PersonalZalo: kind == "personal_zalo_import", ZaloUserID: "456", AgentType: "public", AgentKey: "public", AgentTools: []string{"search_knowledge", "complaint_record"}, Complaints: true, TurnID: "turn", ComplaintTurnID: "turn", Retry: true}
			sign, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
			if err != nil {
				t.Fatal(err)
			}
			token, err := engine.SignKnowledgePreviewToken(stockFixtureSigningKey, tenant, "public")
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			recordComplaint = func(ctx context.Context, r customercases.Report) (customercases.Outcome, error) {
				calls++
				if r.SubjectType != "user" || !r.SubjectOnly || r.SubjectID != p.ZaloUserID || r.CustomerCode != "" || r.ZaloGroupID != p.ZaloGroupID || r.TurnID != "turn" {
					t.Fatalf("guest report: %+v", r)
				}
				return customercases.Outcome{Case: models.CustomerCase{CustomerUpdate: "private note"}}, nil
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
			if out := call("complaint_record"); calls != 1 || strings.Contains(out, "private note") || !strings.Contains(out, "recorded") {
				t.Fatalf("guest receipt: %s", out)
			}
			if p.PersonalZalo {
				if err := tx.Model(&approval).Update("present", false).Error; err != nil {
					t.Fatal(err)
				}
				if out := call("complaint_record"); calls != 1 || !strings.Contains(out, "forbidden_token") {
					t.Fatalf("revoked approval: %s", out)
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
