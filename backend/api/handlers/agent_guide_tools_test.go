package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The guide tool mapping reads what the model reads about each tool: every
// tool an agent can be given has a description.
func TestMCPToolDescriptionsCoverTheCatalog(t *testing.T) {
	public, private := mcpToolDescriptions("fixture", agents.TierPublic), mcpToolDescriptions("fixture", agents.TierPrivate)
	for _, tool := range agents.Catalog() {
		if tool.Hidden || tool.Name == agents.ToolReadAgentPlaybook {
			continue
		}
		if strings.TrimSpace(public[tool.Name]) == "" && strings.TrimSpace(private[tool.Name]) == "" {
			t.Errorf("tool %s has no description for the guide tool mapping", tool.Name)
		}
	}
	if _, ok := public[agents.ToolReadAgentPlaybook]; ok {
		t.Error("the guide tool itself must not be a mapping target")
	}
}

func useGuideMapper(t *testing.T, ask agents.AskFunc) {
	t.Helper()
	agents.RegisterGuideMapper(func(string) agents.AskFunc { return ask })
	t.Cleanup(func() { agents.RegisterGuideMapper(nil) })
}

// The editor's "AI gắn lại" returns the AI's tools without saving; an AI
// failure is a 503, and a Sales draft needs the Sales permission.
func TestSuggestAIAgentGuideTools(t *testing.T) {
	gin.SetMode(gin.TestMode)
	call := func(perms string, body map[string]any) *httptest.ResponseRecorder {
		r := gin.New()
		r.POST("/g", func(c *gin.Context) {
			c.Set("tenant_id", "tenant-a")
			c.Set("tenant_role", "member")
			c.Set("tenant_permissions", perms)
			SuggestAIAgentGuideTools(c)
		})
		payload, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/g", bytes.NewReader(payload)))
		return w
	}
	body := map[string]any{"audience": "customer", "tools": []string{agents.ToolLookupOrder, agents.ToolComplaintRecord},
		"playbooks": map[string]any{"bao-hanh": map[string]any{"description": "Bảo hành", "content": "Tra đơn rồi ghi khiếu nại."}},
		"topics":    []string{"bao-hanh"}}
	var asked string
	useGuideMapper(t, func(_ context.Context, prompt, input string) (string, error) {
		asked = prompt + input
		return `{"topics": {"bao-hanh": ["complaint_record", "lookup_order", "search_products"]}}`, nil
	})
	w := call(`{"ai_agent_management":"rw"}`, body)
	var out struct {
		Topics map[string]agents.Playbook `json:"topics"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("suggest: %d %s", w.Code, w.Body.String())
	}
	if got := out.Topics["bao-hanh"]; !slices.Equal(got.Tools, []string{"complaint_record", "lookup_order"}) ||
		got.ToolsSource != agents.GuideToolsAI || got.ToolsFingerprint == "" {
		t.Fatalf("suggestion = %+v", got)
	}
	if !strings.Contains(asked, "- lookup_order: Tra đơn") || !strings.Contains(asked, "bao-hanh") {
		t.Fatalf("the mapping did not read the tool descriptions: %s", asked)
	}
	useGuideMapper(t, func(context.Context, string, string) (string, error) { return "", errors.New("down") })
	if w := call(`{"ai_agent_management":"rw"}`, body); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("failing AI: %d %s", w.Code, w.Body.String())
	}
	body["kind"] = agents.KindSales
	if w := call(`{"ai_agent_management":"rw"}`, body); w.Code != http.StatusForbidden {
		t.Fatalf("sales draft without permission: %d", w.Code)
	}
	if w := call(`{"ai_agent_management":"rw"}`, map[string]any{"audience": "customer"}); w.Code != http.StatusBadRequest {
		t.Fatalf("no topics: %d", w.Code)
	}
}

// A section rule saved without tools gets the AI's mapping; whatever the
// client sends as a mapping is dropped.
func TestSaveSectionRuleMapsToolsByAI(t *testing.T) {
	router, _ := taskPromptRuleTestRouter(t)
	previousSave := saveTaskPromptRule
	t.Cleanup(func() { saveTaskPromptRule = previousSave })
	var stored engine.TaskPromptRule
	saveTaskPromptRule = func(_ context.Context, _, _ string, rule engine.TaskPromptRule) (engine.TaskPromptRule, engine.TaskPromptRule, error) {
		stored = rule
		rule.ID = "rule-1"
		return rule, engine.TaskPromptRule{}, nil
	}
	save := func(body string) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/rules", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusCreated {
			t.Fatalf("save: %d %s", response.Code, response.Body.String())
		}
	}
	const forged = `{"group":"chatbot","title":"Giá sỉ","value":"Chỉ báo giá sỉ cho đại lý.","ai_tools":["lookup_debt"],"ai_tools_fingerprint":"x"}`
	save(forged)
	if stored.AITools != nil || stored.AIToolsFingerprint != "" {
		t.Fatalf("client mapping kept: %+v", stored)
	}
	useGuideMapper(t, func(context.Context, string, string) (string, error) {
		return `{"topics": {"quy-tac": ["search_products"]}}`, nil
	})
	save(forged)
	if !slices.Equal(stored.AITools, []string{"search_products"}) || stored.AIToolsFingerprint == "" || stored.AIToolsFingerprint == "x" {
		t.Fatalf("AI mapping = %+v", stored)
	}
	save(`{"group":"chatbot","title":"Kho","value":"x","tools":["inventory_by_sku"]}`)
	if stored.AITools != nil {
		t.Fatalf("a rule with its own tools got an AI mapping: %+v", stored)
	}
}
