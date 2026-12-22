package agentsession

import (
	"context"
	"log"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A run's setup is the text of what its agent was given. The caller that
// planned the turn puts it in the context (WithSetup), from what it holds in
// memory, and the runtime's Start records it. It is never read again from the
// settings later: an edit in between would put a wrong version on the run. A
// path that does not say its setup leaves the run without one.

type setupKey struct{}

type turnSetup struct {
	agentID, agentKey string
	describe          func(signedTools []string) string
}

// WithSetup makes describe the setup of the runs the agent starts under ctx.
// describe gets the tools the turn was signed with. Another agent started
// under ctx does not take it.
func WithSetup(ctx context.Context, agentID, agentKey string, describe func(signedTools []string) string) context.Context {
	return context.WithValue(ctx, setupKey{}, turnSetup{agentID, agentKey, describe})
}

// AgentIDFrom returns the id of the agent planned under ctx when its key is
// agentKey, or "". A run named by key alone gets it: by the time the run is
// written, another agent may have the key.
func AgentIDFrom(ctx context.Context, agentKey string) string {
	if s, ok := ctx.Value(setupKey{}).(turnSetup); ok && agentKey != "" && s.agentKey == agentKey {
		return s.agentID
	}
	return ""
}

// SetupFrom returns the setup text of a run of agentKey under ctx, or "".
func SetupFrom(ctx context.Context, agentKey string, signedTools []string) string {
	s, ok := ctx.Value(setupKey{}).(turnSetup)
	if !ok || agentKey == "" || s.agentKey != agentKey {
		return ""
	}
	return s.describe(signedTools)
}

// SetupID names a setup by its text: the same setup always has the same id.
func SetupID(tenantID, body string) string { return sessionID(tenantID, "setup:"+body) }

// startSession records a run's start with its setup. The setup is stored once
// per content; when it cannot be, the run is recorded all the same. Only the
// start that creates the run names a setup: a retry never puts a later one on
// it.
func startSession(db *gorm.DB, o op) error {
	if o.meta.Setup == "" {
		return upsertSession(db, o, true, "")
	}
	row := models.AgentSetup{ID: SetupID(o.tenantID, o.meta.Setup), TenantID: o.tenantID, Body: o.meta.Setup, CreatedAt: o.at}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		return upsertSession(tx, o, true, row.ID)
	})
	if err == nil {
		return nil
	}
	log.Printf("[agentsession] keep the setup of session %s: %v", o.sessionID, err)
	return upsertSession(db, o, true, "")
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

// pruneSetups drops the setups no kept run names.
func pruneSetups(db *gorm.DB) error {
	return db.Where("NOT EXISTS (SELECT 1 FROM agent_sessions s WHERE s.setup_id = agent_setups.id)").
		Limit(5000).Delete(&models.AgentSetup{}).Error
}
