package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// The sales test console runs the whole loop on a sandbox mission: offers,
// a question to the person in charge (answered in the console), the deal,
// the confirmation and the customer's XÁC NHẬN. Nothing reaches a real chat,
// the missions list, the person in charge's Zalo or the order drafts.
func TestSalesConsoleSandboxMySQL(t *testing.T) {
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
	tester := pkg.NewUUID()
	must(db.DB.Create(&models.User{ID: tester, Email: "console-" + tester + "@example.com", PasswordHash: "x", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.UserTenant{UserID: tester, TenantID: tenant, Role: "member"}).Error)
	t.Cleanup(func() { db.DB.Where("id = ?", tester).Delete(&models.User{}) })
	must(db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_agent_erp_token_public", ValuePlain: "console-agent", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: tenant, MA: "FF800-2205", TEN: "LS2 FF800 Storm 2205", DVT: "Cái", DON_GIA_BAN: 2_030_000, CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "S062", HO_VA_TEN: "Cửa hàng Minh Anh", CreatedAt: now, UpdatedAt: now}).Error)
	t.Cleanup(func() {
		for _, m := range []any{&models.SalesMissionQuestion{}, &models.SalesMissionEvent{}, &models.SalesMission{}, &models.OrderAction{},
			&models.CachedProduct{}, &models.CachedCustomer{}, &models.UserTenant{}, &models.ERPAuditLog{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	sales, err := agents.SaveAgent(ctx, tenant, tester, agents.Agent{Key: "sale", Name: "Sale tập sự", Kind: agents.KindSales,
		SystemPrompt: "Bạn là nhân viên sale.", IsActive: false})
	must(err)

	call := func(handler gin.HandlerFunc, method, path, user, role string, body any) (int, map[string]any) {
		t.Helper()
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Handle(method, "/s/:missionId/*rest", func(c *gin.Context) {
			c.Set("tenant_id", tenant)
			c.Set("user_id", user)
			c.Set("tenant_role", role)
			handler(c)
		})
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/s/"+path+"/", bytes.NewReader(payload)))
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	// Only a sales agent can be tried.
	if code, body := call(CreateSalesConsoleSession, http.MethodPost, "new", tester, "member", map[string]any{
		"customer_code": "S062", "sku": "FF800-2205", "quantity": 100, "opening_price": 1_700_000, "floor_price": 1_500_000,
	}); code != http.StatusUnprocessableEntity || body["field"] != "agent_key" {
		t.Fatalf("console without agent: %d %v", code, body)
	}
	code, body := call(CreateSalesConsoleSession, http.MethodPost, "new", tester, "member", map[string]any{
		"agent_key": sales.Key, "customer_code": "s062", "sku": "FF800-2205", "quantity": 100,
		"opening_price": 1_700_000, "floor_price": 1_500_000, "max_step": 70_000, "brief": "Hàng tồn cuối mùa.",
	})
	if code != http.StatusCreated {
		t.Fatalf("create console: %d %v", code, body)
	}
	missionID := body["state"].(map[string]any)["mission"].(map[string]any)["id"].(string)
	if code, _ := call(GetSalesConsoleSession, http.MethodGet, missionID, "someone-else", "member", nil); code != http.StatusNotFound {
		t.Fatalf("another member opened the test chat: %d", code)
	}

	// The sandbox stays out of every real path.
	if list, err := salesmissions.List(ctx, tenant, ""); err != nil || len(list) != 0 {
		t.Fatalf("sandbox in the missions list: %v %v", list, err)
	}
	if _, _, err := salesmissions.Get(ctx, tenant, missionID); err != salesmissions.ErrNotFound {
		t.Fatalf("sandbox opened on the missions page: %v", err)
	}
	if missions, err := salesmissions.ForChat(ctx, tenant, []string{"S062"}, sales.Key); err != nil || len(missions) != 0 || salesmissions.Negotiating(ctx, tenant, []string{"S062"}) {
		t.Fatal("a real chat of S062 sees the sandbox mission")
	}
	if _, ok := salesmissions.PlanForCustomer(ctx, tenant, []string{"S062"}, false, agents.Plan{Mode: agents.ModeSilent}); ok {
		t.Fatal("a real S062 turn was handed to the sales coordinator")
	}

	// The console's signed scope: dry run, the sandbox mission, the agent.
	plan, err := agents.SalesConsolePlan(ctx, tenant, sales.Key)
	must(err)
	scope, _, err := salesConsoleScope(ctx, tenant, models.SalesMission{ID: missionID, CustomerCode: "S062"}, "console-session", "")
	must(err)
	plan.Sign(&scope)
	if !scope.DryRun || scope.ChannelID != "" || scope.AgentKey != sales.Key {
		t.Fatalf("console scope: %+v", scope)
	}
	if block := salesmissions.PromptBlock(ctx, tenant, &scope); !strings.Contains(block, missionID) {
		t.Fatalf("console prompt lacks the sandbox mission: %s", block)
	}
	assertNoFloor(t, "console prompt", salesmissions.PromptBlock(ctx, tenant, &scope))
	// The test turn reads the prompt a real turn of this agent reads: the
	// mission and the follow-up rules, not the order or stock rules of tools
	// the agent does not have.
	input, prompt := salesConsolePrompt(ctx, tenant, plan, scope, "Giá lô này sao em?", nil)
	follow := engine.TaskPromptText(tenant, engine.PromptZaloFollowUp)
	switch {
	case !strings.Contains(prompt, "Bạn là nhân viên sale.") || !strings.Contains(prompt, missionID) || !strings.Contains(prompt, follow):
		t.Fatalf("console prompt misses the agent, mission or follow-up rules: %s", prompt)
	case strings.Contains(prompt, engine.TaskPromptText(tenant, engine.PromptOrderRequest)),
		strings.Contains(prompt, engine.TaskPromptText(tenant, engine.PromptZaloStockFollowUp)),
		strings.Contains(prompt, engine.ZaloQuietReply):
		t.Fatalf("console prompt carries rules this agent cannot use: %s", prompt)
	case input != "Giá lô này sao em?":
		t.Fatalf("console input: %q", input)
	}
	assertNoFloor(t, "console system prompt", prompt)

	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	rpc := func(p engine.GroupPermissionContext, method string, params any) string {
		t.Helper()
		token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
		must(err)
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", "console-agent")
		req.Header.Set("X-Permission-Token", token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Body.String()
	}
	tool := func(p engine.GroupPermissionContext, name string, args map[string]any) map[string]any {
		t.Helper()
		out := rpc(p, "tools/call", map[string]any{"name": name, "arguments": args})
		assertNoFloor(t, name, out)
		var resp struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
			} `json:"result"`
		}
		must(json.Unmarshal([]byte(out), &resp))
		var got map[string]any
		must(json.Unmarshal([]byte(resp.Result.Content[0].Text), &got))
		return got
	}
	listed := rpc(scope, "tools/list", map[string]any{})
	if !strings.Contains(listed, agents.ToolSalesMissionOffer) || !strings.Contains(listed, agents.ToolSalesMissionAsk) {
		t.Fatalf("console turn lacks the mission tools: %s", listed)
	}
	// Other writes stay refused.
	for _, info := range agents.Catalog() {
		if info.Writes && info.Group != agents.ToolGroupSales {
			withTool := scope
			withTool.AgentTools = append(append([]string(nil), scope.AgentTools...), info.Name)
			if out := rpc(withTool, "tools/call", map[string]any{"name": info.Name, "arguments": map[string]any{}}); !strings.Contains(out, "dry_run") {
				t.Fatalf("console ran write tool %s: %s", info.Name, out)
			}
			break
		}
	}
	// A plain dry run (the agent test console) still gets no mission tools.
	plainDry := scope
	plainDry.SalesSandboxMissionID = ""
	if out := rpc(plainDry, "tools/list", map[string]any{}); strings.Contains(out, "sales_mission") {
		t.Fatalf("agent console sees mission tools: %s", out)
	}

	turn := func(id string) engine.GroupPermissionContext {
		p := scope
		p.TurnID = id
		return p
	}
	if got := tool(turn("c1"), agents.ToolSalesMissionOffer, map[string]any{"mission_id": missionID, "price": 1_650_000, "customer_price": 1_400_000}); got["allowed"] != true {
		t.Fatalf("console offer: %v", got)
	}
	// The bot asks; the question waits in the console, never in Zalo.
	if got := tool(turn("c2"), agents.ToolSalesMissionAsk, map[string]any{"mission_id": missionID, "question": "Khách trả 1tr45 cả lô, bán không?", "price": 1_450_000}); got["code"] != "asked" {
		t.Fatalf("console ask: %v", got)
	}
	var q models.SalesMissionQuestion
	must(db.DB.Where("tenant_id = ? AND mission_id = ?", tenant, missionID).Take(&q).Error)
	if !q.Sandbox || q.SentVia != salesmissions.ViaConsole || q.OwnerUserID != tester {
		t.Fatalf("console question: %+v", q)
	}
	if r := salesmissions.HandleManagerReply(ctx, tenant, tester, "ok bán", salesmissions.Chat{}); r.Handled {
		t.Fatal("a real Zalo reply answered the console question")
	}
	// The tester answers as the person in charge: 1,450k approved.
	code, body = call(SalesConsoleAnswer, http.MethodPost, missionID+"/answer", tester, "member", map[string]any{"text": "ok bán 1tr45 nếu lấy cả lô"})
	if code != http.StatusOK || body["answer"].(map[string]any)["ack"] == "" {
		t.Fatalf("console answer: %d %v", code, body)
	}
	mission := body["state"].(map[string]any)["mission"].(map[string]any)
	if mission["manager_price"].(float64) != 1_450_000 {
		t.Fatalf("approved price not recorded: %v", mission)
	}
	assertNoFloor(t, "bot brief", mission["bot_brief"].(string))
	if code, _ := call(SalesConsoleAnswer, http.MethodPost, missionID+"/answer", tester, "member", map[string]any{"text": "ok"}); code != http.StatusConflict {
		t.Fatalf("second answer without a question: %d", code)
	}

	// The deal: the confirmation is shown, no draft is saved or sent.
	deps := salesMissionDeps{
		notify: func(context.Context, *engine.GroupPermissionContext, string) error {
			t.Fatal("console sent a confirmation")
			return nil
		},
		freshStock: fixedStock(map[string]float64{"FF800-2205": 140}),
	}
	closing := turn("c3")
	raw := map[string]json.RawMessage{}
	for k, v := range map[string]any{"mission_id": missionID, "outcome": "agreed", "price": 1_450_000, "quantity": 100} {
		b, _ := json.Marshal(v)
		raw[k] = b
	}
	res := runSalesMissionTool(ctx, tenant, &closing, agents.ToolSalesMissionClose, raw, deps)
	if text := res["content"].([]gin.H)[0]["text"].(string); !strings.Contains(text, "zalo_rich_message_sent_directly") {
		t.Fatalf("console agreement: %s", text)
	}
	var drafts int64
	db.DB.Model(&models.OrderAction{}).Where("tenant_id = ?", tenant).Count(&drafts)
	if drafts != 0 {
		t.Fatalf("console saved %d order drafts", drafts)
	}

	// The customer answers XÁC NHẬN: won, Cloudify untouched.
	code, body = call(NewSalesConsoleMessage(&config.Config{}), http.MethodPost, missionID+"/message", tester, "member", map[string]any{"message": "xác nhận"})
	if code != http.StatusOK || body["confirmed"] != true {
		t.Fatalf("console XÁC NHẬN: %d %v", code, body)
	}
	state := body["state"].(map[string]any)
	if state["mission"].(map[string]any)["status"] != salesmissions.StatusWon {
		t.Fatalf("after XÁC NHẬN: %v", state["mission"])
	}
	kinds := map[string]int{}
	for _, e := range state["events"].([]any) {
		kinds[e.(map[string]any)["kind"].(string)]++
	}
	for _, k := range []string{salesmissions.EventOffer, salesmissions.EventAskedManager, salesmissions.EventManagerAnswer,
		salesmissions.EventAgreed, salesmissions.EventConfirmPreview, salesmissions.EventReportPreview, salesmissions.EventOrderWritten} {
		if kinds[k] == 0 {
			t.Errorf("console history lacks %s: %v", k, kinds)
		}
	}

	// Ending the test chat removes it.
	if code, _ := call(DeleteSalesConsoleSession, http.MethodDelete, missionID, tester, "member", nil); code != http.StatusOK {
		t.Fatalf("delete console: %d", code)
	}
	var left int64
	db.DB.Model(&models.SalesMissionEvent{}).Where("mission_id = ?", missionID).Count(&left)
	if left != 0 {
		t.Fatalf("%d events left after delete", left)
	}
}
