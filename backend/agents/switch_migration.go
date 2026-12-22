package agents

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	singleSwitchMigrationKey = "migration_single_ai_agents_switch_v1"
	// retiredEnabledKey chose between the AI Engine bot and agents while a
	// tenant had both. Nothing reads it now; the migration leaves it on so
	// that a release rolled back to that choice still answers with agents.
	retiredEnabledKey = "ai_agents_enabled"
)

// MigrateSingleSwitch moves every tenant, once, from two switches ("AI
// Chatbot", which was on unless turned off, and "Agents AI", which chose
// agents over the AI Engine bot) to the one of package agentswitch. A tenant
// whose bot could answer a chat keeps being answered: its AI Engine bot
// becomes the first two agents, with the same prompts, flows and tools. A
// tenant that had turned its bots off, or never had a chat channel, starts
// off. It must run after the schema migration and before any worker starts.
func MigrateSingleSwitch(ctx context.Context) error {
	d, err := database(ctx)
	if err != nil {
		return err
	}
	return d.Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{Key: singleSwitchMigrationKey})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		var tenants []string
		if err := tx.Model(&models.Tenant{}).Order("created_at, id").Pluck("id", &tenants).Error; err != nil {
			return err
		}
		for _, id := range tenants {
			if err := migrateTenantSwitch(tx, id); err != nil {
				return fmt.Errorf("tenant %s: %w", id, err)
			}
		}
		return nil
	})
}

func migrateTenantSwitch(tx *gorm.DB, tenantID string) error {
	var rows []models.AppSetting
	if err := tx.Where("tenant_id = ? AND setting_key IN ?", tenantID, []string{agentswitch.SettingKey, retiredEnabledKey}).Find(&rows).Error; err != nil {
		return err
	}
	on, hadAgents := true, false
	for _, row := range rows {
		switch row.SettingKey {
		case agentswitch.SettingKey:
			on = agentswitch.On(row.ValuePlain)
		case retiredEnabledKey:
			hadAgents = agentswitch.On(row.ValuePlain)
		}
	}
	if on && !hadAgents {
		var chats int64
		if err := tx.Model(&models.Channel{}).Where("tenant_id = ? AND channel_type IN ?", tenantID, ChatChannelTypes).Count(&chats).Error; err != nil {
			return err
		}
		if on = chats > 0; on {
			// In its own savepoint: agents that cannot be made for one tenant
			// must not stop the release for all. Its chats then stay with
			// people, and the health check of the channel says why.
			if err := tx.Transaction(func(tx *gorm.DB) error { return ensureAnsweringTeam(tx, tenantID) }); err != nil {
				log.Printf("[agents] WARNING tenant %s: its AI Engine bot could not become agents: %v", tenantID, err)
			}
		}
	}
	if err := agentswitch.Set(tx, tenantID, on); err != nil {
		return err
	}
	retired := models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: retiredEnabledKey, ValuePlain: "true"}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&retired).Error; err != nil {
		return err
	}
	log.Printf("[agents] tenant %s: AI Agents on=%t (answered by agents before: %t)", tenantID, on, hadAgents)
	return nil
}

// ensureAnsweringTeam gives the tenant an active default team with an agent
// for customers and one for staff, adding only what is missing: the AI Engine
// bot answered both, whatever teams had been prepared for the day agents
// would be turned on.
func ensureAnsweringTeam(tx *gorm.DB, tenantID string) error {
	if err := lockTenantForTeamChange(tx, tenantID); err != nil {
		return err
	}
	missing := []string{AudienceCustomer, AudienceStaff}
	var team models.AITeam
	err := tx.Where("tenant_id = ? AND is_default = ? AND is_active = ? AND kind = ?", tenantID, true, true, "").Order("created_at").Take(&team).Error
	switch {
	case err == nil:
		members, err := loadMembers(tx, tenantID, team.ID, true)
		if err != nil {
			return err
		}
		missing = slices.DeleteFunc(missing, func(audience string) bool {
			return slices.ContainsFunc(members, func(a Agent) bool { return a.Serves(audience) })
		})
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	return createDefaultTeam(tx, tenantID, "", missing)
}
