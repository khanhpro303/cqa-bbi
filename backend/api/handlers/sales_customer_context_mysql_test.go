package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// A customer whose mã KH sits only on a CRM group (no approved Zalo
// customer): the console plays them inside that group with the group's ERP
// permissions, and the sales agent's prompt then carries their purchase
// history, read through its own tool. Without the group's permission, or
// without the tool, nothing is pre-loaded.
func TestSalesConsoleGroupRoleAndCustomerContextMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	ctx := context.Background()
	now := time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setting := func(key, value string) {
		must(db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value, CreatedAt: now, UpdatedAt: now}).Error)
	}
	setting("ai_agent_erp_token_public", "console-agent")
	setting("erp_integration_active", "true")
	run := pkg.NewUUID()
	setting("recommend_active_run", `{"run_id":"`+run+`"}`)
	must(db.DB.Create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: tenant, MA: "FF800-2205", MA_CHA: "SP800", TEN: "LS2 FF800 Storm 2205",
		DVT: "Cái", DON_GIA_BAN: 2_030_000, CreatedAt: now, UpdatedAt: now}).Error)
	for _, p := range []models.CustomerPurchase{
		{RunID: run, CustomerCode: "S084", SKU: "FF800-2205", OrderDate: now.AddDate(0, -2, 0), Quantity: 12, Amount: 21_000_000, OrderRef: "SO-1"},
		{RunID: run, CustomerCode: "S084", SKU: "FF800-2205", OrderDate: now.AddDate(0, -1, 0), Quantity: 8, Amount: 14_000_000, OrderRef: "SO-2"},
	} {
		p.TenantID, p.SyncedAt = tenant, now
		must(db.DB.Create(&p).Error)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Nhóm Shop Minh Anh", CustomerCode: "S084", CreatedAt: now, UpdatedAt: now}
	must(db.DB.Omit("ChannelID").Create(&group).Error)
	must(db.DB.Create(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, CustomerCode: "S084", IsPrimary: true, CreatedAt: now, UpdatedAt: now}).Error)
	orders := models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, Resource: "orders", IsEnabled: true, AllBrands: true, CreatedAt: now, UpdatedAt: now}
	must(db.DB.Create(&orders).Error)
	other := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Nhóm khác", CustomerCode: "S999", CreatedAt: now, UpdatedAt: now}
	must(db.DB.Omit("ChannelID").Create(&other).Error)
	t.Cleanup(func() {
		for _, m := range []any{&models.CustomerPurchase{}, &models.CachedProduct{}, &models.ERPEndpoint{}, &models.CRMGroupCustomerCode{},
			&models.SalesMission{}, &models.ERPAuditLog{}, &models.CustomerAISummary{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
	})

	// The AI summary is written ahead of the chat (no model in tests).
	var summarized []string
	oldSummarize := summarizeCustomer
	summarizeCustomer = func(_ context.Context, _ string, input string) (string, string, error) {
		summarized = append(summarized, input)
		return "- Khách nhập FF800 đều, khoảng 10 cái mỗi lần.", "test-model", nil
	}
	t.Cleanup(func() { summarizeCustomer = oldSummarize })

	// A topic about the pre-loaded tool: the read ahead gets no guide in
	// its result, which it parses as data.
	sales, err := agents.SaveAgent(ctx, tenant, "tester", agents.Agent{Key: "sale", Name: "Sale", Kind: agents.KindSales, Audience: agents.AudienceCustomer, IsActive: true,
		SystemPrompt: "Bạn là nhân viên sale.", Tools: []string{agents.ToolPurchaseHistory},
		Options: agents.Options{Playbooks: map[string]agents.Playbook{"lich-su-mua": {Description: "Đọc lịch sử mua",
			Content: "Nhắc khách món hay nhập.", Tools: []string{agents.ToolPurchaseHistory}, ToolsSource: agents.GuideToolsManual}}}})
	must(err)
	plan, err := agents.SalesConsolePlan(ctx, tenant, sales.Key)
	must(err)
	mission := models.SalesMission{ID: pkg.NewUUID(), CustomerCode: "S084"}

	// Roles: no approved Zalo customer holds S084, one CRM group does.
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/roles", func(c *gin.Context) { c.Set("tenant_id", tenant); SalesConsoleRoles(c) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/roles?customer_code=s084", nil))
	var roles struct {
		Direct salesConsoleGrant   `json:"direct"`
		Groups []salesConsoleGrant `json:"groups"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &roles))
	if w.Code != http.StatusOK || roles.Direct.Source != "none" || !roles.Direct.ERPToken || len(roles.Groups) != 1 ||
		roles.Groups[0].GroupID != group.ID || roles.Groups[0].Name != group.Name || !slices.Equal(roles.Groups[0].Resources, []string{"orders"}) {
		t.Fatalf("roles: %d %s", w.Code, w.Body.String())
	}

	// A group that does not hold the code is refused.
	if _, _, err := salesConsoleScope(ctx, tenant, mission, "s", other.ID); err != errSalesConsoleGroup {
		t.Fatalf("console played S084 in another customer's group: %v", err)
	}

	// 1:1 without an approved customer: no ERP permissions, nothing pre-loaded.
	direct, _, err := salesConsoleScope(ctx, tenant, mission, "s", "")
	must(err)
	plan.Sign(&direct)
	if got := salesCustomerContext(ctx, tenant, &direct); got.Block != "" {
		t.Fatalf("pre-loaded without ERP permissions: %+v", got)
	}

	// In the group: the group's permissions, the purchase history pre-loaded
	// through the agent's own tool, under the AI Engine prompt.
	scope, grant, err := salesConsoleScope(ctx, tenant, mission, "s2", group.ID)
	must(err)
	if grant.Source != "group" || !scope.GroupChat || !scope.DryRun || scope.SalesSandboxMissionID != mission.ID {
		t.Fatalf("group scope: %+v %+v", grant, scope)
	}
	plan.Sign(&scope)
	got := salesCustomerContext(ctx, tenant, &scope)
	header := strings.SplitN(engine.TaskPromptText(tenant, engine.PromptSalesCustomerContext), "\n", 2)[0]
	switch {
	case !slices.Equal(got.Tools, []string{agents.ToolPurchaseHistory}):
		t.Fatalf("pre-loaded tools: %+v", got)
	case !strings.Contains(got.Block, header), !strings.Contains(got.Block, "[customer_purchase_history]"),
		!strings.Contains(got.Block, "FF800"), !strings.Contains(got.Block, "<ho_so_khach>"):
		t.Fatalf("context block: %s", got.Block)
	case strings.Contains(got.Block, agents.ToolRecommendProducts):
		t.Fatalf("pre-loaded a tool the agent does not have: %s", got.Block)
	}

	// The mission block carries it (PromptBlock is what every chat path adds).
	missionRow := models.SalesMission{ID: mission.ID, TenantID: tenant, AgentKey: sales.Key, CustomerCode: "S084", Sandbox: true,
		Status: salesmissions.StatusActive, SKU: "FF800-2205", ProductName: "LS2 FF800 Storm 2205", Quantity: 10, WholeLot: true,
		OpeningPrice: 1_700_000, FloorPrice: 1_500_000, CurrentOffer: 1_700_000, CreatedAt: now, UpdatedAt: now}
	must(db.DB.Create(&missionRow).Error)
	if block := salesmissions.PromptBlock(ctx, tenant, &scope); !strings.Contains(block, mission.ID) || !strings.Contains(block, "[customer_purchase_history]") {
		t.Fatalf("mission block lacks the customer context: %s", block)
	}

	// The opening is written with the profile of the chat it goes to: the
	// group's permissions in the group, none in a 1:1 chat without a
	// verified customer.
	if got := openingCustomerContext(ctx, missionRow, group.ID); !slices.Equal(got.Tools, []string{agents.ToolPurchaseHistory}) ||
		!strings.Contains(salesmissions.OpeningContext(ctx, missionRow, group.ID), "<ho_so_khach>") {
		t.Fatalf("opening context in the group: %+v", got)
	}
	if got := openingCustomerContext(ctx, missionRow, ""); got.Block != "" {
		t.Fatalf("opening context without permissions: %+v", got)
	}

	// The opening had the customer's AI summary written first (customer-
	// facing data: no amounts, no stock) and reads it next to the numbers.
	if len(summarized) != 1 || !strings.Contains(summarized[0], `"lich_su"`) || !strings.Contains(summarized[0], "FF800") ||
		strings.Contains(summarized[0], "21000000") || strings.Contains(summarized[0], `"amount"`) {
		t.Fatalf("summary input: %v", summarized)
	}
	if got := openingCustomerContext(ctx, missionRow, group.ID); !strings.Contains(got.Block, "ai_summary") || !strings.Contains(got.Block, "nhập FF800 đều") {
		t.Fatalf("opening context lacks the AI summary: %s", got.Block)
	}
	if len(summarized) != 1 {
		t.Fatalf("summary written again for the same run: %d", len(summarized))
	}

	// The refresh writes summaries for real open missions only, and drops
	// those of older runs.
	must(db.DB.Create(&models.CustomerAISummary{TenantID: tenant, CustomerCode: "S999", RunID: "old-run", Summary: "cũ", UpdatedAt: now}).Error)
	if n, warnings := refreshCustomerSummaries(ctx, tenant, run); n != 0 || len(warnings) != 0 {
		t.Fatalf("refresh summarized a sandbox mission's customer: %d %v", n, warnings)
	}
	must(db.DB.Model(&models.SalesMission{}).Where("id = ?", missionRow.ID).Update("sandbox", false).Error)
	if n, warnings := refreshCustomerSummaries(ctx, tenant, run); n != 1 || len(warnings) != 0 || len(summarized) != 2 {
		t.Fatalf("refresh: %d %v (%d calls)", n, warnings, len(summarized))
	}
	must(db.DB.Model(&models.SalesMission{}).Where("id = ?", missionRow.ID).Update("sandbox", true).Error)
	var left int64
	db.DB.Model(&models.CustomerAISummary{}).Where("tenant_id = ? AND run_id = ?", tenant, "old-run").Count(&left)
	if left != 0 {
		t.Fatal("summaries of an older run were kept")
	}

	// Turned off in the sales coordinator: nothing pre-loaded.
	team, ok, err := agents.SalesTeam(ctx, tenant)
	must(err)
	if !ok {
		t.Fatal("no sales coordinator")
	}
	team.Options.Sales = &agents.SalesOptions{ContextOff: true}
	opts, _ := json.Marshal(team.Options)
	must(db.DB.Model(&models.AITeam{}).Where("id = ?", team.ID).Update("options", string(opts)).Error)
	scope.TurnID = "another-turn"
	if got := salesContextTools(ctx, tenant, &scope); len(got) != 0 {
		t.Fatalf("context off still pre-loads: %v", got)
	}

	// Without the group's orders permission the tool refuses: nothing.
	must(db.DB.Model(&orders).Update("is_enabled", false).Error)
	team.Options.Sales = nil
	opts, _ = json.Marshal(team.Options)
	must(db.DB.Model(&models.AITeam{}).Where("id = ?", team.ID).Update("options", string(opts)).Error)
	refused, _, err := salesConsoleScope(ctx, tenant, mission, "s3", group.ID)
	must(err)
	plan.Sign(&refused)
	if got := salesCustomerContext(ctx, tenant, &refused); got.Block != "" {
		t.Fatalf("pre-loaded past the group's permissions: %s", got.Block)
	}
}
