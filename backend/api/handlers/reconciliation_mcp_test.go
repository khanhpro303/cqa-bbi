package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/reconciliation"
)

func TestReconciliationMCPOnlyAllowsPeriodAndCodeAsArguments(t *testing.T) {
	tools := reconciliationMCPTools()
	if len(tools) != 2 || tools[0].Name != reconciliation.SummaryToolName || tools[1].Name != reconciliation.ToolName {
		t.Fatalf("unexpected reconciliation tools: %#v", tools)
	}
	for _, tool := range tools {
		fields, ok := tool.InputSchema["properties"].(map[string]any)
		if !ok || len(fields) != 2 || fields["period"] == nil || fields["customer_code"] == nil ||
			tool.InputSchema["additionalProperties"] != false {
			t.Fatalf("tool schema exposes unsupported arguments: %#v", tool.InputSchema)
		}
		got, _ := json.Marshal(handleReconciliationMCPTool(t.Context(), &engine.GroupPermissionContext{}, tool.Name,
			map[string]json.RawMessage{"recipient": json.RawMessage(`"forged"`), "period": json.RawMessage(`"2026-08"`)}))
		if !strings.Contains(string(got), "forbidden") || strings.Contains(string(got), "forged") {
			t.Fatalf("unauthorized tool was called: %s", got)
		}
	}
}

func TestReconciliationMCPRejectsOrdinaryTurn(t *testing.T) {
	res := reconciliation.Execute(t.Context(), nil, &engine.GroupPermissionContext{
		TenantID: "t", ChannelID: "channel", ZaloUserID: "customer", TurnID: "turn", AgentType: "public",
	}, reconciliation.ToolInput{Year: 2026, Month: 8})
	if res.State != "forbidden" || res.Period != "" {
		t.Fatalf("ordinary turn gained access: %#v", res)
	}
}
