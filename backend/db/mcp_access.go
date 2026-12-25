package db

import (
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// RevokeMCPAccess signs a person out of every outside AI app (package mcp),
// when their password changes. Sign-in codes go first: an exchange under way
// holds its code's row, so its token exists by the time tokens are deleted.
// Call it in the transaction that saves the new password.
func RevokeMCPAccess(tx *gorm.DB, userID string) error {
	if err := tx.Where("user_id = ?", userID).Delete(&models.OAuthAuthorizationCode{}).Error; err != nil {
		return err
	}
	return tx.Where("user_id = ?", userID).Delete(&models.OAuthToken{}).Error
}
