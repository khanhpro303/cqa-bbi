package engine

import (
	"strings"
	"testing"
)

func TestIncomingStockGuardFollowsSignedGrant(t *testing.T) {
	p := GroupPermissionContext{
		AgentType: "public", AgentKey: "kho", AgentTools: []string{ToolLookupIncomingStock},
		Groups: []GroupPermission{{Resources: []ResourcePermission{{Resource: "inventory", IsEnabled: true}}}},
	}
	for _, base := range []string{"", "Hướng dẫn hiện hành"} {
		input, prompt := AddERPLookupInstructions("Hàng sắp về không?", base, &p, false, "")
		input, prompt = AddERPLookupInstructions(input, prompt, &p, false, "")
		if strings.Count(input+prompt, IncomingStockGuard) != 1 {
			t.Fatalf("guard missing or repeated with base %q", base)
		}
	}
	withoutTool := p
	withoutTool.AgentTools = []string{"inventory_by_sku"}
	guest := p
	guest.GroupGuest = true
	withoutScope := p
	withoutScope.Groups = nil
	for _, perms := range []*GroupPermissionContext{nil, &withoutTool, &guest, &withoutScope} {
		input, prompt := AddERPLookupInstructions("Hàng sắp về không?", "base", perms, false, "")
		if strings.Contains(input+prompt, ToolLookupIncomingStock) {
			t.Fatalf("unexpected lookup capability with permissions %+v", perms)
		}
	}
}
