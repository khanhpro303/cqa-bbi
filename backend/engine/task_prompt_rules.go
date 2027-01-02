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
//
// A rule without TaskKey is a section rule: it stands on its own under the
// section (Group) and is added to the answering bot's prompt on every chat
// turn (agents.Plan.ReplyGuide), or only when the agent has one of Tools.
type TaskPromptRule struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	TaskKey string `json:"task_key"`
	Title   string `json:"title"`
	Value   string `json:"value"`
	// Missing fields on existing rules mean enabled and default order.
	Disabled bool `json:"disabled"`
	Position int  `json:"position"`
	// Tools (section rules only): the rule is added when the answering
	// agent has any of them; none = every agent.
	Tools []string `json:"tools,omitempty"`
	// AITools (section rules without Tools only): the tools the tenant's AI
	// found the rule is about (agents.PrepareSectionRuleTools). They never
	// gate the rule; an agent reading its guides on demand gets the rule as
	// a guide delivered with the first result of one of them.
	// AIToolsFingerprint names what the mapping read, so it is redone when
	// the rule or the tools change. The server sets both, never the client.
	AITools            []string `json:"ai_tools,omitempty"`
	AIToolsFingerprint string   `json:"ai_tools_fingerprint,omitempty"`
}

// SectionRuleValidator reports whether a section rule may live in group
// and be gated by tools. The agents package sets it (it knows the sections
// that hold bot rules and the tool catalog); without it no section rule is
// accepted.
var SectionRuleValidator func(group string, tools []string) bool

// IsSection reports whether the rule is a section rule (no target task).
func (r TaskPromptRule) IsSection() bool { return r.TaskKey == "" }

// Same reports whether two rules hold the same saved values.
func (r TaskPromptRule) Same(o TaskPromptRule) bool {
	return r.ID == o.ID && r.Group == o.Group && r.TaskKey == o.TaskKey && r.Title == o.Title && r.Value == o.Value &&
		r.Disabled == o.Disabled && r.Position == o.Position && slices.Equal(r.Tools, o.Tools) &&
		slices.Equal(r.AITools, o.AITools) && r.AIToolsFingerprint == o.AIToolsFingerprint
}

func normalizeRuleTools(tools []string) []string {
	var out []string
	for _, t := range tools {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}

// AllowsCustomRules excludes literal messages, tool texts (edited as a whole),
// machine-readable outputs and
// instructions that a classifier uses. Required markers also drive runtime actions.
func (p TaskPrompt) AllowsCustomRules() bool {
	if p.Kind != "" || len(p.Required) != 0 {
		return false
	}
	switch p.Key {
	case PromptOrderApproval, PromptIntentClassifier, PromptStaffSenderIntent, PromptAgentRouter, PromptAgentGuideToolMapper, PromptGroupClassifier, PromptBusinessScope, PromptMyAssistantsIntent, PromptSecondBrainIntent, PromptStaffDriveIntent, PromptStaffLawIntent,
		PromptInventoryKeyword, PromptComplaintMatch, PromptProductCodeMatch, PromptAttributeMatch, PromptCRMGroupCustomerMatch,
		PromptInternalWork, PromptInternalWorkStream, PromptZaloHandoverContext, PromptPZInternbotCollection, PromptPZInternbotHandoverDraft, PromptPZInternbotWork,
		PromptChatMemorySummary, PromptChatMemoryProfile, PromptChatMemoryIssues, PromptCasualReply, PromptOpsReportDigest, PromptAgentMemoryGuard, PromptAgentRunReview, PromptWorkSuggestions, PromptWorkSuggestionMatch:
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

// sectionRuleMark starts the key part of a section rule's setting key; no
// task key starts with it, so task and section rules never share a pattern.
const sectionRuleMark = "@"

func (r TaskPromptRule) settingKey() string {
	if r.IsSection() {
		return taskPromptRulePrefix + sectionRuleMark + r.Group + ":" + r.ID
	}
	return taskPromptRulePrefix + r.TaskKey + ":" + r.ID
}

// pattern matches the setting keys of the rules that share r's budget: the
// task's rules, or the section's rules.
func (r TaskPromptRule) pattern() string {
	if r.IsSection() {
		return taskPromptRulePrefix + sectionRuleMark + strings.ReplaceAll(r.Group, "_", "!_") + ":%"
	}
	return taskPromptRulePattern(r.TaskKey)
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
	if rule.IsSection() {
		rule.Tools, rule.AITools = normalizeRuleTools(rule.Tools), normalizeRuleTools(rule.AITools)
		if len(rule.Tools) > 0 {
			rule.AITools, rule.AIToolsFingerprint = nil, ""
		}
		if rule.Group == "" || setting.SettingKey != rule.settingKey() || strings.TrimSpace(rule.Value) == "" {
			return TaskPromptRule{}, false
		}
		return rule, true
	}
	prompt, ok := LookupTaskPrompt(rule.TaskKey)
	if !ok || setting.SettingKey != rule.settingKey() || strings.TrimSpace(rule.Value) == "" {
		return TaskPromptRule{}, false
	}
	rule.Group, rule.Tools, rule.AITools, rule.AIToolsFingerprint = prompt.Group, nil, nil, ""
	return rule, true
}

// SectionRules returns the tenant's enabled section rules in their order.
// A rule saved before the limits were introduced that would push its
// section over TaskPromptRuleCharacterLimit is left out, as for task rules.
func SectionRules(ctx context.Context, tenantID string) ([]TaskPromptRule, error) {
	if tenantID == "" || db.DB == nil {
		return nil, nil
	}
	var settings []models.AppSetting
	if err := db.DB.WithContext(ctx).Select("id", "setting_key", "value_plain").
		Where("tenant_id = ? AND setting_key LIKE ?", tenantID, taskPromptRulePrefix+sectionRuleMark+"%").
		Order("created_at, id").Find(&settings).Error; err != nil {
		return nil, err
	}
	var rules []TaskPromptRule
	for _, setting := range settings {
		if rule, ok := readTaskPromptRule(setting); ok && rule.IsSection() && !rule.Disabled {
			rules = append(rules, rule)
		}
	}
	sortTaskPromptRules(rules)
	remaining := map[string]int{}
	kept := rules[:0]
	for _, rule := range rules {
		left, seen := remaining[rule.Group]
		if !seen {
			left = TaskPromptRuleCharacterLimit
		}
		if size := rule.characterCount(); size <= left {
			remaining[rule.Group] = left - size
			kept = append(kept, rule)
		} else {
			remaining[rule.Group] = left
		}
	}
	return kept, nil
}

// Text is the rule as it is added to a prompt: title, then the rule.
func (r TaskPromptRule) Text() string {
	return r.Title + "\n" + r.Value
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
	rule.TaskKey = strings.TrimSpace(rule.TaskKey)
	rule.Title = strings.TrimSpace(rule.Title)
	rule.Value = strings.TrimSpace(rule.Value)
	if tenantID == "" || rule.Title == "" || rule.Value == "" || utf8.RuneCountInString(rule.Title) > 120 || rule.Position < 0 {
		return TaskPromptRule{}, previous, ErrInvalidTaskPromptRule
	}
	if rule.IsSection() {
		rule.Group, rule.Tools, rule.AITools = strings.TrimSpace(rule.Group), normalizeRuleTools(rule.Tools), normalizeRuleTools(rule.AITools)
		if len(rule.Tools) > 0 {
			rule.AITools, rule.AIToolsFingerprint = nil, ""
		}
		if rule.Group == "" || SectionRuleValidator == nil || !SectionRuleValidator(rule.Group, rule.Tools) ||
			!SectionRuleValidator(rule.Group, rule.AITools) {
			return TaskPromptRule{}, previous, ErrTaskPromptRuleIneligible
		}
	} else {
		prompt, ok := LookupTaskPrompt(rule.TaskKey)
		if !ok {
			return TaskPromptRule{}, previous, ErrInvalidTaskPromptRule
		}
		if !prompt.AllowsCustomRules() {
			return TaskPromptRule{}, previous, ErrTaskPromptRuleIneligible
		}
		rule.Group, rule.Tools, rule.AITools, rule.AIToolsFingerprint = prompt.Group, nil, nil, ""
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
				Where("tenant_id = ? AND setting_key LIKE ? ESCAPE '!' AND id <> ?", tenantID, rule.pattern(), rule.ID).
				Find(&settings).Error; err != nil {
				return err
			}
			total := rule.characterCount()
			for _, setting := range settings {
				if other, ok := readTaskPromptRule(setting); ok && other.TaskKey == rule.TaskKey && other.Group == rule.Group && !other.Disabled {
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
		if previous.Same(rule) {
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

// FindTaskPromptRule returns one of the tenant's rules.
func FindTaskPromptRule(ctx context.Context, tenantID, id string) (TaskPromptRule, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || db.DB == nil {
		return TaskPromptRule{}, gorm.ErrRecordNotFound
	}
	return findTaskPromptRule(db.DB.WithContext(ctx), tenantID, parsed.String())
}

// SetSectionRuleAITools stores the AI tool mapping of a section rule without
// a revision: it is the system's reading of the rule, not an edit. It
// changes nothing, and reports false, when the rule was edited since basis
// was read (title, text or tools differ) or now has tools of its own.
func SetSectionRuleAITools(ctx context.Context, tenantID string, basis TaskPromptRule, tools []string, fingerprint string) (bool, error) {
	if db.DB == nil || !basis.IsSection() {
		return false, nil
	}
	tools = normalizeRuleTools(tools)
	if SectionRuleValidator == nil || !SectionRuleValidator(basis.Group, tools) {
		return false, ErrTaskPromptRuleIneligible
	}
	changed := false
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTaskPromptRules(tx, tenantID); err != nil {
			return err
		}
		current, err := findTaskPromptRule(tx, tenantID, basis.ID)
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, ErrInvalidTaskPromptRule) {
			return nil
		}
		if err != nil {
			return err
		}
		if !current.IsSection() || current.Group != basis.Group || current.Title != basis.Title || current.Value != basis.Value ||
			len(current.Tools) > 0 || len(basis.Tools) > 0 {
			return nil
		}
		if slices.Equal(current.AITools, tools) && current.AIToolsFingerprint == fingerprint {
			return nil
		}
		current.AITools, current.AIToolsFingerprint = tools, fingerprint
		value, err := json.Marshal(current)
		if err != nil {
			return err
		}
		changed = true
		return taskPromptRuleRow(tx, tenantID, current.ID).Update("value_plain", string(value)).Error
	})
	if err != nil {
		return false, err
	}
	return changed, nil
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
