package agents

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Each tenant moves to the one switch as it was being served: a bot that
// answered keeps answering, one that was stopped stays stopped.
func TestMigrateSingleSwitchMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	const public, internal = "Prompt khách của bot cũ", "Prompt nội bộ của bot cũ"

	set := func(tenantID, key, value string) {
		must(t, db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: key, ValuePlain: value}).Error)
	}
	oldBot, oldChannels := seedTenant(t, public, internal) // no switch row: the old bot was on by default
	stopped, _ := seedTenant(t, public, internal)
	set(stopped, agentswitch.SettingKey, "false")
	set(stopped, retiredEnabledKey, "true")
	withAgents, _ := seedTenant(t, public, internal)
	set(withAgents, agentswitch.SettingKey, "true")
	set(withAgents, retiredEnabledKey, "true")
	noChat, noChatChannels := seedTenant(t, public, internal)
	must(t, db.DB.Where("id IN ?", noChatChannels[:2]).Delete(&models.Channel{}).Error)

	// Prepared for later: the default team serves customers only, and the
	// staff agent is switched off.
	prepared, preparedChannels := seedTenant(t, public, internal)
	set(prepared, retiredEnabledKey, "false")
	_, err := EnsureDefaults(ctx, prepared, "admin")
	must(t, err)
	must(t, db.DB.Model(&models.AIAgent{}).Where("tenant_id = ? AND `key` = ?", prepared, LegacyStaffAgentKey).Update("is_active", false).Error)
	must(t, db.DB.Model(&models.AIAgent{}).Where("tenant_id = ? AND `key` = ?", prepared, LegacyCustomerAgentKey).Update("system_prompt", "Prompt đã soạn").Error)

	// Also prepared: one channel already has its own team, for customers only,
	// and a sales agent took the key of the first customer agent.
	assigned, assignedChannels := seedTenant(t, public, internal)
	_, err = SaveAgent(ctx, assigned, "admin", Agent{Key: LegacyCustomerAgentKey, Name: "Sales", Kind: KindSales, SystemPrompt: "Bán hàng", IsActive: true})
	must(t, err)
	debt, err := SaveAgent(ctx, assigned, "admin", Agent{Key: "cong-no", Name: "Công nợ", Audience: AudienceCustomer, SystemPrompt: "Nhắc nợ", IsActive: true})
	must(t, err)
	team, err := SaveTeam(ctx, assigned, "admin", TeamInput{Name: "Công nợ", DefaultAgentID: debt.ID, Members: []MemberInput{{AgentID: debt.ID, Enabled: true}}})
	must(t, err)
	must(t, SetChannelTeam(ctx, assigned, assignedChannels[0], team.ID))

	// AutoMigrate ran on this database before; let the move run again.
	reset := func() {
		must(t, db.DB.Where(&models.DataMigration{Key: singleSwitchMigrationKey}).Delete(&models.DataMigration{}).Error)
	}
	reset()
	t.Cleanup(reset)
	must(t, MigrateSingleSwitch(ctx))

	for name, tc := range map[string]struct {
		tenantID string
		want     bool
	}{
		"old bot answering": {oldBot, true}, "bots stopped": {stopped, false}, "agents answering": {withAgents, true},
		"no chat channel": {noChat, false}, "agents prepared": {prepared, true}, "channel with its own team": {assigned, true},
	} {
		if on, err := Enabled(ctx, tc.tenantID); err != nil || on != tc.want {
			t.Errorf("%s: on = %t %v, want %t", name, on, err, tc.want)
		}
		// A release rolled back to the two switches answers with agents where
		// there are some.
		var retired string
		must(t, db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", tc.tenantID, retiredEnabledKey).Pluck("value_plain", &retired).Error)
		if want := map[bool]string{true: "", false: "true"}[tc.tenantID == noChat]; retired != want {
			t.Errorf("%s: retired switch = %q, want %q", name, retired, want)
		}
	}
	for tier, want := range map[string]struct{ key, prompt, preparedPrompt string }{
		TierPublic:  {LegacyCustomerAgentKey, public, "Prompt đã soạn"},
		TierPrivate: {LegacyStaffAgentKey, internal, internal},
	} {
		plan, err := PlanTurn(ctx, oldBot, oldChannels[0], tier)
		if err != nil || plan.AgentKey() != want.key || plan.Selection.Agent.SystemPrompt != want.prompt ||
			len(plan.Selection.Agent.Tools) != len(AllToolNames()) || plan.Selection.Agent.Runtime != RuntimeLangflow {
			t.Errorf("old bot, %s plan = %+v %v", tier, plan, err)
		}
		plan, err = PlanTurn(ctx, prepared, preparedChannels[1], tier)
		if err != nil || plan.AgentKey() != want.key || plan.Selection.Agent.SystemPrompt != want.preparedPrompt {
			t.Errorf("prepared agents, %s plan = %+v %v", tier, plan, err)
		}
	}
	// The channel's own team keeps its customer agent and now serves staff too.
	for _, tc := range []struct{ channel, tier, key, prompt string }{
		{assignedChannels[0], TierPublic, "cong-no", "Nhắc nợ"}, {assignedChannels[0], TierPrivate, LegacyStaffAgentKey, internal},
		{assignedChannels[1], TierPublic, LegacyCustomerAgentKey + "-2", public}, {assignedChannels[1], TierPrivate, LegacyStaffAgentKey, internal},
	} {
		plan, err := PlanTurn(ctx, assigned, tc.channel, tc.tier)
		if err != nil || plan.AgentKey() != tc.key || plan.Selection.Agent.SystemPrompt != tc.prompt {
			t.Errorf("channel with its own team, %s = %+v %v, want agent %s", tc.tier, plan, err, tc.key)
		}
	}
	var agents int64
	must(t, db.DB.Model(&models.AIAgent{}).Where("tenant_id IN ?", []string{stopped, withAgents, noChat}).Count(&agents).Error)
	if agents != 0 {
		t.Errorf("agents made for tenants that did not need them: %d", agents)
	}

	// Once only: a tenant turned off later stays off after a restart.
	must(t, SetEnabled(ctx, oldBot, "admin", false))
	must(t, MigrateSingleSwitch(ctx))
	if on, err := Enabled(ctx, oldBot); err != nil || on {
		t.Errorf("second start turned the tenant on again: %t %v", on, err)
	}
}
