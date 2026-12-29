package engine

import "strings"

const productLookupHeading = "QUY TẮC TRA GIÁ, MÃ SKU VÀ TỒN KHO"

// fixedRulesHeading opens the rules every lookup of one kind follows.
const fixedRulesHeading = "QUY TẮC CỐ ĐỊNH CỦA HỆ THỐNG"

// AddProductLookupInstruction uses the same signed resource and tool grants as ERP.
func AddProductLookupInstruction(input, prompt string, permissions *GroupPermissionContext, draft bool) (string, string) {
	return addProductLookup(input, prompt, permissions, draft, toolTextsFor(permissions))
}

func addProductLookup(input, prompt string, permissions *GroupPermissionContext, draft bool, texts ToolTexts) (string, string) {
	if permissions == nil || permissions.DryRun {
		return input, prompt
	}
	if permissions.AgentType != "public" && permissions.AgentType != "private" {
		return input, prompt
	}
	products, _, _ := permissions.IsResourceAllowed("products")
	stock, _, _ := permissions.IsResourceAllowed("inventory")
	tools := make([]string, 0, 4)
	for _, tool := range []struct {
		name, rule string
		allowed    bool
	}{
		{"search_products", PromptToolProductSearchRule, products},
		{"search_product_variants", PromptToolVariantRule, products},
		{"inventory_by_line", PromptToolLineStockRule, stock},
		{"inventory_by_sku", PromptToolSKUStockRule, stock},
	} {
		if tool.allowed && permissions.ToolAllowed(tool.name) {
			tools = append(tools, "- "+tool.name+": "+texts.Text(tool.rule, nil))
		}
	}
	if len(tools) == 0 {
		return input, prompt
	}
	if products && stock && permissions.ToolAllowed("search_product_variants") {
		tools = append(tools, "- "+texts.Text(PromptToolVariantStockRule, nil))
	}

	parts := []string{productLookupHeading,
		TaskPromptInstructions(permissions.TenantID, PromptProductLookup),
		TaskPromptText(permissions.TenantID, PromptMissingDataRules),
	}
	if permissions.AgentType == "public" {
		parts = append(parts, TaskPromptText(permissions.TenantID, PromptPublicStockRules))
	}
	parts = append(parts, fixedRulesHeading+"\n"+texts.Text(PromptToolProductRules, nil), "CÔNG CỤ TRA SẢN PHẨM ĐƯỢC CẤP\n"+strings.Join(tools, "\n"))
	if permissions.AgentType == "public" {
		parts = append(parts, texts.Text(PromptToolPublicStockRules, nil))
	}
	if draft {
		parts = append(parts, "INTERNBOT SOẠN BẢN NHÁP TRA SẢN PHẨM\n"+texts.Text(PromptToolProductDraftRules, nil))
	} else if permissions.PersonalZalo {
		parts = append(parts, "CHATBOT ZALO CÁ NHÂN\n"+texts.Text(PromptToolProductZaloRules, nil))
	} else {
		parts = append(parts, "ZALO OA\n"+texts.Text(PromptToolProductOARules, nil))
	}
	guide := "\n\n" + strings.Join(parts, "\n\n")
	if strings.TrimSpace(prompt) == "" {
		if !strings.HasSuffix(input, guide) {
			input += guide
		}
	} else if !strings.HasSuffix(prompt, guide) {
		prompt += guide
	}
	return input, prompt
}
