package engine

import (
	"strings"
	"testing"
)

func TestERPLookupPromptsComposeForAllChatModes(t *testing.T) {
	for _, channel := range []string{"OA", "Chatbot", "Internbot"} {
		for _, agent := range []bool{false, true} {
			p := GroupPermissionContext{
				AgentType: "public", CustomerCode: "QA001", PersonalZalo: channel != "OA",
				Groups: []GroupPermission{{Resources: []ResourcePermission{
					{Resource: "products", IsEnabled: true}, {Resource: "inventory", IsEnabled: true},
					{Resource: "debt", IsEnabled: true}, {Resource: "orders", IsEnabled: true},
				}}},
			}
			if agent {
				p.AgentKey = "qa"
				p.AgentTools = []string{"search_products", "lookup_order", "lookup_debt", "lookup_b2b_promotions"}
			}
			promo := PromotionAdvice("", "public")
			input, prompt := AddERPLookupInstructions("question", "base", &p, channel == "Internbot", promo)
			if input != "question" || !strings.HasPrefix(prompt, "base\n\n") {
				t.Fatalf("%s agent=%t did not preserve its base", channel, agent)
			}
			for _, marker := range []string{debtPolicyHead, orderLookupHeading, productLookupHeading, "## Tra cứu khuyến mãi B2B", erpLookupToolRouting} {
				if strings.Count(prompt, marker) != 1 {
					t.Fatalf("%s agent=%t expected one %q", channel, agent, marker)
				}
			}
			if strings.Contains(prompt, "search=\"công nợ tháng này\"") != (channel == "Internbot") {
				t.Fatalf("%s agent=%t wrong debt period default", channel, agent)
			}
			if agent && strings.Contains(prompt, productLineStockPolicy) {
				t.Fatal("agent received instructions for an ungranted inventory tool")
			}
		}
	}
}
