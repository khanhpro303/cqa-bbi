package agenttask

import (
	"context"
	"errors"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// StopOwner stops all the open work of a person's assistants, or of the one
// named agentID, with the approvals it waits for.
func (s Store) StopOwner(ctx context.Context, tenantID, ownerUserID, agentID, actor string) error {
	if ownerUserID == "" {
		return nil
	}
	open := s.DB.WithContext(ctx).Model(&models.AgentTask{}).
		Where("tenant_id = ? AND owner_user_id = ? AND status IN ?", tenantID, ownerUserID, Open)
	if agentID != "" {
		open = open.Where("agent_id = ?", agentID)
	}
	var ids []string
	if err := open.Order("depth, id").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		// Stopping a task stops what is under it, which may come next here.
		if err := s.Cancel(ctx, tenantID, id, actor); err != nil && !errors.Is(err, ErrEnded) {
			return err
		}
	}
	return nil
}
