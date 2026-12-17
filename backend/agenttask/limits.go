package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LimitsSettingKey is the app_settings key of a tenant's own limits.
const LimitsSettingKey = "agent_task_limits"

// Limits are the guardrails the server enforces on every tree of tasks,
// whatever the agents' prompts say. A field at 0 takes the default.
type Limits struct {
	// MaxDepth: how many levels of sub-tasks under the task a person gave.
	MaxDepth int `json:"max_depth"`
	// MaxChildren: sub-tasks one task may give.
	MaxChildren int `json:"max_children"`
	// MaxTree: tasks in one tree, the root included.
	MaxTree int `json:"max_tree"`
	// MaxRuns: times an agent may run on one task (each resume is a run).
	MaxRuns int `json:"max_runs"`
	// RunToolCalls: tool calls of one run.
	RunToolCalls int `json:"run_tool_calls"`
	// HumanWaitHours: how long a task waits for a person's answer.
	HumanWaitHours int `json:"human_wait_hours"`
	// BudgetUSD: default model cost cap of a tree.
	BudgetUSD float64 `json:"budget_usd"`
	// EmailRouteID is the email notification route approved emails go
	// through; empty: the first email route that can send.
	EmailRouteID string `json:"email_route_id,omitempty"`
}

// DefaultLimits are safe for a small team.
func DefaultLimits() Limits {
	return Limits{MaxDepth: 3, MaxChildren: 5, MaxTree: 20, MaxRuns: 12, RunToolCalls: 20, HumanWaitHours: 24, BudgetUSD: 2}
}

// Upper bounds of what a tenant may set.
var maxLimits = Limits{MaxDepth: 5, MaxChildren: 20, MaxTree: 100, MaxRuns: 50, RunToolCalls: 60, HumanWaitHours: 24 * 14, BudgetUSD: 100}

// ErrInvalidLimits rejects limits out of bounds.
var ErrInvalidLimits = errors.New("invalid agent task limits")

// Validate checks limits a person typed (0 = default).
func (l Limits) Validate() error {
	ints := [][2]int{{l.MaxDepth, maxLimits.MaxDepth}, {l.MaxChildren, maxLimits.MaxChildren}, {l.MaxTree, maxLimits.MaxTree},
		{l.MaxRuns, maxLimits.MaxRuns}, {l.RunToolCalls, maxLimits.RunToolCalls}, {l.HumanWaitHours, maxLimits.HumanWaitHours}}
	for _, v := range ints {
		if v[0] < 0 || v[0] > v[1] {
			return ErrInvalidLimits
		}
	}
	if l.BudgetUSD < 0 || l.BudgetUSD > maxLimits.BudgetUSD {
		return ErrInvalidLimits
	}
	return nil
}

// Normalize fills fields left at 0 from the defaults.
func (l Limits) Normalize() Limits {
	d := DefaultLimits()
	pick := func(v, fallback int) int {
		if v <= 0 {
			return fallback
		}
		return v
	}
	l.MaxDepth = pick(l.MaxDepth, d.MaxDepth)
	l.MaxChildren = pick(l.MaxChildren, d.MaxChildren)
	l.MaxTree = pick(l.MaxTree, d.MaxTree)
	l.MaxRuns = pick(l.MaxRuns, d.MaxRuns)
	l.RunToolCalls = pick(l.RunToolCalls, d.RunToolCalls)
	l.HumanWaitHours = pick(l.HumanWaitHours, d.HumanWaitHours)
	if l.BudgetUSD <= 0 {
		l.BudgetUSD = d.BudgetUSD
	}
	return l
}

// HumanWait is how long a task waits for a person.
func (l Limits) HumanWait() time.Duration { return time.Duration(l.HumanWaitHours) * time.Hour }

// LoadLimits returns the tenant's limits in force and whether it set its own.
func LoadLimits(ctx context.Context, db *gorm.DB, tenantID string) (Limits, bool, error) {
	var rows []models.AppSetting
	if err := db.WithContext(ctx).Select("value_plain").Where("tenant_id = ? AND setting_key = ?", tenantID, LimitsSettingKey).
		Limit(1).Find(&rows).Error; err != nil {
		return DefaultLimits(), false, err
	}
	if len(rows) == 1 {
		var own Limits
		if json.Unmarshal([]byte(rows[0].ValuePlain), &own) == nil && own.Validate() == nil {
			return own.Normalize(), true, nil
		}
	}
	return DefaultLimits(), false, nil
}

// SaveLimits stores a tenant's own limits; all zero returns to the defaults.
func SaveLimits(ctx context.Context, db *gorm.DB, tenantID string, l Limits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	db = db.WithContext(ctx)
	if l == (Limits{}) {
		return db.Where("tenant_id = ? AND setting_key = ?", tenantID, LimitsSettingKey).Delete(&models.AppSetting{}).Error
	}
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	now := time.Now()
	row := models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: LimitsSettingKey, ValuePlain: string(raw), CreatedAt: now, UpdatedAt: now}
	return db.Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{
		"value_plain": string(raw), "value_encrypted": nil, "updated_at": now,
	})}).Create(&row).Error
}
