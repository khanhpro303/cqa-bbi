package agents

import (
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

// Every AI Engine task prompt is classified exactly once: run on its own,
// shared by every agent, or tied to tools that exist in the catalog. A new
// prompt that is added to the bot's prompt must be placed here, or this
// test fails.
func TestEveryTaskPromptIsClassified(t *testing.T) {
	seen := map[string]string{}
	mark := func(key, kind string) {
		if prev, ok := seen[key]; ok {
			t.Errorf("%s is both %s and %s", key, prev, kind)
		}
		seen[key] = kind
		if _, ok := engine.LookupTaskPrompt(key); !ok {
			t.Errorf("%s (%s) is not in the task prompt registry", key, kind)
		}
	}
	for _, k := range standalonePrompts {
		mark(k, "standalone")
	}
	for _, k := range sharedRules {
		mark(k, "shared")
	}
	for _, k := range messageTemplates {
		mark(k, "message")
	}
	for k, need := range toolRules {
		mark(k, "tool rule")
		if len(need.tools)+len(need.groups) == 0 {
			t.Errorf("%s needs no tool", k)
		}
		for _, tool := range need.tools {
			if _, ok := LookupTool(tool); !ok {
				t.Errorf("%s needs unknown tool %s", k, tool)
			}
		}
		for _, g := range need.groups {
			found := false
			for _, info := range Catalog() {
				found = found || info.Group == g
			}
			if !found {
				t.Errorf("%s needs unknown tool group %s", k, g)
			}
		}
	}
	for _, p := range engine.TaskPrompts() {
		if p.Kind == engine.TaskKindTool {
			mark(p.Key, "tool text")
			if len(p.DescribesTools) == 0 {
				t.Errorf("tool text %s names no tool", p.Key)
			}
		}
		if _, ok := seen[p.Key]; !ok {
			t.Errorf("task prompt %s (%s) is not classified in agents/rules.go", p.Key, p.Title)
		}
		if (p.Kind == engine.TaskKindMessage) != (seen[p.Key] == "message") {
			t.Errorf("%s: kind %q does not match its %s classification", p.Key, p.Kind, seen[p.Key])
		}
	}
}

func TestUsesRule(t *testing.T) {
	agent := func(tools ...string) Plan {
		return Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", Tools: tools}}}
	}
	debt := agent("lookup_debt", "find_customer")
	stock := agent("inventory_by_sku")
	docs := agent("search_knowledge")
	sales := agent("order_cart_view", "lookup_order", "complaint_record")
	silent := Plan{Mode: ModeSilent}
	for _, tc := range []struct {
		name string
		plan Plan
		rule string
		want bool
	}{
		{"debt agent, stock rules", debt, engine.PromptPublicStockRules, false},
		{"debt agent, missing ERP data rules", debt, engine.PromptMissingDataRules, false},
		{"debt agent, product advice", debt, engine.PromptProductAdvice, false},
		{"debt agent, document images", debt, engine.PromptKnowledgeImages, false},
		{"debt agent, cart", debt, engine.PromptOrderCart, false},
		{"debt agent, complaints", debt, engine.PromptComplaintBot, false},
		{"debt agent, handover (shared)", debt, engine.PromptUnansweredHandover, true},
		{"debt agent, customer card (shared)", debt, engine.PromptChatMemoryContext, true},
		{"stock agent, stock rules", stock, engine.PromptPublicStockRules, true},
		{"stock agent, missing ERP data rules", stock, engine.PromptMissingDataRules, true},
		{"stock agent, order lookup", stock, engine.PromptPublicOrderLookup, false},
		{"docs agent, OA images", docs, engine.PromptKnowledgeImages, true},
		{"docs agent, personal Zalo images", docs, engine.PromptPZKnowledgeImages, true},
		{"docs agent, stock rules", docs, engine.PromptPublicStockRules, false},
		{"sales agent, cart", sales, engine.PromptOrderCart, true},
		{"sales agent, order lookup", sales, engine.PromptPublicOrderLookup, true},
		{"sales agent, staff complaint", sales, engine.PromptPZStaffCode, true},
		{"no agent, stock rules", silent, engine.PromptPublicStockRules, false},
		{"no agent, handover (shared)", silent, engine.PromptUnansweredHandover, false},
	} {
		if got := tc.plan.UsesRule(tc.rule); got != tc.want {
			t.Errorf("%s: UsesRule = %t, want %t", tc.name, got, tc.want)
		}
	}
	// The older helpers agree with the rule table.
	for _, p := range []Plan{debt, stock, docs, sales, silent} {
		if p.UsesRule(engine.PromptOrderCart) != p.TakesOrders() ||
			p.UsesRule(engine.PromptComplaintBot) != p.Allows(ToolComplaintRecord) ||
			p.UsesRule(engine.PromptPublicStockRules) != p.AllowsGroup(ToolGroupProducts) {
			t.Errorf("rule table and plan helpers disagree for %v", p.Selection.Agent.Tools)
		}
	}
}

func TestKeepCandidatesForGuests(t *testing.T) {
	team := Team{ID: "t", DefaultAgentID: "a-docs", Members: []Agent{
		{ID: "a-debt", Key: "cong-no", Audience: AudienceCustomer, IsActive: true, Tools: []string{"lookup_debt"}},
		{ID: "a-sales", Key: "ban-hang", Audience: AudienceCustomer, IsActive: true, Tools: []string{"search_knowledge", "search_products"}},
		{ID: "a-docs", Key: "tai-lieu", Audience: AudienceCustomer, IsActive: true, Tools: []string{"search_knowledge"}},
	}}
	sel, _ := team.Pick(AudienceCustomer)
	plan := Plan{Mode: ModeAgent, Selection: sel}
	plan.StickTo("cong-no")
	if !plan.KeepCandidates(AnswersFromDocuments) || plan.Selection.Agent.Key != "tai-lieu" || len(plan.Selection.Candidates) != 2 {
		t.Fatalf("guest plan = %+v", plan.Selection)
	}
	// A sticky agent that can search documents keeps the guest.
	plan = Plan{Mode: ModeAgent, Selection: sel}
	plan.StickTo("ban-hang")
	if !plan.KeepCandidates(AnswersFromDocuments) || plan.Selection.Agent.Key != "ban-hang" || plan.Selection.Reason != ReasonSticky {
		t.Fatalf("sticky guest plan = %+v", plan.Selection)
	}
	// No agent can: nothing changes, and the caller is told.
	only := Plan{Mode: ModeAgent, Selection: Selection{Agent: team.Members[0], Candidates: team.Members[:1]}}
	if only.KeepCandidates(AnswersFromDocuments) || only.Selection.Agent.Key != "cong-no" {
		t.Fatalf("no-docs plan = %+v", only.Selection)
	}
	if silent := (Plan{Mode: ModeSilent}); silent.KeepCandidates(AnswersFromDocuments) {
		t.Fatal("a turn without an agent answers guests")
	}
}

func TestKeepGuestCandidatesPreservesPersonalZaloComplaints(t *testing.T) {
	docs := Agent{ID: "docs", Key: "docs", Tools: []string{"search_knowledge"}}
	complaints := Agent{ID: "case", Key: "case", Tools: []string{ToolComplaintRecord}}
	debt := Agent{ID: "debt", Key: "debt", Tools: []string{"lookup_debt"}}
	start := Plan{Mode: ModeAgent, Selection: Selection{
		Agent: complaints, Candidates: []Agent{complaints, docs, debt},
	}}
	knowledgeOnly := start
	if !knowledgeOnly.KeepGuestCandidates(false) || knowledgeOnly.Selection.Agent.ID != docs.ID ||
		len(knowledgeOnly.Selection.Candidates) != 1 {
		t.Fatalf("knowledge-only candidates = %+v", knowledgeOnly.Selection)
	}
	withComplaints := start
	if !withComplaints.KeepGuestCandidates(true) || withComplaints.Selection.Agent.ID != complaints.ID ||
		len(withComplaints.Selection.Candidates) != 2 || withComplaints.UsesRule(engine.PromptGuestKnowledge) {
		t.Fatalf("complaint-enabled candidates = %+v", withComplaints.Selection)
	}
}

// ReplyGuide gives every agent the follow-up rules, and the stock follow-up and
// order request rules only to one that can look products up or handle
// orders: a sales agent with only its mission tools reads neither.
func TestReplyGuideFollowsTools(t *testing.T) {
	agent := func(tools ...string) Plan {
		return Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", Tools: tools, Options: Options{InlineGuides: true}}}}
	}
	follow := engine.TaskPromptText("t", engine.PromptZaloFollowUp)
	stock := engine.TaskPromptText("t", engine.PromptZaloStockFollowUp)
	order := engine.TaskPromptText("t", engine.PromptOrderRequest)
	quiet := engine.TaskPromptText("t", engine.PromptZaloQuietEnding)
	closing := engine.TaskPromptText("t", engine.PromptZaloClosingEnding)
	if follow == "" || stock == "" || order == "" || quiet == "" || closing == "" {
		t.Fatal("a reply guide prompt has no default text")
	}
	for _, tc := range []struct {
		name                 string
		plan                 Plan
		quiet                bool
		wantStock, wantOrder bool
	}{
		{"sales agent, mission tools only", agent(ToolSalesMissionOffer, ToolSalesMissionClose, ToolSalesMissionAsk), false, false, false},
		{"sales agent with product search", agent(ToolSalesMissionOffer, "search_products"), false, true, true},
		{"order lookup agent", agent(ToolLookupOrder), false, false, true},
		{"debt agent in a group", agent("lookup_debt"), true, false, false},
		{"docs agent", agent("search_knowledge"), false, false, false},
	} {
		got := tc.plan.ReplyGuide("t", tc.quiet, false)
		if !strings.HasPrefix(got, follow) {
			t.Errorf("%s: guide does not start with the follow-up rules: %s", tc.name, got)
		}
		if strings.Contains(got, stock) != tc.wantStock || strings.Contains(got, order) != tc.wantOrder {
			t.Errorf("%s: stock %t order %t, want %t %t", tc.name, strings.Contains(got, stock), strings.Contains(got, order), tc.wantStock, tc.wantOrder)
		}
		if strings.Contains(got, quiet) != tc.quiet || strings.Contains(got, closing) == tc.quiet {
			t.Errorf("%s: wrong ending (quiet=%t): %s", tc.name, tc.quiet, got)
		}
		if wantQuietMarker := tc.quiet || tc.wantOrder; strings.Contains(got, engine.ZaloQuietReply) != wantQuietMarker {
			t.Errorf("%s: quiet marker present=%t, want %t", tc.name, !wantQuietMarker, wantQuietMarker)
		}
	}
}

// A guest reads the same shared rules whatever the channel and however the
// agent reads its guides, led by the line that keeps them inside the guest
// rules. The turn may only search documents, so rules about the agent's other
// tools and the guide index, which it cannot read, stay out.
func TestGuestPromptSharesTheReplyRules(t *testing.T) {
	const persona = "Tư vấn bảo hành."
	lead := engine.TaskPromptText("t", engine.PromptPZGuestChannelLead)
	agent := func(inline bool, tools ...string) Plan {
		return Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", SystemPrompt: persona, Tools: tools,
			Options: Options{InlineGuides: inline, Playbooks: map[string]Playbook{"doi-tra": {Description: "Đổi trả", Content: "Nội dung cẩm nang."}}}}}}
	}
	for _, tc := range []struct {
		name string
		plan Plan
	}{
		{"documents, guides on demand", agent(false, toolSearchKnowledge)},
		{"documents, guides inline", agent(true, toolSearchKnowledge)},
		{"every kind of tool, guides on demand", agent(false, toolSearchKnowledge, "search_products", ToolLookupOrder)},
		{"every kind of tool, guides inline", agent(true, toolSearchKnowledge, "search_products", ToolLookupOrder)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.plan.GuestTurn(guestGrant(tc.plan, false), false).Prompt
			shared := engine.TaskPromptText("t", engine.PromptZaloFollowUp) + "\n" + engine.TaskPromptText("t", engine.PromptZaloClosingEnding)
			if want := lead + "\n" + tc.plan.BasePrompt() + "\n\n" + shared; got != want {
				t.Fatalf("guest prompt = %q\nwant %q", got, want)
			}
			if personal := tc.plan.GuestTurn(guestGrant(tc.plan, true), false).Prompt; personal != got {
				t.Fatalf("personal Zalo guest prompt = %q\nwant the OA's %q", personal, got)
			}
			for _, key := range []string{engine.PromptOrderRequest, engine.PromptZaloStockFollowUp} {
				if strings.Contains(got, engine.TaskPromptText("t", key)) {
					t.Errorf("guest prompt has %s, about tools the guest does not have", key)
				}
			}
			if strings.Contains(got, "doi-tra") {
				t.Error("guest prompt lists a guide the guest cannot read")
			}
		})
	}
	tools := []string{toolSearchKnowledge, "search_products"}
	plan := agent(true, tools...)
	grant := guestGrant(plan, false)
	plan.GuestTurn(grant, false)
	if signed := plan.ForGrant(grant); !slices.Equal(plan.Selection.Agent.Tools, tools) || !signed.Allows("search_products") {
		t.Fatalf("the guest prompt changed the agent's tools: %v", plan.Selection.Agent.Tools)
	}
	if got := (Plan{Mode: ModeSilent, Selection: plan.Selection}).GuestTurn(grant, false).Prompt; got != "" {
		t.Fatalf("a turn no agent answers has a guest prompt: %q", got)
	}
}

// Every section that takes section rules holds a bot rule, so a rule added
// there is read by the bots like the rules around it.
func TestSectionRuleGroupsHoldBotRules(t *testing.T) {
	groups := map[string]bool{}
	for _, k := range sharedRules {
		p, _ := engine.LookupTaskPrompt(k)
		groups[p.Group] = true
	}
	for k := range toolRules {
		p, _ := engine.LookupTaskPrompt(k)
		groups[p.Group] = true
	}
	for _, g := range SectionRuleGroups() {
		if !groups[g] {
			t.Errorf("section %s takes section rules but holds no bot rule", g)
		}
	}
	if engine.SectionRuleValidator == nil || !engine.SectionRuleValidator("sales", []string{ToolSalesMissionOffer}) ||
		engine.SectionRuleValidator("reports", nil) || engine.SectionRuleValidator("chatbot", []string{"no_such_tool"}) {
		t.Fatal("section rule validator")
	}
}

func TestTaskPromptScope(t *testing.T) {
	if s, tools := TaskPromptScope(engine.PromptOrderRequest); s != "tool" || !slices.Contains(tools, "search_products") || !slices.Contains(tools, ToolLookupOrder) || slices.Contains(tools, "draft_order_create") {
		t.Fatalf("order request: %s %v", s, tools)
	}
	if s, _ := TaskPromptScope(engine.PromptZaloFollowUp); s != "shared" {
		t.Fatalf("follow-up: %s", s)
	}
	if s, _ := TaskPromptScope(engine.PromptIntentClassifier); s != "standalone" {
		t.Fatalf("classifier: %s", s)
	}
	if s, _ := TaskPromptScope(engine.PromptSalesMissionAlert); s != "message" {
		t.Fatalf("alert: %s", s)
	}
	rules := ToolRules()
	if !slices.Contains(rules["lookup_debt"], engine.PromptDebtLookup) || !slices.Contains(rules[ToolSalesMissionOffer], engine.PromptSalesMissionGuide) {
		t.Fatalf("tool rules: %v", rules)
	}
	sales := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Tools: []string{ToolSalesMissionOffer}}}}
	if !sales.HasAnyTool(nil) || !sales.HasAnyTool([]string{"lookup_debt", ToolSalesMissionOffer}) || sales.HasAnyTool([]string{"lookup_debt"}) ||
		(Plan{Mode: ModeSilent}).HasAnyTool([]string{"lookup_debt"}) {
		t.Fatal("HasAnyTool")
	}
}

// The AI Engine page files a tool text under the group its tools are in.
func TestToolTextGroup(t *testing.T) {
	for want, tools := range map[string][]string{
		ToolGroupOrders:          {"lookup_order"},
		ToolGroupProducts:        {"search_products", "inventory_by_sku"},
		ToolGroupInternalFinance: {"sepay_list_transactions", "sepay_render_report_png"},
		ToolGroupApp:             {"cqa_get_stats"},
		"":                       {"lookup_order", "search_products"},
	} {
		if got := ToolTextGroup(tools); got != want {
			t.Errorf("%v: %q, want %q", tools, got, want)
		}
	}
	for _, p := range engine.TaskPrompts() {
		if p.Kind == engine.TaskKindTool && ToolTextGroup(p.DescribesTools) == "" && p.Key != engine.PromptToolRouting {
			t.Errorf("%s has no group on the AI Engine page", p.Key)
		}
	}
}
