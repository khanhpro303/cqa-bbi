package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Only a turn of the in-app chat has the tool, whatever its token names.
func TestChartToolIsForTheInAppChatOnly(t *testing.T) {
	grant := func(change func(*engine.GroupPermissionContext)) mcpTurn {
		p := &engine.GroupPermissionContext{TenantID: "t", AgentType: agents.TierPrivate, AgentKey: agents.AppChatAgentKey, AppChatTurnID: "turn", StaffUserID: "u",
			AgentTools: []string{agents.ToolDrawChart}}
		change(p)
		return mcpTurn{permissions: p}
	}
	args := map[string]json.RawMessage{"type": []byte(`"pie"`), "title": []byte(`"T"`), "labels": []byte(`["a"]`), "series": []byte(`[{"values":[1]}]`)}
	check := func(name string, turn mcpTurn, want bool) {
		t.Helper()
		if got := len(visibleChartMCPTools(turn)) == 1; got != want {
			t.Errorf("%s: listed = %t", name, got)
		}
		if got := handleChartTool(turn, args)["isError"] == false; got != want {
			t.Errorf("%s: served = %t", name, got)
		}
	}
	check("the in-app chat", grant(func(*engine.GroupPermissionContext) {}), true)
	for name, change := range map[string]func(*engine.GroupPermissionContext){
		"no such tool":       func(p *engine.GroupPermissionContext) { p.AgentTools = []string{agents.ToolAppRead} },
		"staff on Zalo":      func(p *engine.GroupPermissionContext) { p.AppChatTurnID, p.ChannelID, p.ZaloUserID = "", "c", "z" },
		"a task":             func(p *engine.GroupPermissionContext) { p.AgentTaskID = "x" },
		"the test console":   func(p *engine.GroupPermissionContext) { p.DryRun = true },
		"a customer":         func(p *engine.GroupPermissionContext) { p.AgentType = agents.TierPublic },
		"an Internbot draft": func(p *engine.GroupPermissionContext) { p.Simulate = true },
	} {
		check(name, grant(change), false)
	}
	check("no token", mcpTurn{}, false)
	check("a bad token", mcpTurn{invalid: true}, false)

	// And no other turn is given it with its agent.
	if agents.ToolServesTasks(agents.ToolDrawChart) || slices.Contains(agents.AllToolNames(), agents.ToolDrawChart) {
		t.Error("another agent gets the tool")
	}
	for _, tier := range []string{agents.TierPublic, agents.TierPrivate} {
		if (agents.Agent{Tools: []string{"search_products"}}).ComesWithTurn(agents.ToolDrawChart, tier) {
			t.Errorf("it comes with every %s turn", tier)
		}
	}
	// What it says goes with every turn: it stays short.
	if n := len([]rune(chartMCPTool().Description)); n > 1700 {
		t.Errorf("the description has %d characters", n)
	}
}

// A member with no grants asks for charts: the page gets them as they are
// drawn and with the saved answer, and the next question knows them.
func TestAppChatDrawsChartsMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	guest := f.member(t, "Minh", "member", `{}`)
	if names := appChatToolList(guest.must(http.MethodGet, "", nil, http.StatusOK)); !slices.Contains(names, agents.ToolDrawChart) {
		t.Fatalf("a member without grants is offered %v", names)
	}
	chart := func(kind, title string) gin.H {
		return gin.H{"type": kind, "title": title, "unit": "lượt", "labels": []string{"E-23", "E-24"}, "series": []gin.H{{"values": []int{21, 17}}}}
	}
	// One wrong call, a chart, the same again, then more than an answer holds.
	calls := []gin.H{{"type": "pie", "title": "Sai", "labels": []string{"a"}, "series": []gin.H{{"values": []int{}}}}, chart("pie", "Một"), chart("pie", "Một")}
	for i := 2; i <= appchat.MaxCharts+1; i++ {
		calls = append(calls, chart("bar", fmt.Sprint("Số ", i)))
	}
	var told []string
	model := func(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		if last := req.Messages[len(req.Messages)-1]; last.Role == ai.RoleTool {
			told = append(told, last.Text)
		}
		if len(told) == len(calls) {
			return appChatSays(""), nil // the charts are the answer
		}
		return appChatCalls(agents.ToolDrawChart, calls[len(told)]), nil
	}
	f.model = model
	out := guest.must(http.MethodPost, "/messages", gin.H{"text": "Vẽ biểu đồ tròn"}, http.StatusAccepted)
	var live []string
	var answer map[string]any
	for _, event := range guest.follow(out["answer"].(map[string]any)["id"].(string)) {
		switch event.name {
		case "chart":
			if event.data["index"] != float64(len(live)) {
				t.Errorf("chart %d has index %v", len(live), event.data["index"])
			}
			live = append(live, event.data["chart"].(map[string]any)["title"].(string))
		case "end":
			answer = event.data
		}
	}
	if len(told) != len(calls) || !strings.Contains(told[0], "0 values nhưng labels có 1 mục") || !strings.Contains(told[1], `"shown"`) || !strings.Contains(told[2], `"shown"`) || !strings.Contains(told[len(told)-1], "too_many_charts") {
		t.Errorf("the model was told %q", told)
	}
	if fmt.Sprint(live) != "[Một Số 2 Số 3 Số 4]" {
		t.Errorf("drawn live: %v", live)
	}
	if answer["status"] != "done" || len(answer["charts"].([]any)) != appchat.MaxCharts {
		t.Errorf("answer = %v", answer)
	}
	chat := out["chat"].(map[string]any)["id"]
	read := guest.must(http.MethodGet, "/chats/"+chat.(string), nil, http.StatusOK)["messages"].([]any)
	if first := read[1].(map[string]any)["charts"].([]any)[0].(map[string]any); first["title"] != "Một" || fmt.Sprint(first["series"]) != "[map[values:[21 17]]]" {
		t.Errorf("read again = %v", first)
	}
	if _, has := read[0].(map[string]any)["charts"]; has {
		t.Error("the question has charts")
	}
	guest.ask(gin.H{"chat_id": chat, "text": "Đổi sang cột"}, func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		return appChatSays("Dạ."), nil
	})
	if history := fmt.Sprint(f.seen[0].Messages); !strings.Contains(history, `"values":[21,17]`) || strings.Contains(history, "chưa trả lời xong") {
		t.Errorf("history = %s", history)
	}
}

// A number or a name on a chart is not a lookup of that customer: it brings
// none of the memories that a lookup would.
func TestChartBringsNoCustomerMemoryMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	owner := f.member(t, "Lan", "owner", `{}`)
	if err := db.DB.Create(&models.AgentMemory{ID: uuid.NewString(), TenantID: f.tenant, Scope: models.AgentMemoryCompany, Status: models.AgentMemoryActive,
		Content: "S084 không nhận nhắc nợ", CustomerCodes: []string{"S084"}, Topics: []string{}}).Error; err != nil {
		t.Fatal(err)
	}
	p := &engine.GroupPermissionContext{TenantID: f.tenant, AgentType: agents.TierPrivate, AgentKey: agents.AppChatAgentKey, AppChatTurnID: uuid.NewString(), StaffUserID: owner.id}
	args := map[string]json.RawMessage{"labels": []byte(`["S084"]`)}
	after := func(tool string) string {
		return fmt.Sprint(withJITMemories(t.Context(), uuid.NewString(), p, tool, args, erpMCPResult([]byte(`{}`), false)))
	}
	if !strings.Contains(after("lookup_order"), "nhắc nợ") {
		t.Fatal("a lookup that names the customer brings no memory")
	}
	if strings.Contains(after(agents.ToolDrawChart), "nhắc nợ") {
		t.Error("a chart brought the memory of a customer")
	}
}
