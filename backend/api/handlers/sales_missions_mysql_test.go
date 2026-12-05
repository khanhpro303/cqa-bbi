package handlers

import (
	"context"
	"encoding/json"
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
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// floorForms are the ways the floor price (1,500,000) could be written. None
// may reach the agent: not in the tool list, not in a tool result, not in
// the prompt.
var floorForms = []string{"1500000", "1.500.000", "1,500,000", "1500k", "1.500k", "1tr5"}

func assertNoFloor(t *testing.T, where, text string) {
	t.Helper()
	for _, f := range floorForms {
		if strings.Contains(text, f) {
			t.Fatalf("%s leaks the floor price (%s): %s", where, f, text)
		}
	}
}

// The user's example end to end: a manager gives the bot 100 FF800 2205 for
// S062 at 1,700k with a 1,500k floor; the bot negotiates through the MCP
// server and closes; the confirmation carries the agreed price; the mission
// is won once Cloudify has the order.
func TestSalesMissionNegotiationMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })

	ctx := context.Background()
	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "sm-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_agent_erp_token_public", ValuePlain: "mission-agent", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: tenant, MA: "FF800-2205", TEN: "LS2 FF800 Storm 2205", DVT: "Cái", DON_GIA_BAN: 2_030_000, CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "S062", HO_VA_TEN: "Cửa hàng Minh Anh", CreatedAt: now, UpdatedAt: now}).Error)
	t.Cleanup(func() {
		for _, m := range []any{&models.SalesMissionEvent{}, &models.SalesMission{}, &models.OrderAction{}, &models.CachedProduct{}, &models.CachedCustomer{}, &models.AppSetting{}, &models.Channel{}, &models.ERPAuditLog{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	// The manager creates the mission on the page.
	w, body := agentsTestRequest(t, CreateSalesMission, http.MethodPost, "", tenant, "owner", map[string]any{
		"customer_code": "s062", "sku": "FF800-2205", "quantity": 100, "opening_price": 1_700_000,
		"floor_price": 1_500_000, "max_step": 70_000, "brief": "Hàng tồn cuối mùa, tem đẹp. Khách hay lấy số lượng lớn.",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %v", w.Code, body)
	}
	missionID := body["mission"].(map[string]any)["id"].(string)
	if got := body["mission"].(map[string]any)["list_price"].(float64); got != 2_030_000 {
		t.Fatalf("list price from ERP cache = %v", got)
	}
	// A floor price in the bot's notes is refused.
	if w, body := agentsTestRequest(t, CreateSalesMission, http.MethodPost, "", tenant, "owner", map[string]any{
		"customer_code": "S062", "sku": "FF800-2205", "quantity": 100, "opening_price": 1_700_000,
		"floor_price": 1_500_000, "brief": "đừng bán dưới 1tr5",
	}); w.Code != http.StatusUnprocessableEntity || body["field"] != "brief" {
		t.Fatalf("floor in brief accepted: %d %v", w.Code, body)
	}

	signed := func(p engine.GroupPermissionContext) string {
		p.TenantID = tenant
		if p.AgentType == "" {
			p.AgentType = "public"
		}
		token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
		must(err)
		return token
	}
	missionTools := []string{agents.ToolSalesMissionOffer, agents.ToolSalesMissionClose, "search_products"}
	customer := engine.GroupPermissionContext{
		TenantID: tenant, AgentType: "public", CustomerCode: "S062", CustomerCodes: []string{"S062"}, ZaloUserID: "zalo-s062", ChannelID: channel,
		AgentKey: "sales", AgentTools: missionTools, TurnID: "turn-1",
	}
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	rpc := func(permission, method string, params any) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", "mission-agent")
		req.Header.Set("X-Permission-Token", permission)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Body.String()
	}
	listed := func(p engine.GroupPermissionContext) string { return rpc(signed(p), "tools/list", map[string]any{}) }

	// Tools are listed only for the mission's customer, on an agent turn
	// whose agent has them.
	if out := listed(customer); !strings.Contains(out, agents.ToolSalesMissionOffer) || !strings.Contains(out, agents.ToolSalesMissionClose) {
		t.Fatalf("mission tools not listed for S062: %s", out)
	} else {
		assertNoFloor(t, "tools/list", out)
	}
	other := customer
	other.CustomerCode, other.CustomerCodes = "S999", []string{"S999"}
	noTools := customer
	noTools.AgentTools = []string{"search_products"}
	legacy := customer
	legacy.AgentKey, legacy.AgentTools = "", nil
	dry := customer
	dry.DryRun = true
	for name, p := range map[string]engine.GroupPermissionContext{"other customer": other, "agent without tools": noTools, "AI Engine bot": legacy, "test console": dry} {
		if out := listed(p); strings.Contains(out, "sales_mission") {
			t.Errorf("%s sees mission tools: %s", name, out)
		}
	}
	// Another customer cannot drive the mission by id.
	if out := rpc(signed(other), "tools/call", map[string]any{"name": agents.ToolSalesMissionOffer, "arguments": map[string]any{"mission_id": missionID, "price": 1_650_000}}); !strings.Contains(out, "mission_not_found") {
		t.Fatalf("other customer reached the mission: %s", out)
	}

	// The prompt block: the brief, no floor.
	p := customer
	block := salesmissions.PromptBlock(ctx, tenant, &p)
	if !strings.Contains(block, missionID) || !strings.Contains(block, "1.700.000") {
		t.Fatalf("prompt block: %s", block)
	}
	assertNoFloor(t, "prompt", block)

	offer := func(turn string, args map[string]any) map[string]any {
		t.Helper()
		pc := customer
		pc.TurnID = turn
		args["mission_id"] = missionID
		out := rpc(signed(pc), "tools/call", map[string]any{"name": agents.ToolSalesMissionOffer, "arguments": args})
		assertNoFloor(t, "offer result", out)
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
	// Customer asks 1,400k; the bot tries 1,450k: refused without a number.
	if got := offer("turn-1", map[string]any{"customer_price": 1_400_000, "price": 1_450_000}); got["allowed"] != false || got["code"] != "below_limit" {
		t.Fatalf("below floor: %v", got)
	}
	if got := offer("turn-1", map[string]any{"price": 1_650_000}); got["allowed"] != true {
		t.Fatalf("first concession: %v", got)
	}
	if got := offer("turn-1", map[string]any{"price": 1_620_000}); got["allowed"] != false || got["code"] != "one_concession_per_message" {
		t.Fatalf("second concession in one message: %v", got)
	}
	if got := offer("turn-2", map[string]any{"price": 1_560_000}); got["allowed"] != false || got["code"] != "step_too_large" {
		t.Fatalf("step: %v", got)
	}

	// Internbot rehearses without recording anything.
	sim := customer
	sim.Simulate, sim.TurnID = true, "internbot-erp:x"
	before, _, _ := salesmissions.Get(ctx, tenant, missionID)
	simOut := rpc(signed(sim), "tools/call", map[string]any{"name": agents.ToolSalesMissionOffer, "arguments": map[string]any{"mission_id": missionID, "price": 1_600_000}})
	after, _, _ := salesmissions.Get(ctx, tenant, missionID)
	if !strings.Contains(simOut, "simulated") || after.CurrentOffer != before.CurrentOffer || after.Offers != before.Offers {
		t.Fatalf("simulation wrote: %s before=%v after=%v", simOut, before.CurrentOffer, after.CurrentOffer)
	}

	// Close: part of the lot refused, the whole lot at 1,620k accepted.
	var pushed string
	deps := salesMissionDeps{
		notify: func(_ context.Context, _ *engine.GroupPermissionContext, text string) error {
			pushed = text
			return nil
		},
		freshStock: func(context.Context) (map[string]float64, bool) { return map[string]float64{"FF800-2205": 140}, true },
	}
	closeCall := func(turn string, args map[string]any) map[string]any {
		t.Helper()
		pc := customer
		pc.TurnID = turn
		args["mission_id"] = missionID
		raw := map[string]json.RawMessage{}
		for k, v := range args {
			b, _ := json.Marshal(v)
			raw[k] = b
		}
		res := runSalesMissionTool(ctx, tenant, &pc, agents.ToolSalesMissionClose, raw, deps)
		text := res["content"].([]gin.H)[0]["text"].(string)
		assertNoFloor(t, "close result", text)
		var got map[string]any
		must(json.Unmarshal([]byte(text), &got))
		return got
	}
	if got := closeCall("turn-3", map[string]any{"outcome": "agreed", "price": 1_620_000, "quantity": 60}); got["code"] != "whole_lot" {
		t.Fatalf("partial lot: %v", got)
	}
	if got := closeCall("turn-3", map[string]any{"outcome": "agreed", "price": 1_620_000, "quantity": 100, "note": "Lấy cả lô, giao tuần này"}); got["message"] != "zalo_rich_message_sent_directly" {
		t.Fatalf("agreement: %v", got)
	}
	if !strings.Contains(pushed, "1.620.000") || !strings.Contains(pushed, "162.000.000") || !strings.Contains(pushed, orderactions.ConfirmationInstruction) {
		t.Fatalf("confirmation: %s", pushed)
	}
	m, _, err := salesmissions.Get(ctx, tenant, missionID)
	must(err)
	if m.Status != salesmissions.StatusAwaitingConfirm || m.OrderActionID == "" || m.AgreedPrice != 1_620_000 {
		t.Fatalf("after agreement: %+v", m)
	}
	var action models.OrderAction
	must(db.DB.Where("id = ?", m.OrderActionID).First(&action).Error)
	var payload struct {
		Customer string `json:"MA_KHACH_HANG"`
		Lines    []struct {
			SKU   string  `json:"MA_HANG"`
			Qty   float64 `json:"SO_LUONG"`
			Price float64 `json:"DON_GIA"`
		} `json:"DON_DAT_HANG_CHI_TIET"`
	}
	must(json.Unmarshal([]byte(action.Payload), &payload))
	if payload.Customer != "S062" || len(payload.Lines) != 1 || payload.Lines[0].Price != 1_620_000 || payload.Lines[0].Qty != 100 {
		t.Fatalf("draft payload: %s", action.Payload)
	}
	if action.WorkKey != engine.BuildSessionKey(channel, "zalo-s062", "") || action.Status != orderactions.StatusPending {
		t.Fatalf("draft not confirmable from the chat: %+v", action)
	}

	// The customer confirms and Cloudify writes the order.
	must(db.DB.Model(&models.OrderAction{}).Where("id = ?", action.ID).Updates(map[string]any{"status": orderactions.StatusDone, "order_code": "CQA-TEST1"}).Error)
	m, events, err := salesmissions.Get(ctx, tenant, missionID)
	must(err)
	if m.Status != salesmissions.StatusWon || m.OrderCode != "CQA-TEST1" {
		t.Fatalf("after commit: %+v", m)
	}
	kinds := map[string]int{}
	for _, e := range events {
		kinds[e.Kind]++
	}
	for _, k := range []string{salesmissions.EventCreated, salesmissions.EventCustomerBid, salesmissions.EventOfferRefused, salesmissions.EventOffer, salesmissions.EventAgreed, salesmissions.EventOrderDraft, salesmissions.EventOrderWritten} {
		if kinds[k] == 0 {
			t.Errorf("history lacks %s: %v", k, kinds)
		}
	}
	// A finished mission no longer reaches the bot.
	if out := listed(customer); strings.Contains(out, "sales_mission") {
		t.Fatalf("won mission still listed: %s", out)
	}
	if _, err := salesmissions.Update(ctx, tenant, missionID, "u", salesmissions.Input{CustomerCode: "S062", SKU: "FF800-2205", Quantity: 100, OpeningPrice: 1_700_000, FloorPrice: 1_500_000}); err != salesmissions.ErrClosed {
		t.Fatalf("edit after win: %v", err)
	}
}
