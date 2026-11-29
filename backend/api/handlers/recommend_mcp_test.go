package handlers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

func TestRecommendCustomerCodesScope(t *testing.T) {
	public := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", CustomerCodes: []string{"KH1 - Shop A", "KH2"}}
	codes, err := recommendCustomerCodes(public, "")
	if err != nil || len(codes) != 2 || codes[0] != "KH1" {
		t.Fatalf("own codes = %v %v", codes, err)
	}
	if codes, err := recommendCustomerCodes(public, "kh2"); err != nil || len(codes) != 1 {
		t.Errorf("own pick = %v %v", codes, err)
	}
	if _, err := recommendCustomerCodes(public, "KH9"); err == nil {
		t.Error("a customer must not read another customer's history")
	}

	// Private bot without private_bot config: full access ("all").
	staff := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private", CustomerCode: "NV1"}
	if codes, err := recommendCustomerCodes(staff, ""); err != nil || codes != nil {
		t.Errorf("staff without a code reads no history: %v %v", codes, err)
	}
	if codes, err := recommendCustomerCodes(staff, "KH9 - Shop"); err != nil || len(codes) != 1 || codes[0] != "KH9" {
		t.Errorf("staff pick = %v %v", codes, err)
	}

	// Private bot whose orders resource is "own": only the staff's codes.
	limited := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private", CustomerCode: "KH5", Groups: []engine.GroupPermission{{
		GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}},
	}}}
	if _, err := recommendCustomerCodes(limited, "KH9"); err == nil {
		t.Error("own scope must refuse other customers")
	}
	if codes, err := recommendCustomerCodes(limited, "KH5"); err != nil || len(codes) != 1 {
		t.Errorf("own scope, own code = %v %v", codes, err)
	}
	noOrders := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private", CustomerCode: "KH5", Groups: []engine.GroupPermission{{
		GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "products", IsEnabled: true, ScopeType: "all"}},
	}}}
	if _, err := recommendCustomerCodes(noOrders, "KH5"); err == nil {
		t.Error("orders resource off must refuse history")
	}
}
