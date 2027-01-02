package engine

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func createTaskPromptRuleTenant(t *testing.T, database *gorm.DB) string {
	t.Helper()
	if err := database.AutoMigrate(&models.TaskPromptRuleRevision{}); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if err := database.Create(&models.Tenant{ID: id, Name: "Prompt rule fixture", Slug: id, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		database.Where("tenant_id = ?", id).Delete(&models.AppSetting{})
		database.Where("id = ?", id).Delete(&models.Tenant{})
	})
	return id
}

func TestMySQLTaskPromptRuleLifecycle(t *testing.T) {
	database := journeyEngineTestDatabase(t)
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })
	tenantID := createTaskPromptRuleTenant(t, database)
	otherTenantID := createTaskPromptRuleTenant(t, database)
	ctx := t.Context()
	prompt, _ := LookupTaskPrompt(PromptPZDirectTurn)
	override := models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: prompt.SettingKey(), ValuePlain: "Hướng dẫn đã lưu"}
	if err := database.Create(&override).Error; err != nil {
		t.Fatal(err)
	}
	rule, previous, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{
		TaskKey: prompt.Key, Title: " Khách ưu tiên ", Value: " Hỏi lại khi khách chưa chọn màu. ", Position: 20,
	})
	if err != nil || !previous.Same(TaskPromptRule{}) || rule.ID == "" || rule.Group != prompt.Group || rule.Title != "Khách ưu tiên" {
		t.Fatalf("save rule: saved=%+v previous=%+v err=%v", rule, previous, err)
	}
	wantInstructions := override.ValuePlain + "\n\n" + rule.Title + "\n" + rule.Value
	if got, want := BuildTaskPrompt(tenantID, rule.TaskKey, nil), ComposeTaskPrompt(wantInstructions, prompt.Format, nil); got != want {
		t.Fatalf("composed prompt = %q; want %q", got, want)
	}
	if got := BuildTaskPrompt(otherTenantID, rule.TaskKey, nil); got != BuildTaskPrompt("", rule.TaskKey, nil) {
		t.Fatal("another tenant received the override or rule")
	}
	if got, err := TaskPromptRules(ctx, tenantID); err != nil || len(got) != 1 || !got[0].Same(rule) {
		t.Fatalf("list rules: %+v, %v", got, err)
	}
	if got, err := TaskPromptRules(ctx, otherTenantID); err != nil || len(got) != 0 {
		t.Fatalf("another tenant listed the rule: %+v, %v", got, err)
	}
	if _, _, err := SaveTaskPromptRule(ctx, otherTenantID, rule.ID, rule); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("another tenant updated the rule: %v", err)
	}
	if _, err := DeleteTaskPromptRule(ctx, otherTenantID, rule.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("another tenant deleted the rule: %v", err)
	}

	rule.Value = "Không chào lại ở câu trả lời nối tiếp."
	rule.Position = 10
	updated, old, err := SaveTaskPromptRule(ctx, tenantID, strings.ToUpper(rule.ID), rule)
	if err != nil || !old.Same(ruleWithValue(rule, "Hỏi lại khi khách chưa chọn màu.", 20)) || updated.ID != rule.ID || updated.Position != 10 {
		t.Fatalf("update rule: saved=%+v previous=%+v err=%v", updated, old, err)
	}
	if _, old, err := SaveTaskPromptRule(ctx, tenantID, updated.ID, updated); err != nil || !old.Same(updated) {
		t.Fatalf("save same rule: previous=%+v err=%v", old, err)
	}
	deleted, err := DeleteTaskPromptRule(ctx, tenantID, updated.ID)
	if err != nil || !deleted.Same(updated) {
		t.Fatalf("delete rule: deleted=%+v err=%v", deleted, err)
	}
	if got := TaskPromptText(tenantID, updated.TaskKey); got != override.ValuePlain {
		t.Fatalf("deleted rule still reaches target: %q", got)
	}
	revisions, err := TaskPromptRuleRevisions(ctx, tenantID, updated.ID)
	if err != nil || len(revisions) != 2 || !revisions[0].Rule.Same(updated) || !revisions[1].Rule.Same(old) {
		t.Fatalf("revisions after update/delete: %+v, %v", revisions, err)
	}
	if revisions[0].ID == "" || revisions[0].CreatedAt.IsZero() {
		t.Fatalf("revision identity is incomplete: %+v", revisions[0])
	}
	if other, err := TaskPromptRuleRevisions(ctx, otherTenantID, updated.ID); err != nil || len(other) != 0 {
		t.Fatalf("other tenant revisions: %+v, %v", other, err)
	}
}

func ruleWithValue(rule TaskPromptRule, value string, position int) TaskPromptRule {
	rule.Value = value
	rule.Position = position
	return rule
}

func TestMySQLTaskPromptRulesOrderAndLegacyDefaults(t *testing.T) {
	database := journeyEngineTestDatabase(t)
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })
	tenantID := createTaskPromptRuleTenant(t, database)
	ctx := t.Context()
	task := PromptPZDirectTurn

	first, _, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{TaskKey: task, Title: "First tie", Value: "A", Position: 10})
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{TaskKey: task, Title: "Second tie", Value: "B", Position: 10})
	if err != nil {
		t.Fatal(err)
	}
	before, _, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{TaskKey: task, Title: "Before", Value: "C", Position: 5})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for id, createdAt := range map[string]time.Time{
		first.ID: now.Add(-3 * time.Minute), second.ID: now.Add(-2 * time.Minute), before.ID: now.Add(-time.Minute),
	} {
		if err := database.Model(&models.AppSetting{}).Where("id = ?", id).Update("created_at", createdAt).Error; err != nil {
			t.Fatal(err)
		}
	}
	legacyID := uuid.NewString()
	legacy := "{\"task_key\":\"" + task + "\",\"title\":\"Legacy\",\"value\":\"D\"}"
	if err := database.Create(&models.AppSetting{ID: legacyID, TenantID: tenantID, SettingKey: taskPromptRulePrefix + task + ":" + legacyID, ValuePlain: legacy}).Error; err != nil {
		t.Fatal(err)
	}
	rules, err := TaskPromptRules(ctx, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 4 || rules[0].ID != first.ID || rules[1].ID != second.ID || rules[2].ID != before.ID || rules[3].ID != legacyID {
		t.Fatalf("rule catalog did not preserve creation order: %+v", rules)
	}
	if rules[3].Disabled || rules[3].Position != 0 {
		t.Fatalf("legacy defaults changed: %+v", rules[3])
	}
	want := TaskPromptInstructions("", task) + "\n\nLegacy\nD\n\nBefore\nC\n\nFirst tie\nA\n\nSecond tie\nB"
	if got := TaskPromptInstructions(tenantID, task); got != want {
		t.Fatalf("runtime rule ordering = %q; want %q", got, want)
	}
}

func TestSaveTaskPromptRuleEnforcesUnicodeBudgetAndDisabledState(t *testing.T) {
	database := journeyEngineTestDatabase(t)
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })
	tenantID := createTaskPromptRuleTenant(t, database)
	ctx := t.Context()
	task := PromptPZDirectTurn
	active, _, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{
		TaskKey: task, Title: "T", Value: strings.Repeat("🙂", TaskPromptRuleCharacterLimit-4),
	})
	if err != nil {
		t.Fatalf("exact Unicode limit rejected: %v", err)
	}
	if _, _, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{TaskKey: task, Title: "T", Value: "V"}); !errors.Is(err, ErrTaskPromptRuleTooLong) {
		t.Fatalf("aggregate over limit: got %v", err)
	}
	disabled, _, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{
		TaskKey: task, Title: "T", Value: strings.Repeat("á", TaskPromptRuleCharacterLimit-4), Disabled: true,
	})
	if err != nil {
		t.Fatalf("disabled rule counted in aggregate: %v", err)
	}
	if got := TaskPromptInstructions(tenantID, task); strings.Contains(got, disabled.Value) || !strings.Contains(got, active.Value) {
		t.Fatal("disabled rule reached runtime or active rule disappeared")
	}
	if _, _, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{
		TaskKey: task, Title: "T", Value: strings.Repeat("á", TaskPromptRuleCharacterLimit-3), Disabled: true,
	}); !errors.Is(err, ErrTaskPromptRuleTooLong) {
		t.Fatalf("disabled single-rule budget bypassed: got %v", err)
	}
}

func TestSaveTaskPromptRuleSerializesConcurrentBudgetChecks(t *testing.T) {
	database := journeyEngineTestDatabase(t)
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })
	tenantID := createTaskPromptRuleTenant(t, database)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, title := range []string{"A", "B"} {
		go func() {
			<-start
			_, _, err := SaveTaskPromptRule(t.Context(), tenantID, "", TaskPromptRule{
				TaskKey: PromptPZDirectTurn, Title: title, Value: strings.Repeat("x", 2500),
			})
			results <- err
		}()
	}
	close(start)
	var saved, rejected int
	for range 2 {
		switch err := <-results; {
		case err == nil:
			saved++
		case errors.Is(err, ErrTaskPromptRuleTooLong):
			rejected++
		default:
			t.Fatalf("unexpected concurrent save error: %v", err)
		}
	}
	if saved != 1 || rejected != 1 {
		t.Fatalf("saved=%d rejected=%d", saved, rejected)
	}
	rules, err := TaskPromptRules(t.Context(), tenantID)
	if err != nil || len(rules) != 1 {
		t.Fatalf("persisted concurrent rules: %+v, %v", rules, err)
	}
}

func TestSaveTaskPromptRuleRejectsMachineReadTasksAndInvalidInput(t *testing.T) {
	for _, key := range []string{PromptOrderApproval, PromptIntentClassifier, PromptStaffSenderIntent, PromptAgentRouter, PromptProductCodeMatch, PromptMyAssistantsIntent, PromptSecondBrainIntent, PromptStaffDriveIntent, PromptStaffLawIntent} {
		t.Run(key, func(t *testing.T) {
			if _, _, err := SaveTaskPromptRule(t.Context(), "tenant", "", TaskPromptRule{TaskKey: key, Title: "T", Value: "V"}); !errors.Is(err, ErrTaskPromptRuleIneligible) {
				t.Fatalf("got %v, want ErrTaskPromptRuleIneligible", err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		rule TaskPromptRule
		err  error
	}{
		{"message", TaskPromptRule{TaskKey: PromptAIFailureAlert, Title: "T", Value: "V"}, ErrTaskPromptRuleIneligible},
		{"unknown", TaskPromptRule{TaskKey: "unregistered", Title: "T", Value: "V"}, ErrInvalidTaskPromptRule},
		{"blank title", TaskPromptRule{TaskKey: PromptPZDirectTurn, Title: " ", Value: "V"}, ErrInvalidTaskPromptRule},
		{"negative position", TaskPromptRule{TaskKey: PromptPZDirectTurn, Title: "T", Value: "V", Position: -1}, ErrInvalidTaskPromptRule},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := SaveTaskPromptRule(t.Context(), "tenant", "", tc.rule); !errors.Is(err, tc.err) {
				t.Fatalf("got %v, want %v", err, tc.err)
			}
		})
	}
}
