package engine

import (
	"strings"
	"testing"
)

func TestUndispatchedOrderPromptForZaloBots(t *testing.T) {
	const question = "Mình còn đơn nào chưa đi k ạ"
	for _, mode := range []string{"Zalo OA", "Zalo cá nhân", "Internbot"} {
		t.Run(mode, func(t *testing.T) {
			p := GroupPermissionContext{
				AgentType: "public", AgentKey: "sales", AgentTools: []string{"lookup_order"},
				PersonalZalo: mode != "Zalo OA", CustomerCode: "S062",
				Groups: []GroupPermission{{Resources: []ResourcePermission{
					{Resource: "orders", IsEnabled: true, ScopeType: "own"},
				}}},
			}
			input, prompt := AddERPLookupInstructions(question, "base", &p, mode == "Internbot", "")
			filter := strings.Index(prompt, `status_filter="not_dispatched"`)
			today := strings.Index(prompt, `search="đơn hàng"`)
			if input != question || filter < 0 || today < filter || !strings.Contains(prompt, question) {
				t.Fatalf("missing undispatched-order instructions before the default lookup: %q", prompt)
			}
		})
	}
}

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
			input, prompt = AddProductAdviceInstruction("", input, prompt)
			if input != "question" || !strings.HasPrefix(prompt, "base\n\n") {
				t.Fatalf("%s agent=%t did not preserve its base", channel, agent)
			}
			for _, marker := range []string{debtPolicyHead, orderLookupHeading, productLookupHeading, "## Tra cứu khuyến mãi B2B", DefaultToolText(PromptToolRouting, nil)} {
				if strings.Count(prompt, marker) != 1 {
					t.Fatalf("%s agent=%t expected one %q", channel, agent, marker)
				}
			}
			// Every mode shares the editable default: closing balance and the
			// next due payment, with this month as the fallback period.
			if strings.Count(prompt, "search=\"công nợ tháng này\"") != 1 || !strings.Contains(prompt, "lookup_customer_debt") {
				t.Fatalf("%s agent=%t wrong debt period default", channel, agent)
			}
			if agent && strings.Contains(prompt, DefaultToolText(PromptToolLineStockRule, nil)) {
				t.Fatal("agent received instructions for an ungranted inventory tool")
			}
			for _, rule := range []string{"tra giá mái che, không báo giá mũ", "Trả lời ngay phần đã có căn cứ", "khách trả lời bằng chữ", "Chỉ kết luận có kèm hoặc không kèm khi nguồn nói rõ"} {
				if !strings.Contains(prompt, rule) {
					t.Errorf("%s agent=%t missing mixed product request rule %q", channel, agent, rule)
				}
			}
		}
	}
}

func TestB2BFallbackPreservesBaseAndComposesOnlyWithoutLookup(t *testing.T) {
	const fallback = "## Khi lượt chat chưa thể tra cứu khuyến mãi B2B"
	for _, base := range []string{"", "Hướng dẫn hiện hành"} {
		promotion := PromotionTurnGuidance{}
		input, prompt := promotion.AddFallback("", "question", base)
		input, prompt = promotion.AddFallback("", input, prompt)
		got := input + prompt
		if strings.Count(got, fallback) != 1 || strings.Contains(got, DefaultToolText(PromptToolRouting, nil)) {
			t.Fatalf("fallback alone must not add any lookup capability: %q", got)
		}
		for _, rule := range []string{"chưa xác nhận được chương trình", "liên hệ nhân viên"} {
			if !strings.Contains(got, rule) {
				t.Errorf("B2B fallback missing %q", rule)
			}
		}
		if base == "" && (prompt != "" || !strings.HasSuffix(input, "\n\nquestion")) {
			t.Fatal("fallback must preserve Langflow's own prompt and the final user message")
		}
		if base != "" && (input != "question" || !strings.HasPrefix(prompt, base+"\n\n")) {
			t.Fatal("fallback must preserve the base prompt")
		}
	}
	promotion := PromotionTurnGuidance{Lookup: PromotionAdvice("", "public")}
	input, prompt := AddERPLookupInstructions("question", "base", nil, false, promotion.Lookup)
	_, prompt = promotion.AddFallback("", input, prompt)
	if strings.Contains(prompt, fallback) || !strings.Contains(prompt, "chưa xác nhận được chương trình của nguồn này") {
		t.Fatal("an available lookup must retain its own rules for unavailable sources")
	}
}

func TestProductOnlyAgentDoesNotReceiveB2BLookupRouting(t *testing.T) {
	p := GroupPermissionContext{
		AgentType: "public", CustomerCode: "S900001", AgentKey: "products",
		AgentTools: []string{"search_products"},
		Groups: []GroupPermission{{Resources: []ResourcePermission{
			{Resource: "products", ScopeType: "own", IsEnabled: true},
		}}},
	}
	input, prompt := AddERPLookupInstructions("question", "base", &p, false, "")
	_, prompt = (PromotionTurnGuidance{}).AddFallback("", input, prompt)
	if !strings.Contains(prompt, productLookupHeading) || !strings.Contains(prompt, DefaultToolText(PromptToolPromotionsUnavailable, nil)) ||
		strings.Contains(prompt, "lookup_b2b_promotions") || strings.Contains(prompt, "Dùng tra khuyến mãi") {
		t.Fatalf("product-only turn received conflicting B2B guidance: %q", prompt)
	}
}

func TestOrderLookupDraftGuideUsesAuthorizedAliasesAndDateRange(t *testing.T) {
	p := GroupPermissionContext{
		AgentType: "public", AgentKey: "sales", AgentTools: []string{"lookup_order"}, PersonalZalo: true,
		CustomerCode: "S062", CustomerCodes: []string{"S062 - G Sports", "LS22 - LS2 Store Trần Khát Chân"},
		Groups: []GroupPermission{{Resources: []ResourcePermission{
			{Resource: "orders", ScopeType: "own", IsEnabled: true},
		}}},
	}
	_, prompt := AddOrderLookupInstruction("đơn hôm qua của tkc", "base", &p, true)
	for _, want := range []string{"from_date", "to_date", "customer_code", "LS22 - LS2 Store Trần Khát Chân",
		"Ngày hiện tại theo giờ Việt Nam", "tra lookup_order trước khi trả lời hoặc chuyển nhân viên"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing %q in signed order lookup guidance", want)
		}
	}
	p.AgentTools = []string{"search_knowledge"}
	if input, prompt := AddOrderLookupInstruction("đơn hôm qua của tkc", "base", &p, true); input != "đơn hôm qua của tkc" || prompt != "base" {
		t.Fatal("order guidance or account names escaped the signed tool scope")
	}
}
