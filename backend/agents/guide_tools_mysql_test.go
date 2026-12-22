package agents

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

// The background remap stores the AI's tools of a stale topic, leaves a
// topic mapped by hand and one edited in the meantime alone, and records no
// revision (it is not an edit of the agent).
func TestRefreshAgentGuideToolsMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, _ := seedTenant(t, "", "")
	saved, err := SaveAgent(ctx, tenantID, "admin", Agent{Key: "cskh", Name: "CSKH", Audience: AudienceCustomer, IsActive: true,
		Tools: []string{ToolLookupOrder, ToolComplaintRecord}, Options: Options{Playbooks: map[string]Playbook{
			"bao-hanh": {Description: "Bảo hành", Content: "Tra đơn rồi ghi khiếu nại."},
			"chao-hoi": {Description: "Chào hỏi", Content: "Xưng em.", Tools: []string{ToolLookupOrder}, ToolsSource: GuideToolsManual},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	revisions, _ := ListRevisions(ctx, tenantID, saved.ID)
	f := &fakeMapper{answer: `{"topics": {"bao-hanh": ["complaint_record", "lookup_order"], "chao-hoi": ["complaint_record"]}}`}
	useMapper(t, f, nil)
	if err := RefreshAgentGuideTools(ctx, tenantID, saved.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := GetAgent(ctx, tenantID, saved.ID)
	if book := got.Options.Playbooks["bao-hanh"]; !slices.Equal(book.Tools, []string{ToolComplaintRecord, ToolLookupOrder}) || book.ToolsSource != GuideToolsAI {
		t.Fatalf("refreshed topic = %+v", book)
	}
	if book := got.Options.Playbooks["chao-hoi"]; !slices.Equal(book.Tools, []string{ToolLookupOrder}) || book.ToolsSource != GuideToolsManual {
		t.Fatalf("manual topic changed = %+v", book)
	}
	if after, _ := ListRevisions(ctx, tenantID, saved.ID); len(after) != len(revisions) {
		t.Fatal("the background mapping recorded a revision")
	}
	if strings.Contains(strings.Join(f.inputs, ""), "chao-hoi") {
		t.Fatal("a manual topic was sent to the AI")
	}
	// Current mapping: no AI call.
	calls := f.count()
	if err := RefreshAgentGuideTools(ctx, tenantID, saved.ID); err != nil || f.count() != calls {
		t.Fatalf("current mapping refreshed: %v (%d calls)", err, f.count())
	}

	// An edit saved while the AI answers wins over the stale answer.
	got.Tools = append(got.Tools, ToolLookupDelivery)
	if _, err := SaveAgent(ctx, tenantID, "admin", got); err != nil {
		t.Fatal(err)
	}
	f.answer = `{"topics": {"bao-hanh": ["lookup_delivery"]}}`
	edited := false
	RegisterGuideMapper(func(string) AskFunc {
		return func(ctx context.Context, prompt, input string) (string, error) {
			if !edited {
				edited = true
				current, _ := GetAgent(ctx, tenantID, saved.ID)
				book := current.Options.Playbooks["bao-hanh"]
				book.Content = "Nội dung mới."
				current.Options.Playbooks["bao-hanh"] = book
				if _, err := SaveAgent(ctx, tenantID, "admin", current); err != nil {
					t.Error(err)
				}
			}
			return f.ask(ctx, prompt, input)
		}
	})
	if err := RefreshAgentGuideTools(ctx, tenantID, saved.ID); err != nil {
		t.Fatal(err)
	}
	if book := mustAgent(t, tenantID, saved.ID).Options.Playbooks["bao-hanh"]; slices.Contains(book.Tools, ToolLookupDelivery) || book.Content != "Nội dung mới." {
		t.Fatalf("stale answer overwrote an edit: %+v", book)
	}
}

func mustAgent(t *testing.T, tenantID, id string) Agent {
	t.Helper()
	a, err := GetAgent(context.Background(), tenantID, id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// A section rule without tools of its own becomes, once the AI maps it to
// tools, a guide for agents reading on demand (delivered with those tools)
// while it still reaches every agent; an inline agent keeps it in its
// prompt. A rule the AI finds about no tool stays in every prompt.
func TestSectionRuleAIToolsMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, _ := seedTenant(t, "", "")
	save := func(r engine.TaskPromptRule) engine.TaskPromptRule {
		t.Helper()
		saved, _, err := engine.SaveTaskPromptRule(ctx, tenantID, "", r)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	price := save(engine.TaskPromptRule{Group: "chatbot", Title: "Giá sỉ", Value: "Chỉ báo giá sỉ cho đại lý đã xác thực."})
	tone := save(engine.TaskPromptRule{Group: "chatbot", Title: "Xưng hô", Value: "Luôn xưng em.", Position: 1})
	f := &fakeMapper{}
	useMapper(t, f, nil)
	RegisterGuideMapper(func(string) AskFunc {
		return func(ctx context.Context, prompt, input string) (string, error) {
			if strings.Contains(input, "Giá sỉ") {
				return `{"topics": {"quy-tac": ["search_products", "no_such_tool"]}}`, nil
			}
			return `{"topics": {"quy-tac": []}}`, nil
		}
	})
	if err := RefreshSectionRuleTools(ctx, tenantID); err != nil {
		t.Fatal(err)
	}
	rules, _ := engine.SectionRules(ctx, tenantID)
	byID := map[string]engine.TaskPromptRule{}
	for _, r := range rules {
		byID[r.ID] = r
	}
	if r := byID[price.ID]; !slices.Equal(r.AITools, []string{"search_products"}) || r.AIToolsFingerprint == "" {
		t.Fatalf("price rule = %+v", r)
	}
	if r := byID[tone.ID]; len(r.AITools) != 0 || r.AIToolsFingerprint == "" {
		t.Fatalf("tone rule = %+v", r)
	}
	if revs, _ := engine.TaskPromptRuleRevisions(ctx, tenantID, price.ID); len(revs) != 0 {
		t.Fatalf("the mapping recorded %d revisions", len(revs))
	}

	has := func(guide string, r engine.TaskPromptRule) bool { return strings.Contains(guide, r.Text()) }
	// An agent without the tools the AI picked keeps the rule in its prompt.
	other := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "b", Tools: []string{ToolLookupOrder}}}}
	if g := other.ReplyGuide(tenantID, false, false); !has(g, price) || strings.Contains(g, sectionGuideKey(price.ID)) {
		t.Fatalf("agent without the mapped tools:\n%s", g)
	}
	onDemand := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", Tools: []string{ToolLookupOrder, "search_products"}}}}
	g := onDemand.ReplyGuide(tenantID, false, false)
	if has(g, price) || !strings.Contains(g, "- "+sectionGuideKey(price.ID)+": Giá sỉ") || !has(g, tone) {
		t.Fatalf("on-demand reply guide:\n%s", g)
	}
	guides := onDemand.Guides(tenantID, false)
	if i := slices.IndexFunc(guides, func(g Guide) bool { return g.Key == sectionGuideKey(price.ID) }); i < 0 ||
		!slices.Equal(guides[i].JITTools, []string{"search_products"}) || guides[i].Render(GuideTurn{}) != price.Text() {
		t.Fatalf("price guide = %+v", guides)
	}
	inline := onDemand
	inline.Selection.Agent.Options.InlineGuides = true
	if g := inline.ReplyGuide(tenantID, false, false); !has(g, price) || !has(g, tone) {
		t.Fatalf("inline agent lost a rule:\n%s", g)
	}
	// A turn signed with all the agent has reads what the unsigned plan says.
	onDemand.Selection.Agent.ID = "a"
	full := &engine.GroupPermissionContext{}
	onDemand.Sign(full)
	if got := onDemand.ForGrant(full).ReplyGuide(tenantID, false, false); got != g {
		t.Fatalf("a full grant changed the reply guide:\n%s", got)
	}
	// A guest turn cannot read guides: a rule for every agent stays inline.
	guest := onDemand.ForGrant(&engine.GroupPermissionContext{})
	if g := guest.ReplyGuide(tenantID, false, false); !has(g, price) || !has(g, tone) || strings.Contains(g, ToolReadAgentPlaybook) {
		t.Fatalf("guest reply guide:\n%s", g)
	}

	// An edit by an administrator wins over a stale mapping.
	edited := price
	edited.Value = "Không báo giá sỉ."
	if _, _, err := engine.SaveTaskPromptRule(ctx, tenantID, price.ID, edited); err != nil {
		t.Fatal(err)
	}
	if ok, err := engine.SetSectionRuleAITools(ctx, tenantID, price, []string{ToolLookupOrder}, "old"); ok || err != nil {
		t.Fatalf("a mapping of the old text was stored: %t %v", ok, err)
	}
	// Tools picked by hand drop the AI mapping.
	gated := edited
	gated.Tools, gated.AITools = []string{ToolLookupOrder}, []string{"search_products"}
	stored, _, err := engine.SaveTaskPromptRule(ctx, tenantID, price.ID, gated)
	if err != nil || stored.AITools != nil || stored.AIToolsFingerprint != "" {
		t.Fatalf("gated rule = %+v, %v", stored, err)
	}
	// A rule gated by hand is about tools a guest turn does not have.
	if g := guest.ReplyGuide(tenantID, false, false); has(g, stored) || !has(g, tone) {
		t.Fatalf("guest reply guide with a gated rule:\n%s", g)
	}
}
