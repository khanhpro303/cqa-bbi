package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// Section rules: saved under a section with an optional tool gate, added to
// the answering bot's reply guide only when the gate holds (and the
// personal Zalo section only on personal Zalo).
func TestSectionRulesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, _ := seedTenant(t, "", "")
	save := func(r engine.TaskPromptRule) engine.TaskPromptRule {
		t.Helper()
		saved, _, err := engine.SaveTaskPromptRule(ctx, tenantID, "", r)
		if err != nil {
			t.Fatalf("save %s: %v", r.Title, err)
		}
		return saved
	}
	sales := save(engine.TaskPromptRule{Group: "sales", Title: "Chốt lô nhanh", Value: "Ưu tiên chốt nguyên lô trong ngày.",
		Tools: []string{ToolSalesMissionOffer, " " + ToolSalesMissionOffer}})
	if !sales.IsSection() || len(sales.Tools) != 1 {
		t.Fatalf("saved section rule: %+v", sales)
	}
	everyone := save(engine.TaskPromptRule{Group: "chatbot", Title: "Xưng hô", Value: "Luôn xưng em, gọi khách là anh/chị.", Position: 1})
	pz := save(engine.TaskPromptRule{Group: SectionPersonalZalo, Title: "Zalo cá nhân", Value: "Ký tên Mia cuối tin."})
	off := save(engine.TaskPromptRule{Group: "chatbot", Title: "Đang tắt", Value: "Không được thấy.", Disabled: true})
	for _, bad := range []engine.TaskPromptRule{
		{Group: "reports", Title: "x", Value: "y"},
		{Group: "chatbot", Title: "x", Value: "y", Tools: []string{"no_such_tool"}},
	} {
		if _, _, err := engine.SaveTaskPromptRule(ctx, tenantID, "", bad); !errors.Is(err, engine.ErrTaskPromptRuleIneligible) {
			t.Fatalf("section rule %+v saved: %v", bad, err)
		}
	}
	if _, _, err := engine.SaveTaskPromptRule(ctx, tenantID, "", engine.TaskPromptRule{Group: "chatbot", Title: "Dài",
		Value: strings.Repeat("a", engine.TaskPromptRuleCharacterLimit)}); !errors.Is(err, engine.ErrTaskPromptRuleTooLong) {
		t.Fatalf("over budget: %v", err)
	}
	// A task rule keeps working next to section rules.
	task := save(engine.TaskPromptRule{TaskKey: engine.PromptOrderRequest, Title: "VIP", Value: "Ưu tiên khách VIP.", Tools: []string{"lookup_debt"}})
	if task.IsSection() || task.Group != "chatbot" || task.Tools != nil {
		t.Fatalf("task rule: %+v", task)
	}
	list, err := engine.TaskPromptRules(ctx, tenantID)
	if err != nil || len(list) != 5 {
		t.Fatalf("rules listed: %d %v", len(list), err)
	}

	has := func(guide string, r engine.TaskPromptRule) bool { return strings.Contains(guide, r.Text()) }
	inline := Options{InlineGuides: true}
	salesAgent := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Tools: []string{ToolSalesMissionOffer, ToolSalesMissionClose}, Options: inline}}}
	debtAgent := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Tools: []string{"lookup_debt"}, Options: inline}}}
	// On demand, a rule gated by the agent's tools is a guide the prompt
	// lists by title; a rule for every bot stays in the prompt.
	onDemand := salesAgent
	onDemand.Selection.Agent.Options = Options{}
	if g := onDemand.ReplyGuide(tenantID, false, false); has(g, sales) || !has(g, everyone) ||
		!strings.Contains(g, "- "+sectionGuideKey(sales.ID)+": "+sales.Title) {
		t.Fatalf("on-demand sales agent: %s", g)
	}
	// Building the prompt reads the section rules once, for the rules and
	// for the guide index.
	reads := 0
	const counter = "test:count_section_rules"
	if err := db.DB.Callback().Query().After("gorm:query").Register(counter, func(tx *gorm.DB) {
		if tx.Statement.Table == "app_settings" && strings.Contains(fmt.Sprint(tx.Statement.Vars...), "ai-task-rule:@") {
			reads++
		}
	}); err != nil {
		t.Fatal(err)
	}
	onDemand.ReplyGuide(tenantID, false, false)
	if err := db.DB.Callback().Query().Remove(counter); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatalf("section rules read %d times for one prompt", reads)
	}
	guides := onDemand.Guides(tenantID, false)
	if i := slices.IndexFunc(guides, func(g Guide) bool { return g.Key == sectionGuideKey(sales.ID) }); i < 0 ||
		guides[i].Render(GuideTurn{TenantID: tenantID}) != sales.Text() || !slices.Contains(guides[i].JITTools, ToolSalesMissionOffer) {
		t.Fatalf("section rule guide: %+v", guides)
	}
	oa := salesAgent.ReplyGuide(tenantID, false, false)
	if !has(oa, sales) || !has(oa, everyone) || has(oa, pz) || has(oa, off) || has(oa, task) {
		t.Fatalf("sales agent on OA: %s", oa)
	}
	if strings.Index(oa, sales.Text()) > strings.Index(oa, everyone.Text()) {
		t.Fatal("section rules out of order")
	}
	if g := salesAgent.ReplyGuide(tenantID, false, true); !has(g, pz) {
		t.Fatalf("personal Zalo section rule missing on personal Zalo: %s", g)
	}
	if g := debtAgent.ReplyGuide(tenantID, false, false); has(g, sales) || !has(g, everyone) {
		t.Fatalf("debt agent: %s", g)
	}
	if g := (Plan{Mode: ModeSilent}).ReplyGuide(tenantID, false, false); g != "" {
		t.Fatalf("a turn without an agent got rules: %s", g)
	}
	// The task rule still rides on its task.
	if text := engine.TaskPromptText(tenantID, engine.PromptOrderRequest); !strings.Contains(text, task.Text()) {
		t.Fatalf("task rule lost: %s", text)
	}
	if _, err := engine.DeleteTaskPromptRule(ctx, tenantID, sales.ID); err != nil {
		t.Fatal(err)
	}
	if g := salesAgent.ReplyGuide(tenantID, false, false); has(g, sales) {
		t.Fatal("deleted section rule still added")
	}
}
