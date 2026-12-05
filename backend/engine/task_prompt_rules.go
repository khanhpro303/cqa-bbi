package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const taskPromptRulePrefix = "ai-task-rule:"

// TaskPromptRuleCharacterLimit bounds the complete rule text added to one task.
const TaskPromptRuleCharacterLimit = 4000

var (
	ErrInvalidTaskPromptRule    = errors.New("invalid prompt rule")
	ErrTaskPromptRuleIneligible = errors.New("task does not accept prompt rules")
	ErrTaskPromptRuleTooLong    = errors.New("prompt rule is too long")
)

// TaskPromptRule adds tenant instructions when the named task is used.
// It follows that task's channel, tool and audience checks.
type TaskPromptRule struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	TaskKey string `json:"task_key"`
	Title   string `json:"title"`
	Value   string `json:"value"`
	// Missing fields on existing rules mean enabled and default order.
	Disabled bool `json:"disabled"`
	Position int  `json:"position"`
}

// AllowsCustomRules excludes literal messages, machine-readable outputs and
// instructions that a classifier uses. Required markers also drive runtime actions.
func (p TaskPrompt) AllowsCustomRules() bool {
	if p.Kind == TaskKindMessage || len(p.Required) != 0 {
		return false
	}
	switch p.Key {
	case PromptOrderApproval, PromptIntentClassifier, PromptAgentRouter, PromptGroupClassifier, PromptBusinessScope,
		PromptInventoryKeyword, PromptComplaintMatch, PromptProductCodeMatch, PromptAttributeMatch, PromptCRMGroupCustomerMatch,
		PromptInternalWork, PromptInternalWorkStream, PromptZaloHandoverContext, PromptPZInternbotCollection, PromptPZInternbotHandoverDraft, PromptPZInternbotWork,
		PromptChatMemorySummary, PromptChatMemoryProfile, PromptChatMemoryIssues, PromptCasualReply, PromptOpsReportDigest:
		return false
	}
	return true
}

func (r TaskPromptRule) characterCount() int {
	// Two line breaks before the title and one before the rule body.
	return 3 + utf8.RuneCountInString(r.Title) + utf8.RuneCountInString(r.Value)
}

func sortTaskPromptRules(rules []TaskPromptRule) {
	slices.SortStableFunc(rules, func(a, b TaskPromptRule) int {
		return cmp.Compare(a.Position, b.Position)
	})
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
	if !ok || setting.SettingKey != rule.settingKey() || strings.TrimSpace(rule.Value) == "" {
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

// SaveTaskPromptRule returns the saved rule and its previous state for auditing.
func SaveTaskPromptRule(ctx context.Context, tenantID, id string, rule TaskPromptRule) (TaskPromptRule, TaskPromptRule, error) {
	var previous TaskPromptRule
	prompt, ok := LookupTaskPrompt(rule.TaskKey)
	rule.Title = strings.TrimSpace(rule.Title)
	rule.Value = strings.TrimSpace(rule.Value)
	if tenantID == "" || !ok || rule.Title == "" || rule.Value == "" || utf8.RuneCountInString(rule.Title) > 120 || rule.Position < 0 {
		return TaskPromptRule{}, previous, ErrInvalidTaskPromptRule
	}
	if !prompt.AllowsCustomRules() {
		return TaskPromptRule{}, previous, ErrTaskPromptRuleIneligible
	}
	if rule.characterCount() > TaskPromptRuleCharacterLimit {
		return TaskPromptRule{}, previous, ErrTaskPromptRuleTooLong
	}

	if id == "" {
		rule.ID = uuid.NewString()
	} else {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return TaskPromptRule{}, previous, gorm.ErrRecordNotFound
		}
		id = parsed.String()
		rule.ID = id
	}
	rule.Group = prompt.Group
	value, err := json.Marshal(rule)
	if err != nil {
		return TaskPromptRule{}, previous, err
	}

	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTaskPromptRules(tx, tenantID); err != nil {
			return err
		}
		if id != "" {
			var err error
			previous, err = findTaskPromptRule(tx, tenantID, id)
			if err != nil {
				return err
			}
		}
		if !rule.Disabled {
			var settings []models.AppSetting
			if err := tx.Select("id", "setting_key", "value_plain").
				Where("tenant_id = ? AND setting_key LIKE ? ESCAPE '!' AND id <> ?", tenantID, taskPromptRulePattern(rule.TaskKey), rule.ID).
				Find(&settings).Error; err != nil {
				return err
			}
			total := rule.characterCount()
			for _, setting := range settings {
				if other, ok := readTaskPromptRule(setting); ok && other.TaskKey == rule.TaskKey && !other.Disabled {
					total += other.characterCount()
					if total > TaskPromptRuleCharacterLimit {
						return ErrTaskPromptRuleTooLong
					}
				}
			}
		}
		if id == "" {
			return tx.Create(&models.AppSetting{
				ID: rule.ID, TenantID: tenantID, SettingKey: rule.settingKey(), ValuePlain: string(value),
			}).Error
		}
		if previous == rule {
			return nil
		}
		if err := recordTaskPromptRuleRevision(tx, tenantID, previous); err != nil {
			return err
		}
		return taskPromptRuleRow(tx, tenantID, id).Updates(map[string]any{
			"setting_key": rule.settingKey(), "value_plain": string(value),
		}).Error
	})
	if err != nil {
		return TaskPromptRule{}, TaskPromptRule{}, err
	}
	return rule, previous, nil
}

// DeleteTaskPromptRule returns the removed rule for auditing.
func DeleteTaskPromptRule(ctx context.Context, tenantID, id string) (TaskPromptRule, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return TaskPromptRule{}, gorm.ErrRecordNotFound
	}
	var deleted TaskPromptRule
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTaskPromptRules(tx, tenantID); err != nil {
			return err
		}
		var err error
		deleted, err = findTaskPromptRule(tx, tenantID, parsed.String())
		if err != nil {
			return err
		}
		if err := recordTaskPromptRuleRevision(tx, tenantID, deleted); err != nil {
			return err
		}
		return taskPromptRuleRow(tx, tenantID, deleted.ID).Delete(&models.AppSetting{}).Error
	})
	return deleted, err
}

func lockTaskPromptRules(tx *gorm.DB, tenantID string) error {
	// Serialize tenant writes even when the target task has no rules yet.
	return tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", tenantID).Take(&models.Tenant{}).Error
}

func findTaskPromptRule(tx *gorm.DB, tenantID, id string) (TaskPromptRule, error) {
	var setting models.AppSetting
	if err := taskPromptRuleRow(tx, tenantID, id).Select("id", "setting_key", "value_plain").Take(&setting).Error; err != nil {
		return TaskPromptRule{}, err
	}
	rule, ok := readTaskPromptRule(setting)
	if !ok {
		return TaskPromptRule{}, ErrInvalidTaskPromptRule
	}
	return rule, nil
}

func taskPromptRuleRow(tx *gorm.DB, tenantID, id string) *gorm.DB {
	return tx.Model(&models.AppSetting{}).
		Where("tenant_id = ? AND id = ? AND setting_key LIKE ?", tenantID, id, taskPromptRulePrefix+"%")
}
