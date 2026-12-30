package engine

import (
	"strings"
	"testing"
)

func TestProductLookupPromptRespectsToolAndResourceGrants(t *testing.T) {
	for _, tc := range []struct {
		name, role      string
		agent           bool
		tools           []string
		products, stock bool
		dryRun, draft   bool
		want, absent    string
	}{
		{name: "draft without an agent", role: "public", products: true, stock: true, draft: true, want: PromptToolProductDraftRules, absent: PromptToolProductOARules},
		{name: "price only", role: "public", agent: true, tools: []string{"search_products"}, products: true, want: PromptToolProductSearchRule, absent: PromptToolSKUStockRule},
		{name: "variant without inventory grant", role: "public", agent: true, tools: []string{"search_product_variants"}, products: true, want: PromptToolVariantRule, absent: PromptToolVariantStockRule},
		{name: "variant with inventory grant", role: "public", agent: true, tools: []string{"search_product_variants"}, products: true, stock: true, want: PromptToolVariantStockRule, absent: PromptToolSKUStockRule},
		{name: "staff SKU stock", role: "private", agent: true, tools: []string{"inventory_by_sku"}, stock: true, want: PromptToolSKUStockRule, absent: PromptToolPublicStockRules},
		{name: "image and promotion tools", role: "public", agent: true, tools: []string{"search_product_by_image", "lookup_b2b_promotions"}, products: true, stock: true},
		{name: "inventory tool without inventory grant", role: "public", agent: true, tools: []string{"inventory_by_sku"}, products: true},
		{name: "sandbox turn", role: "public", products: true, stock: true, dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := GroupPermissionContext{AgentType: tc.role, AgentTools: tc.tools, DryRun: tc.dryRun,
				Groups: []GroupPermission{{GroupID: "private_bot", Resources: []ResourcePermission{
					{Resource: "products", IsEnabled: tc.products}, {Resource: "inventory", IsEnabled: tc.stock},
				}}}}
			if tc.agent {
				p.AgentKey = "catalog"
			}
			input, prompt := AddProductLookupInstruction("question", "base", &p, tc.draft)
			if tc.want == "" {
				if input != "question" || prompt != "base" {
					t.Fatal("unavailable product lookup added a rule")
				}
				return
			}
			if input != "question" || strings.Count(prompt, productLookupHeading) != 1 || !strings.Contains(prompt, DefaultToolText(tc.want, nil)) || strings.Contains(prompt, DefaultToolText(tc.absent, nil)) {
				t.Fatalf("incorrect rules in %q", prompt)
			}
		})
	}
}

func TestProductVariantLineChoicesKeepIntentAndAttributes(t *testing.T) {
	const chosen = "LS2 FF901"
	lines := []string{chosen, chosen + " Carbon"}
	for _, intent := range []string{"price", "stock", "sku", "price_stock"} {
		options := BuildProductVariantLineChoices(lines, intent, "đen bóng", "L", "LS2")
		if len(options) != 2 || options[0].Title != chosen {
			t.Fatalf("wrong menu: %v", options)
		}
		data := ProductVariantLineContinuation(options[0].Payload)
		for _, want := range []string{`web_name="LS2 FF901"`, `màu="đen bóng"`, `size="L"`, `intent="` + intent + `"`} {
			if !strings.Contains(data, want) || strings.Contains(data, "Carbon") {
				t.Fatalf("selection lost %q: %q", want, data)
			}
		}
	}
	options := BuildProductVariantLineChoices(lines, "price", "", "", "")
	if i, line := ParseStockPickWeb(options[0].Payload); i != "price" || line != chosen {
		t.Fatalf("existing line-only price postback changed: %q, %q", i, line)
	}
}
