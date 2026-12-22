package engine

import (
	"context"
	"testing"
)

type flowlessFake struct {
	prompt, permission, token string
}

func (f *flowlessFake) RunFlowWithCustomerUsage(_ context.Context, _, _, _, apiURL, apiKey, flowID, _, permission, token, prompt string) (LangflowResult, error) {
	f.prompt, f.permission, f.token = prompt, permission, token
	return LangflowResult{Text: "Dạ, chính sách đổi trả trong 7 ngày ạ."}, nil
}

func (*flowlessFake) RunsWithoutLangflow() bool { return true }

// A native agent answers a guest without the tenant's Langflow flow; the
// guest still gets only the knowledge token.
func TestGuestKnowledgeRunsOnFlowlessRunner(t *testing.T) {
	runner := &flowlessFake{}
	res, err := RunGuestKnowledgeWithMemory(context.Background(), runner, LangflowConfig{}, "01234567890123456789012345678901",
		"tenant", "scope", "Chính sách đổi trả?", "permission", "Prompt agent.", "", GuestKnowledgeRules{Knowledge: true})
	if err != nil || res.Text == "" || res.Text == GuestKnowledgeUnavailableReply {
		t.Fatalf("result = %+v %v", res, err)
	}
	if runner.permission != "permission" || runner.token == "" {
		t.Fatalf("tokens = %q %q", runner.permission, runner.token)
	}
	// ERP questions reach the agent too: the guest prompt decides and
	// answers with GuestVerificationMarker (no keyword guard first).
	res, err = RunGuestKnowledgeWithMemory(context.Background(), runner, LangflowConfig{}, "01234567890123456789012345678901", "tenant", "scope", "giá bao nhiêu", "permission", "", "", GuestKnowledgeRules{Knowledge: true})
	if err != nil || res.Text == "" || res.Text == GuestKnowledgeVerificationReply {
		t.Fatalf("ERP question = %+v %v", res, err)
	}
}

// The turn's cost goes to the agent that answers it.
func TestWithUsageAgentKey(t *testing.T) {
	scope := AIUsageScope{ChannelID: "c", AgentKey: "first"}
	ctx := WithLangflowUsageLog(WithAIUsageScope(context.Background(), scope), "tenant", scope)
	ctx = WithUsageAgentKey(ctx, "routed")
	if got, _ := AIUsageScopeFrom(ctx); got.AgentKey != "routed" || got.ChannelID != "c" {
		t.Fatalf("scope = %+v", got)
	}
	if sink := ctx.Value(langflowUsageKey{}).(langflowUsageLog); sink.scope.AgentKey != "routed" || sink.tenantID != "tenant" {
		t.Fatalf("flow usage sink = %+v", sink)
	}
	if WithUsageAgentKey(context.Background(), "x") == nil {
		t.Fatal("nil ctx")
	}
}
