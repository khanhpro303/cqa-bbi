package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

func TestBuildSupplementOrderDraft(t *testing.T) {
	setupDraftFixture(t)
	permissions := draftPermissions("public",
		engine.ResourcePermission{Resource: resourceOrderCreate, IsEnabled: true, ScopeType: "own"},
	)
	var checkedParent string
	var checkErr error
	check := func(_ context.Context, action *models.OrderAction, parent string) error {
		checkedParent = parent
		if action.CustomerERPMA != "KH125 - Shop A" {
			t.Fatalf("lookup lost the exact customer account: %+v", action)
		}
		return checkErr
	}
	args := orderDraftArgs{ParentOrderCode: "dh0001-2", Items: []orderDraftItem{{SKU: "SP462694", Quantity: 1}}}
	action, err := buildOrderDraft(t.Context(), permissions, createTool(), args, orderDraftDeps{checkOrderFamily: check})
	if err != nil {
		t.Fatal(err)
	}
	if checkedParent != "DH0001" || action.OrderCode != "DH0001" || !strings.Contains(action.Summary, "Đơn gốc DH0001") {
		t.Fatalf("supplemental draft did not preserve its parent: %+v", action)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(action.Payload), &body); err != nil || string(body[orderactions.SupplementOrderParentField]) != `"DH0001"` || body["MA_HOA_DON"] != nil {
		t.Fatalf("expected an exact parent without a preallocated child: %s", action.Payload)
	}
	checkErr = cloudifyorders.ErrOrderFamilyNotFound
	if action, err = buildOrderDraft(t.Context(), permissions, createTool(), args, orderDraftDeps{checkOrderFamily: check}); action != nil || err == nil || !strings.Contains(err.Error(), "chưa tìm được đơn gốc DH0001") {
		t.Fatalf("an order of another account should prevent a supplemental draft: %+v, %v", action, err)
	}
}
