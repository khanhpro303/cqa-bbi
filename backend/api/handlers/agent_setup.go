package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/vietbui/chat-quality-agent/agentreview"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db"
)

// agentSetup is what an agent is given on a tier when it speaks for team, from
// the prompt preview of the agent editor. The same settings give the same
// setup, so its text can name a version (agentsession.SetupID).
func agentSetup(ctx context.Context, tenantID string, agent agents.Agent, team agents.Team, tier string) agentreview.Setup {
	preview := buildPromptPreview(ctx, tenantID, agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Team: team, Agent: agent}}, tier)
	options := agent.Options
	options.Playbooks = nil // their text is in the parts, as the agent reads it
	return agentreview.Setup{
		Name: agent.Name, Audience: agent.Audience, Tier: tier, TeamID: team.ID,
		Runtime: agent.Runtime, FlowID: agent.LangflowFlowID, Provider: agent.Provider, Model: agent.Model,
		Tools: agent.Tools, KnowledgeTags: agent.KnowledgeTags, Options: options,
		Parts: slices.Concat(preview.Parts, preview.Context),
	}
}

// AgentRunSetup is the agentsession.SetupSource of the app: the setup of a run
// that just started. An agent or team saved after the turn was planned gives
// ErrSetupChanged, so a run is never named after a setup it did not have.
func AgentRunSetup(ctx context.Context, ref agentsession.SetupRef) (string, error) {
	agent, err := agents.GetAgent(ctx, ref.TenantID, ref.AgentID)
	var team agents.Team
	if err == nil && ref.TeamID != "" {
		team, err = agents.TeamByID(ctx, ref.TenantID, ref.TeamID)
	}
	if errors.Is(err, agents.ErrNotFound) {
		return "", agentsession.ErrSetupChanged
	}
	if err != nil {
		return "", err
	}
	if (agents.Selection{Team: team, Agent: agent}).SavedAt() != ref.SavedAt {
		return "", agentsession.ErrSetupChanged
	}
	raw, err := json.Marshal(agentSetup(ctx, ref.TenantID, agent, team, cmp.Or(ref.Tier, agents.TierPublic)))
	return string(raw), err
}

// setUpReviewRuns adds to each run what its agent was given when it ran, if
// that was kept, and what the agent is given now (none when it is gone). Runs
// with the same setup share it.
func setUpReviewRuns(ctx context.Context, tenantID string, runs []agentreview.Run) error {
	var ids []string
	for _, run := range runs {
		if id := run.Session.Agent.Setup; id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	bodies, err := agentsession.Setups(ctx, db.DB, tenantID, ids)
	if err != nil {
		return err
	}
	kept := map[string]*agentreview.Setup{}
	for id, body := range bodies {
		var setup agentreview.Setup
		if err := json.Unmarshal([]byte(body), &setup); err != nil {
			return err
		}
		kept[id] = &setup
	}
	current := map[string]*agentreview.Setup{}
	for i := range runs {
		ref := runs[i].Session.Agent
		runs[i].Setup = kept[ref.Setup]
		if ref.ID == "" {
			continue
		}
		agent, err := agents.GetAgent(ctx, tenantID, ref.ID)
		if errors.Is(err, agents.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		team, err := reviewTeam(ctx, tenantID, agent, runs[i])
		if err != nil {
			return err
		}
		tier := cmp.Or(ref.Tier, agents.TierPublic)
		key := agent.ID + "\x00" + tier + "\x00" + team.ID
		if current[key] == nil {
			setup := agentSetup(ctx, tenantID, agent, team, tier)
			current[key] = &setup
		}
		runs[i].Now = current[key]
	}
	return nil
}

// reviewTeam is the team whose persona the agent of a run speaks with: the one
// kept with the run, else the sales team for a sales agent, else the team of
// the run's channel when the agent is in it.
func reviewTeam(ctx context.Context, tenantID string, agent agents.Agent, run agentreview.Run) (agents.Team, error) {
	if run.Setup != nil && run.Setup.TeamID != "" {
		team, err := agents.TeamByID(ctx, tenantID, run.Setup.TeamID)
		if !errors.Is(err, agents.ErrNotFound) {
			return team, err
		}
	}
	if agent.IsSales() {
		team, _, err := agents.SalesTeam(ctx, tenantID)
		return team, err
	}
	channelID := ""
	if channel := run.Session.Channel; channel != nil {
		channelID = channel.ID
	}
	team, _, err := agents.TeamForChannel(ctx, tenantID, channelID)
	if err != nil || !slices.ContainsFunc(team.Members, func(a agents.Agent) bool { return a.ID == agent.ID }) {
		return agents.Team{}, err
	}
	return team, nil
}
