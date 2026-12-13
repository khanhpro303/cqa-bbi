package handlers

import (
	"context"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// SePayMCPStaffAllowed checks that the staff identity in a verified turn
// still belongs to the workspace and its source channel is enabled.
func SePayMCPStaffAllowed(ctx context.Context, permission engine.GroupPermissionContext) bool {
	if db.DB == nil {
		return false
	}
	channelType := "zalo_oa"
	if permission.PersonalZalo {
		channelType = "personal_zalo_import"
	}
	database := db.DB.WithContext(ctx)
	var channel models.Channel
	if err := database.Take(&channel, "id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?",
		permission.ChannelID, permission.TenantID, channelType, true).Error; err != nil || !dongNghiepChannelEnabled(channel) {
		return false
	}
	userID, err := dongNghiepStaffUser(database, channel, permission.ZaloUserID, false)
	return err == nil && userID != ""
}
