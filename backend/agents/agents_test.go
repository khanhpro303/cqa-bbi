package agents

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestNormalizeAgent(t *testing.T) {
	temp := 2.5
	base := Agent{Key: " Cong-No ", Name: " Bot công nợ ", Audience: AudienceCustomer,
		Tools: []string{"lookup_debt", "find_customer", "lookup_debt", " "}, KnowledgeTags: []string{"công nợ", "Công nợ", ""}}
	got, err := Normalize(base)
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "cong-no" || got.Name != "Bot công nợ" || got.Runtime != RuntimeLangflow {
		t.Errorf("unexpected normalized agent: %+v", got)
	}
	if !reflect.DeepEqual(got.Tools, []string{"find_customer", "lookup_debt"}) {
		t.Errorf("tools = %v", got.Tools)
	}
	if !reflect.DeepEqual(got.KnowledgeTags, []string{"công nợ"}) {
		t.Errorf("knowledge tags = %v", got.KnowledgeTags)
	}

	langflowModel := base
	langflowModel.Provider, langflowModel.Model = "openai", "gpt-x"
	if got, err := Normalize(langflowModel); err != nil || got.Provider != "" || got.Model != "" {
		t.Errorf("langflow agent kept a model it does not use: %+v %v", got, err)
	}

	for name, tc := range map[string]struct {
		mutate func(*Agent)
		field  string
	}{
		"bad key":           {func(a *Agent) { a.Key = "Công nợ" }, "key"},
		"empty name":        {func(a *Agent) { a.Name = " " }, "name"},
		"bad audience":      {func(a *Agent) { a.Audience = "vip" }, "audience"},
		"bad runtime":       {func(a *Agent) { a.Runtime = "python" }, "runtime"},
		"unknown tool":      {func(a *Agent) { a.Tools = []string{"drop_tables"} }, "tools"},
		"native no model":   {func(a *Agent) { a.Runtime, a.Provider = RuntimeNative, "openai" }, "model"},
		"native bad vendor": {func(a *Agent) { a.Runtime, a.Provider, a.Model = RuntimeNative, "acme", "m1" }, "provider"},
		"native bad model":  {func(a *Agent) { a.Runtime, a.Provider, a.Model = RuntimeNative, "openai", "gpt 5" }, "model"},
		"native no prompt": {func(a *Agent) {
			a.Runtime, a.Provider, a.Model, a.SystemPrompt = RuntimeNative, "openai", "gpt-5-mini", " "
		}, "system_prompt"},
		"bad flow":    {func(a *Agent) { a.LangflowFlowID = "../../etc" }, "langflow_flow_id"},
		"bad tag":     {func(a *Agent) { a.KnowledgeTags = []string{"#tag"} }, "knowledge_tags"},
		"temperature": {func(a *Agent) { a.Options.Temperature = &temp }, "options.temperature"},
		"tool calls":  {func(a *Agent) { a.Options.MaxToolCalls = 99 }, "options.max_tool_calls"},
		"long prompt": {func(a *Agent) { a.SystemPrompt = strings.Repeat("x", MaxPromptChars+1) }, "system_prompt"},
	} {
		a := base
		tc.mutate(&a)
		_, err := Normalize(a)
		verr, ok := err.(*ValidationError)
		if !ok || verr.Field != tc.field {
			t.Errorf("%s: got %v, want error on %s", name, err, tc.field)
		}
	}

	native := base
	native.Runtime, native.Provider, native.Model = RuntimeNative, "OpenRouter", "vendor/model:free"
	native.SystemPrompt = "Bạn là bot công nợ."
	if got, err := Normalize(native); err != nil || got.Provider != "openrouter" {
		t.Errorf("native agent: %+v %v", got, err)
	}
}

func TestFromModelBadJSONHasNoTools(t *testing.T) {
	a := FromModel(models.AIAgent{Key: "x", Tools: "{not json", KnowledgeTags: "null"})
	if a.Tools == nil || len(a.Tools) != 0 || a.KnowledgeTags == nil {
		t.Errorf("malformed columns must decode as empty lists: %+v", a)
	}
	var stored models.AIAgent
	Agent{Key: "k", Tools: []string{"lookup_debt"}, Options: Options{InlineGuides: true}}.ApplyTo(&stored)
	back := FromModel(stored)
	if !reflect.DeepEqual(back.Tools, []string{"lookup_debt"}) || !back.Options.InlineGuides {
		t.Errorf("round trip lost data: %+v", back)
	}
}

func TestCatalogToolsServeBothTiers(t *testing.T) {
	// The first two agents get every shared tool, so each audience must
	// normalize cleanly.
	for _, audience := range []string{AudienceCustomer, AudienceStaff, AudienceAll} {
		if _, err := normalizeTools(AllToolNames(), audience); err != nil {
			t.Errorf("%s: %v", audience, err)
		}
	}
	if _, err := normalizeTools([]string{ToolDraftDebtReminder}, AudienceStaff); err != nil {
		t.Errorf("staff debt drafts: %v", err)
	}
	if _, err := normalizeTools([]string{ToolDraftDebtReminder}, AudienceCustomer); err == nil {
		t.Error("customer agent accepted a staff-only draft tool")
	}
	for _, name := range []string{ToolDraftOrderApprove, ToolDraftOrderUnapprove} {
		if _, err := normalizeTools([]string{name}, AudienceStaff); err != nil {
			t.Errorf("staff order approval tool %s: %v", name, err)
		}
		if _, err := normalizeTools([]string{name}, AudienceCustomer); err == nil {
			t.Errorf("customer agent accepted staff-only order approval tool %s", name)
		}
		if !ToolWrites(name) {
			t.Errorf("order approval tool %s must be marked as a write", name)
		}
	}
	if !ToolWrites("not_a_tool") || ToolWrites("lookup_debt") || !ToolWrites("order_cart_checkout") {
		t.Error("ToolWrites misclassifies tools")
	}
	c := Catalog()
	c[0].Tiers[0] = "changed"
	if Catalog()[0].Tiers[0] == "changed" {
		t.Error("Catalog must return a copy")
	}
}

func teamFixture() Team {
	return Team{
		ID: "team", PersonaPrompt: "Xưng em, gọi anh/chị.", DefaultAgentID: "b",
		Members: []Agent{
			{ID: "a", Key: "san-pham", Audience: AudienceCustomer, IsActive: true, SystemPrompt: "Tư vấn sản phẩm."},
			{ID: "b", Key: "cong-no", Audience: AudienceAll, IsActive: true, SystemPrompt: "Tra công nợ."},
			{ID: "c", Key: "tat", Audience: AudienceStaff, IsActive: false},
		},
	}
}

func TestTeamPick(t *testing.T) {
	team := teamFixture()
	sel, ok := team.Pick(AudienceCustomer)
	if !ok || sel.Agent.ID != "b" || sel.Reason != "team_default" || len(sel.Candidates) != 2 {
		t.Errorf("customer pick = %+v %v", sel, ok)
	}
	sel, ok = team.Pick(AudienceStaff)
	if !ok || sel.Agent.ID != "b" || sel.Reason != "only_agent" {
		t.Errorf("staff pick (inactive member skipped) = %+v %v", sel, ok)
	}
	team.DefaultAgentID = "c"
	if sel, _ := team.Pick(AudienceCustomer); sel.Agent.ID != "a" || sel.Reason != "first_member" {
		t.Errorf("fallback pick = %+v", sel)
	}
	team.Members = team.Members[:1]
	if _, ok := team.Pick(AudienceStaff); ok {
		t.Error("no staff member must not pick")
	}
}

func TestSelectionSystemPrompt(t *testing.T) {
	sel, _ := teamFixture().Pick(AudienceCustomer)
	// An agent reading its guides on demand starts with the core prompt.
	if got := sel.SystemPrompt(); got != corePrompt("")+"\n\nXưng em, gọi anh/chị.\n\nTra công nợ." {
		t.Errorf("on-demand prompt = %q", got)
	}
	// An agent with no prompt of its own keeps the flow's prompt.
	empty := Selection{Agent: Agent{Key: "x"}}
	if got := empty.SystemPrompt(); got != "" {
		t.Errorf("empty on-demand prompt = %q", got)
	}
	sel.Agent.Options.InlineGuides = true
	if got := sel.SystemPrompt(); got != "Xưng em, gọi anh/chị.\n\nTra công nợ." {
		t.Errorf("composed prompt = %q", got)
	}
	sel.Team.PersonaPrompt = "  "
	// Without a team voice the agent's prompt is sent as it is.
	if got := sel.SystemPrompt(); got != "Tra công nợ." {
		t.Errorf("prompt without persona = %q", got)
	}
	sel.Team.PersonaPrompt, sel.Agent.SystemPrompt = "Giọng chung.", ""
	if got := sel.SystemPrompt(); got != "Giọng chung." {
		t.Errorf("persona only = %q", got)
	}
}

func TestPlan(t *testing.T) {
	// No agent answers: whatever team the plan names, nothing may be read,
	// called or said on its behalf.
	team := teamFixture()
	unused, _ := team.Pick(AudienceCustomer)
	for name, off := range map[string]Plan{"zero": {}, "silent": {Mode: ModeSilent, Selection: unused}} {
		if off.BasePrompt() != "" || off.Allows("lookup_debt") || off.TakesOrders() || off.AllowsGroup(ToolGroupProducts) ||
			off.AgentKey() != "" || off.HasAnyTool(nil) || off.ReplyGuide("t", false, false) != "" {
			t.Errorf("%s plan answers without an agent", name)
		}
		if id, own := off.Flow("tier-flow"); id != "tier-flow" || own {
			t.Errorf("%s plan flow = %s %v", name, id, own)
		}
		signed := engine.GroupPermissionContext{TenantID: "t", AgentKey: "cu", AgentTools: []string{"lookup_debt"}}
		off.Sign(&signed)
		if signed.ToolAllowed("lookup_debt") || signed.ToolAllowed("search_knowledge") || signed.RunsAsAgent() {
			t.Errorf("%s plan signed tools: %+v", name, signed)
		}
	}
	p := engine.GroupPermissionContext{TenantID: "t"}
	team.Members[1].Tools = []string{"find_customer", "lookup_debt"}
	team.Members[1].LangflowFlowID = "debt-flow"
	team.Members[1].KnowledgeTags = []string{"công nợ"}
	sel, _ := team.Pick(AudienceCustomer)
	plan := Plan{Mode: ModeAgent, Selection: sel}
	if plan.Allows(ToolComplaintRecord) || !plan.Allows("lookup_debt") || plan.TakesOrders() ||
		plan.AllowsGroup(ToolGroupProducts) || !plan.AllowsGroup(ToolGroupDebt) {
		t.Error("agent plan must follow the agent's tools")
	}
	if id, own := plan.Flow("tier-flow"); id != "debt-flow" || !own {
		t.Errorf("agent flow = %s %v", id, own)
	}
	if plan.BasePrompt() != sel.SystemPrompt() {
		t.Error("agent plan must use the agent prompt")
	}
	plan.Sign(&p)
	if p.AgentKey != "cong-no" || !p.ToolAllowed("lookup_debt") || p.ToolAllowed("order_cart_update") ||
		!reflect.DeepEqual(p.KnowledgeTags, []string{"công nợ"}) {
		t.Errorf("signed agent context = %+v", p)
	}
	// The token holds a copy: editing the agent afterwards does not widen it.
	sel.Agent.Tools[0] = "order_cart_update"
	if p.ToolAllowed("order_cart_update") {
		t.Error("permission context shares the agent's tool slice")
	}
	if !strings.Contains(plan.LogFields(), "agent=cong-no") {
		t.Errorf("log fields = %s", plan.LogFields())
	}

	empty := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "rong"}}}
	p2 := engine.GroupPermissionContext{}
	empty.Sign(&p2)
	if p2.ToolAllowed("lookup_debt") {
		t.Error("an agent with no tools must not get every tool")
	}
}

func TestSilentAudiences(t *testing.T) {
	team := teamFixture()
	links := []models.AITeamMember{{AgentID: "a", Enabled: true}, {AgentID: "b", Enabled: false}, {AgentID: "c", Enabled: true}}
	if got := silentAudiences(team.Members, links); !reflect.DeepEqual(got, []string{AudienceStaff}) {
		t.Errorf("silent = %v", got)
	}
	links[1].Enabled = true
	if got := silentAudiences(team.Members, links); len(got) != 0 {
		t.Errorf("silent = %v", got)
	}
}

func TestRuntimeAvailable(t *testing.T) {
	if !RuntimeAvailable("") || !RuntimeAvailable(RuntimeLangflow) {
		t.Error("langflow is always available")
	}
	if RuntimeAvailable(RuntimeNative) {
		t.Skip("a native runtime is registered in this build")
	}
}

// Every tool group says which workspace permission a person needs before an
// agent uses it for them, and ToolsFor drops what they lack.
func TestToolGroupsNamePersonPermission(t *testing.T) {
	for _, tool := range Catalog() {
		if _, ok := ToolGroupPermission[tool.Group]; !ok {
			t.Errorf("tool %s: group %q has no ToolGroupPermission entry", tool.Name, tool.Group)
		}
	}
	tools := []string{"search_products", "search_knowledge", ToolReadAgentPlaybook, ToolCreateFile, ToolFinishTask, "no_such_tool"}
	got := ToolsFor(tools, func(p, _ string) bool { return p != "knowledge" })
	want := []string{"search_products", ToolReadAgentPlaybook, ToolCreateFile, ToolFinishTask}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ToolsFor = %v, want %v", got, want)
	}
}

// Every task run may deliver its result as an artifact: create_file comes
// with the run, ticked or not, and only once.
func TestTaskToolsAlwaysCanCreateAnArtifact(t *testing.T) {
	for _, agent := range []Agent{{}, {Tools: []string{ToolCreateFile, ToolLookupDebt}}} {
		tools := agent.TaskTools()
		n := 0
		for _, name := range tools {
			if name == ToolCreateFile {
				n++
			}
		}
		if n != 1 {
			t.Errorf("TaskTools(%v) = %v: create_file %d times", agent.Tools, tools, n)
		}
	}
	if info, _ := LookupTool(ToolCreateFile); !info.Hidden || !info.Tasks {
		t.Fatalf("create_file = %+v: a task tool every run gets is not ticked", info)
	}
}

// Reading a task's files, and reading back earlier tasks, come with every task
// run of someone's own assistant. An agent of the company never gets them,
// even saved with them.
func TestPersonalTaskTools(t *testing.T) {
	for _, tool := range []string{ToolReadFile, ToolPastWork} {
		count := func(a Agent) (n int) {
			for _, name := range a.TaskTools() {
				if name == tool {
					n++
				}
			}
			return n
		}
		for _, tools := range [][]string{nil, {tool, ToolLookupOrder}} {
			if n := count(Agent{Tools: tools}); n != 0 {
				t.Errorf("a company agent with %v got %s", tools, tool)
			}
			if n := count(Agent{Tools: tools, OwnerUserID: "user"}); n != 1 {
				t.Errorf("an assistant with %v got %s %d times", tools, tool, n)
			}
		}
		if info, _ := LookupTool(tool); !info.Hidden || info.Writes || ToolResultShareable(tool) {
			t.Errorf("%s = %+v: it is not ticked, only reads, and no run log keeps what it read", tool, info)
		}
	}
}

// The tools a task run may use, on purpose: one more here reaches every
// agent that has it ticked, so it must work with no chat to ask back in and
// read nothing wider than what was asked.
func TestToolsThatServeTasks(t *testing.T) {
	var got []string
	for _, tool := range Catalog() {
		if tool.Tasks && tool.Group != ToolGroupTeamwork {
			got = append(got, tool.Name)
		}
	}
	want := []string{"search_products", "search_product_variants", "inventory_by_sku", "inventory_by_line", "lookup_incoming_stock", ToolB2BPromotions,
		"find_customer", ToolLookupOrder, ToolLookupDelivery, ToolLookupShipment, ToolDraftShipment, ToolLookupPaymentAccount, ToolLookupCustomerDebt, ToolDraftDebtReminder,
		"search_knowledge", ToolSearchDrive, ToolSearchLaw, ToolSearchWeb, ToolReadAgentPlaybook,
		ToolProposeOrder, ToolProposeComplaint, ToolProposeCustomerMessage, ToolEmailCustomer,
		ToolReadConversations, ToolProposeReply, ToolRecommendProducts, ToolPurchaseHistory, ToolAppRead}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tools serving tasks = %v, want %v", got, want)
	}
}

// What a colleague must hold to read what a task found with each tool:
// customers' data takes the rights of the app's own pages, the rest none.
func TestCustomerDataPermissionsOfTaskTools(t *testing.T) {
	want := map[string]string{"find_customer": "crm", ToolLookupOrder: "orders,crm", ToolLookupDelivery: "orders,crm",
		ToolLookupShipment: "dropship", ToolDraftShipment: "dropship", ToolLookupCustomerDebt: "jobs,crm", ToolDraftDebtReminder: "jobs,crm",
		ToolLookupPaymentAccount: "orders", ToolB2BPromotions: "crm", ToolRecommendProducts: PermAdmin, ToolPurchaseHistory: PermAdmin,
		ToolProposeOrder: "orders,crm", ToolProposeComplaint: "cases,crm", ToolProposeCustomerMessage: "crm", ToolEmailCustomer: "crm",
		ToolReadConversations: "messages", ToolProposeReply: "messages"}
	for _, tool := range Catalog() {
		if !tool.Tasks {
			continue
		}
		if got := strings.Join(CustomerDataPermissions(tool.Name), ","); got != want[tool.Name] {
			t.Errorf("%s: %q, want %q", tool.Name, got, want[tool.Name])
		}
	}
}

// What a person may tick on their assistant works on a task, and names what
// they lack to have it used for them.
func TestPersonalTools(t *testing.T) {
	needs := map[string][]string{}
	for _, tool := range PersonalTools(func(perm, action string) bool { return perm == models.PermOrders && action == "r" }) {
		info, known := LookupTool(tool.Name)
		if !known || !info.Tasks || info.Hidden {
			t.Errorf("%s does not work on a task", tool.Name)
		}
		needs[tool.Name] = tool.Needs
	}
	if got, ok := needs[ToolLookupOrder]; !ok || !slices.Equal(got, []string{models.PermCRM}) {
		t.Errorf("needs of %s = %v", ToolLookupOrder, got)
	}
	if got, ok := needs[ToolLookupShipment]; !ok || !slices.Equal(got, []string{models.PermDropship}) {
		t.Errorf("needs of %s = %v", ToolLookupShipment, got)
	}
	// Seeing orders is not writing them.
	if got, ok := needs[ToolProposeOrder]; !ok || !slices.Equal(got, []string{models.PermOrders, models.PermCRM}) {
		t.Errorf("needs of %s = %v", ToolProposeOrder, got)
	}
	// Its page is the owner's and the admins'.
	if got, ok := needs[ToolPurchaseHistory]; !ok || !slices.Equal(got, []string{PermAdmin}) {
		t.Errorf("needs of %s = %v", ToolPurchaseHistory, got)
	}
	for _, tool := range []string{ToolCreateFile, ToolAppRead} {
		if _, ok := needs[tool]; ok {
			t.Errorf("%s comes with every task: there is nothing to tick", tool)
		}
	}
	if _, ok := needs[ToolLookupDebt]; ok {
		t.Error("lookup_debt needs a chat")
	}
	if got, ok := needs[ToolSearchDrive]; !ok || len(got) != 0 {
		t.Errorf("needs of %s = %v: each note has its own rights", ToolSearchDrive, got)
	}
	// A tool that would never work is refused, not saved in silence.
	draft := personalDraft("Trợ lý")
	draft.Key, draft.Kind, draft.OwnerUserID, draft.Tools = "rieng-1", KindPersonal, "user", []string{ToolLookupDebt}
	if _, err := Normalize(draft); err == nil {
		t.Error("a tool that needs a chat was accepted")
	}
}

// A change takes the edit right on what it changes: someone who only sees
// orders gets no draft of one. The company's agents propose as the assistants do.
func TestProposingTakesTheEditRight(t *testing.T) {
	for tool, edits := range map[string]string{ToolProposeOrder: models.PermOrders, ToolProposeComplaint: models.PermCases, ToolProposeCustomerMessage: models.PermCRM} {
		sees := func(_, action string) bool { return action == "r" }
		if got := ToolsFor([]string{tool}, sees); len(got) != 0 {
			t.Errorf("%s with read rights only", tool)
		}
		if got := ToolsFor([]string{tool}, func(p, action string) bool { return action == "r" || p == edits }); len(got) != 1 {
			t.Errorf("%s refused with %s:w", tool, edits)
		}
		if !slices.Contains((Agent{Tools: []string{tool}}).TaskTools(), tool) || slices.Contains(Agent{}.TaskTools(), tool) {
			t.Errorf("a company agent has %s on a task when it is ticked, and only then", tool)
		}
		info, _ := LookupTool(tool)
		if !info.Writes || info.Hidden || !slices.Equal(info.Tiers, []string{TierPrivate}) || ToolResultShareable(tool) {
			t.Errorf("%s = %+v", tool, info)
		}
	}
}

// Emailing customers is an add-on: no agent starts with it, no turn brings it,
// and it takes the right to edit customers.
func TestEmailCustomerIsTicked(t *testing.T) {
	info, _ := LookupTool(ToolEmailCustomer)
	if info.Hidden || !info.Writes || !info.Tasks || !slices.Equal(info.Tiers, []string{TierPrivate}) || ToolResultShareable(ToolEmailCustomer) {
		t.Errorf("tool = %+v", info)
	}
	if slices.Contains(AllToolNames(), ToolEmailCustomer) {
		t.Error("the first agents of a workspace start with it")
	}
	p := &engine.GroupPermissionContext{AgentType: TierPrivate, StaffID: "s", StaffUserID: "u", ZaloUserID: "z", PersonalZalo: true, InternalWorkTurnID: "m"}
	Selection{Agent: Agent{Key: "kho", Tools: []string{"find_customer", ToolInternalWorkCommit}}}.ApplyTo(p)
	if p.ToolAllowed(ToolEmailCustomer) {
		t.Errorf("a turn brought it: %v", p.AgentTools)
	}
	if slices.Contains((Agent{Tools: []string{"find_customer"}}).TaskTools(), ToolEmailCustomer) {
		t.Error("a task brought it")
	}
	if !slices.Contains((Agent{Tools: []string{ToolEmailCustomer}}).TaskTools(), ToolEmailCustomer) {
		t.Error("a company agent it is ticked on lacks it on a task")
	}
	if appChatRules[ToolEmailCustomer].Mode != AppChatNo {
		t.Error("the in-app chat has it by default")
	}
	if got := ToolsFor([]string{ToolEmailCustomer}, func(p, action string) bool { return action == "r" }); len(got) != 0 {
		t.Error("given for read rights only")
	}
	if got := ToolsFor([]string{ToolEmailCustomer}, func(p, action string) bool { return p == models.PermCRM }); len(got) != 1 {
		t.Error("refused to someone who edits customers")
	}
}

// Reading and answering conversations is ticked on an agent, the company's or a
// person's own, and works on a task only.
func TestConversationToolsAreTicked(t *testing.T) {
	for _, name := range []string{ToolReadConversations, ToolProposeReply} {
		info, _ := LookupTool(name)
		if info.Hidden || !info.Tasks || info.Writes != (name == ToolProposeReply) || !slices.Equal(info.Tiers, []string{TierPrivate}) || ToolResultShareable(name) {
			t.Errorf("tool = %+v", info)
		}
		if slices.Contains(AllToolNames(), name) || slices.Contains((Agent{Tools: []string{"find_customer"}}).TaskTools(), name) {
			t.Errorf("%s comes without being ticked", name)
		}
		if !slices.Contains((Agent{Tools: []string{name}}).TaskTools(), name) {
			t.Errorf("a company agent %s is ticked on lacks it on a task", name)
		}
		if appChatRules[name].Mode != AppChatNo {
			t.Errorf("the in-app chat has %s, and tools of its own that do the same", name)
		}
	}
	reads := func(_, action string) bool { return action == "r" }
	if got := ToolsFor([]string{ToolReadConversations, ToolProposeReply}, reads); !slices.Equal(got, []string{ToolReadConversations}) {
		t.Errorf("someone who only reads messages has %v", got)
	}
}

// The Drive store, the law and the web are ticked on an agent, the company's or a
// person's own. They only read, for whoever gave the task: no agent starts
// with them, and no run log keeps what they read.
func TestDriveAndWebAreTicked(t *testing.T) {
	for _, tool := range []string{ToolSearchDrive, ToolSearchLaw, ToolSearchWeb} {
		for name, draft := range map[string]Agent{
			"assistant": {Key: "rieng-1", Kind: KindPersonal, OwnerUserID: "user", Audience: AudienceStaff},
			"company":   {Key: "kho", Audience: AudienceStaff},
		} {
			in := personalDraft("Kho")
			in.Key, in.Kind, in.OwnerUserID, in.Audience, in.Tools = draft.Key, draft.Kind, draft.OwnerUserID, draft.Audience, []string{tool}
			saved, err := Normalize(in)
			if err != nil || !slices.Equal(saved.Tools, []string{tool}) || !slices.Contains(saved.TaskTools(), tool) {
				t.Errorf("%s with %s: tools %v, on a task %v, %v", name, tool, saved.Tools, saved.TaskTools(), err)
			}
		}
		info, _ := LookupTool(tool)
		if info.Hidden || info.Writes || !slices.Equal(info.Tiers, []string{TierPrivate}) || ToolResultShareable(tool) {
			t.Errorf("%+v", info)
		}
		if slices.Contains(AllToolNames(), tool) || slices.Contains(Agent{}.TaskTools(), tool) {
			t.Errorf("%s comes without being ticked", tool)
		}
	}
}

// The law is for staff too, and the classifier of Zalo OA hears of it only while
// this server has the store.
func TestLawSearchIsForStaff(t *testing.T) {
	draft := personalDraft("Luật")
	draft.Key, draft.Kind, draft.OwnerUserID, draft.Tools = "luat", "", "", []string{ToolSearchLaw}
	for _, audience := range []string{AudienceCustomer, AudienceAll} {
		draft.Audience = audience
		var refused *ValidationError
		if _, err := Normalize(draft); !errors.As(err, &refused) || refused.Field != "tools" {
			t.Errorf("an agent for %s was saved with it: %v", audience, err)
		}
	}
	if slices.ContainsFunc(sectionGuideTools("tenant"), func(tool guideTool) bool { return tool.Name == ToolSearchLaw }) {
		t.Error("section rules may be attached to it")
	}
	with := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", Tools: []string{ToolSearchLaw}}}}
	without := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "b", Tools: []string{ToolSearchDrive}}}}
	t.Setenv("LEGAL_RAG_URL", "")
	if got := with.StaffLawIntentRule("", "cũ"); got != "cũ" {
		t.Errorf("without the store: %q", got)
	}
	t.Setenv("LEGAL_RAG_URL", "http://legal-rag:8000")
	t.Setenv("LEGAL_RAG_KEY", "khoa")
	if got := with.StaffLawIntentRule("", "cũ"); !strings.HasPrefix(got, "cũ\n\n") || !strings.Contains(got, "nghị định") {
		t.Errorf("with it: %q", got)
	}
	if got := without.StaffLawIntentRule("", "cũ"); got != "cũ" {
		t.Errorf("an agent without the tool: %q", got)
	}
}

// Staff alone are answered from the Drive store, on tasks and in their own Zalo
// chats: an agent that serves customers cannot have it.
func TestDriveSearchIsForStaff(t *testing.T) {
	draft := personalDraft("Kho")
	draft.Key, draft.Kind, draft.OwnerUserID, draft.Tools = "kho", "", "", []string{ToolSearchDrive}
	for _, audience := range []string{AudienceCustomer, AudienceAll} {
		draft.Audience = audience
		var refused *ValidationError
		if _, err := Normalize(draft); !errors.As(err, &refused) || refused.Field != "tools" {
			t.Errorf("an agent for %s was saved with it: %v", audience, err)
		}
	}
	// Section rules are the customer agents' too: adding this tool changes none.
	if slices.ContainsFunc(sectionGuideTools("tenant"), func(tool guideTool) bool { return tool.Name == ToolSearchDrive }) {
		t.Error("section rules may be attached to it")
	}
	// On Zalo OA the classifier lets staff ask about the company, when an agent
	// of theirs can look it up.
	with, without := Agent{Key: "a", Tools: []string{ToolSearchDrive}}, Agent{Key: "b", Tools: []string{ToolLookupOrder}}
	for name, c := range map[string]struct {
		plan Plan
		told bool
	}{
		"the agent has it":     {Plan{Mode: ModeAgent, Selection: Selection{Agent: with}}, true},
		"another candidate":    {Plan{Mode: ModeAgent, Selection: Selection{Agent: without, Candidates: []Agent{without, with}}}, true},
		"none has it":          {Plan{Mode: ModeAgent, Selection: Selection{Agent: without, Candidates: []Agent{without}}}, false},
		"no agent answers":     {Plan{Mode: ModeSilent, Selection: Selection{Agent: with}}, false},
		"nothing was resolved": {Plan{}, false},
	} {
		rule := c.plan.StaffDriveIntentRule("", "cũ")
		if told := strings.HasPrefix(rule, "cũ\n\n") && strings.Contains(rule, "phòng ban"); told != c.told || !told && rule != "cũ" {
			t.Errorf("%s: the classifier reads %q", name, rule)
		}
	}
}
