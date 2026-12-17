package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Policy is how long a tenant keeps its agent runs, in two tiers. Steps
// (the timeline: request, reasoning notes, tool calls, browser logs) are
// the bulk of the data and are dropped first; the run itself (its list
// row: agent, requester, status, tool counts, tokens, cost, linked work)
// is small and stays longer for statistics. Steps never outlive their run.
type Policy struct {
	StepsDays int `json:"steps_days"`
	RunsDays  int `json:"runs_days"`
}

const (
	// DefaultStepsDays applies without AGENT_SESSION_RETENTION_DAYS.
	DefaultStepsDays = 14
	// DefaultRunsDays applies without AGENT_SESSION_RUN_RETENTION_DAYS.
	DefaultRunsDays = 90
	// MaxRetentionDays bounds either tier.
	MaxRetentionDays = 365
	// RetentionSettingKey stores a tenant's own policy (app_settings).
	RetentionSettingKey = "agent_session_retention"
)

// ErrInvalidPolicy rejects a policy out of bounds.
var ErrInvalidPolicy = errors.New("invalid agent session retention policy")

// Validate checks a policy a person typed: each tier 0 (the default) or
// 1..MaxRetentionDays, and runs kept at least as long as their steps.
func (p Policy) Validate() error {
	for _, days := range []int{p.StepsDays, p.RunsDays} {
		if days < 0 || days > MaxRetentionDays {
			return ErrInvalidPolicy
		}
	}
	if p.StepsDays > 0 && p.RunsDays > 0 && p.RunsDays < p.StepsDays {
		return ErrInvalidPolicy
	}
	return nil
}

// Normalize fills a tier left at 0 from fallback and bounds both, runs
// never shorter than steps.
func (p Policy) Normalize(fallback Policy) Policy {
	if p.StepsDays <= 0 {
		p.StepsDays = fallback.StepsDays
	}
	if p.RunsDays <= 0 {
		p.RunsDays = fallback.RunsDays
	}
	p.StepsDays = min(max(p.StepsDays, 1), MaxRetentionDays)
	p.RunsDays = min(max(p.RunsDays, p.StepsDays), MaxRetentionDays)
	return p
}

// Cutoffs are the times before which a run loses its steps, and itself.
func (p Policy) Cutoffs(now time.Time) (steps, runs time.Time) {
	day := 24 * time.Hour
	return now.Add(-time.Duration(p.StepsDays) * day), now.Add(-time.Duration(p.RunsDays) * day)
}

// DefaultPolicy is the policy of tenants that set none:
// AGENT_SESSION_RETENTION_DAYS for steps (default 14) and
// AGENT_SESSION_RUN_RETENTION_DAYS for runs (default 90).
func DefaultPolicy() Policy {
	return Policy{StepsDays: envDays("AGENT_SESSION_RETENTION_DAYS"), RunsDays: envDays("AGENT_SESSION_RUN_RETENTION_DAYS")}.
		Normalize(Policy{StepsDays: DefaultStepsDays, RunsDays: DefaultRunsDays})
}

func envDays(key string) int {
	days, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || days <= 0 {
		return 0
	}
	return days
}

// Policies is every tenant's policy for one retention pass.
type Policies struct {
	Default Policy
	Tenants map[string]Policy
}

// For is the policy of a tenant.
func (p Policies) For(tenantID string) Policy {
	if own, ok := p.Tenants[tenantID]; ok {
		return own
	}
	return p.Default
}

// Loosest keeps what any tenant keeps: sweeps that are not per tenant
// (rows written after their run was dropped) never cut into a policy.
func (p Policies) Loosest() Policy {
	out := p.Default
	for _, own := range p.Tenants {
		out.StepsDays = max(out.StepsDays, own.StepsDays)
		out.RunsDays = max(out.RunsDays, own.RunsDays)
	}
	return out
}

// LoadPolicies reads the default and every tenant's own policy.
func LoadPolicies(ctx context.Context, db *gorm.DB) (Policies, error) {
	out := Policies{Default: DefaultPolicy(), Tenants: map[string]Policy{}}
	var rows []models.AppSetting
	if err := db.WithContext(ctx).Select("tenant_id", "value_plain").Where("setting_key = ?", RetentionSettingKey).Find(&rows).Error; err != nil {
		return out, err
	}
	for _, row := range rows {
		if own, ok := parsePolicy(row.ValuePlain); ok {
			out.Tenants[row.TenantID] = own.Normalize(out.Default)
		}
	}
	return out, nil
}

func parsePolicy(raw string) (Policy, bool) {
	var p Policy
	if json.Unmarshal([]byte(raw), &p) != nil || p.Validate() != nil || (p.StepsDays == 0 && p.RunsDays == 0) {
		return Policy{}, false
	}
	return p, true
}

// TenantPolicy is a tenant's policy in force and whether the tenant set
// its own.
func TenantPolicy(ctx context.Context, db *gorm.DB, tenantID string) (Policy, bool, error) {
	fallback := DefaultPolicy()
	var rows []models.AppSetting
	if err := db.WithContext(ctx).Select("value_plain").Where("tenant_id = ? AND setting_key = ?", tenantID, RetentionSettingKey).
		Limit(1).Find(&rows).Error; err != nil {
		return fallback, false, err
	}
	if len(rows) == 1 {
		if own, ok := parsePolicy(rows[0].ValuePlain); ok {
			return own.Normalize(fallback), true, nil
		}
	}
	return fallback, false, nil
}

// SaveTenantPolicy stores a tenant's own policy (a tier at 0 follows the
// default). A policy with both tiers at 0 returns the tenant to the default.
func SaveTenantPolicy(ctx context.Context, db *gorm.DB, tenantID string, p Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	db = db.WithContext(ctx)
	if p.StepsDays == 0 && p.RunsDays == 0 {
		return db.Where("tenant_id = ? AND setting_key = ?", tenantID, RetentionSettingKey).Delete(&models.AppSetting{}).Error
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	now := time.Now()
	row := models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: RetentionSettingKey, ValuePlain: string(raw), CreatedAt: now, UpdatedAt: now}
	return db.Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{
		"value_plain": string(raw), "value_encrypted": nil, "updated_at": now,
	})}).Create(&row).Error
}

// Pruner is a store of agent runs that keeps only what each tenant's
// policy allows: it drops the steps of runs older than the steps tier and
// the runs older than the runs tier. It never drops a run still at work.
type Pruner interface {
	Prune(ctx context.Context, policies Policies, now time.Time) error
}

var (
	prunersMu sync.RWMutex
	pruners   = map[string]Pruner{}
)

// RegisterPruner adds a store to the hourly retention pass. A nil p
// removes it.
func RegisterPruner(name string, p Pruner) {
	prunersMu.Lock()
	defer prunersMu.Unlock()
	if p == nil {
		delete(pruners, name)
		return
	}
	pruners[name] = p
}

const (
	retentionFirst    = time.Minute
	retentionInterval = time.Hour
	// pruneTimeout bounds one store's share of a pass.
	pruneTimeout = 2 * time.Minute
	// pruneBatch rows per delete, pruneRounds batches per tenant and tier
	// per pass: a large backlog is worked off over several passes instead
	// of holding the tables.
	pruneBatch  = 500
	pruneRounds = 50
)

// runRetention prunes every registered store a minute after start, then
// hourly, one pass at a time, beside the writer (a large delete never
// stalls the recording queue).
func runRetention(ctx context.Context, db *gorm.DB) {
	timer := time.NewTimer(retentionFirst)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := PruneNow(ctx, db); err != nil && ctx.Err() == nil {
				log.Printf("[agentsession] retention: %v", err)
			}
			timer.Reset(retentionInterval)
		}
	}
}

// PruneNow runs one retention pass over every registered store. A store
// that fails does not stop the others.
func PruneNow(ctx context.Context, db *gorm.DB) error {
	policies, err := LoadPolicies(ctx, db)
	if err != nil {
		return err
	}
	prunersMu.RLock()
	names := make([]string, 0, len(pruners))
	for name := range pruners {
		names = append(names, name)
	}
	sort.Strings(names)
	list := make([]Pruner, len(names))
	for i, name := range names {
		list[i] = pruners[name]
	}
	prunersMu.RUnlock()
	var errs []error
	for i, p := range list {
		storeCtx, cancel := context.WithTimeout(ctx, pruneTimeout)
		if err := p.Prune(storeCtx, policies, time.Now()); err != nil {
			errs = append(errs, errors.New(names[i]+": "+err.Error()))
		}
		cancel()
	}
	return errors.Join(errs...)
}
