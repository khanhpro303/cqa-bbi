package agents

import (
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

func guideKeysOf(guides []Guide) []string {
	var keys []string
	for _, g := range guides {
		keys = append(keys, g.Key)
	}
	return keys
}

// An agent reading on demand gets only the index of its guides in the reply
// guide: the tool rules themselves come from read_agent_playbook.
func TestReplyGuideListsGuidesInsteadOfToolRules(t *testing.T) {
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", Tools: []string{"search_products", ToolLookupOrder, "lookup_debt"}}}}
	got := plan.ReplyGuide("t", false, false)
	for _, key := range []string{engine.PromptZaloStockFollowUp, engine.PromptOrderRequest} {
		if text := engine.TaskPromptText("t", key); strings.Contains(got, text) {
			t.Errorf("on-demand reply guide still inlines %s", key)
		}
	}
	for _, want := range []string{"HƯỚNG DẪN NGHIỆP VỤ", ToolReadAgentPlaybook, "- san-pham:", "- don-hang:", "- cong-no:", "- dat-hang:", "- tu-van-san-pham:"} {
		if !strings.Contains(got, want) {
			t.Errorf("reply guide lacks %q:\n%s", want, got)
		}
	}
	if !strings.HasPrefix(got, engine.TaskPromptText("t", engine.PromptZaloFollowUp)) {
		t.Error("the conversation rules must stay in the prompt")
	}
	// Every tier reading documents gets the evidence rules as a guide,
	// delivered with its first search_knowledge result.
	docs := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "d", Tools: []string{"search_knowledge"}}}}
	g := docs.Guides("t", false)
	if keys := guideKeysOf(g); !slices.Equal(keys, []string{"tai-lieu"}) || !slices.Equal(g[0].JITTools, []string{"search_knowledge"}) {
		t.Errorf("docs agent guides = %v", keys)
	} else if text := g[0].Render(GuideTurn{TenantID: "t"}); text != engine.KnowledgeGrounding("t") {
		t.Errorf("document guide = %q", text)
	}
	if !strings.Contains(agentCorePrompt, "tra search_knowledge trước khi trả lời") {
		t.Error("the core prompt must ask to search documents before answering company questions")
	}
	plain := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "p", Tools: []string{"find_customer"}}}}
	if strings.Contains(plain.ReplyGuide("t", false, false), "HƯỚNG DẪN NGHIỆP VỤ") {
		t.Error("an agent without guides must not get an empty index")
	}
	if g := (Plan{Mode: ModeLegacy}).Guides("t", false); g != nil {
		t.Error("the AI Engine bot keeps its rules inline")
	}
}

// Guides render for the signed scope: a debt guide with no debt permission
// is empty, and the product guide follows the tier and the turn kind.
func TestGuidesRenderForSignedScope(t *testing.T) {
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", Tools: []string{"search_products", "inventory_by_sku", "lookup_debt"}}}}
	guides := plan.Guides("t", false)
	byKey := map[string]Guide{}
	for _, g := range guides {
		byKey[g.Key] = g
	}
	scope := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", CustomerCode: "KH1", AgentKey: "a", AgentTools: plan.Selection.Agent.Tools,
		Groups: []engine.GroupPermission{{GroupID: "g", Resources: []engine.ResourcePermission{
			{Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true},
			{Resource: "inventory", IsEnabled: true, ScopeType: "own", AllBrands: true},
		}}}}
	turn := GuideTurn{TenantID: "t", Permissions: scope}
	product := byKey["san-pham"].Render(turn)
	if product == "" || !strings.Contains(product, "search_products") || !strings.Contains(product, engine.TaskPromptText("t", engine.PromptZaloStockFollowUp)) {
		t.Fatalf("product guide = %q", product)
	}
	if got := byKey["cong-no"].Render(turn); got != "" {
		t.Errorf("debt guide without debt permission = %q", got)
	}
	if !slices.Contains(byKey["san-pham"].JITTools, "search_products") || !slices.Contains(byKey["cong-no"].JITTools, "lookup_debt") {
		t.Errorf("jit tools = %v / %v", byKey["san-pham"].JITTools, byKey["cong-no"].JITTools)
	}
	if len(byKey["tu-van-san-pham"].JITTools) != 0 {
		t.Error("product advice is read on demand, not attached to every product lookup")
	}
}

func TestPlaybooksJoinTheGuides(t *testing.T) {
	a := Agent{Key: "fixture", Name: "Fixture", Audience: AudienceCustomer, SystemPrompt: "Mô tả vai trò ngắn.",
		Tools: []string{"search_knowledge", "search_products"}, Options: Options{Playbooks: map[string]Playbook{
			"service":  {Description: "Bảo hành và đổi trả", Content: "Chỉ tải hướng dẫn này khi cần."},
			"orders":   {Description: "Tra cứu đơn hàng", Content: "Chỉ tải quy trình đơn hàng khi cần."},
			"san-pham": {Description: "Bổ sung", Content: "Quy tắc riêng về sản phẩm."},
		}}}
	a, err := Normalize(a)
	if err != nil {
		t.Fatal(err)
	}
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: a, Team: Team{PersonaPrompt: "Giọng của nhóm."}}}
	prompt := plan.Selection.SystemPrompt() + "\n" + plan.ReplyGuide("t", false, false)
	for _, want := range []string{"Giọng của nhóm.", "Mô tả vai trò ngắn.", ToolReadAgentPlaybook, "- service: Bảo hành và đổi trả", "- orders: Tra cứu đơn hàng"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(prompt, "Chỉ tải") || strings.Contains(prompt, "Quy tắc riêng") || strings.Index(prompt, "- orders") > strings.Index(prompt, "- service") {
		t.Fatal("prompt exposes guide content or uses an unstable topic order")
	}
	guides := plan.Guides("t", false)
	if keys := guideKeysOf(guides); slices.Index(keys, "san-pham") < 0 || slices.Contains(keys[slices.Index(keys, "san-pham")+1:], "san-pham") {
		t.Fatalf("a playbook named like a built-in guide must extend it: %v", keys)
	}
	for _, g := range guides {
		if g.Key == "san-pham" && !strings.Contains(g.Render(GuideTurn{TenantID: "t"}), "Quy tắc riêng về sản phẩm.") {
			t.Error("the playbook does not extend the built-in guide")
		}
	}
	plan.Selection.Agent.Options.InlineGuides = true
	if got := plan.Selection.SystemPrompt(); got != "Giọng của nhóm.\n\nMô tả vai trò ngắn." {
		t.Fatalf("inline prompt changed: %q", got)
	}
	if plan.Guides("t", false) != nil {
		t.Fatal("inline agents have no guides")
	}
	if slices.Contains(AllToolNames(), ToolReadAgentPlaybook) || ToolWrites(ToolReadAgentPlaybook) {
		t.Fatal("the guide tool is granted with on-demand guides and is read-only")
	}
}

func TestApplyToGrantsGuideTool(t *testing.T) {
	var p engine.GroupPermissionContext
	Selection{Agent: Agent{ID: "id", Key: "a", Tools: []string{"search_products", "search_knowledge"}, KnowledgeTags: []string{"public"}}}.ApplyTo(&p)
	if p.AgentGuideID != "id" || !p.ToolAllowed(ToolReadAgentPlaybook) {
		t.Fatalf("on-demand grant = %+v", p)
	}
	p.RestrictToKnowledge()
	if p.AgentGuideID != "" || p.AgentKey != "a" || !slices.Equal(p.AgentTools, []string{"search_knowledge"}) ||
		!slices.Equal(p.KnowledgeTags, []string{"public"}) {
		t.Fatalf("knowledge-only grant = %+v", p)
	}
	Selection{Agent: Agent{ID: "id", Key: "a", Tools: []string{"search_products"}, Options: Options{InlineGuides: true}}}.ApplyTo(&p)
	if p.AgentGuideID != "" || p.ToolAllowed(ToolReadAgentPlaybook) {
		t.Fatalf("inline grant = %+v", p)
	}
}

func TestValidatePlaybooksRejectsLargeRoleAndTopic(t *testing.T) {
	a := Agent{Key: "fixture", Name: "Fixture", Audience: AudienceCustomer,
		Options: Options{Playbooks: map[string]Playbook{"products": {Description: "Sản phẩm", Content: "Hướng dẫn mẫu"}}}}
	a.SystemPrompt = strings.Repeat("ệ", 2001)
	if _, err := Normalize(a); err == nil {
		t.Fatal("allowed a large role prompt with on-demand playbooks")
	}
	a.SystemPrompt = "Vai trò"
	a.Options.Playbooks["products"] = Playbook{Description: "Sản phẩm", Content: strings.Repeat("ệ", 12001)}
	if _, err := Normalize(a); err == nil {
		t.Fatal("allowed a topic exceeding the tool result budget")
	}
	a.Options.Playbooks = map[string]Playbook{sectionGuidePrefix + "x": {Description: "x", Content: "x"}}
	if _, err := Normalize(a); err == nil {
		t.Fatal("allowed a playbook topic in the section rule namespace")
	}
}

// An agent with lookup_shipment gets the shipping guide, attached to its
// first shipment lookup; an agent without the tool does not.
func TestShipmentGuideFollowsTheTool(t *testing.T) {
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "s", Tools: []string{ToolLookupShipment}}}}
	guides := plan.Guides("t", false)
	i := slices.Index(guideKeysOf(guides), "van-chuyen")
	if i < 0 || !slices.Equal(guides[i].JITTools, []string{ToolLookupShipment}) {
		t.Fatalf("shipment agent guides = %v", guideKeysOf(guides))
	}
	if text := guides[i].Render(GuideTurn{TenantID: "t"}); text != engine.TaskPromptText("t", engine.PromptShipmentGuide) || text == "" {
		t.Errorf("shipping guide = %q", text)
	}
	if !strings.Contains(plan.ReplyGuide("t", false, false), "- van-chuyen:") {
		t.Error("the reply guide must list the shipping guide")
	}
	other := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "o", Tools: []string{ToolLookupOrder}}}}
	if slices.Contains(guideKeysOf(other.Guides("t", false)), "van-chuyen") {
		t.Error("an agent without lookup_shipment got the shipping guide")
	}
}
