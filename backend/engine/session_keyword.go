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
	"github.com/vietbui/chat-quality-agent/intake"
)

const openingKeywordMigrationKey = "migration_zalo_oa_opening_keyword_v1"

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
	if keyword = strings.TrimSpace(keyword); intake.HasKeyword(current) || keyword == "" {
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
// OA channel whose own is empty, once. Those channels already answer to it:
// the bot behaves the same, and the setting shows what is in force. From then
// on an empty keyword can mean that none is needed, as on personal Zalo
// (intake.SessionSetting). It must run after the schema migration and before
// any worker starts.
func FillZaloOAOpeningKeywords(ctx context.Context, keyword string) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{Key: openingKeywordMigrationKey})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		var channels []models.Channel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "metadata").
			Where("channel_type = ?", "zalo_oa").Find(&channels).Error; err != nil {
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
