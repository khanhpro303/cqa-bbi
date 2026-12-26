package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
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
	// PersonalAgents and PersonalOpen: personal assistants one person may
	// keep, and tasks they may have open with them at once. PersonalBudgetUSD
	// caps the budget a person may set on one of those tasks.
	PersonalAgents    int     `json:"personal_agents"`
	PersonalOpen      int     `json:"personal_open"`
	PersonalBudgetUSD float64 `json:"personal_budget_usd"`
	// PersonalNoticesOff keeps bots from writing first to the people who give
	// their assistants work by chat (notices.go).
	PersonalNoticesOff bool `json:"personal_notices_off,omitempty"`
	// PersonalSchedules: schedules one person may keep for their assistants
	// (schedules.go); PersonalSchedulesOff stops them all.
	PersonalSchedules    int  `json:"personal_schedules"`
	PersonalSchedulesOff bool `json:"personal_schedules_off,omitempty"`
	// EmailRouteID is the email notification route approved emails go
	// through; empty: the first email route that can send.
	EmailRouteID string `json:"email_route_id,omitempty"`
}

// DefaultLimits are safe for a small team.
func DefaultLimits() Limits {
	return Limits{MaxDepth: 3, MaxChildren: 5, MaxTree: 20, MaxRuns: 12, RunToolCalls: 20, HumanWaitHours: 24, BudgetUSD: 2,
		PersonalAgents: 3, PersonalOpen: 2, PersonalBudgetUSD: 5, PersonalSchedules: 3}
}

// Upper bounds of what a tenant may set.
var maxLimits = Limits{MaxDepth: 5, MaxChildren: 20, MaxTree: 100, MaxRuns: 50, RunToolCalls: 60, HumanWaitHours: 24 * 14, BudgetUSD: agents.MaxTaskBudgetUSD,
	PersonalAgents: 20, PersonalOpen: 20, PersonalBudgetUSD: agents.MaxTaskBudgetUSD, PersonalSchedules: 20}

// ErrInvalidLimits rejects limits out of bounds.
var ErrInvalidLimits = errors.New("invalid agent task limits")

// Validate checks limits a person typed (0 = default).
func (l Limits) Validate() error {
	ints := [][2]int{{l.MaxDepth, maxLimits.MaxDepth}, {l.MaxChildren, maxLimits.MaxChildren}, {l.MaxTree, maxLimits.MaxTree},
		{l.MaxRuns, maxLimits.MaxRuns}, {l.RunToolCalls, maxLimits.RunToolCalls}, {l.HumanWaitHours, maxLimits.HumanWaitHours},
		{l.PersonalAgents, maxLimits.PersonalAgents}, {l.PersonalOpen, maxLimits.PersonalOpen}, {l.PersonalSchedules, maxLimits.PersonalSchedules}}
	for _, v := range ints {
		if v[0] < 0 || v[0] > v[1] {
			return ErrInvalidLimits
		}
	}
	if l.BudgetUSD < 0 || l.BudgetUSD > maxLimits.BudgetUSD || l.PersonalBudgetUSD < 0 || l.PersonalBudgetUSD > maxLimits.PersonalBudgetUSD {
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
	l.PersonalAgents = pick(l.PersonalAgents, d.PersonalAgents)
	l.PersonalOpen = pick(l.PersonalOpen, d.PersonalOpen)
	l.PersonalSchedules = pick(l.PersonalSchedules, d.PersonalSchedules)
	if l.PersonalBudgetUSD <= 0 {
		l.PersonalBudgetUSD = d.PersonalBudgetUSD
	}
	return l
}

// MaxBudget is the most a person may set on a task tree of ownerUserID's
// agents ("" = the company's).
func (l Limits) MaxBudget(ownerUserID string) float64 {
	if ownerUserID != "" {
		return l.PersonalBudgetUSD
	}
	return maxLimits.BudgetUSD
}

// TreeBudget is the budget of a new tree given to agent: what the person
// set, else the agent's own, else the tenant's default, within MaxBudget.
func (l Limits) TreeBudget(agent agents.Agent, asked float64) float64 {
	budget := asked
	if budget <= 0 {
		budget = agent.Options.TaskBudgetUSD
	}
	if budget <= 0 {
		budget = l.BudgetUSD
	}
	return min(budget, l.MaxBudget(agent.OwnerUserID))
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
