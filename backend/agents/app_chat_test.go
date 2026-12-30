package agents

import (
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

// A tool added to the catalog must say what the in-app chat does with it, and
// one that changes data is never run by the model alone.
func TestAppChatDecidesEveryTool(t *testing.T) {
	for _, tool := range toolCatalog {
		rule, decided := appChatRules[tool.Name]
		switch {
		case !decided:
			t.Errorf("%s: add it to appChatRules (read, confirm or no)", tool.Name)
		case tool.Writes && rule.Mode == AppChatRead:
			t.Errorf("%s writes, so a card must confirm it", tool.Name)
		case rule.Mode == AppChatNo && rule.Why == "":
			t.Errorf("%s is left out without a reason", tool.Name)
		case rule.Mode != AppChatNo && !slices.Contains(tool.Tiers, TierPrivate):
			t.Errorf("%s is not a staff tool", tool.Name)
		}
		for _, need := range rule.Needs {
			for one := range strings.SplitSeq(need, "|") {
				if resource, action, ok := strings.Cut(one, ":"); !ok || resource == "" || (action != "r" && action != "w") {
					t.Errorf("%s: need %q", tool.Name, need)
				}
			}
		}
	}
	for name := range appChatRules {
		if _, ok := LookupTool(name); !ok {
			t.Errorf("%s is no longer in the catalog", name)
		}
	}
	if AppChatRuleFor("made_up").Mode != AppChatNo {
		t.Error("an unknown tool is offered")
	}
}

func TestAppChatToolsFollowGrants(t *testing.T) {
	grants := func(list ...string) func(string, string) bool {
		return func(resource, action string) bool { return slices.Contains(list, resource+":"+action) }
	}
	none := AppChatTools("member", grants())
	for _, tool := range none {
		if len(AppChatRuleFor(tool).Needs) > 0 {
			t.Errorf("a member with no grants is offered %s", tool)
		}
	}
	for tool, c := range map[string]struct {
		grants []string
		want   bool
	}{
		"inventory_by_sku":     {[]string{"knowledge:r"}, true},
		ToolLookupOrder:        {[]string{"orders:r"}, false},
		ToolLookupDelivery:     {[]string{"orders:r", "crm:r"}, true},
		ToolPurchaseHistory:    {[]string{"orders:r", "ai_agents:r"}, false}, // its page is the admins'
		"draft_order_create":   {[]string{"orders:r", "crm:r"}, false},
		"draft_order_update":   {[]string{"orders:w", "crm:r"}, true},
		ToolLookupCustomerDebt: {[]string{"crm:r", "orders:r"}, false},
		"search_knowledge":     {[]string{"orders:r", "crm:r"}, false},
		ToolMyAssistantWork:    {[]string{"personal_assistants:r"}, false},
		"order_cart_update":    {[]string{"orders:w", "crm:r"}, false},
		// Shipments follow the Dropship page's right, not Orders.
		ToolLookupShipment:       {[]string{"dropship:r"}, true},
		ToolDraftShipment:        {[]string{"dropship:r", "orders:w"}, false},
		ToolAssignShipment:       {[]string{"dropship:w", "crm:r"}, true},
		ToolLookupPaymentAccount: {[]string{"dropship:w"}, false},
	} {
		if got := slices.Contains(AppChatTools("member", grants(c.grants...)), tool); got != c.want {
			t.Errorf("%s with %v = %t, want %t", tool, c.grants, got, c.want)
		}
	}
	if !slices.Contains(AppChatTools("admin", grants("orders:r", "ai_agents:r")), ToolPurchaseHistory) {
		t.Error("an admin is not offered purchase history")
	}
	if left := AppChatTools("", func(string, string) bool { return true }); len(left) != 0 {
		t.Errorf("someone who is no member is offered %v", left)
	}
}

// The shared guides describe confirming in a Zalo chat; this chat's own rule
// must be the last word.
func TestAppChatPrompt(t *testing.T) {
	prompt := AppChatPrompt(AppChatAgent("tenant", []string{"search_products"}), "", "NGƯỜI ĐANG CHAT\n- Lan")
	if !strings.HasSuffix(prompt, appChatWriting) || !strings.Contains(prompt, "NGƯỜI ĐANG CHAT\n- Lan") || strings.Contains(prompt, "\n\n\n") {
		t.Errorf("prompt = %s", prompt)
	}
	if strings.Index(prompt, "VAI TRÒ") > strings.Index(prompt, "NGƯỜI ĐANG CHAT") {
		t.Error("the member comes before the role")
	}
	// Whoever trains the vault is asked first, as its rules say.
	trains := AppChatPrompt(AppChatAgent("tenant", []string{"search_products", ToolSecondBrainRead, ToolSecondBrainDraft}), "", "NGƯỜI ĐANG CHAT\n- Lan")
	if extra, ok := strings.CutPrefix(trains, prompt); !ok || !strings.Contains(extra, "Riêng second_brain_draft thì hỏi trước") {
		t.Errorf("with the vault it ends with %q", extra)
	}
}

func TestAppChatPlan(t *testing.T) {
	grant := engine.GroupPermissionContext{TenantID: "tenant", AgentType: TierPrivate, AgentKey: AppChatAgentKey, AgentGuideID: AppChatAgentID,
		AppChatTurnID: "turn", AgentTools: []string{ToolReadAgentPlaybook, "search_products"}}
	plan, ok := TurnPlan(t.Context(), "tenant", &grant)
	if !ok || !slices.Equal(plan.Selection.Agent.Tools, grant.AgentTools) {
		t.Fatalf("plan = %+v, %t", plan, ok)
	}
	if _, ok := TurnPlan(t.Context(), "other", &grant); ok {
		t.Error("another company's turn has a plan")
	}
	public := grant
	public.AgentType = TierPublic
	if _, ok := TurnPlan(t.Context(), "tenant", &public); ok {
		t.Error("a customer turn has the in-app plan")
	}
	if agentKeyPattern.MatchString(AppChatAgentKey) {
		t.Error("a company could name its own agent like this chat")
	}
}
