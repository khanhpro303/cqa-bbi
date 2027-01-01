package agents

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/engine"
)

// ApplyTo signs the selected agent into the turn's permission context: the
// ERP MCP server then lists and serves only the agent's tools, and
// search_knowledge reads only its tagged documents. Identity, tier and
// data scope in the context are left as the caller resolved them.
func (s Selection) ApplyTo(p *engine.GroupPermissionContext) {
	p.AgentKey = s.Agent.Key
	p.AgentTools = append([]string{}, s.Agent.Tools...)
	p.KnowledgeTags = append([]string(nil), s.Agent.KnowledgeTags...)
	p.AgentGuideID = ""
	if s.Agent.GuidesOnDemand() {
		// The guide tool comes with on-demand guides: it is not ticked.
		p.AgentGuideID = s.Agent.ID
		if !slices.Contains(p.AgentTools, ToolReadAgentPlaybook) {
			p.AgentTools = append(p.AgentTools, ToolReadAgentPlaybook)
		}
	}
	// Long-term memory comes with the verified staff member, whatever the
	// agent: it is a capability of the harness, not a ticked tool. So do
	// their own assistants, with the right to have them.
	add := func(tools []string) {
		for _, tool := range tools {
			if !slices.Contains(p.AgentTools, tool) {
				p.AgentTools = append(p.AgentTools, tool)
			}
		}
	}
	if p.AgentType == TierPrivate && p.StaffUserID != "" {
		// The app's modules, for a staff member with an app account: what
		// they may read is checked against their pages at each call.
		add([]string{ToolAppRead})
	}
	if p.AgentType == TierPrivate && ((p.InStaffInbox() && p.StaffUserID != "") || (p.StaffMessage != nil && p.StaffMessage.UserID != "")) {
		// The buttons of the app's pages, the Messages page's first, and work for
		// the company's agents: their right to each is checked at each call.
		add([]string{ToolMessageCustomer})
		add(StaffAppTools)
	}
	if _, _, ok := p.MemoryOwner(); ok {
		add(MemoryTools)
	}
	if p.InStaffInbox() {
		add([]string{ToolInternalGroups})
		if s.Agent.HasTool(ToolInternalWorkCommit) {
			add(InternalNoticeTools)
		}
	}
	if p.Assistants != nil && p.AgentType == TierPrivate {
		add(AssistantTools)
	}
	if p.SecondBrain != nil && p.AgentType == TierPrivate {
		add(SecondBrainTools)
	}
}

// ComesWithTurn reports whether name is a tool the harness gives a turn of
// the agent on tier without it being ticked: the ones ApplyTo signs into the
// permission token. The ERP MCP server still decides, from that token,
// whether this turn has it (memory needs a verified staff member, their
// assistants the right to have them, the vault the right to train it, the
// internal groups their own inbox, the app's modules an app account that may
// open their pages, messages to customers the right to answer them, the
// buttons of its pages the rights those take).
func (a Agent) ComesWithTurn(name, tier string) bool {
	return (name == ToolReadAgentPlaybook && a.GuidesOnDemand()) || (tier == TierPrivate && (IsMemoryTool(name) || IsAssistantTool(name) ||
		IsSecondBrainTool(name) || name == ToolInternalGroups || name == ToolAppRead || name == ToolMessageCustomer || slices.Contains(StaffAppTools, name) || (slices.Contains(InternalNoticeTools, name) && a.HasTool(ToolInternalWorkCommit))))
}

// Runtime runs one agent turn. The Langflow runtime sends the composed
// prompt to a Langflow flow; the native runtime (separate work) calls the
// provider with the agent's tools directly.
type Runtime interface {
	Run(ctx context.Context, in RunInput) (RunResult, error)
}

// RunInput is everything a runtime needs for one turn.
type RunInput struct {
	Agent Agent
	// Tier is the security tier of the sender ("public" | "private").
	Tier      string
	SessionID string
	SenderID  string
	// Input is the user's message, with group context when there is one.
	Input string
	// SystemPrompt is already composed (team voice, agent prompt, context).
	SystemPrompt string
	// History is the recent conversation from chat memory, for runtimes
	// that do not keep their own (the native runtime).
	History []chatmemory.RecentTurn
	// PermissionToken is signed with the agent applied (Selection.ApplyTo).
	PermissionToken string
	// AgentToken authenticates the bot to the ERP MCP server for its tier.
	AgentToken   string
	CustomerCode string
	Deadline     time.Time
	// Meter requests runtime statistics for an evaluation turn.
	Meter *MeterOptions
	// Langflow connection for the Langflow runtime; FlowID is already the
	// agent's flow (Agent.FlowFor).
	LangflowURL    string
	LangflowAPIKey string
	FlowID         string
}

// Usage is what a turn cost.
type Usage struct {
	Provider        string
	Model           string
	InputTokens     int
	OutputTokens    int
	HasUsage        bool
	ReportedCostUSD *float64
}

// MeterOptions controls the native runtime meter for a single turn.
type MeterOptions struct {
	Feedback bool // Make the budget visible to the model.
}

// TurnMeter describes a native turn without including prompts or tool data.
type TurnMeter struct {
	Feedback        bool  `json:"feedback"`
	ElapsedMS       int64 `json:"elapsed_ms"`
	ModelRounds     int   `json:"model_rounds"`
	UsageRounds     int   `json:"usage_rounds"`
	ToolCalls       int   `json:"tool_calls"`
	ToolCallLimit   int   `json:"tool_call_limit"`
	LastInputTokens int   `json:"last_input_tokens,omitempty"`
}

// RunResult is a runtime's answer.
type RunResult struct {
	Text string
	// SePayReportPNG travels only in memory to a verified staff DM.
	SePayReportPNG []byte `json:"-"`
	// Handoff is the key of the teammate the agent passed the turn to, or "".
	Handoff string
	Usage   Usage
	Meter   *TurnMeter
}

// LangflowRuntime runs agents on the tenant's Langflow flows.
type LangflowRuntime struct {
	Client *engine.LangflowClient
}

// ErrNoFlow means the agent has no Langflow flow to run on.
var ErrNoFlow = errors.New("agent has no Langflow flow")

// ErrPermanent marks a runtime error that trying again will not fix: no API
// key for the agent's provider, a model id the provider does not know, a
// refused key. Callers answer with their fallback instead of retrying.
var ErrPermanent = errors.New("agent runtime error is permanent")

// Run sends the turn to the agent's flow.
func (r LangflowRuntime) Run(ctx context.Context, in RunInput) (RunResult, error) {
	if r.Client == nil {
		return RunResult{}, errors.New("langflow client not configured")
	}
	if in.FlowID == "" || in.LangflowURL == "" {
		return RunResult{}, ErrNoFlow
	}
	if !in.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, in.Deadline)
		defer cancel()
	}
	res, err := r.Client.RunFlowWithCustomerUsage(ctx, in.SessionID, in.SenderID, in.Input,
		in.LangflowURL, in.LangflowAPIKey, in.FlowID, in.CustomerCode, in.PermissionToken, in.AgentToken, in.SystemPrompt)
	if err != nil {
		return RunResult{}, err
	}
	return RunResult{
		Text: res.Text,
		Usage: Usage{
			Provider: res.Provider, Model: res.Model, InputTokens: res.InputTokens,
			OutputTokens: res.OutputTokens, HasUsage: res.HasUsage, ReportedCostUSD: res.ReportedCostUSD,
		},
	}, nil
}

var (
	runtimesMu sync.RWMutex
	runtimes   = map[string]Runtime{}
)

// RegisterRuntime makes a runtime available to agents under name. The
// Langflow runtime needs no registration: every agent can fall back to the
// AI Engine flows. A nil r removes the runtime.
func RegisterRuntime(name string, r Runtime) {
	runtimesMu.Lock()
	defer runtimesMu.Unlock()
	if r == nil {
		delete(runtimes, name)
		return
	}
	runtimes[name] = r
}

// RuntimeFor returns the registered runtime for name.
func RuntimeFor(name string) (Runtime, bool) {
	runtimesMu.RLock()
	defer runtimesMu.RUnlock()
	r, ok := runtimes[name]
	return r, ok
}

// RuntimeAvailable reports whether agents may be saved with runtime name.
func RuntimeAvailable(name string) bool {
	if name == "" || name == RuntimeLangflow {
		return true
	}
	_, ok := RuntimeFor(name)
	return ok
}

// NativeRuntime returns the runtime that answers the turn without Langflow:
// the answering agent runs on runtime "native" and this server has it
// installed. Otherwise the turn runs on Langflow as before (an agent saved
// as native while the runtime is missing keeps working on the tier's flow).
func (p Plan) NativeRuntime() (Runtime, bool) {
	sel, ok := p.Agent()
	if !ok || sel.Agent.Runtime != RuntimeNative {
		return nil, false
	}
	return RuntimeFor(RuntimeNative)
}
