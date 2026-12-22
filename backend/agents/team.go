package agents

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// TeamOptions are per-team knobs stored as JSON.
type TeamOptions struct {
	// StickyMinutes keeps the agent answering a chat for this long after
	// its last turn (0 = the chat session's own timeout).
	StickyMinutes int `json:"sticky_minutes,omitempty"`
	// DisableHandoff stops agents from passing a turn to a teammate.
	DisableHandoff bool `json:"disable_handoff,omitempty"`
	// Sales holds the sales coordinator's settings (nil on other teams).
	Sales *SalesOptions `json:"sales,omitempty"`
}

// Report levels of the sales coordinator: what the person in charge of a
// mission is told in a private Zalo message.
const (
	SalesReportKey  = "key"  // deal closed, order written, customer declined, bot stuck
	SalesReportAll  = "all"  // the above and every price the bot offers
	SalesReportNone = "none" // nothing (the alert group still is)
)

// SalesOptions configure how sales agents work with the person in charge of
// a mission.
type SalesOptions struct {
	// NoManagerQuestions stops the bot asking the person in charge for
	// direction (the ask tool is not offered).
	NoManagerQuestions bool `json:"no_manager_questions,omitempty"`
	// QuestionHours is how long a question waits for an answer (0 = 4).
	QuestionHours int `json:"question_hours,omitempty"`
	// Report is one of SalesReport* ("" = key).
	Report string `json:"report,omitempty"`
	// ContactChannelID is the Zalo OA or personal Zalo channel the bot uses
	// to message the person in charge ("" = the only active Zalo OA).
	ContactChannelID string `json:"contact_channel_id,omitempty"`
	// ContextOff stops pre-loading the customer's ERP data into the sales
	// agent's prompt (the agent still calls the tools itself).
	ContextOff bool `json:"context_off,omitempty"`
	// ContextTools are the read tools whose answers are pre-loaded into the
	// sales agent's prompt when a customer with a mission writes, each only
	// when the agent has that tool and the chat's ERP permissions allow it
	// (empty = SalesContextDefault).
	ContextTools []string `json:"context_tools,omitempty"`
}

// SalesContextTools are the read tools a sales agent's customer context may
// pre-load, in prompt order. SalesContextDefault is the default choice (debt
// is opt-in: it reads Cloudify live and is sensitive).
var (
	SalesContextTools   = []string{ToolPurchaseHistory, ToolRecommendProducts, ToolLookupDebt}
	SalesContextDefault = []string{ToolPurchaseHistory, ToolRecommendProducts}
)

// SalesSettings returns the sales coordinator settings with defaults.
func (o TeamOptions) SalesSettings() SalesOptions {
	out := SalesOptions{}
	if o.Sales != nil {
		out = *o.Sales
	}
	if out.QuestionHours <= 0 {
		out.QuestionHours = 4
	}
	switch out.Report {
	case SalesReportKey, SalesReportAll, SalesReportNone:
	default:
		out.Report = SalesReportKey
	}
	// Known tools only, in prompt order, each once.
	var tools []string
	for _, name := range SalesContextTools {
		for _, picked := range out.ContextTools {
			if strings.TrimSpace(picked) == name {
				tools = append(tools, name)
				break
			}
		}
	}
	if len(tools) == 0 {
		tools = append([]string(nil), SalesContextDefault...)
	}
	out.ContextTools = tools
	return out
}

// Team is a decoded models.AITeam with its active members in order.
type Team struct {
	ID             string      `json:"id"`
	TenantID       string      `json:"tenant_id"`
	Name           string      `json:"name"`
	Kind           string      `json:"kind"`
	PersonaPrompt  string      `json:"persona_prompt"`
	RouterPrompt   string      `json:"router_prompt"`
	DefaultAgentID string      `json:"default_agent_id"`
	IsDefault      bool        `json:"is_default"`
	IsActive       bool        `json:"is_active"`
	Options        TeamOptions `json:"options"`
	Members        []Agent     `json:"members"`
	// SavedAt is when the team was last saved.
	SavedAt time.Time `json:"-"`
}

// TeamFromModel decodes a stored team; members are filled by the caller.
func TeamFromModel(m models.AITeam) Team {
	t := Team{
		ID: m.ID, TenantID: m.TenantID, Name: m.Name, Kind: m.Kind, PersonaPrompt: m.PersonaPrompt,
		RouterPrompt: m.RouterPrompt, DefaultAgentID: m.DefaultAgentID,
		IsDefault: m.IsDefault, IsActive: m.IsActive, SavedAt: m.UpdatedAt,
	}
	if m.Options != "" {
		_ = json.Unmarshal([]byte(m.Options), &t.Options)
	}
	return t
}

// IsSales reports whether the team is the sales coordinator.
func (t Team) IsSales() bool { return t.Kind == KindSales }

// Candidates returns the active members that may answer someone of
// audience, in team order.
func (t Team) Candidates(audience string) []Agent {
	out := make([]Agent, 0, len(t.Members))
	for _, a := range t.Members {
		if a.IsActive && a.Serves(audience) {
			out = append(out, a)
		}
	}
	return out
}

// Selection is the agent chosen to answer a turn.
type Selection struct {
	Team  Team
	Agent Agent
	// Candidates are the team's agents for the sender's audience; more than
	// one means the coordinator chose among them.
	Candidates []Agent
	// Reason is a short note for logs and the test console.
	Reason string
	// SalesTeam is the sales coordinator, when a customer's mission put its
	// sales agent among the candidates (Plan.WithSales): that agent then
	// speaks in the sales coordinator's voice.
	SalesTeam *Team
}

// Pick chooses the agent for a turn without asking a model: the only
// candidate, else the team default when it fits, else the first candidate.
// ok is false when no member serves the audience.
func (t Team) Pick(audience string) (Selection, bool) {
	candidates := t.Candidates(audience)
	if len(candidates) == 0 {
		return Selection{}, false
	}
	sel := Selection{Team: t, Candidates: candidates}
	if len(candidates) == 1 {
		sel.Agent, sel.Reason = candidates[0], "only_agent"
		return sel, true
	}
	for _, a := range candidates {
		if a.ID == t.DefaultAgentID {
			sel.Agent, sel.Reason = a, "team_default"
			return sel, true
		}
	}
	sel.Agent, sel.Reason = candidates[0], "first_member"
	return sel, true
}

// voice is the team whose persona the agent speaks with: a sales agent
// brought in by a customer's mission keeps its own coordinator's.
func (s Selection) voice() Team {
	if s.SalesTeam != nil && s.Agent.IsSales() {
		return *s.SalesTeam
	}
	return s.Team
}

// SavedAt is when what the turn is planned with, the agent and the team it
// speaks for, was last saved, in Unix milliseconds; 0 when not known.
func (s Selection) SavedAt() int64 {
	if s.Agent.SavedAt.IsZero() {
		return 0
	}
	return max(s.Agent.SavedAt.UnixMilli(), s.voice().SavedAt.UnixMilli())
}

// SystemPrompt is the agent's base prompt for this team: the team's shared
// voice, then the agent's own prompt. Context sections (customer card, cart,
// complaints...) are appended by the caller as before. With no persona the
// result is the agent prompt unchanged. An agent that reads its guides on
// demand starts with the core prompt (how to work and read guides) when it
// has a prompt; an empty prompt still leaves the flow's own prompt in place.
func (s Selection) SystemPrompt() string {
	persona := strings.TrimSpace(s.voice().PersonaPrompt)
	prompt := s.Agent.SystemPrompt
	if persona != "" && strings.TrimSpace(prompt) == "" {
		prompt = persona
	} else if persona != "" {
		prompt = persona + "\n\n" + prompt
	}
	if s.Agent.GuidesOnDemand() && strings.TrimSpace(prompt) != "" {
		prompt = agentCorePrompt + "\n\n" + prompt
	}
	return prompt
}

// FlowFor returns the Langflow flow the agent runs on for tier: its own
// flow when set, else the tenant's AI Engine flow for the tier.
func (a Agent) FlowFor(tierFlowID string) string {
	if a.LangflowFlowID != "" {
		return a.LangflowFlowID
	}
	return tierFlowID
}
