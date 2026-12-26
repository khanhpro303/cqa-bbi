package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// rememberPersonalZaloSibling records that this account sees another account
// of the workspace (siblingID, a channel) as senderID, so every later check of
// the sender knows it, also one that has only the sender ID. It writes once
// per pair of accounts.
func rememberPersonalZaloSibling(ctx context.Context, channel models.Channel, senderID, siblingID string) error {
	if siblingID == "" || siblingID == channel.ID || !personalZaloUIDPattern.MatchString(senderID) {
		return nil
	}
	links := func(tx *gorm.DB) *gorm.DB {
		return personalZaloIdentityLinks(tx, channel).Where("kind = ?", models.PersonalZaloSiblingIdentity)
	}
	var known int64
	if err := links(db.DB.WithContext(ctx)).Where("target_id = ? AND sender_id = ?", siblingID, senderID).
		Count(&known).Error; err != nil || known > 0 {
		return err
	}
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The lock lets one of two simultaneous messages write.
		if _, err := lockPersonalZaloRosterChannel(tx, channel.TenantID, channel.ID); err != nil {
			return err
		}
		var siblings int64
		if err := tx.Model(&models.Channel{}).Where("id = ? AND tenant_id = ? AND channel_type = ?",
			siblingID, channel.TenantID, "personal_zalo_import").Count(&siblings).Error; err != nil || siblings == 0 {
			return err
		}
		// Either side can have changed: another account on that channel, or
		// this account now on another channel.
		if err := links(tx).Where("target_id = ? OR sender_id = ?", siblingID, senderID).
			Delete(&models.PersonalZaloIdentityLink{}).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		return tx.Create(&models.PersonalZaloIdentityLink{
			ID: uuid.NewString(), TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			Kind: models.PersonalZaloSiblingIdentity, TargetID: siblingID, SenderID: &senderID,
			VerifiedAt: &now, ExpiresAt: now, CreatedAt: now,
		}).Error
	})
}
