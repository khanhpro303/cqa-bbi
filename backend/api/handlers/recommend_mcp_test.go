package handlers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

func TestRecommendCustomerCodesScope(t *testing.T) {
	ordersOwn := []engine.GroupPermission{{GroupID: "g1", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}}}}
	public := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", CustomerCodes: []string{"KH1 - Shop A", "KH2"}, Groups: ordersOwn}
	codes, err := recommendCustomerCodes(public, "", false)
	if err != nil || len(codes) != 2 || codes[0] != "KH1" {
		t.Fatalf("own codes = %v %v", codes, err)
	}
	if codes, err := recommendCustomerCodes(public, "kh2", false); err != nil || len(codes) != 1 {
		t.Errorf("own pick = %v %v", codes, err)
	}
	if _, err := recommendCustomerCodes(public, "KH9", false); err == nil {
		t.Error("a customer must not read another customer's history")
	}

	// Private bot without private_bot config: full access ("all").
	staff := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private", CustomerCode: "NV1"}
	if codes, err := recommendCustomerCodes(staff, "", false); err != nil || codes != nil {
		t.Errorf("staff without a code reads no history: %v %v", codes, err)
	}
	if codes, err := recommendCustomerCodes(staff, "KH9 - Shop", false); err != nil || len(codes) != 1 || codes[0] != "KH9" {
		t.Errorf("staff pick = %v %v", codes, err)
	}

	// Private bot whose orders resource is "own": only the staff's codes.
	limited := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private", CustomerCode: "KH5", Groups: []engine.GroupPermission{{
		GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}},
	}}}
	if _, err := recommendCustomerCodes(limited, "KH9", false); err == nil {
		t.Error("own scope must refuse other customers")
	}
	if codes, err := recommendCustomerCodes(limited, "KH5", false); err != nil || len(codes) != 1 {
		t.Errorf("own scope, own code = %v %v", codes, err)
	}
	noOrders := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private", CustomerCode: "KH5", Groups: []engine.GroupPermission{{
		GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "products", IsEnabled: true, ScopeType: "all"}},
	}}}
	if _, err := recommendCustomerCodes(noOrders, "KH5", false); err == nil {
		t.Error("orders resource off must refuse history")
	}
	if codes, err := recommendCustomerCodes(noOrders, "", false); err != nil || codes != nil {
		t.Errorf("orders off, recommend without history = %v %v", codes, err)
	}
	if _, err := recommendCustomerCodes(noOrders, "", true); err == nil {
		t.Error("orders off must refuse purchase history even without a code")
	}

	// A customer whose groups do not grant orders gets products only.
	publicNoOrders := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", CustomerCodes: []string{"KH1"}}
	if codes, err := recommendCustomerCodes(publicNoOrders, "", false); err != nil || codes != nil {
		t.Errorf("public without orders = %v %v", codes, err)
	}
	if _, err := recommendCustomerCodes(publicNoOrders, "", true); err == nil {
		t.Error("public without orders must not read purchase history")
	}
}
