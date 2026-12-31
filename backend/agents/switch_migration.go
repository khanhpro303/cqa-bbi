package agents

import (
	"context"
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
	// tenant had both. Nothing reads it now; turnOn keeps it on so that a
	// release rolled back to that choice still answers with agents.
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
	// Someone may be using either switch on the release that is stopping.
	if err := lockTenantForTeamChange(tx, tenantID); err != nil {
		return err
	}
	var rows []models.AppSetting
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND setting_key IN ?", tenantID,
		[]string{agentswitch.SettingKey, retiredEnabledKey}).Find(&rows).Error; err != nil {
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
			if err := ensureAnsweringTeams(tx, tenantID); err != nil {
				return err
			}
		}
	}
	// A tenant that stays off keeps the retired switch as it was: it has no
	// agents yet, so a release rolled back would have nobody to answer with.
	var err error
	if on {
		err = turnOn(tx, tenantID)
	} else {
		err = agentswitch.Set(tx, tenantID, false)
	}
	if err != nil {
		return err
	}
	log.Printf("[agents] tenant %s: AI Agents on=%t (answered by agents before: %t)", tenantID, on, hadAgents)
	return nil
}

// turnOn stores the switch as on, together with the retired one.
func turnOn(tx *gorm.DB, tenantID string) error {
	if err := agentswitch.Set(tx, tenantID, true); err != nil {
		return err
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: retiredEnabledKey, ValuePlain: "true"}).Error
}

// ensureAnsweringTeams gives every team that a chat reaches, the default one
// and those set on channels, an agent for customers and one for staff, adding
// only what is missing: the AI Engine bot answered both on every channel,
// whatever teams had been prepared for the day agents would be turned on.
// The caller holds the tenant's team lock.
func ensureAnsweringTeams(tx *gorm.DB, tenantID string) error {
	onChannels := tx.Session(&gorm.Session{NewDB: true}).Model(&models.Channel{}).Select("ai_team_id").
		Where("tenant_id = ? AND channel_type IN ? AND ai_team_id IS NOT NULL", tenantID, ChatChannelTypes)
	var teams []models.AITeam
	if err := tx.Where("tenant_id = ? AND is_active = ? AND kind = ? AND (is_default = ? OR id IN (?))", tenantID, true, "", true, onChannels).
		Order("created_at, id").Find(&teams).Error; err != nil {
		return err
	}
	hasDefault := false
	for _, team := range teams {
		hasDefault = hasDefault || team.IsDefault
		members, err := loadMembers(tx, tenantID, team.ID, true)
		if err != nil {
			return err
		}
		missing := slices.DeleteFunc([]string{AudienceCustomer, AudienceStaff}, func(audience string) bool {
			return slices.ContainsFunc(members, func(a Agent) bool { return a.Serves(audience) })
		})
		if len(missing) == 0 {
			continue
		}
		// The flow that answered keeps answering.
		ids, err := firstAgents(tx, tenantID, "", missing, langflowRuntime)
		if err != nil {
			return err
		}
		if err := joinTeam(tx, team, "", ids); err != nil {
			return err
		}
	}
	if hasDefault {
		return nil
	}
	return createDefaultTeam(tx, tenantID, "", langflowRuntime)
}
