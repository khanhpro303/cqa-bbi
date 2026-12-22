package agentsession

import (
	"context"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// recordedPrunerName registers this store's runs with the retention pass.
const recordedPrunerName = "run"

// Delete removes the viewer's ended runs among ids, with their steps and
// links, and returns the ids it removed. Runs still at work, and runs of
// agents the viewer may not delete, are kept.
func (r Recorded) Delete(ctx context.Context, v Viewer, ids []string) ([]string, error) {
	if r.DB == nil || !r.writable(v) || len(ids) == 0 {
		return nil, nil
	}
	var deleted []string
	err := r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&models.AgentSession{}).Where("tenant_id = ? AND id IN ?", v.TenantID, ids).
			Where("NOT (status = ? AND updated_at > ?)", StatusRunning, time.Now().Add(-staleAfter))
		// Locked until the rows are gone: a retry of the same turn waits
		// and then starts a new run instead of writing into a deleted one.
		if err := r.scope(ctx, q, v, "w").Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &deleted).Error; err != nil {
			return err
		}
		return deleteRuns(tx, v.TenantID, deleted)
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

// deleteRuns removes runs of one tenant with their steps and links.
func deleteRuns(tx *gorm.DB, tenantID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	// tenant_id first: the deletes walk the (tenant, session) indexes.
	for _, model := range []any{&models.AgentSessionEvent{}, &models.AgentSessionLink{}} {
		if err := tx.Where("tenant_id = ? AND session_id IN ?", tenantID, ids).Delete(model).Error; err != nil {
			return err
		}
	}
	return tx.Where("tenant_id = ? AND id IN ?", tenantID, ids).Delete(&models.AgentSession{}).Error
}

// Prune keeps what each tenant's policy allows: runs older than the runs
// tier go with their steps and links; runs older than the steps tier lose
// their steps and are marked so the page can say why. Rows written after
// their run was dropped (a late tool call) go with the loosest policy.
func (r Recorded) Prune(ctx context.Context, policies Policies, now time.Time) error {
	db := r.DB.WithContext(ctx)
	var tenants []string
	if err := db.Model(&models.AgentSession{}).Distinct("tenant_id").Pluck("tenant_id", &tenants).Error; err != nil {
		return err
	}
	for _, tenantID := range tenants {
		steps, runs := policies.For(tenantID).Cutoffs(now)
		if err := pruneBatches(func() (int, error) {
			var ids []string
			err := db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Model(&models.AgentSession{}).Where("tenant_id = ? AND updated_at < ?", tenantID, runs).
					Limit(pruneBatch).Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &ids).Error; err != nil {
					return err
				}
				return deleteRuns(tx, tenantID, ids)
			})
			return len(ids), err
		}); err != nil {
			return err
		}
		if err := pruneBatches(func() (int, error) {
			var ids []string
			err := db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Model(&models.AgentSession{}).Where("tenant_id = ? AND steps_pruned_at IS NULL AND updated_at < ?", tenantID, steps).
					Limit(pruneBatch).Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
					return err
				}
				if err := tx.Where("tenant_id = ? AND session_id IN ?", tenantID, ids).Delete(&models.AgentSessionEvent{}).Error; err != nil {
					return err
				}
				// UpdateColumn: the run keeps its updated_at (its place in
				// the list and in the runs tier).
				return tx.Model(&models.AgentSession{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).
					UpdateColumn("steps_pruned_at", now).Error
			})
			return len(ids), err
		}); err != nil {
			return err
		}
	}
	steps, runs := policies.Loosest().Cutoffs(now)
	if err := db.Where("at < ?", steps).
		Where("NOT EXISTS (SELECT 1 FROM agent_sessions s WHERE s.tenant_id = agent_session_events.tenant_id AND s.id = agent_session_events.session_id)").
		Limit(5000).Delete(&models.AgentSessionEvent{}).Error; err != nil {
		return err
	}
	if err := db.Where("created_at < ?", runs).
		Where("NOT EXISTS (SELECT 1 FROM agent_sessions s WHERE s.tenant_id = agent_session_links.tenant_id AND s.id = agent_session_links.session_id)").
		Limit(5000).Delete(&models.AgentSessionLink{}).Error; err != nil {
		return err
	}
	return pruneSetups(db, policies, now)
}

// pruneBatches runs batch until it finds less than a full batch, at most
// pruneRounds times: a backlog larger than that waits for the next pass.
func pruneBatches(batch func() (int, error)) error {
	for range pruneRounds {
		n, err := batch()
		if err != nil || n < pruneBatch {
			return err
		}
	}
	return nil
}
