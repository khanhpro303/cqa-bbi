package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func TestMySQLTaskPromptRuleLifecycle(t *testing.T) {
	database := journeyEngineTestDatabase(t)
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })
	tenantID, otherTenantID := uuid.NewString(), uuid.NewString()
	ctx := t.Context()
	prompt, _ := LookupTaskPrompt(PromptProductCodeMatch)
	override := models.AppSetting{
		ID: uuid.NewString(), TenantID: tenantID, SettingKey: prompt.SettingKey(), ValuePlain: "Hướng dẫn đã lưu",
	}
	if err := database.Create(&override).Error; err != nil {
		t.Fatal(err)
	}
	rule, err := SaveTaskPromptRule(ctx, tenantID, "", TaskPromptRule{
		TaskKey: PromptProductCodeMatch, Title: " Giữ mã gốc ", Value: " Giữ nguyên chuỗi {{keyword}} trong ví dụ. ",
	})
	if err != nil || rule.ID == "" || rule.Group != prompt.Group || rule.Title != "Giữ mã gốc" {
		t.Fatalf("save rule: %+v, %v", rule, err)
	}
	vars := map[string]string{"keyword": "MATCH_INPUT", "candidates": "FF818"}
	wantInstructions := override.ValuePlain + "\n\nQuy tắc bổ sung cho tác vụ:\n" + rule.Value
	if got, want := BuildTaskPrompt(tenantID, rule.TaskKey, vars), ComposeTaskPrompt(wantInstructions, prompt.Format, vars); got != want {
		t.Fatalf("composed prompt = %q; want %q", got, want)
	}
	if got := BuildTaskPrompt(otherTenantID, rule.TaskKey, vars); got != BuildTaskPrompt("", rule.TaskKey, vars) {
		t.Fatal("another tenant received the override or rule")
	}
	if got, err := TaskPromptRules(ctx, tenantID); err != nil || len(got) != 1 || got[0] != rule {
		t.Fatalf("list rules: %+v, %v", got, err)
	}
	if got, err := TaskPromptRules(ctx, otherTenantID); err != nil || len(got) != 0 {
		t.Fatalf("another tenant listed the rule: %+v, %v", got, err)
	}
	if _, err := SaveTaskPromptRule(ctx, otherTenantID, rule.ID, rule); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("another tenant updated the rule: %v", err)
	}
	if err := DeleteTaskPromptRule(ctx, otherTenantID, rule.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("another tenant deleted the rule: %v", err)
	}

	rule.TaskKey = PromptPZDirectTurn
	rule.Value = "Hỏi lại khi khách chưa chọn màu."
	updated, err := SaveTaskPromptRule(ctx, tenantID, strings.ToUpper(rule.ID), rule)
	if err != nil || updated.ID != rule.ID || updated.Group != "personal_zalo" {
		t.Fatalf("move rule: %+v, %v", updated, err)
	}
	if _, err := SaveTaskPromptRule(ctx, tenantID, updated.ID, updated); err != nil {
		t.Fatalf("save the same rule again: %v", err)
	}
	if got := TaskPromptInstructions(tenantID, PromptProductCodeMatch); got != override.ValuePlain {
		t.Fatalf("previous target still has the rule: %q", got)
	}
	if got := TaskPromptText(tenantID, updated.TaskKey); !strings.Contains(got, updated.Value) {
		t.Fatal("new target is missing the moved rule")
	}
	if err := DeleteTaskPromptRule(ctx, tenantID, updated.ID); err != nil {
		t.Fatal(err)
	}
	if got := TaskPromptText(tenantID, updated.TaskKey); got != TaskPromptText("", updated.TaskKey) {
		t.Fatal("deleted rule still reaches the target")
	}
}

func TestSaveTaskPromptRuleRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		rule TaskPromptRule
		err  error
	}{
		{TaskPromptRule{TaskKey: PromptAIFailureAlert, Title: "T", Value: "V"}, ErrInvalidTaskPromptRule},
		{TaskPromptRule{TaskKey: "unregistered", Title: "T", Value: "V"}, ErrInvalidTaskPromptRule},
		{TaskPromptRule{TaskKey: PromptProductCodeMatch, Title: " ", Value: "V"}, ErrInvalidTaskPromptRule},
		{TaskPromptRule{TaskKey: PromptProductCodeMatch, Title: "T", Value: strings.Repeat("x", 20001)}, ErrTaskPromptRuleTooLong},
		{TaskPromptRule{TaskKey: PromptProductCodeMatch, Title: "T", Value: strings.Repeat("\x01", 12000)}, ErrTaskPromptRuleTooLong},
	} {
		if _, err := SaveTaskPromptRule(t.Context(), "tenant", "", tc.rule); !errors.Is(err, tc.err) {
			t.Errorf("rule for %s: got %v, want %v", tc.rule.TaskKey, err, tc.err)
		}
	}
}
