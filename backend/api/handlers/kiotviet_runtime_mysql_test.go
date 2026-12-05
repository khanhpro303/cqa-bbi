package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/kiotviet"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestKiotVietSignedCustomerScopeMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	key := stockFixtureSigningKey
	t.Setenv("JWT_SECRET", key)
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "fixture")
	previousDB := db.DB
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousReconcile := callKiotVietReconcile
	t.Cleanup(func() {
		db.DB = previousDB
		callKiotVietReconcile = previousReconcile
		_ = sqlDB.Close()
	})
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}

	tenantID, customerID, oaID, personalID, linkID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	secret, err := pkg.Encrypt([]byte("kiotviet-fixture-secret"), key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sender, privateSender := "oa-customer", "1234567890"
	for _, fixture := range []any{
		&models.Tenant{ID: tenantID, Name: "Fixture", Slug: tenantID, Settings: "{}"},
		&models.KiotVietConnection{TenantID: tenantID, Retailer: "fixture-shop", RetailerID: 42,
			ClientID: "client", ClientSecretEncrypted: secret, Revision: pkg.NewUUID(), VerifiedAt: now},
		&models.ZaloCustomer{ID: customerID, TenantID: tenantID, Name: "Fixture", ZaloUserID: sender, Status: "approved",
			NeedsManagement: true, KiotVietBranchID: 701, KiotVietBranchRetailerID: 42, KiotVietBranchCode: "CN701"},
		&models.Channel{ID: oaID, TenantID: tenantID, Name: "OA fixture", ChannelType: "zalo_oa", ExternalID: "oa",
			CredentialsEncrypted: []byte("fixture"), Metadata: "{}"},
		&models.Channel{ID: personalID, TenantID: tenantID, Name: "Personal fixture", ChannelType: "personal_zalo_import",
			ExternalID: "1230000000", PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"},
		&models.PersonalZaloIdentityLink{ID: linkID, TenantID: tenantID, ChannelID: personalID, AccountExternalID: "1230000000",
			TargetID: customerID, Kind: "customer", SenderID: &privateSender, ExpiresAt: now, VerifiedAt: &now},
	} {
		if err := db.DB.Create(fixture).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Delete(&models.PersonalZaloIdentityLink{}, "id = ?", linkID)
		db.DB.Delete(&models.Channel{}, "id IN ?", []string{oaID, personalID})
		db.DB.Delete(&models.ZaloCustomer{}, "id = ?", customerID)
		db.DB.Delete(&models.Tenant{}, "id = ?", tenantID)
	})

	calls := 0
	revokeDuringLookup := false
	reassignDuringLookup := false
	callKiotVietReconcile = func(ctx context.Context, credentials kiotviet.Credentials, id int64, input kiotviet.ReconcileInput) (kiotviet.Summary, error) {
		calls++
		if id != 701 || credentials.RetailerID != 42 || credentials.ClientSecret != "kiotviet-fixture-secret" || input.InvoiceCode != "HD701" {
			t.Fatalf("incorrect upstream scoping: branch=%d retailer=%d input=%+v", id, credentials.RetailerID, input)
		}
		if revokeDuringLookup {
			if err := db.DB.WithContext(ctx).Model(&models.ZaloCustomer{}).Where("id = ?", customerID).Update("needs_management", false).Error; err != nil {
				t.Fatal(err)
			}
		}
		if reassignDuringLookup {
			if err := db.DB.WithContext(ctx).Model(&models.ZaloCustomer{}).Where("id = ?", customerID).Update("kiotviet_branch_id", 702).Error; err != nil {
				t.Fatal(err)
			}
		}
		return kiotviet.Summary{Invoices: []kiotviet.Invoice{{Code: "HD701"}}}, nil
	}
	agentToken, err := engine.SignKnowledgePreviewToken(key, tenantID, agents.TierPublic)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	sign := func(scope engine.GroupPermissionContext) string {
		t.Helper()
		token, err := engine.SignPermissionToken(scope, key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	request := func(permission, body string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenantID, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", agentToken)
		req.Header.Set("X-Permission-Token", permission)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP status=%d body=%s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"reconcile_kiotviet_invoices","arguments":{"invoice_code":"HD701"}}}`
	scope := engine.GroupPermissionContext{TenantID: tenantID, AgentType: agents.TierPublic, ChannelID: oaID, ZaloUserID: sender,
		VerifiedZaloCustomerID: customerID, AgentKey: "orders", AgentTools: []string{agents.ToolReconcileKiotVietInvoices}}
	oa := sign(scope)
	if got := request(oa, list); !strings.Contains(got, agents.ToolReconcileKiotVietInvoices) {
		t.Fatalf("authorized tool missing: %s", got)
	}
	for name, mutate := range map[string]func(*engine.GroupPermissionContext){
		"group":        func(p *engine.GroupPermissionContext) { p.ZaloGroupID = "group" },
		"other sender": func(p *engine.GroupPermissionContext) { p.ZaloUserID = "another-sender" },
		"other tenant": func(p *engine.GroupPermissionContext) { p.TenantID = pkg.NewUUID() },
		"generic guest": func(p *engine.GroupPermissionContext) {
			p.VerifiedZaloCustomerID = ""
		},
		"no tool grant": func(p *engine.GroupPermissionContext) { p.AgentTools = nil },
		"dry run":       func(p *engine.GroupPermissionContext) { p.DryRun = true },
	} {
		t.Run(name, func(t *testing.T) {
			denied := scope
			mutate(&denied)
			if got := request(sign(denied), list); strings.Contains(got, agents.ToolReconcileKiotVietInvoices) {
				t.Fatalf("tool visible for unauthorized turn: %s", got)
			}
			if got := request(sign(denied), call); !strings.Contains(got, `"isError":true`) {
				t.Fatalf("unauthorized lookup accepted: %s", got)
			}
		})
	}
	if got := request("", call); !strings.Contains(got, "forbidden_scope") || calls != 0 {
		t.Fatalf("unsigned request reached upstream: %s, calls=%d", got, calls)
	}
	if got := request(oa, call); !strings.Contains(got, "HD701") || calls != 1 {
		t.Fatalf("authorized OA lookup failed: %s, calls=%d", got, calls)
	}

	personalScope := scope
	personalScope.ChannelID, personalScope.ZaloUserID, personalScope.PersonalZalo = personalID, privateSender, true
	personal := sign(personalScope)
	if got := request(personal, call); !strings.Contains(got, "HD701") || calls != 2 {
		t.Fatalf("verified personal Zalo lookup failed: %s, calls=%d", got, calls)
	}
	if err := db.DB.Delete(&models.PersonalZaloIdentityLink{}, "id = ?", linkID).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(personal, call); !strings.Contains(got, "forbidden_scope") || calls != 2 {
		t.Fatalf("revoked personal Zalo link reached upstream: %s, calls=%d", got, calls)
	}

	revokeDuringLookup = true
	if got := request(oa, call); !strings.Contains(got, "forbidden_scope") || strings.Contains(got, "HD701") || calls != 3 {
		t.Fatalf("revocation during lookup returned data: %s, calls=%d", got, calls)
	}
	if got := request(oa, call); !strings.Contains(got, "forbidden_scope") || calls != 3 {
		t.Fatalf("unmanaged customer reached upstream: %s, calls=%d", got, calls)
	}
	revokeDuringLookup = false
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenantID, Name: "Managed fixture", ChannelID: oaID, NeedsManagementExplicit: true}
	if err := db.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	membership := models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customerID}
	t.Cleanup(func() {
		db.DB.Delete(&membership)
		db.DB.Unscoped().Delete(&group)
	})
	if err := db.DB.Create(&membership).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(oa, call); !strings.Contains(got, "HD701") || calls != 4 {
		t.Fatalf("inherited label did not permit the verified customer: %s, calls=%d", got, calls)
	}
	if err := db.DB.Model(&group).Update("needs_management", false).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(oa, call); !strings.Contains(got, "forbidden_scope") || calls != 4 {
		t.Fatalf("removed group designation did not revoke access: %s, calls=%d", got, calls)
	}
	if err := db.DB.Model(&models.ZaloCustomer{}).Where("id = ?", customerID).
		Updates(map[string]any{"needs_management": true, "kiotviet_branch_id": 0, "kiotviet_customer_id": 701}).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(oa, list); strings.Contains(got, agents.ToolReconcileKiotVietInvoices) {
		t.Fatalf("legacy customer link exposed the branch tool: %s", got)
	}
	if got := request(oa, call); !strings.Contains(got, "forbidden_scope") || calls != 4 {
		t.Fatalf("legacy customer ID granted branch access: %s, calls=%d", got, calls)
	}
	if err := db.DB.Model(&models.ZaloCustomer{}).Where("id = ?", customerID).Update("kiotviet_branch_id", 701).Error; err != nil {
		t.Fatal(err)
	}
	duplicate := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenantID, Name: "Duplicate branch fixture",
		Status: "pending_approval", KiotVietBranchID: 701, KiotVietBranchRetailerID: 42}
	if err := db.DB.Create(&duplicate).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Delete(&duplicate) })
	if got := request(oa, call); !strings.Contains(got, "forbidden_scope") || calls != 4 {
		t.Fatalf("ambiguous branch assignment reached upstream: %s, calls=%d", got, calls)
	}
	if err := db.DB.Delete(&duplicate).Error; err != nil {
		t.Fatal(err)
	}
	reassignDuringLookup = true
	if got := request(oa, call); !strings.Contains(got, "forbidden_scope") || strings.Contains(got, "HD701") || calls != 5 {
		t.Fatalf("branch reassignment during lookup returned old data: %s, calls=%d", got, calls)
	}
}
