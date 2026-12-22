// Package agentswitch is the tenant's one switch for AI Agents. While it is
// off no bot works: chats, agent tasks, browser tasks and sales missions all
// wait or stay with people. Off is also the answer when the switch was never
// set, so a new tenant starts with every bot stopped.
//
// Channels keep their own on/off switches; they only decide where the bots
// work while this one is on.
package agentswitch

import (
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SettingKey stores the switch. It keeps the name of the older "AI Chatbot"
// switch, which already stopped every bot, so a release that is rolled back
// still obeys what the tenant chose.
const SettingKey = "chatbot_active"

// ErrOff is returned for work that needs an agent while the switch is off.
var ErrOff = errors.New("AI Agents is off")

// On reads a stored value.
func On(value string) bool { return strings.TrimSpace(value) == "true" }

// Enabled reports whether the tenant's agents may work.
func Enabled(tx *gorm.DB, tenantID string) (bool, error) {
	if tx == nil {
		return false, errors.New("database unavailable")
	}
	var row models.AppSetting
	err := tx.Select("value_plain").Where("tenant_id = ? AND setting_key = ?", tenantID, SettingKey).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil && On(row.ValuePlain), err
}

// Require is Enabled as an error: ErrOff while the switch is off.
func Require(tx *gorm.DB, tenantID string) error {
	on, err := Enabled(tx, tenantID)
	if err == nil && !on {
		return ErrOff
	}
	return err
}

// Tenants is the subquery of the tenants whose switch is on, for pollers
// that pick work across tenants: "tenant_id IN (?)".
func Tenants(tx *gorm.DB) *gorm.DB {
	return tx.Session(&gorm.Session{NewDB: true}).Model(&models.AppSetting{}).Select("tenant_id").
		Where("setting_key = ? AND value_plain = ?", SettingKey, "true")
}

// Set stores the switch. Turning on goes through agents.SetEnabled, which
// also makes sure there is an agent to answer.
func Set(tx *gorm.DB, tenantID string, enabled bool) error {
	value := "false"
	if enabled {
		value = "true"
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: SettingKey, ValuePlain: value}).Error
}
