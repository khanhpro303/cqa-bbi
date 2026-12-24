package agenttask

import (
	"context"
	"time"

	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const (
	pruneBatch  = 200
	pruneRounds = 50
)

// Prune drops the trees whose task a person gave ended before the runs
// tier of the tenant's retention policy, with their history and files
// (agentsession.Pruner). A tree with any open task stays. The runs of the
// agents on those tasks are agent sessions, pruned on their own.
func (s Store) Prune(ctx context.Context, policies agentsession.Policies, now time.Time) error {
	db := s.DB.WithContext(ctx)
	var tenants []string
	if err := db.Model(&models.AgentTask{}).Distinct("tenant_id").Pluck("tenant_id", &tenants).Error; err != nil {
		return err
	}
	for _, tenant := range tenants {
		_, runs := policies.For(tenant).Cutoffs(now)
		for range pruneRounds {
			var roots []string
			open := s.DB.Model(&models.AgentTask{}).Select("1").
				Where("t.tenant_id = agent_tasks.tenant_id AND t.root_id = agent_tasks.id AND t.status IN ?", Open)
			if err := db.Model(&models.AgentTask{}).Where("tenant_id = ? AND parent_id = '' AND status IN ? AND updated_at < ?", tenant, Ended, runs).
				Where("NOT EXISTS (?)", open.Table("agent_tasks AS t")).Limit(pruneBatch).Pluck("id", &roots).Error; err != nil {
				return err
			}
			if len(roots) == 0 {
				break
			}
			if err := db.Transaction(func(tx *gorm.DB) error { return deleteTrees(tx, tenant, roots) }); err != nil {
				return err
			}
			if len(roots) < pruneBatch {
				break
			}
		}
	}
	return nil
}

// deleteTrees deletes files before what was read in them, so that a reading
// kept at the same time (keepReading) goes too.
func deleteTrees(tx *gorm.DB, tenant string, roots []string) error {
	ids := tx.Model(&models.AgentTask{}).Select("id").Where("tenant_id = ? AND root_id IN ?", tenant, roots)
	for _, model := range []any{&models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTaskFileReading{}} {
		if err := tx.Where("tenant_id = ? AND task_id IN (?)", tenant, ids).Delete(model).Error; err != nil {
			return err
		}
	}
	return tx.Where("tenant_id = ? AND root_id IN ?", tenant, roots).Delete(&models.AgentTask{}).Error
}

// DeleteTree removes an ended tree a person gave (the page's delete).
func (s Store) DeleteTree(ctx context.Context, tenantID, rootID string) error {
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var open int64
		if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND root_id = ? AND status IN ?", tenantID, rootID, Open).Count(&open).Error; err != nil {
			return err
		}
		if open > 0 {
			return ErrNotRunning
		}
		var n int64
		if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND id = ? AND parent_id = ''", tenantID, rootID).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return deleteTrees(tx, tenantID, []string{rootID})
	})
	if err == nil {
		s.changed(tenantID)
	}
	return err
}
