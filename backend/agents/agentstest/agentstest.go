// Package agentstest gives tests of other packages an agent that answers.
package agentstest

import (
	"context"
	"slices"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Agent serves customers and staff on Langflow with every tool, reads its
// rules in the prompt and has no flow of its own.
func Agent(prompt string) agents.Agent {
	return agents.Agent{ID: "fixture-agent", Key: "tro-ly", Name: "Trợ lý", Audience: agents.AudienceAll,
		Runtime: agents.RuntimeLangflow, SystemPrompt: prompt, Tools: agents.AllToolNames(), IsActive: true,
		Options: agents.Options{InlineGuides: true}}
}

// Plan answers a turn with Agent(prompt).
func Plan(prompt string) agents.Plan {
	a := Agent(prompt)
	return agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: a, Candidates: []agents.Agent{a}}}
}

// Row is a as stored.
func Row(a agents.Agent, tenantID string) models.AIAgent {
	row := models.AIAgent{ID: a.ID, TenantID: tenantID}
	a.ApplyTo(&row)
	return row
}

// Serve is a query callback for a test without a database: it fills the rows
// a turn reads to find who answers, with AI Agents on and Agent(prompt) in the
// default team. It reports whether the query was only about that; settings
// may need more rows.
func Serve(tx *gorm.DB, tenantID, prompt string) bool {
	on := models.AppSetting{TenantID: tenantID, SettingKey: agentswitch.SettingKey, ValuePlain: "true"}
	a := Agent(prompt)
	switch row := tx.Statement.Dest.(type) {
	case *models.AppSetting:
		if !slices.Contains(tx.Statement.Vars, any(agentswitch.SettingKey)) {
			return false
		}
		*row = on
	case *[]models.AppSetting:
		*row = append(*row, on)
		return false
	case *models.AITeam:
		*row = models.AITeam{ID: "fixture-team", TenantID: tenantID, DefaultAgentID: a.ID, IsDefault: true, IsActive: true}
	case *[]models.AITeamMember:
		*row = []models.AITeamMember{{TeamID: "fixture-team", AgentID: a.ID, TenantID: tenantID, Enabled: true}}
	case *[]models.AIAgent:
		*row = []models.AIAgent{Row(a, tenantID)}
	default:
		return false
	}
	return true
}

// TurnOn turns AI Agents on for a tenant of the test's database (db.DB), as an
// owner does: the two default agents then answer in the default team.
func TurnOn(ctx context.Context, tenantID string) error {
	if err := db.DB.WithContext(ctx).AutoMigrate(&models.AppSetting{}, &models.AIAgent{}, &models.AIAgentRevision{},
		&models.AITeam{}, &models.AITeamMember{}); err != nil {
		return err
	}
	return agents.SetEnabled(ctx, tenantID, "", true)
}
