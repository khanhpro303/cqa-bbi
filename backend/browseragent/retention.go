package browseragent

import (
	"context"
	"time"

	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	pruneBatch  = 200
	pruneRounds = 50
)

// Delete removes the tenant's ended tasks among ids, with their steps and
// logs, and returns the ids it removed. With agents set, only tasks of
// those agents. Artifacts on disk belong to the browser runner, which
// keeps them BROWSER_MCP_RETENTION_HOURS.
func (s Store) Delete(ctx context.Context, tenant string, ids, agents []string) ([]string, error) {
	if len(ids) == 0 || (agents != nil && len(agents) == 0) {
		return nil, nil
	}
	var deleted []string
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&models.BrowserTask{}).Where("tenant_id = ? AND id IN ? AND status IN ?", tenant, ids, Ended).
			// Without the task nobody would end a rented browser that is still open.
			Where("remote_session = '' OR remote_until IS NULL OR remote_until <= ?", time.Now())
		if agents != nil {
			q = q.Where("agent_id IN ?", agents)
		}
		if err := q.Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &deleted).Error; err != nil {
			return err
		}
		return deleteTasks(tx, tenant, deleted)
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

func deleteTasks(tx *gorm.DB, tenant string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, model := range []any{&models.BrowserTaskLog{}, &models.BrowserTaskStep{}} {
		if err := tx.Where("tenant_id = ? AND task_id IN ?", tenant, ids).Delete(model).Error; err != nil {
			return err
		}
	}
	return tx.Where("tenant_id = ? AND id IN ?", tenant, ids).Delete(&models.BrowserTask{}).Error
}

// Prune keeps what each tenant's policy allows (agentsession.Pruner): an
// ended task older than the runs tier goes with its plan and log; one
// older than the steps tier loses its log (the timeline), keeping its
// plan and outcome. Tasks still at work or waiting for a person stay.
func (s Store) Prune(ctx context.Context, policies agentsession.Policies, now time.Time) error {
	db := s.DB.WithContext(ctx)
	var tenants []string
	if err := db.Model(&models.BrowserTask{}).Distinct("tenant_id").Pluck("tenant_id", &tenants).Error; err != nil {
		return err
	}
	for _, tenant := range tenants {
		steps, runs := policies.For(tenant).Cutoffs(now)
		if err := batches(func() (int, error) {
			var ids []string
			if err := db.Model(&models.BrowserTask{}).Where("tenant_id = ? AND status IN ? AND updated_at < ?", tenant, Ended, runs).
				Limit(pruneBatch).Pluck("id", &ids).Error; err != nil {
				return 0, err
			}
			return len(ids), db.Transaction(func(tx *gorm.DB) error { return deleteTasks(tx, tenant, ids) })
		}); err != nil {
			return err
		}
		if err := batches(func() (int, error) {
			var ids []string
			logs := db.Model(&models.BrowserTaskLog{}).Select("1").
				Where("browser_task_logs.tenant_id = browser_tasks.tenant_id AND browser_task_logs.task_id = browser_tasks.id")
			if err := db.Model(&models.BrowserTask{}).Where("tenant_id = ? AND status IN ? AND updated_at < ?", tenant, Ended, steps).
				Where("EXISTS (?)", logs).Limit(pruneBatch).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
				return 0, err
			}
			return len(ids), db.Where("tenant_id = ? AND task_id IN ?", tenant, ids).Delete(&models.BrowserTaskLog{}).Error
		}); err != nil {
			return err
		}
	}
	return nil
}

func batches(batch func() (int, error)) error {
	for range pruneRounds {
		n, err := batch()
		if err != nil || n < pruneBatch {
			return err
		}
	}
	return nil
}
