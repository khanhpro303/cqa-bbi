package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// stopPersonalZaloSibling notes which account of the workspace a message was
// written from, before anything asks who the sender is. It ends a 1:1 message
// from a staff member's own Zalo that belongs to nobody on the staff list now:
// there is no one to serve, and they are not a customer. In a group, that is up
// to engine.ResolveZaloGroupAccess.
func stopPersonalZaloSibling(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest) bool {
	direct := req.ThreadType == personalZaloThreadUser
	if !direct && req.SenderChannelID == "" {
		return false
	}
	channel, _, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (!channel.IsActive || channel.ExternalID != req.AccountExternalID)) {
		return false // The turn stops at its own check of the channel.
	}
	if err == nil {
		err = rememberPersonalZaloSibling(ctx, channel, req.SenderID, req.SenderChannelID, req.SenderAccountID)
	}
	var staff engine.ZaloStaff
	// Linking themselves with a code makes them staff. A reply on its way out
	// has checks of its own.
	_, linking := personalZaloVerificationCommand(req.Text)
	if err == nil && direct && !linking && req.DeliveryToken == "" && req.DeliveryReceipt == "" {
		staff, err = engine.ResolveZaloStaff(ctx, channel, req.SenderID)
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_verification_unavailable"})
		return true
	}
	if staff.Ours {
		c.Status(http.StatusNoContent)
	}
	return staff.Ours
}

// rememberPersonalZaloSibling records that this account sees another account
// of the workspace (accountID, connected at the channel siblingID) as senderID,
// so every later check of the sender knows it, also one that has only the
// sender ID. It writes once per pair of accounts.
func rememberPersonalZaloSibling(ctx context.Context, channel models.Channel, senderID, siblingID, accountID string) error {
	if siblingID == "" || siblingID == channel.ID || !personalZaloUIDPattern.MatchString(senderID) {
		return nil
	}
	links := func(tx *gorm.DB) *gorm.DB {
		return personalZaloIdentityLinks(tx, channel).Where("kind = ?", models.PersonalZaloSiblingIdentity)
	}
	seen := links(db.DB.WithContext(ctx)).Where("target_id = ? AND sender_id = ?", siblingID, senderID)
	if accountID != "" { // A link from before the gateway named the account is written again.
		seen = seen.Where("target_account_id = ?", accountID)
	}
	var known int64
	if err := seen.Count(&known).Error; err != nil || known > 0 {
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
			Kind: models.PersonalZaloSiblingIdentity, TargetID: siblingID, TargetAccountID: accountID, SenderID: &senderID,
			VerifiedAt: &now, ExpiresAt: now, CreatedAt: now,
		}).Error
	})
}

// ownZaloStaff is the staff record of a sender whom only their own Zalo names
// (db.ZaloStaffPeers), for the checks that read the channel's records and links
// themselves.
func ownZaloStaff(database *gorm.DB, channel models.Channel, sender string, lock bool) ([]models.ZaloWhitelist, error) {
	tx := database.Session(&gorm.Session{NewDB: true})
	var staff []models.ZaloWhitelist
	err := tx.Table("(?) AS peer", db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: channel.TenantID, ChannelID: channel.ID, OwnZalo: true, Lock: lock})).
		Select("peer.whitelist_id AS id, peer.user_id").
		Where("peer.peer_id = ? AND peer.link_account = ?", sender, channel.ExternalID).Scan(&staff).Error
	return staff, err
}
