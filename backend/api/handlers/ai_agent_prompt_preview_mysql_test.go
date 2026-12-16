package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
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
	for _, want := range []string{"erp_lookup", engine.PromptZaloStockFollowUp, engine.PromptOrderRequest} {
		if !slices.Contains(got, want) {
			t.Fatalf("stock agent misses %s: %v", want, got)
		}
	}
	if stock.Chars <= sales.Chars {
		t.Fatalf("stock agent (%d chars) should read more than the sales agent (%d)", stock.Chars, sales.Chars)
	}
}
