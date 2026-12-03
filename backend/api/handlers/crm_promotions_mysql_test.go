package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/promotions"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type promotionFixtureSource func(context.Context, []string) ([]promotions.Program, error)

func (f promotionFixtureSource) Fetch(ctx context.Context, codes []string) ([]promotions.Program, error) {
	return f(ctx, codes)
}

func TestCRMPromotionJobAndSignedMCPMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := database.AutoMigrate(&models.Tenant{}, &models.Job{}, &models.JobRun{}, &models.AppSetting{},
		&models.ActivityLog{}, &models.PromotionSync{}, &models.WebDealerPromotionSync{}, &models.CachedProduct{}, &models.ERPEndpoint{}); err != nil {
		t.Fatal(err)
	}
	previousDB, previousService, previousWebDealer := db.DB, promotionService, webDealerPromotionService
	db.DB = database
	tenantID := uuid.NewString()
	otherTenantID := uuid.NewString()
	now := time.Now()
	if err := database.Create(&models.Tenant{ID: tenantID, Name: "Fixture", Slug: "promo-" + tenantID[:8], Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		database.Where("tenant_id IN ?", []string{tenantID, otherTenantID}).Delete(&models.CachedProduct{})
		for _, model := range []any{&models.JobRun{}, &models.Job{}, &models.AppSetting{}, &models.ActivityLog{}, &models.PromotionSync{}, &models.WebDealerPromotionSync{}} {
			database.Where("tenant_id = ?", tenantID).Delete(model)
		}
		database.Where("id = ?", tenantID).Delete(&models.Tenant{})
		db.DB, promotionService, webDealerPromotionService = previousDB, previousService, previousWebDealer
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	calls, failed := 0, false
	source := promotionFixtureSource(func(_ context.Context, codes []string) ([]promotions.Program, error) {
		calls++
		if codes != nil {
			t.Fatalf("read codes = %v", codes)
		}
		if failed {
			return nil, errors.New("private DSN details")
		}
		return []promotions.Program{{ProgramCode: "MUA5", ProgramName: "Mua 5 tặng 1", PromotionType: "buy_gift",
			StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour), Conditions: []promotions.Condition{{BuyQuantity: 5,
				BuySKUs: []string{"A1", "A2"}, GiftQuantity: 1, GiftSKUs: []string{"GIFT"}}}}}, nil
	})
	SetPromotionService(promotions.New(database, source).ForTenant(tenantID))
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	for key, value := range map[string]string{"erp_integration_active": "true", "ai_agent_erp_token_public": "promotion-fixture-agent"} {
		if err := database.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}

	router := gin.New()
	tenant := router.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", c.GetHeader("X-Fixture-Role"))
		c.Set("tenant_permissions", `{"crm":"rw","jobs":"rw","settings":"r"}`)
	})
	crm := tenant.Group("/crm/promotions")
	crm.GET("", middleware.RequirePermission("crm", "r"), ListCRMPromotions)
	crm.GET("/config", middleware.RequireRole("owner", "admin"), GetCRMPromotionConfig)
	crm.PUT("/config", middleware.RequireRole("owner", "admin"), SaveCRMPromotionConfig)
	crm.POST("/sync", middleware.RequireRole("owner", "admin"), RefreshCRMPromotions)
	tenant.GET("/settings", middleware.RequirePermission("settings", "r"), GetSettings)
	tenant.GET("/mcp/bot-tools", middleware.RequireRole("owner", "admin"), GetMCPBotTools)
	tenant.PUT("/mcp/bot-tools/:mode/:tool", middleware.RequireRole("owner", "admin"), SaveMCPBotTool)
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	request := func(method, path, body, role, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Fixture-Role", role)
		req.Header.Set("X-Agent-Token", "promotion-fixture-agent")
		req.Header.Set("X-Permission-Token", token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	base := "/tenants/" + tenantID + "/crm/promotions"
	const config = `{"approvals":[{"program_code":"mua5","all_customers":false,"customer_codes":["S052"],"repeat_gifts":true,"pool_buy_skus":true}],"approval_revision":0}`
	if res := request(http.MethodPut, base+"/config", config, "member", ""); res.Code != http.StatusForbidden {
		t.Fatalf("member save: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPut, base+"/config", config, "admin", ""); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "promotion_not_discovered") {
		t.Fatalf("cannot approve a code before discovery: %d %s", res.Code, res.Body)
	}
	if err := EnsureCRMPromotionJob(context.Background(), tenantID); err != nil {
		t.Fatal(err)
	}
	if res := request(http.MethodGet, base, "", "admin", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"is_active":true`) {
		t.Fatalf("default discovery schedule: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPost, base+"/sync", "", "admin", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"program_count":1`) {
		t.Fatalf("manual discovery without approvals: %d %s", res.Code, res.Body)
	}
	if calls != 1 {
		t.Fatalf("snapshot sync called source %d times", calls)
	}
	if res := request(http.MethodGet, base, "", "admin", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"pending_programs":[{"program_code":"MUA5"`) {
		t.Fatalf("admin discovery queue: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodGet, base, "", "member", ""); res.Code != http.StatusOK || strings.Contains(res.Body.String(), "MUA5") {
		t.Fatalf("member received unapproved promotion: %d %s", res.Code, res.Body)
	}

	signed, err := engine.SignPermissionToken(engine.GroupPermissionContext{TenantID: tenantID, AgentType: "public", PersonalZalo: true,
		CustomerCodes: []string{"S052"}, Groups: []engine.GroupPermission{{Resources: []engine.ResourcePermission{
			{Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true},
		}}}}, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	toolPath := "/mcp/erp/" + tenantID
	const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if res := request(http.MethodPost, toolPath, listTools, "", signed); !strings.Contains(res.Body.String(), "lookup_b2b_promotions") {
		t.Fatalf("configured tool not listed: %s", res.Body)
	}
	const lookup = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_b2b_promotions","arguments":{"items":[{"sku":"A1","quantity":4},{"sku":"A2","quantity":6}]}}}`
	if res := request(http.MethodPost, toolPath, lookup, "", ""); !strings.Contains(res.Body.String(), "forbidden_token") {
		t.Fatalf("unverified lookup: %s", res.Body)
	}
	if res := request(http.MethodPost, toolPath, lookup, "", signed); strings.Contains(res.Body.String(), "MUA5") || !strings.Contains(res.Body.String(), `\"programs\":[]`) {
		t.Fatalf("AI received unapproved promotion: %s", res.Body)
	}
	const paused = `{"approvals":[],"schedule_enabled":false,"approval_revision":0}`
	if res := request(http.MethodPut, base+"/config", paused, "admin", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"is_active":false`) {
		t.Fatalf("pause auto discovery: %d %s", res.Code, res.Body)
	}
	if err := EnsureCRMPromotionJob(context.Background(), tenantID); err != nil {
		t.Fatal(err)
	}
	if res := request(http.MethodPut, base+"/config", config, "admin", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"approval_revision":1`) || !strings.Contains(res.Body.String(), `"is_active":false`) {
		t.Fatalf("admin approved discovered code: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPut, base+"/config", config, "admin", ""); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "approvals_changed") {
		t.Fatalf("stale edit was accepted: %d %s", res.Code, res.Body)
	}
	cached := []models.CachedProduct{
		{ID: uuid.NewString(), TenantID: tenantID, MA: "A1", MA_CHA: " a-parent ", TEN: "Mũ trong cache BBI", TEN_DONG_BO_WEB: "Tên từ biến thể", LINK_ANH: "https://fixture.example/helmet.jpg", DON_GIA_BAN: 1250000},
		{ID: uuid.NewString(), TenantID: tenantID, MA: "A-PARENT", TEN_DONG_BO_WEB: "Dòng mũ đồng bộ web"},
		{ID: uuid.NewString(), TenantID: tenantID, MA: "GIFT", MA_CHA: "G-PARENT", TEN: "Kính tặng", TEN_DONG_BO_WEB: "Dòng kính đồng bộ web"},
		{ID: uuid.NewString(), TenantID: tenantID, MA: "G-SIBLING", MA_CHA: "G-PARENT", TEN_DONG_BO_WEB: "outside-promotion sibling"},
		{ID: uuid.NewString(), TenantID: tenantID, MA: "UNRELATED", TEN: "outside-promotion"},
		{ID: uuid.NewString(), TenantID: otherTenantID, MA: "A2", TEN: "outside-tenant"},
		{ID: uuid.NewString(), TenantID: otherTenantID, MA: "G-PARENT", TEN_DONG_BO_WEB: "outside-tenant parent"},
	}
	if err := database.Create(&cached).Error; err != nil {
		t.Fatal(err)
	}
	if res := request(http.MethodGet, base+"?customer_code=S052", "", "member", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"program_code":"MUA5"`) || strings.Contains(res.Body.String(), `"customer_codes"`) {
		t.Fatalf("filtered matching CRM data: %d %s", res.Code, res.Body)
	} else if body := res.Body.String(); !strings.Contains(body, `"A1":{"name":"Mũ trong cache BBI","image_url":"https://fixture.example/helmet.jpg","retail_price":1250000,"parent_code":"A-PARENT","parent_web_name":"Dòng mũ đồng bộ web"}`) ||
		!strings.Contains(body, `"GIFT":{"name":"Kính tặng","parent_code":"G-PARENT","parent_web_name":"Dòng kính đồng bộ web"}`) ||
		strings.Contains(body, "outside-") || strings.Contains(body, `"A-PARENT":`) {
		t.Fatalf("CRM product metadata did not match the visible tenant catalog: %s", body)
	}
	if res := request(http.MethodGet, base+"?customer_code=S999", "", "member", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"programs":[]`) || strings.Contains(res.Body.String(), `"products"`) {
		t.Fatalf("filtered other CRM data: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPost, toolPath, lookup, "", signed); !strings.Contains(res.Body.String(), `\"earned_gift_quantity\":2`) {
		t.Fatalf("verified lookup: %s", res.Body)
	}
	forged := strings.Replace(lookup, `"arguments":{"items":`, `"arguments":{"customer_code":"S999","items":`, 1)
	if res := request(http.MethodPost, toolPath, forged, "", signed); !strings.Contains(res.Body.String(), "customer_code_required") || strings.Contains(res.Body.String(), "MUA5") {
		t.Fatalf("other code lookup: %s", res.Body)
	}

	// All modes share the same promotion tool and scope. The signed turn
	// distinguishes Chatbot and Internbot on the same Personal Zalo channel.
	sharedChannelID := uuid.NewString()
	botTokens := map[string]string{}
	for _, mode := range promotionBotModes {
		p := engine.GroupPermissionContext{TenantID: tenantID, ChannelID: sharedChannelID,
			AgentType: "public", PersonalZalo: mode != promotionBotOA, CustomerCodes: []string{"S052"},
			Groups: []engine.GroupPermission{{Resources: []engine.ResourcePermission{
				{Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true},
			}}}}
		if mode == promotionBotInternbot {
			p.TurnID = internbotERPReadPrefix + uuid.NewString()
		}
		botTokens[mode], err = engine.SignPermissionToken(p, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
	}
	botToolsPath := "/tenants/" + tenantID + "/mcp/bot-tools"
	if res := request(http.MethodGet, botToolsPath, "", "member", ""); res.Code != http.StatusForbidden {
		t.Fatalf("member can read tool access: %d", res.Code)
	}
	if res := request(http.MethodPut, botToolsPath+"/internbot/search_products", `{"enabled":false}`, "admin", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("unmanaged tool accepted: %d", res.Code)
	}
	disable := `{"enabled":false}`
	enable := `{"enabled":true}`
	if res := request(http.MethodPut, botToolsPath+"/internbot/lookup_b2b_promotions", disable, "member", ""); res.Code != http.StatusForbidden {
		t.Fatalf("member can change tool access: %d", res.Code)
	}
	if res := request(http.MethodPut, botToolsPath+"/unknown/lookup_b2b_promotions", disable, "admin", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("invalid bot mode accepted: %d", res.Code)
	}
	if res := request(http.MethodPut, botToolsPath+"/internbot/lookup_b2b_promotions", `{}`, "admin", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("missing enabled accepted: %d", res.Code)
	}
	for _, disabledMode := range promotionBotModes {
		if res := request(http.MethodPut, botToolsPath+"/"+disabledMode+"/lookup_b2b_promotions", disable, "admin", ""); res.Code != http.StatusOK {
			t.Fatalf("disable %s: %d %s", disabledMode, res.Code, res.Body)
		}
		for mode, token := range botTokens {
			wantTool := mode != disabledMode
			list := request(http.MethodPost, toolPath, listTools, "", token).Body.String()
			if strings.Contains(list, "lookup_b2b_promotions") != wantTool || !strings.Contains(list, "search_products") {
				t.Fatalf("disabled=%s signed mode=%s wrong tool list: %s", disabledMode, mode, list)
			}
			response := request(http.MethodPost, toolPath, lookup, "", token).Body.String()
			if wantTool && !strings.Contains(response, "earned_gift_quantity") ||
				!wantTool && (!strings.Contains(response, "promotion_tool_disabled") || strings.Contains(response, "MUA5")) {
				t.Fatalf("disabled=%s signed mode=%s wrong call result: %s", disabledMode, mode, response)
			}
		}
		if res := request(http.MethodGet, botToolsPath, "", "owner", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"mode":"`+disabledMode+`","tools":[{"name":"lookup_b2b_promotions","enabled":false}]`) {
			t.Fatalf("saved switch not reflected in config: %s", res.Body)
		}
		// Langflow can still discover the server tool before it receives a
		// customer turn. Calling it requires a signed grant.
		if res := request(http.MethodPost, toolPath, listTools, "", ""); !strings.Contains(res.Body.String(), "lookup_b2b_promotions") {
			t.Fatalf("tool discovery unexpectedly bound to a bot mode: %s", res.Body)
		}
		if res := request(http.MethodPut, botToolsPath+"/"+disabledMode+"/lookup_b2b_promotions", enable, "owner", ""); res.Code != http.StatusOK {
			t.Fatalf("enable %s: %d %s", disabledMode, res.Code, res.Body)
		}
	}

	t.Setenv("CATALOG_IMAGE_TENANT_ID", "")
	if res := request(http.MethodPut, botToolsPath+"/internbot/"+agents.ToolSearchProductByImage, enable, "admin", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("catalog image tool accepted before its index is configured: %d %s", res.Code, res.Body)
	}
	t.Setenv("ASTRA_DB_API_ENDPOINT", "https://fixture.apps.astra.datastax.com")
	t.Setenv("ASTRA_DB_TOKEN", "fixture")
	t.Setenv("ASTRA_DB_COLLECTION", "chat_history_fixture")
	t.Setenv("ASTRA_DB_PRODUCT_COLLECTION", "products_fixture")
	t.Setenv("ASTRA_DB_CATALOG_IMAGE_COLLECTION", "catalog_images_fixture")
	t.Setenv("CATALOG_IMAGE_ENCODER_URL", "http://127.0.0.1:8765/embed")
	t.Setenv("CATALOG_IMAGE_TENANT_ID", tenantID)
	if res := request(http.MethodGet, botToolsPath, "", "owner", ""); res.Code != http.StatusOK ||
		!strings.Contains(res.Body.String(), `"name":"search_product_by_image","enabled":false`) {
		t.Fatalf("catalog image tool did not default off: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPut, botToolsPath+"/internbot/"+agents.ToolSearchProductByImage, enable, "owner", ""); res.Code != http.StatusOK {
		t.Fatalf("enable catalog image tool: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodGet, botToolsPath, "", "owner", ""); res.Code != http.StatusOK ||
		!strings.Contains(res.Body.String(), `"name":"search_product_by_image","enabled":true`) {
		t.Fatalf("catalog image tool setting not reflected: %d %s", res.Code, res.Body)
	}

	if res := request(http.MethodGet, "/tenants/"+tenantID+"/settings", "", "member", ""); res.Code != http.StatusOK ||
		strings.Contains(res.Body.String(), promotionBotKeyPrefix) || strings.Contains(res.Body.String(), "catalog_image_tool_") {
		t.Fatalf("workspace settings expose bot tool policy or are unavailable: HTTP %d", res.Code)
	}

	var job models.Job
	if err := database.First(&job, "id = ?", promotionJobID(tenantID)).Error; err != nil || job.ScheduleCron != promotionSchedule || job.IsActive {
		t.Fatalf("saved job: %+v, %v", job, err)
	}
	failed = true
	if run, err := RunPromotionJob(context.Background(), job); err == nil || run == nil || run.Status != "error" || strings.Contains(run.ErrorMessage, "DSN") {
		t.Fatalf("failed scheduled run: %+v, %v", run, err)
	}
	if res := request(http.MethodPost, toolPath, lookup, "", signed); !strings.Contains(res.Body.String(), "unavailable") || strings.Contains(res.Body.String(), "MUA5") {
		t.Fatalf("stale AI lookup: %s", res.Body)
	}
	if res := request(http.MethodGet, base, "", "member", ""); !strings.Contains(res.Body.String(), `"state":"stale"`) || !strings.Contains(res.Body.String(), "MUA5") {
		t.Fatalf("stale CRM view: %s", res.Body)
	}
	var historyCount int64
	if err := database.Model(&models.JobRun{}).Where("job_id = ?", job.ID).Count(&historyCount).Error; err != nil || historyCount != 2 {
		t.Fatalf("JobRun history count = %d, %v", historyCount, err)
	}

	webReady := false
	SetWebDealerPromotionService(promotions.NewWebDealer(database, promotionFixtureSource(func(context.Context, []string) ([]promotions.Program, error) {
		if !webReady {
			return nil, promotions.ErrWebDealerNotReady
		}
		return []promotions.Program{{ProgramCode: "MUA5", ProgramName: "Ưu đãi Web", SourceID: "45", SourceStatus: "active",
			Scope: "invoice", PromotionType: "invoice_discount", Audience: &promotions.Approval{CustomerCodes: []string{"S052"}},
			Conditions: []promotions.Condition{{MinInvoiceAmount: 500000, DiscountType: "percent", DiscountValue: 5}}}}, nil
	}), tenantID))
	const webSource = "?source=web_dealer"
	if res := request(http.MethodPost, base+"/sync"+webSource, "", "member", ""); res.Code != http.StatusForbidden {
		t.Fatalf("member synced Web Dealer: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPut, base+"/config"+webSource, config, "admin", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("modified Web Dealer audience from CQA: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPost, base+"/sync"+webSource, "", "admin", ""); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "source_not_ready") {
		t.Fatalf("Web Dealer unready: %d %s", res.Code, res.Body)
	}
	webReady = true
	if res := request(http.MethodPost, base+"/sync"+webSource, "", "admin", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"program_count":1`) {
		t.Fatalf("Web Dealer sync: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodPut, base+"/config"+webSource, `{"schedule_enabled":false}`, "admin", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"is_active":false`) {
		t.Fatalf("Web Dealer schedule: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodGet, base+webSource, "", "member", ""); !strings.Contains(res.Body.String(), `"source_id":"45"`) ||
		strings.Contains(res.Body.String(), "S052") || strings.Contains(res.Body.String(), `"pending_programs"`) {
		t.Fatalf("Web Dealer CRM catalog: %d %s", res.Code, res.Body)
	}
	if res := request(http.MethodGet, base+"?source=unknown", "", "member", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("unknown source accepted: %d %s", res.Code, res.Body)
	}
	failed = false
	if _, err := RunPromotionJob(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if res := request(http.MethodPost, toolPath, lookup, "", signed); !strings.Contains(res.Body.String(), `\"source\":\"mini_app\"`) ||
		!strings.Contains(res.Body.String(), `\"source\":\"web_dealer\"`) || strings.Count(res.Body.String(), `\"program_code\":\"MUA5\"`) != 2 {
		t.Fatalf("cross-channel same-code lookup: %s", res.Body)
	}
	webLookup := strings.Replace(lookup, `"arguments":{`, `"arguments":{"source":"web_dealer",`, 1)
	if res := request(http.MethodPost, toolPath, webLookup, "", signed); !strings.Contains(res.Body.String(), `\"source\":\"web_dealer\"`) ||
		strings.Contains(res.Body.String(), "mini_app") {
		t.Fatalf("Web Dealer-only lookup: %s", res.Body)
	}
	SetPromotionService(promotions.New(database, nil).ForTenant(tenantID))
	if res := request(http.MethodPost, toolPath, listTools, "", signed); !strings.Contains(res.Body.String(), "lookup_b2b_promotions") {
		t.Fatalf("Web Dealer-only workspace lacks the promotion tool: %s", res.Body)
	}
}
