package workers

import (
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// crmGroupArchived reports whether the Zalo group belongs only to archived CRM
// groups on the resolved OA channel. The caller checks active groups first.
func crmGroupArchived(tenantID, channelID, zaloGroupID string) bool {
	var archived int64
	db.DB.Unscoped().Model(&models.CRMGroup{}).Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ? AND archived_at IS NOT NULL", tenantID, channelID, zaloGroupID).Count(&archived)
	return archived > 0
}
