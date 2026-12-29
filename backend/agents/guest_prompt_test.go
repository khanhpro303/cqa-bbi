package agents

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// guestGrant is plan signed for an unverified guest: documents only, plus the
// tools of keep.
func guestGrant(plan Plan, personalZalo bool, keep ...string) *engine.GroupPermissionContext {
	g := &engine.GroupPermissionContext{TenantID: "t", PersonalZalo: personalZalo}
	plan.Sign(g)
	g.RestrictToKnowledge()
	g.AgentTools = append(g.AgentTools, keep...)
	return g
}

// Guests read the same section rules on Zalo OA and on personal Zalo, which
// adds only its own section: the rules for every agent, also when the AI
// mapped them to a tool, and the rules about a tool the turn was signed with,
// in the prompt since a guest reads no guides. A rule about any other tool of
// the agent stays out.
func TestGuestPromptSectionRules(t *testing.T) {
	rules := map[string]engine.TaskPromptRule{
		"everyone": {Group: "chatbot", Title: "Xưng hô", Value: "Luôn xưng em, gọi khách là anh/chị."},
		"mapped":   {Group: "chatbot", Title: "Hỏi kỳ", Value: "Hỏi rõ thời gian.", AITools: []string{"lookup_debt"}},
		"gated":    {Group: "chatbot", Title: "Tra công nợ", Value: "Nêu kỳ công nợ.", Tools: []string{"lookup_debt"}},
		"docs":     {Group: "chatbot", Title: "Tra tài liệu", Value: "Nêu tên tài liệu đã dùng.", Tools: []string{toolSearchKnowledge}},
		"case":     {Group: "complaints", Title: "Khiếu nại", Value: "Xin ảnh lỗi trước.", Tools: []string{ToolComplaintRecord}},
		"personal": {Group: SectionPersonalZalo, Title: "Zalo cá nhân", Value: "Ký tên cuối tin."},
	}
	serveSectionRules(t, rules)
	for _, inline := range []bool{false, true} {
		plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", SystemPrompt: "Tư vấn.",
			Tools: []string{toolSearchKnowledge, "lookup_debt", ToolComplaintRecord}, Options: Options{InlineGuides: inline}}}}
		for _, tc := range []struct {
			name  string
			grant *engine.GroupPermissionContext
			want  []string
		}{
			{"OA guest", guestGrant(plan, false), []string{"docs", "everyone", "mapped"}},
			{"personal Zalo guest", guestGrant(plan, true), []string{"docs", "everyone", "mapped", "personal"}},
			{"personal Zalo guest who may complain", guestGrant(plan, true, ToolComplaintRecord), []string{"case", "docs", "everyone", "mapped", "personal"}},
		} {
			prompt := plan.GuestTurn(tc.grant, false).Prompt
			var got []string
			for name, rule := range rules {
				if strings.Contains(prompt, rule.Text()) {
					got = append(got, name)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s (inline guides %t) reads rules %v, want %v", tc.name, inline, got, tc.want)
			}
		}
	}
}

// The setup of a guest turn is what the turn reads: the guest rules, the line
// that leads the agent's part, and the shared rules. It names no tool or guide
// the guest does not have.
func TestGuestTurnRecordsWhatItReads(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		tools                    []string
		complaints, personalZalo bool
		first, last              []string
	}{
		{"documents", []string{toolSearchKnowledge, "lookup_debt"}, false, false,
			[]string{engine.PromptGuestKnowledge}, []string{engine.PromptKnowledgeImages, "b2b_promotion_fallback"}},
		{"documents and products", []string{toolSearchKnowledge, "search_products"}, false, false,
			[]string{engine.PromptGuestKnowledge, engine.PromptProductAdvice}, []string{engine.PromptKnowledgeImages, "b2b_promotion_fallback"}},
		{"documents and complaints", []string{toolSearchKnowledge, ToolComplaintRecord}, true, true,
			[]string{engine.PromptGuestKnowledge, engine.PromptPZGuestComplaint}, []string{engine.PromptPZKnowledgeImages, "b2b_promotion_fallback"}},
		{"complaints only", []string{ToolComplaintRecord}, true, true, []string{"guest_complaint_only", engine.PromptPZGuestComplaint}, nil},
	} {
		plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", SystemPrompt: "Tư vấn.", Tools: tc.tools,
			Options: Options{Playbooks: map[string]Playbook{"doi-tra": {Description: "Đổi trả", Content: "Nội dung cẩm nang."}}}}}}
		grant := guestGrant(plan, tc.personalZalo)
		if grant.Complaints = tc.complaints; tc.complaints {
			grant.AgentTools = append(grant.AgentTools, ToolComplaintRecord)
		}
		turn := plan.GuestTurn(grant, false)
		setup := turn.Setup
		setup.SignedTools = grant.AgentTools

		read := strings.Join([]string{turn.Rules.Prompt, turn.Prompt, turn.Rules.Complaint, turn.Rules.Images}, "\n")
		if turn.Rules.Knowledge {
			read += "\n" + engine.GuestPromotionGuide("") // as the engine adds it
		}
		var keys []string
		for _, part := range setup.Parts() {
			keys = append(keys, part.Key)
			if part.Text == "" || !strings.Contains(read, part.Text) {
				t.Errorf("%s: the turn does not read the recorded %s", tc.name, part.Key)
			}
			read = strings.Replace(read, part.Text, "", 1)
		}
		if left := strings.TrimSpace(read); left != "" {
			t.Errorf("%s: the turn reads what is not recorded: %q", tc.name, left)
		}
		want := slices.Concat([]string{"agent"}, tc.first, []string{engine.PromptPZGuestChannelLead, engine.PromptZaloFollowUp, engine.PromptZaloClosingEnding}, tc.last)
		if !setup.Guest || !slices.Equal(keys, want) {
			t.Errorf("%s: guest %t, parts %v, want %v", tc.name, setup.Guest, keys, want)
		}
		if tools := setup.Tools(); len(tools) != len(grant.AgentTools) || slices.Contains(tools, "lookup_debt") || slices.Contains(tools, "search_products") {
			t.Errorf("%s: tools = %v, signed %v", tc.name, tools, grant.AgentTools)
		}
	}
}

// serveSectionRules answers the settings query with rules, without a database.
func serveSectionRules(t *testing.T, rules map[string]engine.TaskPromptRule) {
	t.Helper()
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	var settings []models.AppSetting
	for id, rule := range rules {
		value, err := json.Marshal(rule)
		if err != nil {
			t.Fatal(err)
		}
		settings = append(settings, models.AppSetting{ID: id, TenantID: "t", SettingKey: "ai-task-rule:@" + rule.Group + ":" + id, ValuePlain: string(value)})
	}
	if err := database.Callback().Query().After("gorm:query").Register("test:section-rules", func(tx *gorm.DB) {
		if rows, ok := tx.Statement.Dest.(*[]models.AppSetting); ok {
			*rows = append([]models.AppSetting(nil), settings...)
		}
	}); err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previous
		if pool, err := database.DB(); err == nil {
			_ = pool.Close()
		}
	})
}
