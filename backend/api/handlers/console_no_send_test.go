package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

// A test-console turn (DryRun) can never reach a Zalo chat: every ERP prompt
// push goes through loadZaloOAAdapterFor, which refuses before any channel
// or CRM group is looked up, even when the role-played customer's real CRM
// groups are in the scope.
func TestConsoleTurnsNeverSend(t *testing.T) {
	dry := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", ZaloUserID: "console-session", DryRun: true,
		CustomerCode: "S062", Groups: []engine.GroupPermission{{GroupID: "real-crm-group"}}}
	if _, _, err := loadZaloOAAdapterFor("t", dry); !errors.Is(err, errConsoleNoSend) {
		t.Fatalf("adapter for a console turn: %v", err)
	}
	ctx := context.Background()
	if err := sendPrivateOrdersPrompt(ctx, "t", dry, "Bạn muốn xem đơn trong mấy ngày?"); !errors.Is(err, errConsoleNoSend) {
		t.Fatalf("orders prompt from a console turn: %v", err)
	}
	if err := sendPrivateDebtPrompt(ctx, "t", dry, "Kỳ công nợ nào?"); !errors.Is(err, errConsoleNoSend) {
		t.Fatalf("debt prompt from a console turn: %v", err)
	}
	key, err := erpCustomerStateKey("t", dry)
	if err != nil || key != "console-erp-state:t:console-session" {
		t.Fatalf("console state key = %q, %v", key, err)
	}
}
