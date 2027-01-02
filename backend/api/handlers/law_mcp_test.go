package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

// lawService stands in for the legal-rag container.
func lawService(t *testing.T) (asked *[]map[string]string, status *int) {
	asked, status = new([]map[string]string), new(int)
	*status = http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		_ = json.NewDecoder(r.Body).Decode(&q)
		*asked = append(*asked, q)
		w.WriteHeader(*status)
		if strings.Contains(q["cau_hoi"], "không có") {
			_, _ = w.Write([]byte(`{"doan":[],"kho":"Cập nhật 01/01/2027"}`))
			return
		}
		_, _ = w.Write([]byte(`{"doan":[{"so_hieu":"48/2024/QH15","dieu":"Điều 9","luu_y":"Hết hiệu lực một phần","noi_dung":"Thuế suất 10%"}],"kho":"Cập nhật 01/01/2027"}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("LEGAL_RAG_URL", server.URL)
	t.Setenv("LEGAL_RAG_KEY", "khoa")
	return asked, status
}

// Staff have search_law in the in-app chat, in their own Zalo chats and on
// tasks; customers and groups never, and nobody while the server has no store.
func TestSearchLawMCP(t *testing.T) {
	setupWarehouseFixture(t)
	type grant = engine.GroupPermissionContext
	asked, status := lawService(t)
	rpc := func(p *grant, agentType, method, params string) string {
		t.Helper()
		turn := mcpTurn{permissions: p}
		if method == "list" {
			encoded, _ := json.Marshal(visibleLawMCPTools(stockFixtureTenant, agentType, turn))
			return string(encoded)
		}
		var args map[string]json.RawMessage
		if err := json.Unmarshal([]byte(params), &args); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(handleLawTool(t.Context(), stockFixtureTenant, agentType, turn, args))
		return string(encoded)
	}
	staff := func(edit func(*grant)) *grant {
		p := staffDriveGrant(stockFixtureTenant, "c", "1", edit)
		p.AgentTools = append(p.AgentTools, agents.ToolSearchLaw)
		return p
	}
	noChat := func(edit func(*grant)) *grant {
		p := &grant{TenantID: stockFixtureTenant, AgentType: agents.TierPrivate, AgentKey: "a", AgentTools: []string{agents.ToolSearchLaw}}
		edit(p)
		return p
	}
	task := noChat(func(p *grant) { p.AgentTaskID = "task" })
	const question = `{"query":"thuế suất","document":"48/2024/QH15","article":9}`
	for name, c := range map[string]struct {
		grant *grant
		tier  string
		want  bool
	}{
		"staff on Zalo":            {staff(nil), agents.TierPrivate, true},
		"the in-app chat":          {noChat(func(p *grant) { p.AppChatTurnID = "turn" }), agents.TierPrivate, true},
		"a task":                   {task, agents.TierPrivate, true},
		"a task without it":        {noChat(func(p *grant) { p.AgentTaskID, p.AgentTools = "task", []string{"find_customer"} }), agents.TierPrivate, false},
		"a task of another tenant": {noChat(func(p *grant) { p.AgentTaskID, p.TenantID = "task", "other" }), agents.TierPrivate, false},
		"a customer":               {staff(func(p *grant) { p.AgentType = agents.TierPublic }), agents.TierPublic, false},
		"a group":                  {staff(func(p *grant) { p.GroupChat = true }), agents.TierPrivate, false},
		"an OA sender unchecked":   {staff(func(p *grant) { p.PersonalZalo, p.StaffID = false, "s" }), agents.TierPrivate, false},
		"no signed turn":           {nil, agents.TierPrivate, false},
	} {
		before := len(*asked)
		if got := strings.Contains(rpc(c.grant, c.tier, "list", ""), agents.ToolSearchLaw); got != c.want {
			t.Errorf("%s: listed = %t", name, got)
		}
		answer := rpc(c.grant, c.tier, "call", question)
		if got := strings.Contains(answer, "Thuế suất 10%") && strings.Contains(answer, "Hết hiệu lực một phần"); got != c.want || len(*asked)-before != map[bool]int{true: 1}[c.want] {
			t.Errorf("%s: answered = %t, %d searches: %s", name, got, len(*asked)-before, answer)
		}
	}
	if last := (*asked)[len(*asked)-1]; last["cau_hoi"] != "thuế suất" || last["van_ban"] != "48/2024/QH15" || last["dieu"] != "9" {
		t.Errorf("searched %v", last)
	}

	before := len(*asked)
	for _, args := range []string{`{}`, `{"query":" "}`, `{"query":["a"]}`, `{"query":"a","tenant":"x"}`, `{"query":"a","article":9}`} {
		if answer := rpc(task, agents.TierPrivate, "call", args); !strings.Contains(answer, "invalid_arguments") {
			t.Errorf("%s: %s", args, answer)
		}
	}
	if len(*asked) != before {
		t.Error("searched with arguments it refused")
	}
	if answer := rpc(task, agents.TierPrivate, "call", `{"query":"không có"}`); !strings.Contains(answer, "Không tìm thấy") || !strings.Contains(answer, `"isError":false`) {
		t.Errorf("nothing found: %s", answer)
	}
	*status = http.StatusServiceUnavailable
	if answer := rpc(task, agents.TierPrivate, "call", question); !strings.Contains(answer, "law_unavailable") || !strings.Contains(answer, `"isError":true`) {
		t.Errorf("the service fails: %s", answer)
	}
	*status = http.StatusOK

	// Through the server itself, as both runtimes call it.
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	post := func(method string) string {
		t.Helper()
		token, err := engine.SignPermissionToken(*staff(nil), stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{"name":"search_law","arguments":`+question+`}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", "fixture-agent-token")
		req.Header.Set("X-Permission-Token", token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Body.String()
	}
	if list, answer := post("tools/list"), post("tools/call"); !strings.Contains(list, `"search_law"`) || !strings.Contains(answer, "Thuế suất 10%") {
		t.Errorf("list: %s\ncall: %s", list, answer)
	}
	before = len(*asked)
	t.Setenv("LEGAL_RAG_KEY", "")
	if list, answer := post("tools/list"), post("tools/call"); strings.Contains(list, `"search_law"`) || !strings.Contains(answer, "tool_not_allowed") || len(*asked) != before {
		t.Errorf("without the store: %s\n%s", list, answer)
	}
}

// Searching the law reads no customer's data: the chat keeps the web.
func TestSearchLawKeepsTheWeb(t *testing.T) {
	if !agents.AppChatKeepsWeb(agents.ToolSearchLaw) || len(agents.CustomerDataPermissions(agents.ToolSearchLaw)) != 0 ||
		!slices.Contains(agents.AppChatTools("member", func(string, string) bool { return false }), agents.ToolSearchLaw) {
		t.Error("search_law is treated as customers' data")
	}
}
