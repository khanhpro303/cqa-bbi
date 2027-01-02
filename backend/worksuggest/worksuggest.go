// Package worksuggest has the company's own AI look through the app on a
// schedule and say what would save its people work ("Đề xuất hôm nay"). It
// writes suggestions and nothing else: to do one, a person presses it and
// confirms what the in-app chat prepares.
//
// There is one AI and no reader per page. It looks for somebody, the managers
// together or one member, with the tools that answer them in the in-app chat
// and no more than they may see (Explore), so a page that chat learns to read is
// one this AI reads too. The internal Zalo groups the company chose are the one
// thing that is brought to it, so that no message of theirs is left out.
package worksuggest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	// JobType is the kind of the job that looks, one per company.
	JobType = "work_suggestions"
	// DefaultCron looks once, before work.
	DefaultCron = "0 7 * * *"

	settingsKey = "work_suggestions_settings"
	// The budget of a day unless the company sets its own, in USD.
	defaultBudget = 1.0
	maxBudget     = 50.0
)

// Settings are what the company chose besides the groups and the schedule.
type Settings struct {
	// BudgetUSD is the most the looks of one day may cost.
	BudgetUSD float64 `json:"budget_usd"`
	// App lets the AI look through the app, and not only read the chosen groups.
	// A company that set this up when it was about groups alone has it off until
	// it says so.
	App bool `json:"app"`
}

// LoadSettings reads them, or the defaults.
func LoadSettings(ctx context.Context, conn *gorm.DB, tenantID string) (Settings, error) {
	settings := Settings{BudgetUSD: defaultBudget, App: true}
	var rows []models.AppSetting
	if err := conn.WithContext(ctx).Select("value_plain").Where("tenant_id = ? AND setting_key = ?", tenantID, settingsKey).Limit(1).Find(&rows).Error; err != nil {
		return settings, err
	}
	if len(rows) == 1 {
		settings.App = false
		_ = json.Unmarshal([]byte(rows[0].ValuePlain), &settings)
	}
	if settings.BudgetUSD <= 0 || settings.BudgetUSD > maxBudget {
		settings.BudgetUSD = defaultBudget
	}
	return settings, nil
}

// ErrBudget is a budget outside what a day may have.
var ErrBudget = fmt.Errorf("mức chi mỗi ngày phải lớn hơn 0 và không quá %.0f USD", maxBudget)

// SaveSettings stores them.
func SaveSettings(tx *gorm.DB, tenantID string, settings Settings) error {
	if settings.BudgetUSD <= 0 || settings.BudgetUSD > maxBudget {
		return ErrBudget
	}
	value, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	now := time.Now()
	return tx.Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{"value_plain": string(value), "updated_at": now})}).
		Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: settingsKey, ValuePlain: string(value), CreatedAt: now, UpdatedAt: now}).Error
}

// Person is whom the AI looks for, with the rights it reads by.
type Person struct{ TenantID, UserID, Role, Permissions string }

// May reports whether they hold a grant.
func (p Person) May(resource, action string) bool {
	return p.Role != "" && models.HasMemberPermission(p.Role, p.Permissions, resource, action)
}

// rights are the kinds of data they may read.
func (p Person) rights() []string {
	return slices.DeleteFunc(slices.Clone(models.MemberPermissionGroups), func(resource string) bool { return !p.May(resource, "r") })
}

// Round is one stretch of the AI at work: what it is asked, and what answers it.
type Round struct {
	Person Person
	// App: it may look things up in the app, and not only read the input.
	App           bool
	System, Input string
	// Trail is where everything it is shown of the app goes, for a code to cite.
	Trail *Trail
	// Suggest takes what it suggests, and answers what of that cannot be used.
	// done: all of it can, and there is nothing more to ask the AI.
	Suggest func(raw json.RawMessage) (answer string, failed, done bool)
	// Budget is what is used of the day's, and the whole of it, in USD.
	Budget func(ctx context.Context) (spent, budget float64, err error)
}

// Explore runs a round and returns the AI's closing words. It fails with
// ErrNoAI or ErrSpent when it is no use to ask again. Tests replace it.
type Explore func(ctx context.Context, round Round) (string, error)

// Near is how much of the day's budget is used when no more is looked up: the
// rest is for what was found to be said.
const Near = 0.85

// ErrSpent: the day's budget is used up.
var ErrSpent = errors.New("đã chạm mức chi của ngày")

// Tool is a tool of the app a suggestion may be done with, as the AI reads of
// it: in the words that describe it to the in-app chat.
type Tool struct {
	Name string `json:"tool"`
	Does string `json:"does"`
}

// Ask asks the model of an AI task and returns its raw answer. It is for what
// needs no tools. Tests replace it.
type Ask func(ctx context.Context, tenantID, task, system, input string) (string, error)

// ErrNoAI means the company has no usable model for this.
var ErrNoAI = errors.New("chưa có model AI cho Đề xuất hôm nay")

// TenantAsk asks the model the company set for the task (Model tác vụ), else
// its default, with the company's own key: what colleagues write goes along.
func TenantAsk(cfg *config.Config) Ask {
	return func(ctx context.Context, tenantID, task, system, input string) (string, error) {
		resolved, err := engine.ResolveTenantAIProviderWithTenantKey(tenantID, cfg, task)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrNoAI, err)
		}
		if resolved.Client == nil {
			return "", ErrNoAI
		}
		var resp ai.AIResponse
		if jp, ok := resolved.Client.(ai.JSONProvider); ok {
			resp, err = jp.AnalyzeJSON(ctx, system, input)
		} else {
			resp, err = resolved.Client.AnalyzeChat(ctx, system, input)
		}
		engine.RecordAITask(engine.WithAIUsageScope(ctx, engine.AIUsageScope{Source: "job"}), tenantID, task, resolved, resp, err)
		return resp.Content, err
	}
}

// tasks are the AI tasks the budget of a day is for.
var tasks = []string{engine.PromptWorkSuggestions, engine.PromptWorkSuggestionMatch}

// spentToday sums what the looks cost since midnight in zone. Calls that
// are logged without a cost count as ai.AIResponse.BudgetCostUSD has them, so
// that the budget also holds for a model whose price is unknown.
func spentToday(ctx context.Context, conn *gorm.DB, tenantID string, now time.Time, zone *time.Location) (float64, error) {
	local := now.In(zone)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone)
	var calls []struct {
		Provider, Model string
		Cost            float64
		Input, Output   int
	}
	err := conn.WithContext(ctx).Model(&models.AIUsageLog{}).Where("tenant_id = ? AND task IN ? AND created_at >= ?", tenantID, tasks, midnight).
		Select("provider, model, SUM(cost_usd) AS cost, SUM(IF(cost_usd > 0, 0, input_tokens)) AS input, SUM(IF(cost_usd > 0, 0, output_tokens)) AS output").
		Group("provider, model").Scan(&calls).Error
	spent := 0.0
	for _, call := range calls {
		spent += call.Cost + ai.AIResponse{Provider: call.Provider, Model: call.Model, InputTokens: call.Input, OutputTokens: call.Output}.BudgetCostUSD()
	}
	return spent, err
}

// zoneOf is the company's time zone.
func zoneOf(tenantID string) *time.Location {
	if zone, err := time.LoadLocation(engine.TenantTimezone(tenantID)); err == nil {
		return zone
	}
	return time.Local
}

const whenLayout = "2006-01-02 15:04"

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		return strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
	}
	return s
}

// without is list less the empty and the repeated.
func without(list []string) []string {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
