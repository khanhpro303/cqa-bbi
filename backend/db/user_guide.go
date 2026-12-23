package db

import (
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const guideSeenMigrationKey = "migration_guide_seen_by_current_users_v1"

// markGuideSeenByCurrentUsers runs once, when the app guide arrives. People who
// have signed in before already know the app, so the guide must not open by
// itself for them. An account that was created but never used still gets it.
func markGuideSeenByCurrentUsers() error {
	return DB.Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{Key: guideSeenMigrationKey})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		// An owner can clear the activity log; the token version of an account in
		// use has moved on from 0 as well.
		signedIn := tx.Model(&models.ActivityLog{}).Select("user_id").
			Where("action IN ?", []string{"user.login", "user.login_facebook"})
		return tx.Model(&models.User{}).
			Where("guide_seen_at IS NULL").
			Where(tx.Where("token_version > 0").Or("id IN (?)", signedIn)).
			UpdateColumn("guide_seen_at", time.Now()).Error
	})
}
