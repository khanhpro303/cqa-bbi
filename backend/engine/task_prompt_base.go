package engine

import (
	"cmp"
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A company's edit of a task prompt replaces the default, so a better default
// in a new version of the app never reaches that company by itself. Beside
// each edit the app keeps the default it was made from: when the two differ,
// the AI Engine page shows both and the company picks one. The bots go on
// reading the edit until then.

const taskPromptBasePrefix = "ai-prompt-base:"

// BaseKey is the app_settings key of the default the company's edit was made
// from. It shares no prefix with SettingKey, so nothing that reads edits reads
// it.
func (p TaskPrompt) BaseKey() string { return taskPromptBasePrefix + p.Key }

// ChangedBase returns the default an edit was made from when the app has
// another one now, and "" when there is nothing to compare.
func (p TaskPrompt) ChangedBase(base string) string {
	base = strings.TrimSpace(base)
	if base == strings.TrimSpace(p.Instructions) {
		return ""
	}
	return base
}

// SaveTaskPromptEdit stores the company's text for p with the default of today
// beside it. An empty value goes back to the default.
func SaveTaskPromptEdit(ctx context.Context, tenantID string, p TaskPrompt, value string) error {
	return db.TransactionRetryingDeadlock(db.DB.WithContext(ctx), func(tx *gorm.DB) error {
		now := time.Now()
		// The two rows are locked in this order whatever is written.
		for _, row := range [][2]string{{p.SettingKey(), value}, {p.BaseKey(), strings.TrimSpace(p.Instructions)}} {
			if value == "" {
				if err := tx.Where("tenant_id = ? AND setting_key = ?", tenantID, row[0]).Delete(&models.AppSetting{}).Error; err != nil {
					return err
				}
				continue
			}
			err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
				DoUpdates: clause.Assignments(map[string]any{"value_plain": row[1], "value_encrypted": nil, "updated_at": now}),
			}).Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: row[0], ValuePlain: row[1], CreatedAt: now, UpdatedAt: now}).Error
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// NoteTaskPromptBases gives the edits saved before the app kept their default
// the default of today, once: from here on a new default shows. It leaves the
// edits themselves alone, and an edit that has a base keeps it.
func NoteTaskPromptBases(ctx context.Context) error {
	prompts := map[string]TaskPrompt{}
	for _, p := range TaskPrompts() {
		prompts[p.SettingKey()] = p
	}
	var edits []models.AppSetting
	err := db.DB.WithContext(ctx).Select("tenant_id", "setting_key").
		Where("setting_key LIKE ? ESCAPE '!' AND value_plain <> ''", "ai!_prompt!_%").
		Where("NOT EXISTS (SELECT 1 FROM app_settings AS base WHERE base.tenant_id = app_settings.tenant_id AND base.setting_key = CONCAT(?, SUBSTRING(app_settings.setting_key, ?)))",
			taskPromptBasePrefix, len(TaskPrompt{}.SettingKey())+1).
		Find(&edits).Error
	if err != nil {
		return err
	}
	now := time.Now()
	var rows []models.AppSetting
	for _, edit := range edits {
		if p, ok := prompts[edit.SettingKey]; ok {
			rows = append(rows, models.AppSetting{ID: uuid.NewString(), TenantID: edit.TenantID, SettingKey: p.BaseKey(),
				ValuePlain: strings.TrimSpace(p.Instructions), CreatedAt: now, UpdatedAt: now})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	// Another instance may start at the same time: each adds the rows in the
	// same order, a few at a time.
	slices.SortFunc(rows, func(a, b models.AppSetting) int {
		return cmp.Or(cmp.Compare(a.TenantID, b.TenantID), cmp.Compare(a.SettingKey, b.SettingKey))
	})
	noted := int64(0)
	for batch := range slices.Chunk(rows, 50) {
		err := db.TransactionRetryingDeadlock(db.DB.WithContext(ctx), func(tx *gorm.DB) error {
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&batch)
			noted += result.RowsAffected
			return result.Error
		})
		if err != nil {
			return err
		}
	}
	if noted > 0 {
		log.Printf("[task-prompts] noted the default of %d edited prompt(s)", noted)
	}
	return nil
}
