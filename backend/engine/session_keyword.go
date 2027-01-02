package engine

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	openingKeywordMigrationKey = "migration_zalo_oa_opening_keyword_v1"
	// The second run is for what was cleared while a switch still kept the
	// default keyword in force.
	openingKeywordSwitchMigrationKey = "migration_zalo_oa_opening_keyword_v2"
	openingKeywordSwitch             = "intake_session"
)

// WithOpeningKeyword returns a channel's metadata with keyword as its opening
// keyword when it has none. Metadata that is not a JSON object stays as it is.
func WithOpeningKeyword(metadata, keyword string) (string, bool) {
	fields := map[string]json.RawMessage{}
	if strings.TrimSpace(metadata) != "" && json.Unmarshal([]byte(metadata), &fields) != nil || fields == nil {
		return metadata, false
	}
	var current string
	if raw, ok := fields["session_keyword"]; ok && string(raw) != "null" && json.Unmarshal(raw, &current) != nil {
		return metadata, false
	}
	if keyword = strings.TrimSpace(keyword); current != "" || keyword == "" {
		return metadata, false
	}
	fields["session_keyword"], _ = json.Marshal(keyword)
	filled, err := json.Marshal(fields)
	if err != nil {
		return metadata, false
	}
	return string(filled), true
}

// FillZaloOAOpeningKeywords writes the default opening keyword into every Zalo
// OA channel whose own is empty and that still answered to the default, once.
// The bot behaves the same there, and the setting shows what is in force: from
// then on an empty keyword means that none is needed, as on personal Zalo. It
// must run after the schema migration and before any worker starts.
func FillZaloOAOpeningKeywords(ctx context.Context, keyword string) error {
	if err := fillZaloOAOpeningKeywords(ctx, openingKeywordMigrationKey, keyword); err != nil {
		return err
	}
	// Where the switch was on for everyone, an empty keyword was meant.
	return fillZaloOAOpeningKeywords(ctx, openingKeywordSwitchMigrationKey, keyword, func(tx *gorm.DB) *gorm.DB {
		meant := db.DB.Model(&models.AppSetting{}).Select("tenant_id").Where("setting_key = ? AND value_plain = ?", openingKeywordSwitch, "all")
		return tx.Where("tenant_id NOT IN (?)", meant)
	})
}

func fillZaloOAOpeningKeywords(ctx context.Context, migration, keyword string, of ...func(*gorm.DB) *gorm.DB) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{Key: migration})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		var channels []models.Channel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "metadata").
			Where("channel_type = ?", "zalo_oa").Scopes(of...).Find(&channels).Error; err != nil {
			return err
		}
		for _, channel := range channels {
			metadata, filled := WithOpeningKeyword(channel.Metadata, keyword)
			if !filled {
				continue
			}
			if err := tx.Model(&models.Channel{}).Where("id = ?", channel.ID).UpdateColumn("metadata", metadata).Error; err != nil {
				return err
			}
			log.Printf("[migration] Zalo OA channel %s: the default opening keyword is now its own setting", channel.ID)
		}
		return nil
	})
}
