package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const taskPromptRulePrefix = "ai-task-rule:"

var (
	ErrInvalidTaskPromptRule = errors.New("invalid prompt rule")
	ErrTaskPromptRuleTooLong = errors.New("prompt rule is too long")
)

// TaskPromptRule adds tenant instructions when the named task is used.
// It follows that task's channel, tool and audience checks.
type TaskPromptRule struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	TaskKey string `json:"task_key"`
	Title   string `json:"title"`
	Value   string `json:"value"`
}

func (r TaskPromptRule) settingKey() string {
	return taskPromptRulePrefix + r.TaskKey + ":" + r.ID
}

func taskPromptRulePattern(taskKey string) string {
	// The catalog uses underscores in task keys. Match them literally in LIKE.
	return taskPromptRulePrefix + strings.ReplaceAll(taskKey, "_", "!_") + ":%"
}

func IsTaskPromptRuleSettingKey(key string) bool {
	return strings.HasPrefix(key, taskPromptRulePrefix)
}

func readTaskPromptRule(setting models.AppSetting) (TaskPromptRule, bool) {
	var rule TaskPromptRule
	if !IsTaskPromptRuleSettingKey(setting.SettingKey) || json.Unmarshal([]byte(setting.ValuePlain), &rule) != nil {
		return TaskPromptRule{}, false
	}
	rule.ID = setting.ID
	prompt, ok := LookupTaskPrompt(rule.TaskKey)
	if !ok || prompt.Kind == TaskKindMessage || setting.SettingKey != rule.settingKey() || strings.TrimSpace(rule.Value) == "" {
		return TaskPromptRule{}, false
	}
	rule.Group = prompt.Group
	return rule, true
}

func TaskPromptRules(ctx context.Context, tenantID string) ([]TaskPromptRule, error) {
	var settings []models.AppSetting
	if err := db.DB.WithContext(ctx).Select("id", "setting_key", "value_plain").
		Where("tenant_id = ? AND setting_key LIKE ?", tenantID, taskPromptRulePrefix+"%").
		Order("created_at, id").Find(&settings).Error; err != nil {
		return nil, err
	}
	rules := make([]TaskPromptRule, 0, len(settings))
	for _, setting := range settings {
		if rule, ok := readTaskPromptRule(setting); ok {
			rules = append(rules, rule)
		}
	}
	return rules, nil
}

func SaveTaskPromptRule(ctx context.Context, tenantID, id string, rule TaskPromptRule) (TaskPromptRule, error) {
	prompt, ok := LookupTaskPrompt(rule.TaskKey)
	rule.Title = strings.TrimSpace(rule.Title)
	rule.Value = strings.TrimSpace(rule.Value)
	if tenantID == "" || !ok || prompt.Kind == TaskKindMessage || rule.Title == "" || rule.Value == "" || utf8.RuneCountInString(rule.Title) > 120 {
		return TaskPromptRule{}, ErrInvalidTaskPromptRule
	}
	if len(rule.Value) > 20000 {
		return TaskPromptRule{}, ErrTaskPromptRuleTooLong
	}
	rule.ID = id
	if id == "" {
		rule.ID = uuid.NewString()
	} else {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return TaskPromptRule{}, gorm.ErrRecordNotFound
		}
		id = parsed.String()
		rule.ID = id
	}
	rule.Group = prompt.Group
	value, err := json.Marshal(rule)
	if err != nil {
		return TaskPromptRule{}, err
	}
	// MySQL TEXT is limited to 65,535 bytes, including JSON escapes.
	if len(value) > 65535 {
		return TaskPromptRule{}, ErrTaskPromptRuleTooLong
	}
	if id == "" {
		err := db.DB.WithContext(ctx).Create(&models.AppSetting{
			ID: rule.ID, TenantID: tenantID, SettingKey: rule.settingKey(), ValuePlain: string(value),
		}).Error
		return rule, err
	}
	query := taskPromptRuleRow(ctx, tenantID, id)
	result := query.Updates(map[string]any{"setting_key": rule.settingKey(), "value_plain": string(value)})
	if result.Error != nil {
		return TaskPromptRule{}, result.Error
	}
	if result.RowsAffected == 0 {
		// MySQL can report zero rows for a repeat of the same update.
		if err := taskPromptRuleRow(ctx, tenantID, id).Select("id").Take(&models.AppSetting{}).Error; err != nil {
			return TaskPromptRule{}, err
		}
	}
	return rule, nil
}

func DeleteTaskPromptRule(ctx context.Context, tenantID, id string) error {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return gorm.ErrRecordNotFound
	}
	result := taskPromptRuleRow(ctx, tenantID, parsed.String()).Delete(&models.AppSetting{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func taskPromptRuleRow(ctx context.Context, tenantID, id string) *gorm.DB {
	return db.DB.WithContext(ctx).Model(&models.AppSetting{}).
		Where("tenant_id = ? AND id = ? AND setting_key LIKE ?", tenantID, id, taskPromptRulePrefix+"%")
}
