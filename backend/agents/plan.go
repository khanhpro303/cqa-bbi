package agents

import (
	"context"
	"fmt"

	"github.com/vietbui/chat-quality-agent/engine"
)

// How a turn is answered.
const (
	// ModeAgent answers with Plan.Selection.
	ModeAgent = "agent"
	// ModeSilent leaves the chat to people: AI Agents is off, or the
	// channel's team has no agent for the sender's audience (for example a
	// staff-only account receiving a customer message). This is a setting,
	// not an error.
	ModeSilent = "silent"
)

// Plan says who answers a turn. Any plan but a ModeAgent one, the zero Plan
// included, has no agent and so no prompt, no tools and no rules.
type Plan struct {
	Mode      string
	Selection Selection
	// Reason is a short note for logs.
	Reason string
	// noGuides: the turn cannot read guides (WithoutGuideReading).
	noGuides bool
}

// WithoutGuideReading is the plan of a turn that cannot read the agent's
// guides, such as a guest signed to documents only: no guide index, and a
// section rule every agent follows stays in the prompt even when the AI
// mapped it to tools. A rule the administrator gated by tools is about
// tools the turn does not have, so it stays out as before.
func (p Plan) WithoutGuideReading() Plan {
	p.noGuides = true
	return p
}

// ForGrant is the plan as the signed grant g lets the turn use it: a grant
// that cannot read guides (engine.GroupPermissionContext.RestrictToKnowledge
// clears the guide grant) gets WithoutGuideReading.
func (p Plan) ForGrant(g *engine.GroupPermissionContext) Plan {
	if p.GuidesOnDemand() && (g == nil || g.AgentGuideID == "") {
		return p.WithoutGuideReading()
	}
	return p
}

// PlanTurn decides who answers a turn on channelID for tier. When the agent
// configuration cannot be resolved, the turn stays silent.
func PlanTurn(ctx context.Context, tenantID, channelID, tier string) (Plan, error) {
	enabled, err := Enabled(ctx, tenantID)
	if err != nil {
		return Plan{Mode: ModeSilent, Reason: "enabled_lookup_failed"}, err
	}
	if !enabled {
		return Plan{Mode: ModeSilent, Reason: "agents_off"}, nil
	}
	return ChannelPlan(ctx, tenantID, channelID, tier)
}

// ChannelPlan is PlanTurn without the AI Agents switch, for a console that
// tries the channel's agents before they are turned on.
func ChannelPlan(ctx context.Context, tenantID, channelID, tier string) (Plan, error) {
	team, ok, err := TeamForChannel(ctx, tenantID, channelID)
	if err != nil {
		return Plan{Mode: ModeSilent, Reason: "team_lookup_failed"}, err
	}
	if !ok {
		return Plan{Mode: ModeSilent, Reason: "no_team"}, nil
	}
	sel, ok := team.Pick(AudienceForTier(tier))
	if !ok {
		return Plan{Mode: ModeSilent, Selection: Selection{Team: team}, Reason: "no_agent_for_" + AudienceForTier(tier)}, nil
	}
	return Plan{Mode: ModeAgent, Selection: sel, Reason: sel.Reason}, nil
}

// Agent reports whether an agent answers, and which.
func (p Plan) Agent() (Selection, bool) {
	return p.Selection, p.Mode == ModeAgent
}

// AgentKey is the answering agent's key, or "" when no agent answers. Usage
// logs carry it so AI cost can be split per agent.
func (p Plan) AgentKey() string {
	if p.Mode != ModeAgent {
		return ""
	}
	return p.Selection.Agent.Key
}

// BasePrompt is the prompt the turn starts from before context is added:
// the agent's, with the team voice. Empty leaves a Langflow flow its own
// prompt.
func (p Plan) BasePrompt() string {
	if p.Mode != ModeAgent {
		return ""
	}
	return p.Selection.SystemPrompt()
}

// Allows reports whether the answering agent may call tool.
func (p Plan) Allows(tool string) bool {
	return p.Mode == ModeAgent && p.Selection.Agent.HasTool(tool)
}

// AllowsGroup reports whether the answering agent has any tool of a catalog
// group (ToolGroupProducts...). The worker uses it for work it does on the
// agent's behalf, such as adding product notes to the prompt.
func (p Plan) AllowsGroup(group string) bool {
	return p.Mode == ModeAgent && p.Selection.Agent.HasToolGroup(group)
}

// TakesOrders reports whether the answering agent runs the chat order cart.
func (p Plan) TakesOrders() bool {
	return p.Mode == ModeAgent && p.Selection.Agent.HasCartTools()
}

// Flow returns the Langflow flow for the turn: the agent's own flow when it
// has one, else tierFlowID. agentFlow is true when the agent's flow is used.
func (p Plan) Flow(tierFlowID string) (flowID string, agentFlow bool) {
	if p.Mode == ModeAgent && p.Selection.Agent.LangflowFlowID != "" {
		return p.Selection.Agent.LangflowFlowID, true
	}
	return tierFlowID, false
}

// Sign applies the agent to the permission context before it is signed (see
// Selection.ApplyTo). A plan without an agent leaves it no tool.
func (p Plan) Sign(perm *engine.GroupPermissionContext) {
	if p.Mode != ModeAgent {
		perm.RevokeTools()
		return
	}
	p.Selection.ApplyTo(perm)
}

// LogFields is "mode=… agent=… team=… reason=…" for routing log lines.
func (p Plan) LogFields() string {
	return fmt.Sprintf("agent_mode=%s agent=%s team=%s agent_reason=%s",
		p.Mode, p.Selection.Agent.Key, p.Selection.Team.ID, p.Reason)
}
