package db

import (
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// RevokeMCPAccess signs a person out of every outside AI app (package mcp),
// when their password changes. Sign-in codes go first: an exchange under way
// holds its code's row, so its token exists by the time tokens are deleted.
// Their Telegram bots (models.AppChatTelegram) go too: whoever held the old
// password could have connected one, and it acts as them without signing in.
// Call it in the transaction that saves the new password.
func RevokeMCPAccess(tx *gorm.DB, userID string) error {
	if err := tx.Where("user_id = ?", userID).Delete(&models.OAuthAuthorizationCode{}).Error; err != nil {
		return err
	}
	if err := tx.Where("user_id = ?", userID).Delete(&models.OAuthToken{}).Error; err != nil {
		return err
	}
	return tx.Where("user_id = ?", userID).Delete(&models.AppChatTelegram{}).Error
}
