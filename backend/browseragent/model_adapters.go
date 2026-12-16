package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
)

// NativeModel makes one provider request for one Browser Tasks decision. The
// shared executor owns the multi-round loop and runs the returned tool call.
type NativeModel struct {
	Caller   ai.ToolCaller
	Provider string
	Model    string
}

func (m NativeModel) Complete(ctx context.Context, in ModelRequest) (ModelResult, error) {
	if m.Caller == nil {
		return ModelResult{}, errors.New("native browser model is not configured")
	}
	resp, err := m.Caller.ChatWithTools(ctx, ai.ToolChatRequest{
		System:   in.System,
		Messages: []ai.ToolChatMessage{{Role: ai.RoleUser, Text: in.Input}},
		Tools:    in.Tools, MaxOutputTokens: in.MaxOutputTokens,
	})
	if err != nil {
		return ModelResult{}, fmt.Errorf("complete browser %s with native model: %w", in.Phase, err)
	}
	if len(resp.ToolCalls) > 1 {
		return ModelResult{}, fmt.Errorf("native browser model returned %d tool calls; expected at most one", len(resp.ToolCalls))
	}

	provider, model := resp.Provider, resp.Model
	if provider == "" {
		provider = m.Provider
	}
	if model == "" {
		model = m.Model
	}
	result := ModelResult{
		Text: resp.Content,
		Usage: agents.Usage{
			Provider: provider, Model: model,
			InputTokens: resp.InputTokens, OutputTokens: resp.OutputTokens,
			HasUsage:        resp.InputTokens > 0 || resp.OutputTokens > 0,
			ReportedCostUSD: resp.ReportedCostUSD,
		},
	}
	if len(resp.ToolCalls) == 1 {
		call := resp.ToolCalls[0]
		result.ToolCall = &call
	}
	return result, nil
}

// LangflowCall runs the Browser Tasks flow selected for the agent. The caller
// binds tenant URL, API key, flow ID, and session policy outside this adapter.
type LangflowCall func(ctx context.Context, input string) (engine.LangflowResult, error)

type LangflowModel struct {
	Call LangflowCall
}

type langflowTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type langflowDecisionRequest struct {
	Phase           string         `json:"phase"`
	System          string         `json:"system"`
	Input           string         `json:"input"`
	Tools           []langflowTool `json:"tools"`
	MaxOutputTokens int            `json:"max_output_tokens"`
}

// Complete sends one self-contained decision envelope to Langflow. The flow
// must return either the phase's domain JSON or an executor action object. The
// shared executor validates and interprets that text, so Langflow never calls
// Playwright directly.
func (m LangflowModel) Complete(ctx context.Context, in ModelRequest) (ModelResult, error) {
	if m.Call == nil {
		return ModelResult{}, errors.New("langflow browser model is not configured")
	}
	tools := make([]langflowTool, 0, len(in.Tools))
	for _, tool := range in.Tools {
		parameters := tool.Parameters
		if parameters == nil {
			parameters = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, langflowTool{
			Name: tool.Name, Description: tool.Description, Parameters: parameters,
		})
	}
	payload, err := json.Marshal(langflowDecisionRequest{
		Phase: in.Phase, System: in.System, Input: in.Input,
		Tools: tools, MaxOutputTokens: in.MaxOutputTokens,
	})
	if err != nil {
		return ModelResult{}, fmt.Errorf("encode langflow browser request: %w", err)
	}
	resp, err := m.Call(ctx, string(payload))
	if err != nil {
		return ModelResult{}, fmt.Errorf("complete browser %s with langflow: %w", in.Phase, err)
	}
	return ModelResult{
		Text: resp.Text,
		Usage: agents.Usage{
			Provider: resp.Provider, Model: resp.Model,
			InputTokens: resp.InputTokens, OutputTokens: resp.OutputTokens,
			HasUsage: resp.HasUsage, ReportedCostUSD: resp.ReportedCostUSD,
		},
	}, nil
}
