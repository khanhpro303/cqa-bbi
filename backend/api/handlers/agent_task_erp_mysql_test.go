package handlers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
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
	// partnerDelay holds the partner search; callTimeout bounds a tool call.
	partnerDelay, callTimeout time.Duration
	// prompt and guides are what the last run's agent was told: its system
	// prompt, and the guides that came with tool results.
	prompt string
	guides []string
	// input is the task as that agent read it.
	input string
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
		for _, m := range []any{&models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTaskFileReading{}, &models.AgentTask{}, &models.ActivityLog{}, &models.UserTenant{},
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
			select {
			case <-time.After(f.partnerDelay):
			case <-req.Context().Done():
				return
			}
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
	// The workspace's only OA, ready to send: a turn without a channel is
	// taken for one of its chats.
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"a","app_secret":"s","access_token":"t","refresh_token":"r","oa_id":"o"}`), stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	create(&models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "oa-" + f.tenant[:8],
		IsActive: true, CredentialsEncrypted: credentials, Metadata: "{}"})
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

// as sends a request to the task and assistant pages' API as a person of the
// workspace.
func (f *taskERPFixture) as(user, role, permissions, method, path string, body any) (int, string) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("tenant_id", f.tenant)
		c.Set("user_id", user)
		c.Set("tenant_role", role)
		c.Set("tenant_permissions", permissions)
	})
	AgentTasksAPI{Sessions: NewAgentSessionsAPI().Hub}.Register(&r.RouterGroup)
	RegisterPersonalAssistantRoutes(&r.RouterGroup, f.cfg)
	payload, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(payload)))
	return w.Code, w.Body.String()
}

// taskToolCall calls an MCP tool (method tools/list without a name) as the
// running task and returns the text the agent reads.
type taskToolCall func(tool string, args map[string]any) (string, bool)

// run gives the agent a task and makes one run of it through script.
func (f *taskERPFixture) run(t *testing.T, script func(call taskToolCall, tools []string)) models.AgentTask {
	t.Helper()
	limits, _, err := agenttask.LoadLimits(t.Context(), db.DB, f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	task, err := AgentTaskStore().CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: f.agentID, Goal: "Tra cứu " + pkg.NewUUID()}, "user-1", limits)
	if err != nil {
		t.Fatal(err)
	}
	return f.runTask(t, task.ID, script)
}

// runTask makes one run of a given task through script, which ends it.
func (f *taskERPFixture) runTask(t *testing.T, id string, script func(call taskToolCall, tools []string)) models.AgentTask {
	t.Helper()
	task := f.runOnce(t, id, script)
	if task.Status != agenttask.Succeeded {
		t.Fatalf("task = %s %q", task.Status, task.Error)
	}
	return task
}

// runOnce makes one run of a given task through script, which may leave it
// waiting.
func (f *taskERPFixture) runOnce(t *testing.T, id string, script func(call taskToolCall, tools []string)) models.AgentTask {
	t.Helper()
	ctx := context.Background()
	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	defer agents.RegisterRuntime(agents.RuntimeNative, old)
	mcp := ERPMCPHandler()
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
		rpc := func(method, tool string, args map[string]any) map[string]any {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{"name": tool, "arguments": args}})
			callCtx, cancel := context.WithTimeout(ctx, cmp.Or(f.callTimeout, time.Minute))
			defer cancel()
			req := httptest.NewRequestWithContext(callCtx, http.MethodPost, "/mcp/erp/"+f.tenant, bytes.NewReader(body))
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
		f.prompt, f.input, f.guides = in.SystemPrompt, in.Input, nil
		var listed []string
		for _, tool := range rpc("tools/list", "", nil)["tools"].([]any) {
			listed = append(listed, tool.(map[string]any)["name"].(string))
		}
		script(func(tool string, args map[string]any) (string, bool) {
			result := rpc("tools/call", tool, args)
			failed, _ := result["isError"].(bool)
			content := result["content"].([]any)
			for _, guide := range content[1:] {
				f.guides = append(f.guides, guide.(map[string]any)["text"].(string))
			}
			return content[0].(map[string]any)["text"].(string), failed
		}, listed)
		cost := 0.25
		return agents.RunResult{Text: "xong", Usage: agents.Usage{Provider: "openai", Model: "gpt-5-mini", InputTokens: 1200, OutputTokens: 80, HasUsage: true, ReportedCostUSD: &cost}}, nil
	}))
	store := AgentTaskStore()
	if err := (agenttask.Runner{Store: store, Exec: AgentTaskExec(f.cfg)}).Run(ctx, f.tenant, id); err != nil {
		t.Fatal(err)
	}
	task, err := store.Get(ctx, f.tenant, id)
	if err != nil {
		t.Fatal(err)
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
			if strings.Contains(text, "zalo_rich_message_sent_directly") || !failed || !strings.Contains(text, "LS2 FF901") || !strings.Contains(text, "exact_web_name=true") {
				t.Errorf("exact=%t: the agent cannot tell what to pass next: %s", exact, text)
			}
			if strings.Contains(text, "inventory_by_line") {
				t.Errorf("exact=%t: the agent is sent to a tool it does not have: %s", exact, text)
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
	deliveryFetch = func(ctx context.Context, _ string, _, _ time.Time) ([]map[string]any, error) {
		if !pkg.CloudifyBackground(ctx) {
			t.Error("a task's ERP read takes a slot from the ones chats wait for")
		}
		return nil, nil
	}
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
			{"a code of two customers", agents.ToolLookupOrder, map[string]any{"search": "S001"}, true, []string{"more_detail_needed", "S001_1", "S001_2"}, []string{"ĐH000016", "hoặc nhắn"}},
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

	// The run is in the cost logs, under its agent and who gave the task, and
	// not among the chatbot's spend.
	var costs []models.AIUsageLog
	if err := db.DB.Where("tenant_id = ? AND task = ?", f.tenant, agentTaskCostTask).Find(&costs).Error; err != nil || len(costs) != 1 {
		t.Fatalf("cost rows = %+v, %v", costs, err)
	}
	if c := costs[0]; c.CostUSD != 0.25 || c.CostUSD != task.SpentUSD || c.AgentKey != "tra-cuu" || c.SenderExternalID != "user-1" || c.SenderName != "Người giao" ||
		c.InputTokens != 1200 || c.OutputTokens != 80 || c.Source != "job" || c.AgentType != "" {
		t.Errorf("cost row = %+v, task spent %v", c, task.SpentUSD)
	}
	if label := aiCostPurposeOf(agentTaskCostTask).Label; label == agentTaskCostTask {
		t.Errorf("cost label = %q", label)
	}
}

// Every agent gets the lookup rules of a task: with its first lookup, or in
// the prompt when its guides are kept there. Never the ones of a chat.
func TestAgentTaskLookupRulesReachTheAgentMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{agents.ToolLookupOrder, agents.ToolLookupCustomerDebt})
	for _, resource := range []string{"orders", "debt"} {
		f.scope(t, resource, "all")
	}
	for _, inline := range []bool{false, true} {
		agent, err := agents.GetAgent(context.Background(), f.tenant, f.agentID)
		if err != nil {
			t.Fatal(err)
		}
		agent.Options.InlineGuides = inline
		if _, err := agents.SaveAgent(context.Background(), f.tenant, "admin", agent); err != nil {
			t.Fatal(err)
		}
		f.run(t, func(call taskToolCall, _ []string) {
			call(agents.ToolLookupOrder, map[string]any{"search": "ĐH000016"})
			call(agents.ToolLookupCustomerDebt, map[string]any{"customer_code": "S001_1"})
		})
		told, silent := strings.Join(f.guides, "\n"), f.prompt
		if inline {
			told, silent = silent, told
		}
		for _, rule := range []string{engine.OrderLookupTaskCalls, "Công cụ công nợ duy nhất là lookup_customer_debt"} {
			if strings.Count(told, rule) != 1 || strings.Contains(silent, rule) {
				t.Errorf("inline=%t: rule %q told %d times: %s", inline, rule, strings.Count(told, rule), told)
			}
		}
		if strings.Contains(told, "NHÂN VIÊN TRA ĐƠN") || strings.Contains(told, "CHẾ ĐỘ NHÂN VIÊN") {
			t.Errorf("inline=%t: a chat's rules on a task: %s", inline, told)
		}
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
// show them: customers' names take the CRM, a customer's debt the report.
func TestAgentTaskLookupsFollowThePersonMySQL(t *testing.T) {
	savedShipments := shipmentToolVisible
	shipmentToolVisible = func(string) bool { return true }
	t.Cleanup(func() { shipmentToolVisible = savedShipments })
	lookups := []string{"find_customer", agents.ToolLookupOrder, agents.ToolLookupCustomerDebt, agents.ToolLookupDelivery, agents.ToolLookupShipment}
	f := newTaskERPFixture(t, lookups)
	for _, resource := range []string{"orders", "customers", "debt"} {
		f.scope(t, resource, "all")
	}
	for permissions, want := range map[string][]string{
		`{"ai_agent_management":"rw","orders":"r"}`:                                      {},
		`{"ai_agent_management":"rw","crm":"r"}`:                                         {"find_customer"},
		`{"ai_agent_management":"rw","orders":"r","crm":"r"}`:                            {"find_customer", agents.ToolLookupOrder, agents.ToolLookupDelivery},
		`{"ai_agent_management":"rw","jobs":"r","crm":"r"}`:                              {"find_customer", agents.ToolLookupCustomerDebt},
		`{"ai_agent_management":"rw","dropship":"r"}`:                                    {agents.ToolLookupShipment},
		`{"ai_agent_management":"rw","orders":"r","dropship":"r","jobs":"r","crm":"rw"}`: lookups,
	} {
		if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").
			Updates(map[string]any{"role": "member", "permissions": permissions}).Error; err != nil {
			t.Fatal(err)
		}
		f.run(t, func(call taskToolCall, listed []string) {
			for _, tool := range lookups {
				if slices.Contains(listed, tool) != slices.Contains(want, tool) {
					t.Errorf("%s: tools = %v, want %v", permissions, listed, want)
				}
				if slices.Contains(want, tool) {
					continue
				}
				if text, failed := call(tool, map[string]any{"search": "S001", "customer_code": "S001_1"}); !failed || strings.Contains(text, "Huy") {
					t.Errorf("%s: %s answered %s", permissions, tool, text)
				}
			}
		})
	}
}

// Colleagues follow every task, but what a run read about customers takes
// the rights the app's own pages ask for: results, questions, history and
// files. The person who gave the task always sees it.
func TestAgentTaskCustomerDataNeedsItsRightsMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{"inventory_by_sku", agents.ToolLookupCustomerDebt})
	f.scope(t, "debt", "all")
	f.scope(t, "inventory", "all")
	readDebt := f.run(t, func(call taskToolCall, _ []string) {
		if text, failed := call(agents.ToolLookupCustomerDebt, map[string]any{"customer_code": "S001_1"}); failed {
			t.Fatalf("debt: %s", text)
		}
		if text, failed := call(agents.ToolCreateFile, map[string]any{"name": "cong-no", "format": "csv", "columns": []string{"KH", "Nợ"}, "rows": [][]any{{"S001_1", 1500}}}); failed {
			t.Fatalf("file: %s", text)
		}
	})
	readStock := f.run(t, func(call taskToolCall, _ []string) { call("inventory_by_sku", map[string]any{"search": "FF901-M"}) })
	if readDebt.DataPermissions != "jobs,crm" || readStock.DataPermissions != "" {
		t.Fatalf("data permissions = %q and %q", readDebt.DataPermissions, readStock.DataPermissions)
	}
	files, err := AgentTaskStore().Files(context.Background(), f.tenant, readDebt.ID)
	if err != nil || len(files) != 1 {
		t.Fatalf("files = %v %v", files, err)
	}
	// A sub-task waits for an answer: its question holds what it read.
	until := time.Now().Add(time.Hour)
	question, _ := json.Marshal(agenttask.Question{Kind: agenttask.AskQuestion, Text: "Nợ 1500, gửi ai?", Until: &until})
	child := readDebt
	child.ID, child.ParentID, child.Depth, child.GoalHash, child.Goal = pkg.NewUUID(), readDebt.ID, 1, pkg.NewUUID(), "Nhắc nợ 1500"
	child.Status, child.Question, child.DataPermissions = agenttask.WaitingHuman, question, ""
	child.WaitUntil, child.EndedAt = &until, nil
	if err := db.DB.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	// So may the root's own error and question, which the list carries too.
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", readDebt.ID).UpdateColumns(map[string]any{"error": "Còn nợ 1500", "question": question}).Error; err != nil {
		t.Fatal(err)
	}

	as := func(user, role, permissions, method, path string, body any) (int, string) {
		return f.as(user, role, permissions, method, "/agent-tasks"+path, body)
	}
	const agentsOnly, withCRM, withBoth = `{"ai_agent_management":"rw"}`, `{"ai_agent_management":"rw","crm":"rw"}`, `{"ai_agent_management":"rw","crm":"r","jobs":"r"}`
	for _, viewer := range []struct {
		name, user, role, permissions string
		sees                          bool
	}{
		{"a colleague with agent rights only", "user-2", "member", agentsOnly, false},
		{"a colleague with half of the rights", "user-2", "member", withCRM, false},
		{"a colleague with the rights", "user-3", "member", withBoth, true},
		{"the person who gave it", "user-1", "member", agentsOnly, true},
		{"the owner", "user-4", "owner", "", true},
	} {
		get := func(path string) (int, string) {
			return as(viewer.user, viewer.role, viewer.permissions, http.MethodGet, path, nil)
		}
		_, tree := get("/" + readDebt.ID)
		_, fromChild := get("/" + child.ID)
		_, inbox := get("/inbox")
		_, list := get("")
		for what, body := range map[string]string{"tree": tree, "tree of the sub-task": fromChild, "inbox": inbox, "list": list} {
			if strings.Contains(body, "1500") != viewer.sees {
				t.Errorf("%s, %s: %s", viewer.name, what, body)
			}
		}
		if !strings.Contains(tree, readDebt.Goal) || !strings.Contains(list, readDebt.ID) || strings.Contains(tree, `"restricted":true`) == viewer.sees ||
			strings.Contains(list, `"restricted":true`) == viewer.sees || strings.Contains(tree, "cong-no") != viewer.sees {
			t.Errorf("%s: tree = %s\nlist = %s", viewer.name, tree, list)
		}
		want := map[bool]int{true: http.StatusOK, false: http.StatusForbidden}[viewer.sees]
		if code, body := get("/" + readDebt.ID + "/files/" + files[0].ID); code != want {
			t.Errorf("%s: file = %d %s", viewer.name, code, body)
		}
		// Nothing about customers in it: open to all who see tasks, as before.
		if _, stock := get("/" + readStock.ID); !strings.Contains(stock, `"result":"xong"`) || strings.Contains(stock, "restricted") {
			t.Errorf("%s: stock task = %s", viewer.name, stock)
		}
		if !viewer.sees {
			if code, body := as(viewer.user, viewer.role, viewer.permissions, http.MethodPost, "/"+child.ID+"/answer", map[string]any{"text": "Gửi tôi"}); code != http.StatusForbidden {
				t.Errorf("%s: answer = %d %s", viewer.name, code, body)
			}
		}
	}
	if code, body := as("user-3", "member", withBoth, http.MethodPost, "/"+child.ID+"/answer", map[string]any{"text": "Gửi kế toán"}); code != http.StatusOK {
		t.Errorf("answer with the rights = %d %s", code, body)
	}
	var answered models.AgentTaskEvent
	if err := db.DB.Where("task_id = ? AND kind = ?", child.ID, agenttask.EventAnswered).Take(&answered).Error; err != nil || len(answered.Data) != 0 {
		t.Errorf("an answer on the page is kept with data %s (%v)", answered.Data, err)
	}

	// A sub-task's read marks the whole tree, once per right.
	ctx := context.Background()
	for range 2 {
		if err := AgentTaskStore().NoteDataRead(ctx, f.tenant, child.ID, []string{"orders", "crm"}); err != nil {
			t.Fatal(err)
		}
	}
	if root, err := AgentTaskStore().Get(ctx, f.tenant, readDebt.ID); err != nil || root.DataPermissions != "jobs,crm,orders" {
		t.Errorf("tree after a sub-task's read = %q %v", root.DataPermissions, err)
	}

	// A run that reads customers' data while a colleague opens the page: what
	// it wrote meanwhile stays hidden.
	const hook = "test:read_meanwhile"
	if err := db.DB.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "agent_task_files" {
			if err := AgentTaskStore().NoteDataRead(ctx, f.tenant, readStock.ID, []string{"crm"}); err != nil {
				t.Error(err)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, body := as("user-2", "member", agentsOnly, http.MethodGet, "/"+readStock.ID, nil)
	if err := db.DB.Callback().Query().Remove(hook); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, `"result"`) || !strings.Contains(body, `"restricted":true`) {
		t.Errorf("page opened during the read = %s", body)
	}

	// No mark, no read.
	if err := db.DB.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if set, ok := tx.Statement.Dest.(map[string]any); ok && set["data_permissions"] != nil {
			_ = tx.AddError(errors.New("the mark cannot be written"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.DB.Callback().Update().Remove(hook) }()
	before := f.called("/th_cong_no_phai_thu/search")
	f.run(t, func(call taskToolCall, _ []string) {
		if text, failed := call(agents.ToolLookupCustomerDebt, map[string]any{"customer_code": "S001_1"}); !failed || !strings.Contains(text, "tool_unavailable") {
			t.Errorf("unmarked read = %s", text)
		}
	})
	if after := f.called("/th_cong_no_phai_thu/search"); after != before {
		t.Error("the ERP was read without the mark")
	}
}

// A read that hangs ends with the run's deadline: past it, the lease would
// lapse and the task would run a second time.
func TestAgentTaskPartnerSearchEndsWithTheRunMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{"find_customer"})
	f.scope(t, "customers", "all")
	f.partnerDelay, f.callTimeout = 10*time.Second, 500*time.Millisecond
	f.run(t, func(call taskToolCall, _ []string) {
		started := time.Now()
		if text, failed := call("find_customer", map[string]any{"search": "Huy"}); !failed {
			t.Errorf("find_customer = %s", text)
		}
		if took := time.Since(started); took > 5*time.Second {
			t.Errorf("find_customer outlived the run: %s", took)
		}
	})
}

// A task run is nobody's chat: no OA adapter, no conversation state, and a
// narrowed scope reads no delivery even when no customer is named.
func TestAgentTaskHasNoChatMySQL(t *testing.T) {
	f := newTaskERPFixture(t, nil)
	run := &engine.GroupPermissionContext{TenantID: f.tenant, AgentType: agents.TierPrivate, AgentTaskID: "task"}
	if _, channel, err := loadActiveZaloOAAdapter(f.tenant); err != nil || channel == nil {
		t.Fatalf("the fixture's OA cannot send: %v", err)
	}
	if _, _, err := loadZaloOAAdapterFor(f.tenant, run); !errors.Is(err, errTaskNoChat) {
		t.Errorf("adapter for a task run: %v", err)
	}
	if key, err := erpCustomerStateKey(f.tenant, run); err == nil {
		t.Errorf("state key of a task run = %q", key)
	}
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		client := redis.NewClient(&redis.Options{Addr: addr})
		previous := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
		_, channel, _ := loadActiveZaloOAAdapter(f.tenant)
		storePendingDisambiguationOptions(context.Background(), f.tenant, run, []channels.ZaloOAButton{{Payload: "FF901-M"}})
		if keys := client.Keys(context.Background(), "zalo_session:"+channel.ID+"*").Val(); len(keys) != 0 {
			t.Errorf("a task run left a menu in a chat: %v", keys)
		}
	}
	for scope, open := range map[string]bool{"all": true, "assigned": false, "own": false} {
		f.scope(t, "orders", scope)
		grant, err := engine.ResolvePrivateERPPermissions(context.Background(), f.tenant)
		if err != nil {
			t.Fatal(err)
		}
		grant.AgentTaskID = "task"
		if _, _, err := deliveryCustomerScope(&grant, ""); (err == nil) != open {
			t.Errorf("delivery lists with scope %s: %v", scope, err)
		}
	}
}
