package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The prompt preview lists the blocks the agent reads on every customer
// turn and, apart, the blocks added only when the turn has them; tools
// decide both.
func TestAIAgentPromptPreviewMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	preview := func(body map[string]any) promptPreview {
		t.Helper()
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.POST("/p", func(c *gin.Context) {
			c.Set("tenant_id", tenant)
			c.Set("tenant_role", "owner")
			AIAgentPromptPreview(c)
		})
		payload, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/p", bytes.NewReader(payload)))
		if w.Code != http.StatusOK {
			t.Fatalf("preview: %d %s", w.Code, w.Body.String())
		}
		var out promptPreview
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	keys := func(parts []agents.PromptPart) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p.Key)
		}
		return out
	}

	sales := preview(map[string]any{"kind": agents.KindSales, "audience": "customer", "system_prompt": "Bạn là sale.",
		"tools": []string{agents.ToolSalesMissionOffer, agents.ToolSalesMissionClose, agents.ToolSalesMissionAsk}})
	got := keys(sales.Parts)
	if got[0] != "agent" || sales.Parts[0].Text == "" || !slices.Contains(got, engine.PromptZaloFollowUp) || !slices.Contains(got, engine.PromptZaloClosingEnding) ||
		slices.Contains(got, engine.PromptOrderRequest) || slices.Contains(got, engine.PromptZaloStockFollowUp) || slices.Contains(got, "erp_lookup") {
		t.Fatalf("sales agent parts: %v", got)
	}
	if ctx := keys(sales.Context); !slices.Contains(ctx, engine.PromptSalesMissionGuide) || slices.Contains(ctx, engine.PromptOrderCart) {
		t.Fatalf("sales agent context parts: %v", ctx)
	}
	if sales.Chars == 0 || sales.Tokens == 0 {
		t.Fatalf("sales agent size: %d chars %d tokens", sales.Chars, sales.Tokens)
	}

	stock := preview(map[string]any{"audience": "customer", "system_prompt": "Bạn tư vấn hàng.",
		"tools": []string{"search_products", "search_product_variants", "inventory_by_sku", "not_a_tool"}})
	got = keys(stock.Parts)
	// The preview reads the company's own words, the rule in the agent's core
	// prompt included.
	rule, _ := engine.LookupTaskPrompt(engine.PromptToolKnowledgeRule)
	if err := engine.SaveTaskPromptEdit(t.Context(), tenant, rule, "Luôn tra tài liệu [của công ty]."); err != nil {
		t.Fatal(err)
	}
	if edited := preview(map[string]any{"audience": "customer", "system_prompt": "Bạn tư vấn hàng.", "tools": []string{"search_products"}}); !strings.Contains(edited.Parts[0].Text, "Luôn tra tài liệu [của công ty].") {
		t.Fatalf("the preview does not read the edit: %s", edited.Parts[0].Text)
	}
	if err := engine.SaveTaskPromptEdit(t.Context(), tenant, rule, ""); err != nil {
		t.Fatal(err)
	}
	// The stock agent reads its rules on demand: the prompt lists them and
	// the preview shows each guide apart, as read through MCP.
	if !slices.Contains(got, agents.GuideIndexKey) {
		t.Fatalf("stock agent misses its guide index: %v", got)
	}
	for _, inline := range []string{"erp_lookup", engine.PromptZaloStockFollowUp, engine.PromptOrderRequest, engine.PromptProductAdvice} {
		if slices.Contains(got, inline) {
			t.Fatalf("stock agent still inlines %s: %v", inline, got)
		}
	}
	for _, want := range []string{"guide:san-pham", "guide:dat-hang", "guide:tu-van-san-pham"} {
		if !slices.Contains(keys(stock.Context), want) {
			t.Fatalf("stock agent preview misses %s: %v", want, keys(stock.Context))
		}
	}
	if stock.Chars <= sales.Chars {
		t.Fatalf("stock agent (%d chars) should read more than the sales agent (%d)", stock.Chars, sales.Chars)
	}

	bookAgent, err := agents.SaveAgent(t.Context(), tenant, "owner", agents.Agent{
		Key: pkg.NewUUID(), Name: "Playbook preview", Audience: agents.AudienceCustomer,
		Runtime: agents.RuntimeLangflow, SystemPrompt: "Vai trò đang lưu.", IsActive: true,
		Tools: []string{agents.ToolReadAgentPlaybook}, Options: agents.Options{Playbooks: map[string]agents.Playbook{
			"service": {Description: "Bảo hành và đổi trả", Content: "NỘI DUNG PLAYBOOK KHÔNG ĐƯỢC NẠP SẴN"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	withPlaybook := preview(map[string]any{
		"agent_id": bookAgent.ID, "audience": "customer", "system_prompt": "Vai trò đang sửa.",
		"tools": []string{agents.ToolReadAgentPlaybook},
	})
	var base strings.Builder
	for _, part := range withPlaybook.Parts {
		base.WriteString(part.Text + "\n")
	}
	if !strings.Contains(base.String(), "Vai trò đang sửa.") || !strings.Contains(base.String(), "- service: Bảo hành và đổi trả") ||
		strings.Contains(base.String(), "NỘI DUNG PLAYBOOK") || strings.Contains(base.String(), "Vai trò đang lưu.") {
		t.Fatalf("playbook preview leaked content or ignored draft role: %q", base.String())
	}
	if !slices.Contains(keys(withPlaybook.Context), "guide:service") {
		t.Fatalf("the preview does not show the playbook as read on demand: %v", keys(withPlaybook.Context))
	}
	// The editor's draft topics replace the saved ones, with their tools.
	draft := preview(map[string]any{
		"agent_id": bookAgent.ID, "audience": "customer", "system_prompt": "Vai trò đang sửa.",
		"tools":     []string{agents.ToolReadAgentPlaybook, agents.ToolLookupOrder},
		"playbooks": map[string]any{"don-moi": map[string]any{"description": "Đơn mới", "content": "NHÁP", "tools": []string{agents.ToolLookupOrder}}},
	})
	if ctx := keys(draft.Context); !slices.Contains(ctx, "guide:don-moi") || slices.Contains(ctx, "guide:service") {
		t.Fatalf("draft topics not previewed: %v", ctx)
	}
	for _, part := range draft.Context {
		if part.Key == "guide:don-moi" && (!slices.Contains(part.Tools, agents.ToolLookupOrder) || part.Text != "NHÁP") {
			t.Fatalf("draft guide = %+v", part)
		}
	}
	inline := preview(map[string]any{"agent_id": bookAgent.ID, "audience": "customer", "system_prompt": "x",
		"tools": []string{agents.ToolReadAgentPlaybook}, "inline_guides": true})
	if slices.ContainsFunc(inline.Context, func(p agents.PromptPart) bool { return strings.HasPrefix(p.Key, "guide:") }) {
		t.Fatalf("an inline draft still previews guides: %v", keys(inline.Context))
	}

	salesAgent, err := agents.SaveAgent(t.Context(), tenant, "owner", agents.Agent{
		Key: pkg.NewUUID(), Name: "Sales playbook", Kind: agents.KindSales,
		Audience: agents.AudienceCustomer, Runtime: agents.RuntimeLangflow, SystemPrompt: "Sales.", IsActive: true,
		Tools: []string{agents.ToolReadAgentPlaybook}, Options: agents.Options{Playbooks: map[string]agents.Playbook{
			"sales": {Description: "Nghiệp vụ sales", Content: "Riêng sales"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"agent_id": salesAgent.ID, "kind": "", "audience": "customer", "system_prompt": "Bản nháp thường.",
		"tools": []string{agents.ToolReadAgentPlaybook},
	})
	r := gin.New()
	r.POST("/p", func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", "member")
		c.Set("tenant_permissions", `{"ai_agent_management":"r"}`)
		AIAgentPromptPreview(c)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/p", bytes.NewReader(body)))
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-kind playbook preview = %d, want 403: %s", w.Code, w.Body.String())
	}
}
