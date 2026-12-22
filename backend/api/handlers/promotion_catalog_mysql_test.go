package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/promotions"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestWebDealerPromotionCatalogAndCustomerLookupMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := database.AutoMigrate(&models.Tenant{}, &models.Channel{}, &models.ZaloWhitelist{},
		&models.PersonalZaloIdentityLink{}, &models.ZaloCustomer{}, &models.ZaloCustomerCode{}, &models.CRMGroup{},
		&models.CRMGroupCustomer{}, &models.AppSetting{}, &models.ERPEndpoint{}, &models.WebDealerPromotionSync{}); err != nil {
		t.Fatal(err)
	}
	previousDB, previousWebDealer := db.DB, webDealerPromotionService
	db.DB = database
	tenantID, groupID := uuid.NewString(), uuid.NewString()
	t.Cleanup(func() {
		if err := database.Where("group_id = ?", groupID).Delete(&models.CRMGroupCustomer{}).Error; err != nil {
			t.Error(err)
		}
		for _, model := range []any{&models.PersonalZaloIdentityLink{}, &models.ZaloCustomerCode{}, &models.ZaloCustomer{},
			&models.CRMGroup{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.ERPEndpoint{}, &models.AppSetting{}, &models.WebDealerPromotionSync{}} {
			if err := database.Unscoped().Where("tenant_id = ?", tenantID).Delete(model).Error; err != nil {
				t.Error(err)
			}
		}
		if err := database.Delete(&models.Tenant{}, "id = ?", tenantID).Error; err != nil {
			t.Error(err)
		}
		db.DB, webDealerPromotionService = previousDB, previousWebDealer
	})
	create := func(record any) {
		t.Helper()
		if err := database.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	create(&models.Tenant{ID: tenantID, Name: "Catalog fixture", Slug: "promo-" + tenantID[:8], Settings: "{}"})
	create(&models.ERPEndpoint{ID: uuid.NewString(), TenantID: tenantID, GroupID: groupID,
		Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true})
	oaChannel := models.Channel{ID: uuid.NewString(), TenantID: tenantID, ChannelType: "zalo_oa", ExternalID: "1000",
		Name: "OA fixture", CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	personalChannel := models.Channel{ID: uuid.NewString(), TenantID: tenantID, ChannelType: "personal_zalo_import", ExternalID: "2000",
		Name: "Personal fixture", CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	create(&oaChannel)
	create(&personalChannel)
	create(&models.CRMGroup{ID: groupID, TenantID: tenantID, ChannelID: oaChannel.ID, Name: "Fixture customers"})
	staff := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenantID, ChannelID: oaChannel.ID, Status: "active", ZaloUserID: "3000"}
	create(&staff)
	linkedSender := "4000"
	create(&models.PersonalZaloIdentityLink{ID: uuid.NewString(), TenantID: tenantID, ChannelID: personalChannel.ID,
		AccountExternalID: personalChannel.ExternalID, Kind: personalZaloStaffIdentity, TargetID: staff.ID,
		SenderID: &linkedSender, VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)})
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	for key, value := range map[string]string{
		"erp_integration_active": "true", "ai_agent_erp_token_public": "promo-public-fixture", "ai_agent_erp_token": "promo-private-fixture",
	} {
		create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: key, ValuePlain: value})
	}
	program := promotions.Program{SourceStatus: "active", Scope: "invoice", PromotionType: "invoice_discount",
		StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
		Conditions: []promotions.Condition{{MinInvoiceAmount: 500000, DiscountType: "percent", DiscountValue: 5}}}
	all := program
	all.ProgramCode, all.ProgramName = "ALL-DEALERS", "Khuyến mãi chung"
	all.Audience = &promotions.Approval{AllCustomers: true}
	restricted := program
	restricted.ProgramCode, restricted.ProgramName = "ONLY-SOME", "Khuyến mãi theo đối tượng"
	restricted.Audience = &promotions.Approval{CustomerCodes: []string{"S052"}}
	future, expired := all, all
	future.ProgramCode, future.StartsAt, future.EndsAt = "FUTURE", now.Add(time.Hour), now.Add(2*time.Hour)
	expired.ProgramCode, expired.StartsAt, expired.EndsAt = "EXPIRED", now.Add(-2*time.Hour), now.Add(-time.Hour)
	programs := []promotions.Program{all, restricted}
	for i := 1; i <= 19; i++ {
		extra := all
		extra.ProgramCode = fmt.Sprintf("EXTRA-%02d", i)
		programs = append(programs, extra)
	}
	programs = append(programs, future, expired)
	snapshot, err := json.Marshal(programs)
	if err != nil {
		t.Fatal(err)
	}
	create(&models.WebDealerPromotionSync{TenantID: tenantID, ApprovalsJSON: "[]", SnapshotJSON: string(snapshot), LastSuccessAt: &now})
	SetWebDealerPromotionService(promotions.NewWebDealer(database, promotionFixtureSource(func(context.Context, []string) ([]promotions.Program, error) {
		return nil, fmt.Errorf("catalog read should use the synced snapshot")
	}), tenantID))

	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	type response struct {
		State, Error, Source string
		CustomerCode         string `json:"customer_code"`
		NextOffset           int    `json:"next_offset"`
		StaffCatalog         string `json:"staff_catalog"`
		Total                int
		Programs             []struct {
			Code         string `json:"program_code"`
			AllCustomers bool   `json:"all_customers"`
			Conditions   []promotions.Condition
		}
	}
	call := func(p engine.GroupPermissionContext, args string) (response, string) {
		t.Helper()
		token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenantID, strings.NewReader(fmt.Sprintf(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_b2b_promotions","arguments":%s}}`, args)))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Permission-Token", token)
		agentToken := "promo-public-fixture"
		if p.AgentType == agents.TierPrivate {
			agentToken = "promo-private-fixture"
		}
		request.Header.Set("X-Agent-Token", agentToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, request)
		var envelope struct {
			Result struct{ Content []struct{ Text string } }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); rec.Code != http.StatusOK || err != nil || len(envelope.Result.Content) != 1 {
			t.Fatalf("invalid MCP response: HTTP %d %s", rec.Code, rec.Body)
		}
		body := envelope.Result.Content[0].Text
		var result response
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatalf("decode promotion result %s: %v", body, err)
		}
		return result, body
	}
	oa := engine.GroupPermissionContext{TenantID: tenantID, AgentType: agents.TierPrivate, ChannelID: oaChannel.ID,
		ZaloUserID: staff.ZaloUserID, WebDealerPromotionOAStaffID: staff.ID}
	personalRequest := personalZaloChatbotRequest{TenantID: tenantID, ChannelID: personalChannel.ID,
		AccountExternalID: personalChannel.ExternalID, SenderID: linkedSender, ThreadID: linkedSender, ThreadType: personalZaloThreadUser}
	directGrant := func(req personalZaloChatbotRequest, tier string, draft bool) engine.GroupPermissionContext {
		t.Helper()
		identity, err := personalZaloOrderIdentity(t.Context(), personalChannel, req)
		if err != nil || identity.AgentType != tier {
			t.Fatalf("resolve linked Personal Zalo identity: %v, %v", identity, err)
		}
		settings := map[string]models.AppSetting{
			"erp_integration_active":    {ValuePlain: "true"},
			"ai_agent_erp_token":        {ValuePlain: "promo-private-fixture"},
			"ai_agent_erp_token_public": {ValuePlain: "promo-public-fixture"},
		}
		flow := engine.LangflowConfig{APIURL: "http://127.0.0.1", FlowID: "private", PublicFlowID: "public"}
		grant, err := preparePersonalZaloDirectGrant(t.Context(), &config.Config{EncryptionKey: stockFixtureSigningKey},
			req, identity, flow, "fixture", settings, agentstest.Plan(""), draft)
		if err != nil || grant.erpPermissions == nil {
			t.Fatalf("prepare linked Personal Zalo ERP grant: %v", err)
		}
		p := *grant.erpPermissions
		// Internbot also signs Simulate when complaint drafts are enabled.
		p.Simulate = draft
		return p
	}
	personal := directGrant(personalRequest, agents.TierPrivate, false)
	internbot := directGrant(personalRequest, agents.TierPrivate, true)
	customer := engine.GroupPermissionContext{TenantID: tenantID, AgentType: agents.TierPublic, ChannelID: oaChannel.ID,
		ZaloUserID: "5000", CustomerCodes: []string{"S052"}, Groups: []engine.GroupPermission{{Resources: []engine.ResourcePermission{
			{Resource: "products", ScopeType: "own", IsEnabled: true, AllBrands: true},
		}}}}
	const list = `{"source":"web_dealer","list_current":true}`
	const byDealer = `{"source":"web_dealer","search":"ONLY-SOME"}`
	for name, p := range map[string]engine.GroupPermissionContext{"verified OA": oa, "linked Personal Zalo staff": personal, "live Internbot staff DM": internbot} {
		t.Run(name, func(t *testing.T) {
			guide := PromotionPromptForTurn(t.Context(), &p)
			if !strings.Contains(guide.Lookup, "source=web_dealer, list_current=true") {
				t.Fatal("staff did not get the Web Dealer catalog instruction")
			}
			first, body := call(p, list)
			if first.State != "current" || first.Source != "web_dealer" || first.Total != 21 || first.NextOffset != 20 ||
				len(first.Programs) != 20 || !first.Programs[0].AllCustomers || first.Programs[1].AllCustomers ||
				strings.Contains(body, "S052") || strings.Contains(body, "customer_code") {
				t.Fatalf("unexpected first catalog page: %s", body)
			}
			second, body := call(p, `{"source":"web_dealer","list_current":true,"catalog_offset":20}`)
			if len(second.Programs) != 1 || second.Programs[0].Code != "EXTRA-19" || second.NextOffset != 0 {
				t.Fatalf("unexpected final catalog page: %s", body)
			}
			if result, body := call(p, byDealer); result.State != "customer_code_required" || !strings.Contains(result.StaffCatalog, "details=true") {
				t.Fatalf("dealer-specific staff lookup did not require code or offer the staff catalog: %s", body)
			}
			// "chi tiết 1" / "tất cả": full rules without a dealer code.
			detail, body := call(p, `{"source":"web_dealer","list_current":true,"details":true,"search":"ALL-DEALERS"}`)
			if detail.State != "current" || detail.Total != 1 || len(detail.Programs) != 1 || !detail.Programs[0].AllCustomers ||
				len(detail.Programs[0].Conditions) != 1 || detail.Programs[0].Conditions[0].DiscountValue != 5 ||
				detail.Programs[0].Conditions[0].MinInvoiceAmount != 500000 || strings.Contains(body, "audience") {
				t.Fatalf("unexpected staff promotion details: %s", body)
			}
			detail, body = call(p, `{"source":"web_dealer","list_current":true,"details":true,"search":"ONLY-SOME"}`)
			if detail.State != "current" || len(detail.Programs) != 1 || detail.Programs[0].AllCustomers ||
				strings.Contains(body, "S052") || strings.Contains(body, "customer_code") {
				t.Fatalf("restricted promotion details leaked its audience: %s", body)
			}
			detail, body = call(p, `{"source":"web_dealer","list_current":true,"details":true,"search":"ALL-DEALERS","subtotal_vnd":600000}`)
			if len(detail.Programs) != 1 || detail.Programs[0].Conditions[0].ThresholdMet == nil || !*detail.Programs[0].Conditions[0].ThresholdMet {
				t.Fatalf("staff details did not estimate the invoice tier: %s", body)
			}
			if result, body := call(p, `{"source":"web_dealer","list_current":true,"subtotal_vnd":600000}`); result.Error != "invalid_arguments" {
				t.Fatalf("plain catalog accepted order details: %s", body)
			}
			if result, body := call(p, `{"source":"web_dealer","details":true,"search":"ALL-DEALERS"}`); result.Error != "invalid_arguments" {
				t.Fatalf("details without list_current was accepted: %s", body)
			}
			if result, body := call(p, `{"source":"web_dealer","search":"ONLY-SOME","customer_code":"S052"}`); result.State != "current" ||
				result.CustomerCode != "S052" || len(result.Programs) != 1 {
				t.Fatalf("dealer-specific staff lookup did not find the authorized promotion: %s", body)
			}
		})
	}
	unsignedOA, unrelatedSender, group, sandbox := oa, personal, oa, internbot
	unsignedOA.WebDealerPromotionOAStaffID = ""
	unrelatedSender.ZaloUserID = "9999"
	group.ZaloGroupID = "6000"
	sandbox.DryRun = true
	for name, p := range map[string]engine.GroupPermissionContext{
		"customer": customer, "OA without verified staff claim": unsignedOA, "unlinked personal sender": unrelatedSender, "group chat": group, "sandbox": sandbox,
	} {
		t.Run(name, func(t *testing.T) {
			want := "forbidden_catalog"
			if p.ZaloGroupID != "" {
				// A staff-tier token pinned to a group fails the live group
				// grant, so every tool refuses it before the catalog check.
				want = "forbidden_token"
			}
			if result, body := call(p, list); result.Error != want || len(result.Programs) != 0 {
				t.Fatalf("catalog allowed without a verified staff 1:1 turn: %s", body)
			}
			if result, body := call(p, `{"source":"web_dealer","list_current":true,"details":true,"search":"ONLY-SOME"}`); result.Error != want || len(result.Programs) != 0 {
				t.Fatalf("details allowed without a verified staff 1:1 turn: %s", body)
			}
		})
	}
	buyerNumber := 5100
	for name, tc := range map[string]struct {
		codes                     []string
		args, wantState, wantCode string
		programCount              int
	}{
		"auto-select one linked code":                     {[]string{"S052"}, byDealer, "current", "S052", 1},
		"other linked code is outside promotion audience": {[]string{"S999"}, byDealer, "current", "S999", 0},
		"ask which of several linked codes":               {[]string{"S999", "S052"}, byDealer, "customer_code_required", "", 0},
		"accept explicitly chosen linked code":            {[]string{"S999", "S052"}, `{"source":"web_dealer","search":"ONLY-SOME","customer_code":"S052"}`, "current", "S052", 1},
		"reject another dealer's code":                    {[]string{"S999"}, `{"source":"web_dealer","search":"ONLY-SOME","customer_code":"S052"}`, "customer_code_required", "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			buyerNumber++
			buyer := models.ZaloCustomer{ID: uuid.NewString(), TenantID: tenantID, Status: "approved",
				Name: "Fixture dealer", ZaloUserID: fmt.Sprint(buyerNumber), CustomerCode: tc.codes[0]}
			create(&buyer)
			create(&models.CRMGroupCustomer{GroupID: groupID, ZaloCustomerID: buyer.ID})
			for i, code := range tc.codes {
				create(&models.ZaloCustomerCode{ID: uuid.NewString(), TenantID: tenantID, ZaloCustomerID: buyer.ID,
					CustomerCode: code, IsPrimary: i == 0})
			}
			pOA, err := engine.ResolvePermissions(t.Context(), tenantID, buyer.ZaloUserID, buyer.CustomerCode, agents.TierPublic)
			if err != nil {
				t.Fatalf("resolve OA permissions: %v", err)
			}
			pOA.ChannelID = oaChannel.ID
			pOA.CustomerCodes = db.GetZaloCustomerCodes(tenantID, buyer.ID, buyer.CustomerCode)
			create(&models.PersonalZaloIdentityLink{ID: uuid.NewString(), TenantID: tenantID, ChannelID: personalChannel.ID,
				AccountExternalID: personalChannel.ExternalID, Kind: personalZaloCustomerIdentity, TargetID: buyer.ID,
				SenderID: &buyer.ZaloUserID, VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)})
			request := personalRequest
			request.SenderID, request.ThreadID = buyer.ZaloUserID, buyer.ZaloUserID
			pPersonal := directGrant(request, agents.TierPublic, false)

			oaGuide := PromotionPromptForTurn(t.Context(), &pOA)
			personalGuide := PromotionPromptForTurn(t.Context(), &pPersonal)
			if oaGuide != personalGuide || !strings.Contains(oaGuide.Lookup, "bỏ trống customer_code") ||
				strings.Contains(oaGuide.Lookup, "list_current=true") {
				t.Fatal("customer promotion instructions should match on both channels and use the linked code")
			}
			_, oaBody := call(pOA, tc.args)
			result, personalBody := call(pPersonal, tc.args)
			if oaBody != personalBody || result.State != tc.wantState || result.CustomerCode != tc.wantCode || len(result.Programs) != tc.programCount {
				t.Fatalf("unexpected or unequal customer lookup:\nOA: %s\nPersonal: %s", oaBody, personalBody)
			}
		})
	}
	if err := database.Model(&models.ZaloWhitelist{}).Where("id = ?", staff.ID).Update("status", "pending").Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range []engine.GroupPermissionContext{oa, personal, internbot} {
		if result, body := call(p, list); result.Error != "forbidden_catalog" {
			t.Fatalf("revoked whitelist grant still listed catalog: %s", body)
		}
	}
}
