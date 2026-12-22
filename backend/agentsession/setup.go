package agentsession

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A run's setup is what its agent was given when it ran: role, team voice,
// rules, guides, tools, model. It is stored once per content (AgentSetup)
// and the run keeps its id, so two runs with the same id had the same setup
// and a review reads what the agent really had, not what it has today.

const (
	setupQueueSize = 256
	setupTimeout   = 10 * time.Second
	// setupMaxWait is how long after its start a run's setup may still be
	// described: the rules every agent reads carry no saved time to compare.
	setupMaxWait = time.Minute
	// setupGrace keeps a setup longer than the last run that started with
	// it: a run is dated by its last record, not by its start.
	setupGrace = 24 * time.Hour
)

// SetupRef names the setup a run started with.
type SetupRef struct {
	TenantID string
	AgentID  string
	// TeamID is the team whose voice the agent spoke with; "" for none.
	TeamID string
	Tier   string
	// SavedAt is when the agent and team the turn was planned with were last
	// saved (Unix milliseconds).
	SavedAt int64
}

// ErrSetupChanged means the agent or its team was saved after the turn was
// planned: what they are now is not what the run had.
var ErrSetupChanged = errors.New("agent setup changed since the turn was planned")

// SetupSource describes a setup as text that is the same for the same setup.
// It returns ErrSetupChanged rather than describe a later one.
type SetupSource func(ctx context.Context, ref SetupRef) (string, error)

// setupJob is one started run whose setup is to be kept.
type setupJob struct {
	ref       SetupRef
	sessionID string
	at        time.Time
}

// SetupID is the id a setup is stored under.
func SetupID(tenantID, body string) string { return sessionID(tenantID, "setup:"+body) }

// queueSetup asks for the setup of a run that just started. A full queue
// leaves the run without one: it never holds up the records.
func (w *writer) queueSetup(o op, agentID string) {
	if w.setupSource == nil || agentID == "" || o.meta.AgentSavedAt == 0 {
		return
	}
	job := setupJob{sessionID: o.sessionID, at: o.at, ref: SetupRef{
		TenantID: o.tenantID, AgentID: agentID, TeamID: o.meta.TeamID, Tier: o.meta.Tier, SavedAt: o.meta.AgentSavedAt,
	}}
	select {
	case w.setups <- job:
	default:
		log.Printf("[agentsession] setup queue full: session %s keeps no setup", o.sessionID)
	}
}

// runSetups keeps setups on its own goroutine: describing one reads the
// tenant's rules, which must not delay the run's own records.
func (w *writer) runSetups(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-w.setups:
			w.keepSetup(ctx, job)
		}
	}
}

// keepSetup stores the setup of one run. Whatever goes wrong here leaves the
// run without a setup: it runs beside the chats and must never stop them.
func (w *writer) keepSetup(ctx context.Context, job setupJob) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[agentsession] describe the setup of session %s: panic: %v", job.sessionID, r)
		}
	}()
	if time.Since(job.at) > setupMaxWait {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	body, err := w.setupSource(ctx, job.ref)
	if err == nil {
		// Cut short, a description may miss parts.
		err = ctx.Err()
	}
	if err == nil && body != "" {
		err = saveSetup(w.db.WithContext(ctx), job, body)
	}
	if err != nil && !errors.Is(err, ErrSetupChanged) {
		log.Printf("[agentsession] keep the setup of session %s: %v", job.sessionID, err)
	}
}

// saveSetup stores body unless it is stored already, then names it on the
// run. A retried run keeps the setup it started with.
func saveSetup(db *gorm.DB, job setupJob, body string) error {
	id, tenantID := SetupID(job.ref.TenantID, body), job.ref.TenantID
	used := db.Model(&models.AgentSetup{}).Where("id = ? AND tenant_id = ?", id, tenantID).Update("last_used_at", job.at)
	if used.Error != nil {
		return used.Error
	}
	if used.RowsAffected == 0 {
		row := models.AgentSetup{ID: id, TenantID: tenantID, Body: body, CreatedAt: job.at, LastUsedAt: job.at}
		if err := db.Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"last_used_at"})}).Create(&row).Error; err != nil {
			return err
		}
	}
	// UpdateColumn: the run keeps its updated_at (its place in the list).
	return db.Model(&models.AgentSession{}).Where("tenant_id = ? AND id = ? AND setup_id = ''", tenantID, job.sessionID).
		UpdateColumn("setup_id", id).Error
}

// Setups returns the stored setups among ids, by id.
func Setups(ctx context.Context, db *gorm.DB, tenantID string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []models.AgentSetup
	if err := db.WithContext(ctx).Select("id", "body").Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row.Body
	}
	return out, nil
}

// pruneSetups drops setups no kept run can have started with.
func pruneSetups(db *gorm.DB, policies Policies, now time.Time) error {
	_, runs := policies.Loosest().Cutoffs(now)
	return db.Where("last_used_at < ?", runs.Add(-setupGrace)).Limit(5000).Delete(&models.AgentSetup{}).Error
}
