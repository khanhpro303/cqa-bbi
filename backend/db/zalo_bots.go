package db

import (
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// PersonalZaloBotChannels is the one definition of "the workspace's bot
// accounts on personal Zalo", as a query on channels.
//
// An account that only imports chats is not a bot: it belongs to a person.
// A paused bot still is one.
func PersonalZaloBotChannels(tx *gorm.DB, tenantID string) *gorm.DB {
	return tx.Model(&models.Channel{}).
		Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "personal_zalo_import", true).
		// A paused legacy Chatbot has no mode. Only a bot session linked to
		// this account's imported conversation distinguishes it from a plain import.
		Where(`(personal_zalo_auto_reply_enabled = ? OR JSON_UNQUOTE(JSON_EXTRACT(metadata, '$.chatbot_mode')) IN ?
			OR (JSON_EXTRACT(metadata, '$.chatbot_mode') IS NULL AND EXISTS (
				SELECT 1 FROM conversations AS c
				JOIN chat_sessions AS s ON s.conversation_id = c.id AND s.tenant_id = c.tenant_id AND s.channel_id = c.channel_id
				WHERE c.tenant_id = channels.tenant_id AND c.channel_id = channels.id
					AND s.source = ? AND JSON_UNQUOTE(JSON_EXTRACT(c.metadata, '$.account_external_id')) = channels.external_id
			)))`, true, []string{"chatbot", "internbot"}, models.ChatSessionSourcePersonalZalo)
}

// SiblingZaloBots is PersonalZaloBotChannels limited to the bot that ch sees
// as senderID in a group (models.PersonalZaloSiblingIdentity). Such a sender is
// our own bot, not a customer or a stranger.
func SiblingZaloBots(tx *gorm.DB, ch models.Channel, senderID string) *gorm.DB {
	return PersonalZaloBotChannels(tx, ch.TenantID).Where("id <> ? AND id IN (?)", ch.ID,
		tx.Model(&models.PersonalZaloIdentityLink{}).Select("target_id").
			Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND kind = ? AND sender_id = ?",
				ch.TenantID, ch.ID, ch.ExternalID, models.PersonalZaloSiblingIdentity, senderID))
}
