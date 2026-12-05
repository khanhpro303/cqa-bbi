package engine

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const maxTaskPromptRuleRevisions = 20

type TaskPromptRuleRevision struct {
	ID        string         `json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	Rule      TaskPromptRule `json:"rule"`
}

func recordTaskPromptRuleRevision(tx *gorm.DB, tenantID string, rule TaskPromptRule) error {
	snapshot, err := json.Marshal(rule)
	if err != nil {
		return err
	}
	if err := tx.Create(&models.TaskPromptRuleRevision{
		TenantID: tenantID, RuleID: rule.ID, Snapshot: string(snapshot),
	}).Error; err != nil {
		return err
	}
	var stale []uint64
	if err := tx.Model(&models.TaskPromptRuleRevision{}).
		Where("tenant_id = ? AND rule_id = ?", tenantID, rule.ID).
		Order("id DESC").Limit(1).Offset(maxTaskPromptRuleRevisions).Pluck("id", &stale).Error; err != nil {
		return err
	}
	if len(stale) != 0 {
		return tx.Where("tenant_id = ? AND rule_id = ? AND id <= ?", tenantID, rule.ID, stale[0]).
			Delete(&models.TaskPromptRuleRevision{}).Error
	}
	return nil
}

// TaskPromptRuleRevisions returns previous saved values in descending order.
func TaskPromptRuleRevisions(ctx context.Context, tenantID, id string) ([]TaskPromptRuleRevision, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	var rows []models.TaskPromptRuleRevision
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND rule_id = ?", tenantID, parsed.String()).
		Order("id DESC").Limit(maxTaskPromptRuleRevisions).Find(&rows).Error; err != nil {
		return nil, err
	}
	revisions := make([]TaskPromptRuleRevision, 0, len(rows))
	for _, row := range rows {
		var rule TaskPromptRule
		if err := json.Unmarshal([]byte(row.Snapshot), &rule); err != nil {
			return nil, err
		}
		revisions = append(revisions, TaskPromptRuleRevision{
			ID: strconv.FormatUint(row.ID, 10), CreatedAt: row.CreatedAt, Rule: rule,
		})
	}
	return revisions, nil
}
