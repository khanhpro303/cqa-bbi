package handlers

import (
	"encoding/json"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
)

func TestKiotVietReconcileToolContract(t *testing.T) {
	tool := kiotVietReconcileMCPTool()
	if tool.Name != agents.ToolReconcileKiotVietInvoices {
		t.Fatalf("tool name = %q", tool.Name)
	}
	properties, ok := tool.InputSchema["properties"].(map[string]any)
	if !ok || len(properties) != 3 {
		t.Fatalf("properties = %#v", tool.InputSchema["properties"])
	}
	if _, required := tool.InputSchema["required"]; required {
		t.Fatal("default seven-day reconciliation must not require arguments")
	}
	public := erpMCPToolsForAgent(agents.TierPublic)
	private := erpMCPToolsForAgent(agents.TierPrivate)
	contains := func(tools []erpMCPTool) bool {
		for _, candidate := range tools {
			if candidate.Name == tool.Name {
				return true
			}
		}
		return false
	}
	if !contains(public) || contains(private) {
		t.Fatalf("tool availability public=%t private=%t", contains(public), contains(private))
	}
	info, ok := agents.LookupTool(tool.Name)
	if !ok || len(info.Tiers) != 2 || info.Writes {
		t.Fatalf("agent catalog = %#v, found=%t", info, ok)
	}
}

func TestParseKiotVietReconcileArgs(t *testing.T) {
	valid, err := parseKiotVietReconcileArgs(map[string]json.RawMessage{
		"invoice_code": json.RawMessage(`" HD001 "`),
	})
	if err != nil || valid.InvoiceCode != "HD001" {
		t.Fatalf("valid args = %#v, %v", valid, err)
	}
	for name, args := range map[string]map[string]json.RawMessage{
		"customer supplied by caller": {"customer_id": json.RawMessage("1")},
		"branch supplied by caller":   {"branch_id": json.RawMessage("701")},
		"wrong type":                  {"from_date": json.RawMessage("42")},
		"null":                        {"to_date": json.RawMessage("null")},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseKiotVietReconcileArgs(args); err == nil {
				t.Fatal("invalid arguments were accepted")
			}
		})
	}
}
