package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestAgentConsoleBudgetFeedbackUsesDryRunScope(t *testing.T) {
	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, old) })
	runtime := &consoleRuntime{text: "Dạ em gửi chính sách."}
	agents.RegisterRuntime(agents.RuntimeNative, runtime)

	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	agent := agents.Agent{Key: "tra-tai-lieu", Runtime: agents.RuntimeNative, Tools: []string{"search_knowledge"}}
	turn := consoleTurn{
		tenantID: "t1", tier: agents.TierPublic, sessionID: "preview1", message: "Đổi trả thế nào?",
		plan:  agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent}},
		scope: engine.GroupPermissionContext{TenantID: "t1", ZaloUserID: "preview1", AgentType: agents.TierPublic, DryRun: true},
		meter: &agents.MeterOptions{Feedback: true},
	}
	_, name, err := runConsoleTurn(context.Background(), cfg, nil, turn)
	if err != nil || name != "native" || len(runtime.inputs) != 1 {
		t.Fatalf("console reply: %q, %v, %d runs", name, err, len(runtime.inputs))
	}
	in := runtime.inputs[0]
	scope, err := engine.VerifyPermissionToken(in.PermissionToken, cfg.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	if in.Meter == nil || !in.Meter.Feedback || !scope.DryRun || scope.CustomerCode != "" ||
		len(scope.Groups) != 0 || !scope.ToolAllowed("search_knowledge") || scope.ToolAllowed("lookup_debt") {
		t.Fatalf("expected budget feedback on a knowledge-only dry run, meter=%+v, scope=%+v", in.Meter, scope)
	}

	turn.plan.Selection.Agent.Runtime = agents.RuntimeLangflow
	_, _, err = runConsoleTurn(context.Background(), cfg, nil, turn)
	if !errors.Is(err, errBudgetFeedbackRequiresNative) || len(runtime.inputs) != 1 {
		t.Fatalf("feedback on Langflow: %v, %d native runs", err, len(runtime.inputs))
	}

	turn.scope.DryRun = false
	turn.plan.Selection.Agent.Runtime = agents.RuntimeNative
	_, _, err = runConsoleTurn(context.Background(), cfg, nil, turn)
	if !errors.Is(err, errAgentConsoleFlow) || len(runtime.inputs) != 1 {
		t.Fatalf("feedback outside dry run: %v, %d native runs", err, len(runtime.inputs))
	}
}
