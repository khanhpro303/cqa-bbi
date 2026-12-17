package agents

import "testing"

// Run logs keep results only of tools a customer may use.
func TestToolResultShareableFollowsTheCatalogTiers(t *testing.T) {
	for name, want := range map[string]bool{
		"search_products": true, ToolDraftOrderApprove: false, ToolInternalWorkPlan: false, "sepay_list_transactions": false,
	} {
		if got := ToolResultShareable(name); got != want {
			t.Errorf("%s shareable = %v, want %v", name, got, want)
		}
	}
}
