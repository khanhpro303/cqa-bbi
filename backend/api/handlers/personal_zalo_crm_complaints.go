package handlers

import (
	"context"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func personalZaloGroupBlocked(ctx context.Context, tenantID, zaloGroupID string) (bool, error) {
	// OA owns its GMF even when paused. An archived CRM group is also
	// excluded so the personal bot cannot keep answering after archive.
	var ids []string
	err := db.DB.WithContext(ctx).Model(&models.CRMGroup{}).Unscoped().
		Joins("LEFT JOIN channels AS oa ON oa.id = crm_groups.channel_id AND oa.tenant_id = crm_groups.tenant_id").
		Where("crm_groups.tenant_id = ? AND crm_groups.zalo_group_id = ?", tenantID, zaloGroupID).
		Where("(oa.channel_type = ? OR crm_groups.archived_at IS NOT NULL)", "zalo_oa").
		Limit(1).Pluck("crm_groups.id", &ids).Error
	return len(ids) > 0, err
}
