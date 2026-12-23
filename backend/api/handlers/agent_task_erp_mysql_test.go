package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// taskERPFixture is a workspace with ERP on, a line of two SKUs, two
// customers whose codes share a prefix, a Zalo OA channel, and an agent
// whose task runs call the ERP MCP server.
type taskERPFixture struct {
	tenant  string
	agentID string
	cfg     *config.Config
	// calls are the Cloudify endpoints the runs reached.
	mu    sync.Mutex
	calls []string
}

func (f *taskERPFixture) called(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool { return !strings.HasSuffix(c, path) }))
}

func newTaskERPFixture(t *testing.T, tools []string) *taskERPFixture {
	t.Helper()
	f := &taskERPFixture{tenant: connectAgentsConsoleMySQL(t), cfg: &config.Config{EncryptionKey: stockFixtureSigningKey}}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTask{}, &models.ActivityLog{}, &models.UserTenant{},
			&models.CachedProduct{}, &models.CachedCustomer{}, &models.ERPEndpoint{}, &models.ERPAuditLog{}, &models.Channel{}, &models.Job{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	create := func(record any) {
		t.Helper()
		if err := db.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, req.URL.Path)
		f.mu.Unlock()
		today := pkg.ToVN(time.Now()).Format("2006-01-02") + " 09:00:00"
		reply := func(rows ...map[string]any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "success": true, "count": len(rows), "data": rows})
		}
		switch req.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/saorders/search":
			reply(map[string]any{"SO_DON_HANG": "ĐH000016", "MA_KHACH_HANG": []any{1, "S001_1 - Huy"}, "TEN_KHACH_HANG": "Huy", "TRANG_THAI": "0", "THOI_GIAN_TAO": today},
				map[string]any{"SO_DON_HANG": "ĐH000017", "MA_KHACH_HANG": []any{2, "S001_2 - Lan"}, "TEN_KHACH_HANG": "Lan", "TRANG_THAI": "2", "THOI_GIAN_TAO": today})
		case "/rest_api/private/partner/search":
			reply(map[string]any{"MA": "S001_1 - Huy", "HO_VA_TEN": "Huy"})
		case "/rest_api/private/th_cong_no_phai_thu/search":
			var request pkg.CloudifyCustomerDebtRequest
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil || request.CustomerCodes != "S001_1 - Huy" {
				t.Errorf("debt read for %q, %v: want the one customer asked for", request.CustomerCodes, err)
			}
			reply(map[string]any{"MA_KHACH_HANG": request.CustomerCodes, "HAN_TT": "2020-01-01", "SO_DU": 1500})
		default:
			reply()
		}
	}))
	t.Cleanup(server.Close)
	for key, value := range map[string]string{"erp_api_url": server.URL, "erp_api_username": "user", "erp_api_password": "fixture",
		"erp_private_active": "true", "ai_agent_erp_token_private": "private-token-" + f.tenant} {
		create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: key, ValuePlain: value})
	}
	for _, sku := range []string{"FF901-M", "FF901-L"} {
		create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: f.tenant, MA: sku, TEN: "LS2 FF901 " + sku, MA_CHA: "FF901", TEN_DONG_BO_WEB: "LS2 FF901"})
	}
	for i, code := range []string{"S001_1 - Huy", "S001_2 - Lan"} {
		create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ERP_ID: int64(100 + i), MA: code, HO_VA_TEN: strings.Split(code, " - ")[1]})
	}
	create(&models.Job{ID: pkg.NewUUID(), TenantID: f.tenant, JobType: CustomerDebtJobType, Name: "Công nợ", InputChannelIDs: "[]", Outputs: "[]",
		RulesConfig: `{"start_date":"2019-01-01","branch":"Fixture"}`})
	// The workspace's only OA: a prompt of a turn without a channel used to
	// go out through it.
	create(&models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "oa-" + f.tenant[:8],
		IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"})
	if err := db.DB.FirstOrCreate(&models.User{ID: "user-1", Email: "user-1@example.com", PasswordHash: "x", Name: "Người giao"}, "id = ?", "user-1").Error; err != nil {
		t.Fatal(err)
	}
	create(&models.UserTenant{UserID: "user-1", TenantID: f.tenant, Role: "owner"})
	if err := agentswitch.Set(db.DB, f.tenant, true); err != nil {
		t.Fatal(err)
	}
	agent, err := agents.SaveAgent(context.Background(), f.tenant, "admin", agents.Agent{Key: "tra-cuu", Name: "Tra cứu", Audience: "staff",
		Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là trợ lý.", IsActive: true, Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	f.agentID = agent.ID
	return f
}

// scope sets what the staff bot may read of a resource.
func (f *taskERPFixture) scope(t *testing.T, resource, scope string) {
	t.Helper()
	db.DB.Where("tenant_id = ? AND group_id = ? AND resource = ?", f.tenant, "private_bot", resource).Delete(&models.ERPEndpoint{})
	if err := db.DB.Create(&models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: f.tenant, GroupID: "private_bot", Resource: resource, IsEnabled: true, ScopeType: scope}).Error; err != nil {
		t.Fatal(err)
	}
}

// taskToolCall calls an MCP tool (method tools/list without a name) as the
// running task and returns the text the agent reads.
type taskToolCall func(tool string, args map[string]any) (string, bool)

// run gives the agent a task and makes one run of it through script.
func (f *taskERPFixture) run(t *testing.T, script func(call taskToolCall, tools []string)) models.AgentTask {
	t.Helper()
	ctx := context.Background()
	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	defer agents.RegisterRuntime(agents.RuntimeNative, old)
	mcp := ERPMCPHandler()
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
		rpc := func(method, tool string, args map[string]any) map[string]any {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{"name": tool, "arguments": args}})
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp/erp/"+f.tenant, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Permission-Token", in.PermissionToken)
			req.Header.Set("X-Agent-Token", in.AgentToken)
			res := httptest.NewRecorder()
			mcp.ServeHTTP(res, req)
			var out struct{ Result map[string]any }
			if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil || out.Result == nil {
				t.Fatalf("%s %s: %d %s", method, tool, res.Code, res.Body)
			}
			return out.Result
		}
		var listed []string
		for _, tool := range rpc("tools/list", "", nil)["tools"].([]any) {
			listed = append(listed, tool.(map[string]any)["name"].(string))
		}
		script(func(tool string, args map[string]any) (string, bool) {
			result := rpc("tools/call", tool, args)
			failed, _ := result["isError"].(bool)
			return result["content"].([]any)[0].(map[string]any)["text"].(string), failed
		}, listed)
		cost := 0.25
		return agents.RunResult{Text: "xong", Usage: agents.Usage{Provider: "openai", Model: "gpt-5-mini", InputTokens: 1200, OutputTokens: 80, HasUsage: true, ReportedCostUSD: &cost}}, nil
	}))
	store := AgentTaskStore()
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateRoot(ctx, agenttask.NewTask{TenantID: f.tenant, AgentID: f.agentID, Goal: "Tra cứu " + pkg.NewUUID()}, "user-1", limits)
	if err != nil {
		t.Fatal(err)
	}
	if err := (agenttask.Runner{Store: store, Exec: AgentTaskExec(f.cfg)}).Run(ctx, f.tenant, task.ID); err != nil {
		t.Fatal(err)
	}
	task, err = store.Get(ctx, f.tenant, task.ID)
	if err != nil || task.Status != agenttask.Succeeded {
		t.Fatalf("task = %s %q %v", task.Status, task.Error, err)
	}
	return task
}

// A line with several SKUs makes a chat ask "the line or one SKU?". A task
// has no chat: the agent reads the question and what to pass instead, and
// nothing goes out through the workspace's OA.
func TestAgentTaskStockOfManySKUsMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{"inventory_by_sku"})
	f.scope(t, "inventory", "all")
	f.run(t, func(call taskToolCall, _ []string) {
		for _, exact := range []bool{true, false} {
			text, failed := call("inventory_by_sku", map[string]any{"search": "LS2 FF901", "exact_web_name": exact})
			if strings.Contains(text, "zalo_rich_message_sent_directly") || !failed || !strings.Contains(text, "LS2 FF901") || !strings.Contains(text, "inventory_by_line") {
				t.Errorf("exact=%t: the agent cannot tell what to pass next: %s", exact, text)
			}
		}
	})
}

// The lookups a task may make: orders, customers, one customer's debt,
// delivery lists and shipments. The debt ledger by period stays out: with
// no customer it reads everyone's.
func TestAgentTaskLookupsMySQL(t *testing.T) {
	savedShipments := shipmentToolVisible
	shipmentToolVisible = func(string) bool { return true }
	savedDelivery := deliveryFetch
	deliveryFetch = func(context.Context, string, time.Time, time.Time) ([]map[string]any, error) { return nil, nil }
	t.Cleanup(func() { shipmentToolVisible, deliveryFetch = savedShipments, savedDelivery })

	lookups := []string{"find_customer", agents.ToolLookupOrder, agents.ToolLookupCustomerDebt, agents.ToolLookupDelivery, agents.ToolLookupShipment}
	f := newTaskERPFixture(t, append(slices.Clone(lookups), agents.ToolLookupDebt))
	for _, resource := range []string{"orders", "customers", "debt"} {
		f.scope(t, resource, "all")
	}
	today := pkg.ToVN(time.Now()).Format("2006-01-02")
	task := f.run(t, func(call taskToolCall, listed []string) {
		for _, want := range lookups {
			if !slices.Contains(listed, want) {
				t.Errorf("task tools %v lack %s", listed, want)
			}
		}
		if slices.Contains(listed, agents.ToolLookupDebt) {
			t.Errorf("the debt ledger by period is open to tasks: %v", listed)
		}
		if text, failed := call(agents.ToolLookupDebt, map[string]any{"search": "tháng này"}); !failed || !strings.Contains(text, "tool_not_allowed") {
			t.Errorf("lookup_debt ran on a task: %s", text)
		}
		for _, tc := range []struct {
			name, tool string
			args       map[string]any
			failed     bool
			want       []string
			never      []string
		}{
			{"one order", agents.ToolLookupOrder, map[string]any{"search": "ĐH000016"}, false, []string{"S001_1"}, []string{"ĐH000017"}},
			{"no customer", agents.ToolLookupOrder, map[string]any{"search": "đơn hàng"}, true, []string{"more_detail_needed", "customer_code"}, []string{"zalo_rich_message_sent_directly"}},
			{"a code of two customers", agents.ToolLookupOrder, map[string]any{"search": "S001"}, true, []string{"more_detail_needed", "S001_1", "S001_2"}, []string{"ĐH000016"}},
			// The question above belongs to its call: the next read does not
			// continue it, as a chat's next message would.
			{"dates only", agents.ToolLookupOrder, map[string]any{"from_date": today, "to_date": today}, true, []string{"more_detail_needed", "tất cả"}, []string{"ĐH000016"}},
			{"every customer", agents.ToolLookupOrder, map[string]any{"search": "tất cả", "from_date": today, "to_date": today}, false, []string{"ĐH000016", "ĐH000017"}, nil},
			{"one customer", agents.ToolLookupOrder, map[string]any{"customer_code": "S001_2", "from_date": today, "to_date": today}, false, []string{"ĐH000017"}, []string{"ĐH000016"}},
			{"customers", "find_customer", map[string]any{"search": "Huy"}, false, []string{"S001_1"}, nil},
			{"debt of one customer", agents.ToolLookupCustomerDebt, map[string]any{"customer_code": "S001_1"}, false, []string{"1500"}, nil},
			{"debt of nobody", agents.ToolLookupCustomerDebt, map[string]any{}, true, []string{"invalid_customer_code"}, nil},
			{"delivery lists", agents.ToolLookupDelivery, map[string]any{}, false, []string{`"count":0`}, nil},
			{"shipments", agents.ToolLookupShipment, map[string]any{}, false, []string{`"count":0`}, nil},
		} {
			text, failed := call(tc.tool, tc.args)
			if failed != tc.failed || slices.ContainsFunc(tc.want, func(s string) bool { return !strings.Contains(text, s) }) ||
				slices.ContainsFunc(tc.never, func(s string) bool { return strings.Contains(text, s) }) {
				t.Errorf("%s: failed = %t, answer = %s", tc.name, failed, text)
			}
		}
	})

	// The run is on the cost page, under its agent and who gave the task.
	var costs []models.AIUsageLog
	if err := db.DB.Where("tenant_id = ? AND task = ?", f.tenant, agentTaskCostTask).Find(&costs).Error; err != nil || len(costs) != 1 {
		t.Fatalf("cost rows = %+v, %v", costs, err)
	}
	if c := costs[0]; c.CostUSD != 0.25 || c.CostUSD != task.SpentUSD || c.AgentKey != "tra-cuu" || c.SenderExternalID != "user-1" || c.SenderName != "Người giao" ||
		c.AgentType != agents.TierPrivate || c.InputTokens != 1200 || c.OutputTokens != 80 || c.Source != "chatbot" {
		t.Errorf("cost row = %+v, task spent %v", c, task.SpentUSD)
	}
	if label := aiTaskCostLabel(agentTaskCostTask); label == agentTaskCostTask || label == botTurnCostLabel {
		t.Errorf("cost label = %q", label)
	}
}

// A staff bot narrowed to assigned customers has no such list on a task: it
// reads none of them, rather than everyone's.
func TestAgentTaskNarrowedScopeReadsNothingMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{"find_customer", agents.ToolLookupOrder, agents.ToolLookupCustomerDebt, agents.ToolLookupDelivery})
	for _, scope := range []string{"assigned", "own"} {
		for _, resource := range []string{"orders", "customers", "debt"} {
			f.scope(t, resource, scope)
		}
		f.run(t, func(call taskToolCall, _ []string) {
			for tool, args := range map[string]map[string]any{
				"find_customer":               {"search": "Huy"},
				agents.ToolLookupOrder:        {"search": "ĐH000016"},
				agents.ToolLookupCustomerDebt: {"customer_code": "S001_1"},
				agents.ToolLookupDelivery:     {"customer_code": "S001_1"},
			} {
				if text, failed := call(tool, args); !failed || strings.Contains(text, "Huy") {
					t.Errorf("%s with scope %s: %s", tool, scope, text)
				}
			}
		})
	}
	if n := f.called("/search"); n != 0 {
		t.Errorf("%d Cloudify reads with a narrowed scope", n)
	}
}

// The agent reads for the person who gave the task only what the app would
// show them: orders without CRM access give no customers and no debt.
func TestAgentTaskLookupsFollowThePersonMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{"find_customer", agents.ToolLookupOrder, agents.ToolLookupCustomerDebt})
	for _, resource := range []string{"orders", "customers", "debt"} {
		f.scope(t, resource, "all")
	}
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ?", f.tenant).
		Updates(map[string]any{"role": "member", "permissions": `{"ai_agent_management":"rw","orders":"r"}`}).Error; err != nil {
		t.Fatal(err)
	}
	f.run(t, func(call taskToolCall, listed []string) {
		if !slices.Contains(listed, agents.ToolLookupOrder) || slices.Contains(listed, "find_customer") || slices.Contains(listed, agents.ToolLookupCustomerDebt) {
			t.Errorf("tools for a person with orders only = %v", listed)
		}
		if text, failed := call("find_customer", map[string]any{"search": "Huy"}); !failed {
			t.Errorf("find_customer ran for a person without CRM access: %s", text)
		}
	})
}
