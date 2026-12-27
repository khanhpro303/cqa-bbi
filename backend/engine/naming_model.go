package engine

import (
	"context"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const namingModelMigrationKey = "migration_naming_model_v1"

// MigrateNamingModel gives naming (AITaskNaming) its own model setting, once.
// Internal work and complaints were named by the model of
// PromptGroupClassifier: a tenant that chose one there keeps naming with it,
// until either is changed. It must run after the schema migration and before
// any worker starts.
func MigrateNamingModel(ctx context.Context) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{Key: namingModelMigrationKey})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		var chosen []models.AppSetting
		if err := tx.Where("setting_key = ?", AITaskModelSettingPrefix+PromptGroupClassifier).Find(&chosen).Error; err != nil {
			return err
		}
		for _, setting := range chosen {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.AppSetting{
				ID: pkg.NewUUID(), TenantID: setting.TenantID, SettingKey: AITaskModelSettingPrefix + AITaskNaming, ValuePlain: setting.ValuePlain,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
