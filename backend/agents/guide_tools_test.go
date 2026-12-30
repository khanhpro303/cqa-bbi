package agents

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

// fakeMapper answers the guide tool mapping with answer (or err) and
// records what it was asked.
type fakeMapper struct {
	mu      sync.Mutex
	answer  string
	err     error
	calls   int
	prompts []string
	inputs  []string
}

func (f *fakeMapper) ask(ctx context.Context, prompt, input string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.prompts = append(f.prompts, prompt)
	f.inputs = append(f.inputs, input)
	return f.answer, f.err
}

func (f *fakeMapper) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// useMapper registers f as the tenant AI and descriptions as the MCP tool
// descriptions for the test; scheduled refreshes are recorded, not run.
func useMapper(t *testing.T, f *fakeMapper, descriptions map[string]string) *[]string {
	t.Helper()
	RegisterGuideMapper(func(string) AskFunc { return f.ask })
	prevDescribe, prevStart := ToolDescriptions, startGuideRefresh
	ToolDescriptions = func(string, string) map[string]string { return descriptions }
	var started []string
	startGuideRefresh = func(key string, _ func(context.Context)) bool {
		started = append(started, key)
		return true
	}
	clearDescriptionCache()
	t.Cleanup(func() {
		RegisterGuideMapper(nil)
		ToolDescriptions, startGuideRefresh = prevDescribe, prevStart
		clearDescriptionCache()
	})
	return &started
}

func clearDescriptionCache() {
	descriptionCache.Lock()
	descriptionCache.entries = map[string]descriptionEntry{}
	descriptionCache.Unlock()
}

func guideAgent(books map[string]Playbook, tools ...string) Agent {
	return Agent{ID: "agent-1", Key: "cskh", Name: "CSKH", Audience: AudienceCustomer, Runtime: RuntimeLangflow,
		Tools: tools, KnowledgeTags: []string{}, Options: Options{Playbooks: books}}
}

// The AI picks the tools of a topic nobody mapped by hand, from the agent's
// own tools; it is not asked again until the topic or the tools change, and
// a topic mapped by hand is never sent to it.
func TestPrepareAgentGuideToolsMapsTopicsByAI(t *testing.T) {
	f := &fakeMapper{answer: "```json\n{\"topics\": {\"bao-hanh\": [\"complaint_record\", \"lookup_order\", \"no_such_tool\", \"search_products\"]}}\n```"}
	useMapper(t, f, map[string]string{"lookup_order": "Tra đơn trong phạm vi được phép.", "complaint_record": "Ghi nhận khiếu nại."})
	books := map[string]Playbook{
		"bao-hanh": {Description: "Bảo hành và đổi trả", Content: "Khách báo hàng lỗi: tra đơn, rồi ghi khiếu nại."},
		"chao-hoi": {Description: "Chào hỏi", Content: "Xưng em.", Tools: []string{"lookup_order"}, ToolsSource: GuideToolsManual},
	}
	a := PrepareAgentGuideTools(context.Background(), "t", guideAgent(books, "lookup_order", "complaint_record", ToolReadAgentPlaybook))
	book := a.Options.Playbooks["bao-hanh"]
	if !slices.Equal(book.Tools, []string{"complaint_record", "lookup_order"}) || book.ToolsSource != GuideToolsAI || book.ToolsFingerprint == "" {
		t.Fatalf("mapped playbook = %+v", book)
	}
	if manual := a.Options.Playbooks["chao-hoi"]; !slices.Equal(manual.Tools, []string{"lookup_order"}) || manual.ToolsSource != GuideToolsManual {
		t.Fatalf("manual playbook changed: %+v", manual)
	}
	if books["bao-hanh"].Tools != nil {
		t.Fatal("the caller's playbooks were changed in place")
	}
	if f.count() != 1 || !strings.Contains(f.prompts[0], "- lookup_order: Tra đơn trong phạm vi được phép.") ||
		strings.Contains(f.prompts[0], ToolReadAgentPlaybook) || strings.Contains(f.prompts[0], "search_products") ||
		!strings.Contains(f.inputs[0], `<chu_de ma="bao-hanh">`) || strings.Contains(f.inputs[0], "chao-hoi") {
		t.Fatalf("mapper asked %d times:\n%s\n%s", f.count(), f.prompts, f.inputs)
	}
	again := PrepareAgentGuideTools(context.Background(), "t", a)
	if f.count() != 1 || !slices.Equal(again.Options.Playbooks["bao-hanh"].Tools, book.Tools) {
		t.Fatalf("an unchanged topic was mapped again (%d calls)", f.count())
	}
	// A new tool on the agent: the topic is mapped again, with it.
	f.answer = `{"topics": {"bao-hanh": ["complaint_record", "lookup_delivery", "lookup_order"]}}`
	a.Tools = append(a.Tools, ToolLookupDelivery)
	remapped := PrepareAgentGuideTools(context.Background(), "t", a)
	if f.count() != 2 || !slices.Contains(remapped.Options.Playbooks["bao-hanh"].Tools, ToolLookupDelivery) ||
		!strings.Contains(f.prompts[1], "- lookup_delivery") {
		t.Fatalf("remap after a new tool: %d calls, %+v", f.count(), remapped.Options.Playbooks["bao-hanh"])
	}
	// The topic is now attached to its tools.
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: remapped}}
	guides := plan.Guides("t", false)
	i := slices.IndexFunc(guides, func(g Guide) bool { return g.Key == "bao-hanh" })
	if i < 0 || !slices.Equal(guides[i].JITTools, remapped.Options.Playbooks["bao-hanh"].Tools) {
		t.Fatalf("guides = %+v", guides)
	}
}

// A description change of a tool makes the mapping stale too, and a turn
// with a stale mapping schedules it again in the background.
func TestStaleGuideMappingIsRefreshedInBackground(t *testing.T) {
	f := &fakeMapper{answer: `{"topics": {"bao-hanh": ["lookup_order"]}}`}
	descriptions := map[string]string{"lookup_order": "Tra đơn."}
	started := useMapper(t, f, descriptions)
	a := PrepareAgentGuideTools(context.Background(), "t", guideAgent(map[string]Playbook{
		"bao-hanh": {Description: "Bảo hành", Content: "Tra đơn trước."}}, "lookup_order"))
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: a}}
	plan.Guides("t", false)
	if len(*started) != 0 {
		t.Fatalf("a current mapping was scheduled again: %v", *started)
	}
	descriptions["lookup_order"] = "Tra đơn, kể cả đơn chưa giao."
	clearDescriptionCache()
	plan.Guides("t", false)
	if !slices.Equal(*started, []string{"agent:agent-1"}) {
		t.Fatalf("stale mapping scheduled = %v", *started)
	}
	// Agents that keep their rules inline read no guides: nothing to map.
	*started = nil
	plan.Selection.Agent.Options.InlineGuides = true
	plan.Guides("t", false)
	if len(*started) != 0 {
		t.Fatalf("inline agent scheduled %v", *started)
	}
}

// When the AI fails, the topic keeps what it had and stays in the index,
// without tools; saving still succeeds.
func TestGuideMappingFailureKeepsTopic(t *testing.T) {
	f := &fakeMapper{err: errors.New("provider down")}
	useMapper(t, f, nil)
	a := PrepareAgentGuideTools(context.Background(), "t", guideAgent(map[string]Playbook{
		"bao-hanh": {Description: "Bảo hành", Content: "Tra đơn trước."}}, "lookup_order"))
	book := a.Options.Playbooks["bao-hanh"]
	if len(book.Tools) != 0 || book.ToolsFingerprint != "" || f.count() != 1 {
		t.Fatalf("failed mapping = %+v (%d calls)", book, f.count())
	}
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: a}}
	if got := plan.ReplyGuide("t", false, false); !strings.Contains(got, "- bao-hanh: Bảo hành") {
		t.Fatalf("topic left the index: %s", got)
	}
	if _, err := SuggestGuideTools(context.Background(), "t", a, []string{"bao-hanh"}); err == nil {
		t.Fatal("the editor must hear that the AI failed")
	}
	// An answer that names no topic is a failure too.
	f.err, f.answer = nil, `{"topics": {"khac": ["lookup_order"]}}`
	if _, err := SuggestGuideTools(context.Background(), "t", a, []string{"bao-hanh"}); err == nil {
		t.Fatal("an answer about other topics was accepted")
	}
}

// The editor's "AI gắn lại": mapped whatever the current state, and saving
// the suggestion keeps it without asking again.
func TestSuggestGuideToolsThenSaveKeepsSuggestion(t *testing.T) {
	f := &fakeMapper{answer: `{"topics": {"bao-hanh": ["lookup_order"]}}`}
	useMapper(t, f, nil)
	a := guideAgent(map[string]Playbook{"bao-hanh": {Description: "Bảo hành", Content: "Tra đơn trước.",
		Tools: []string{"complaint_record"}, ToolsSource: GuideToolsManual}}, "lookup_order", "complaint_record")
	got, err := SuggestGuideTools(context.Background(), "t", a, []string{"bao-hanh", "khong-co"})
	if err != nil || len(got) != 1 || !slices.Equal(got["bao-hanh"].Tools, []string{"lookup_order"}) || got["bao-hanh"].ToolsSource != GuideToolsAI {
		t.Fatalf("suggestion = %+v, %v", got, err)
	}
	book := a.Options.Playbooks["bao-hanh"]
	book.Tools, book.ToolsSource, book.ToolsFingerprint = got["bao-hanh"].Tools, GuideToolsAI, got["bao-hanh"].ToolsFingerprint
	a.Options.Playbooks = map[string]Playbook{"bao-hanh": book}
	PrepareAgentGuideTools(context.Background(), "t", a)
	if f.count() != 1 {
		t.Fatalf("saving a fresh suggestion asked the AI again (%d calls)", f.count())
	}
}

// Saved playbook tools are the agent's own tools only, once each; a manual
// mapping has no fingerprint; an unknown source is refused.
func TestNormalizeKeepsPlaybookToolsOfTheAgent(t *testing.T) {
	a := guideAgent(map[string]Playbook{"bao-hanh": {Description: "Bảo hành", Content: "x",
		Tools: []string{"lookup_order", " lookup_order", "lookup_debt", ToolReadAgentPlaybook}, ToolsSource: GuideToolsManual, ToolsFingerprint: "abc"}}, "lookup_order")
	n, err := Normalize(a)
	if err != nil {
		t.Fatal(err)
	}
	if book := n.Options.Playbooks["bao-hanh"]; !slices.Equal(book.Tools, []string{"lookup_order"}) || book.ToolsFingerprint != "" {
		t.Fatalf("normalized playbook = %+v", book)
	}
	if got := a.Options.Playbooks["bao-hanh"].Tools; len(got) != 4 {
		t.Fatal("Normalize changed the caller's playbooks")
	}
	bad := guideAgent(map[string]Playbook{"x": {Description: "x", Content: "x", ToolsSource: "human"}}, "lookup_order")
	if _, err := Normalize(bad); !isValidation(err, "options.playbooks") {
		t.Fatalf("unknown tools source: %v", err)
	}
}

// A playbook extending a built-in guide adds its tools to the built-in's.
func TestPlaybookExtendingBuiltinAddsTools(t *testing.T) {
	a := guideAgent(map[string]Playbook{"don-hang": {Description: "Đơn", Content: "Riêng.", Tools: []string{ToolLookupDelivery}}},
		ToolLookupOrder, ToolLookupDelivery)
	guides := Plan{Mode: ModeAgent, Selection: Selection{Agent: a}}.Guides("t", false)
	i := slices.IndexFunc(guides, func(g Guide) bool { return g.Key == "don-hang" })
	if i < 0 || !slices.Contains(guides[i].JITTools, ToolLookupOrder) || !slices.Contains(guides[i].JITTools, ToolLookupDelivery) {
		t.Fatalf("guides = %+v", guides)
	}
}

func TestParseGuideToolMap(t *testing.T) {
	tools := []guideTool{{Name: "lookup_order"}, {Name: "complaint_record"}}
	got, err := parseGuideToolMap(`Đây: {"topics": {"a": ["lookup_order", "lookup_order", "x"], "b": [], "c": ["complaint_record"]}}`, []string{"a", "b"}, tools)
	if err != nil || !slices.Equal(got["a"], []string{"lookup_order"}) || got["b"] == nil || len(got["b"]) != 0 || got["c"] != nil {
		t.Fatalf("parsed = %v, %v", got, err)
	}
	for _, bad := range []string{"", "không biết", `{"topics": "x"}`, `{"khac": {}}`} {
		if _, err := parseGuideToolMap(bad, []string{"a"}, tools); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// A section rule with tools of its own is not mapped; one without is, and
// the client cannot set the mapping. Without a registered AI nothing runs.
func TestPrepareSectionRuleTools(t *testing.T) {
	gated := engine.TaskPromptRule{Group: "chatbot", Title: "Kho", Value: "x", Tools: []string{"inventory_by_sku"},
		AITools: []string{"lookup_order"}, AIToolsFingerprint: "forged"}
	if got := PrepareSectionRuleTools(context.Background(), "t", gated, engine.TaskPromptRule{}); got.AITools != nil || got.AIToolsFingerprint != "" {
		t.Fatalf("gated rule = %+v", got)
	}
	open := engine.TaskPromptRule{Group: "chatbot", Title: "Giá sỉ", Value: "Chỉ báo giá sỉ khi tra giá cho đại lý.", AITools: []string{"lookup_debt"}}
	if got := PrepareSectionRuleTools(context.Background(), "t", open, engine.TaskPromptRule{}); got.AITools != nil {
		t.Fatalf("client mapping kept without an AI: %+v", got)
	}
	f := &fakeMapper{answer: `{"topics": {"quy-tac": ["search_products"]}}`}
	useMapper(t, f, nil)
	got := PrepareSectionRuleTools(context.Background(), "t", open, engine.TaskPromptRule{})
	if !slices.Equal(got.AITools, []string{"search_products"}) || got.AIToolsFingerprint == "" || f.count() != 1 {
		t.Fatalf("mapped rule = %+v", got)
	}
	got.ID = "r1"
	PrepareSectionRuleTools(context.Background(), "t", open, got)
	if f.count() != 1 {
		t.Fatal("an unchanged rule was mapped again")
	}
	empty := open
	empty.Value = "  "
	if PrepareSectionRuleTools(context.Background(), "t", empty, engine.TaskPromptRule{}); f.count() != 1 {
		t.Fatal("a rule the save refuses was sent to the AI")
	}
	f.err = errors.New("down")
	open.Value = "Đổi nội dung."
	if kept := PrepareSectionRuleTools(context.Background(), "t", open, got); !slices.Equal(kept.AITools, got.AITools) ||
		kept.AIToolsFingerprint != got.AIToolsFingerprint {
		t.Fatalf("a failed remap lost the stored mapping: %+v", kept)
	}
}

// Chats never list the tools of given work, so no guide is tied to one: ticking
// them on an agent leaves what its chats read as it was. (The teamwork ones were
// there before; taking them out would have every rule mapped again.)
func TestGuidesAreNotTiedToTaskTools(t *testing.T) {
	taskOnly := []string{}
	for _, tool := range Catalog() {
		if tool.TasksOnly && tool.Group != ToolGroupTeamwork {
			taskOnly = append(taskOnly, tool.Name)
		}
	}
	agent := Agent{Tools: append([]string{"lookup_order"}, taskOnly...)}
	for name, tools := range map[string][]guideTool{"playbooks": agentGuideTools("tenant", agent), "section rules": sectionGuideTools("tenant")} {
		if len(tools) == 0 || slices.ContainsFunc(tools, func(t guideTool) bool { return slices.Contains(taskOnly, t.Name) }) {
			t.Errorf("%s may be tied to %v", name, tools)
		}
	}
}
