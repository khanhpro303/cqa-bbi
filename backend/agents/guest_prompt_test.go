package agents

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// A Zalo OA guest reads the tenant's section rules a personal Zalo guest
// reads, except those of the personal Zalo section and those about tools a
// guest does not have. A rule for every agent stays, also when the AI mapped
// it to a tool, and so does a rule about searching documents: the guest
// cannot read it as a guide.
func TestGuestPromptSectionRules(t *testing.T) {
	rules := map[string]engine.TaskPromptRule{
		"everyone": {Group: "chatbot", Title: "Xưng hô", Value: "Luôn xưng em, gọi khách là anh/chị."},
		"mapped":   {Group: "chatbot", Title: "Hỏi kỳ", Value: "Hỏi rõ thời gian.", AITools: []string{"lookup_debt"}},
		"gated":    {Group: "chatbot", Title: "Tra công nợ", Value: "Nêu kỳ công nợ.", Tools: []string{"lookup_debt"}},
		"docs":     {Group: "chatbot", Title: "Tra tài liệu", Value: "Nêu tên tài liệu đã dùng.", Tools: []string{toolSearchKnowledge}},
		"personal": {Group: SectionPersonalZalo, Title: "Zalo cá nhân", Value: "Ký tên cuối tin."},
	}
	serveSectionRules(t, rules)
	has := func(prompt, name string) bool { return strings.Contains(prompt, rules[name].Text()) }
	for _, inline := range []bool{false, true} {
		plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "a", SystemPrompt: "Tư vấn.",
			Tools: []string{toolSearchKnowledge, "lookup_debt"}, Options: Options{InlineGuides: inline}}}}
		oa := plan.GuestPrompt("t", false)
		if !has(oa, "everyone") || !has(oa, "mapped") || !has(oa, "docs") || has(oa, "gated") || has(oa, "personal") {
			t.Errorf("OA guest (inline guides %t): %s", inline, oa)
		}
		personal := plan.GuestPrompt("t", true)
		if !has(personal, "everyone") || !has(personal, "mapped") || has(personal, "gated") || !has(personal, "personal") {
			t.Errorf("personal Zalo guest (inline guides %t): %s", inline, personal)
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
