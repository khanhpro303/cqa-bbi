package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
)

type fakeToolCaller struct {
	request ai.ToolChatRequest
	result  ai.ToolChatResponse
	err     error
	calls   int
}

func (f *fakeToolCaller) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	f.calls++
	f.request = req
	return f.result, f.err
}

func TestNativeModelReturnsOneDecision(t *testing.T) {
	cost := 0.012
	call := ai.ToolCall{ID: "call-1", Name: "browser_snapshot", Arguments: json.RawMessage(`{}`)}
	fake := &fakeToolCaller{result: ai.ToolChatResponse{
		AIResponse: ai.AIResponse{Content: "progress", InputTokens: 30, OutputTokens: 7, ReportedCostUSD: &cost},
		ToolCalls:  []ai.ToolCall{call},
	}}
	tools := []ai.ToolSpec{{Name: "browser_snapshot", Parameters: map[string]any{"type": "object"}}}
	got, err := (NativeModel{Caller: fake, Provider: "openai", Model: "gpt-test"}).Complete(t.Context(), ModelRequest{
		Phase: "executor", System: "system", Input: "input", Tools: tools, MaxOutputTokens: 400,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 1 || fake.request.System != "system" || !reflect.DeepEqual(fake.request.Tools, tools) {
		t.Fatalf("unexpected native request: calls=%d request=%+v", fake.calls, fake.request)
	}
	if len(fake.request.Messages) != 1 || fake.request.Messages[0].Role != ai.RoleUser || fake.request.Messages[0].Text != "input" {
		t.Fatalf("native messages = %+v", fake.request.Messages)
	}
	if got.Text != "progress" || got.ToolCall == nil || !reflect.DeepEqual(*got.ToolCall, call) {
		t.Fatalf("native result = %+v", got)
	}
	if got.Usage.Provider != "openai" || got.Usage.Model != "gpt-test" || !got.Usage.HasUsage ||
		got.Usage.InputTokens != 30 || got.Usage.OutputTokens != 7 || got.Usage.ReportedCostUSD != &cost {
		t.Fatalf("native usage = %+v", got.Usage)
	}
}

func TestNativeModelRejectsSeveralToolCalls(t *testing.T) {
	fake := &fakeToolCaller{result: ai.ToolChatResponse{ToolCalls: []ai.ToolCall{{Name: "one"}, {Name: "two"}}}}
	if _, err := (NativeModel{Caller: fake}).Complete(t.Context(), ModelRequest{Phase: "executor"}); err == nil {
		t.Fatal("expected multiple tool calls to be rejected")
	}
}

func TestNativeModelPropagatesProviderError(t *testing.T) {
	fake := &fakeToolCaller{err: errors.New("provider down")}
	if _, err := (NativeModel{Caller: fake}).Complete(t.Context(), ModelRequest{Phase: "planner"}); err == nil || !errors.Is(err, fake.err) {
		t.Fatalf("error = %v", err)
	}
}

func TestLangflowModelSendsDecisionEnvelope(t *testing.T) {
	cost := 0.004
	var sent string
	model := LangflowModel{Call: func(_ context.Context, input string) (engine.LangflowResult, error) {
		sent = input
		return engine.LangflowResult{
			Text: `{"tool":"browser_snapshot","arguments":{}}`, Provider: "openrouter", Model: "test-model",
			InputTokens: 41, OutputTokens: 8, HasUsage: true, ReportedCostUSD: &cost,
		}, nil
	}}
	got, err := model.Complete(t.Context(), ModelRequest{
		Phase: "executor", System: "system", Input: `{"goal":"inspect"}`, MaxOutputTokens: 512,
		Tools: []ai.ToolSpec{
			{Name: "browser_snapshot", Description: "read page", Parameters: map[string]any{"type": "object"}},
			{Name: "browser_navigate", Parameters: nil},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Phase           string         `json:"phase"`
		System          string         `json:"system"`
		Input           string         `json:"input"`
		Tools           []langflowTool `json:"tools"`
		MaxOutputTokens int            `json:"max_output_tokens"`
	}
	if err := json.Unmarshal([]byte(sent), &envelope); err != nil {
		t.Fatalf("invalid envelope %q: %v", sent, err)
	}
	if envelope.Phase != "executor" || envelope.System != "system" || envelope.Input != `{"goal":"inspect"}` ||
		envelope.MaxOutputTokens != 512 || len(envelope.Tools) != 2 {
		t.Fatalf("langflow envelope = %+v", envelope)
	}
	if envelope.Tools[0].Description != "read page" || envelope.Tools[1].Parameters["type"] != "object" {
		t.Fatalf("langflow tools = %+v", envelope.Tools)
	}
	if got.Text != `{"tool":"browser_snapshot","arguments":{}}` || got.ToolCall != nil ||
		got.Usage.Provider != "openrouter" || got.Usage.Model != "test-model" || !got.Usage.HasUsage ||
		got.Usage.InputTokens != 41 || got.Usage.OutputTokens != 8 || got.Usage.ReportedCostUSD != &cost {
		t.Fatalf("langflow result = %+v", got)
	}
}

func TestLangflowModelPropagatesFlowError(t *testing.T) {
	want := errors.New("flow down")
	model := LangflowModel{Call: func(context.Context, string) (engine.LangflowResult, error) {
		return engine.LangflowResult{}, want
	}}
	if _, err := model.Complete(t.Context(), ModelRequest{Phase: "verifier"}); err == nil || !errors.Is(err, want) {
		t.Fatalf("error = %v", err)
	}
}
