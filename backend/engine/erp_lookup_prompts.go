package engine

import "context"

// AddERPLookupInstructions composes the rules for the active permissions. The
// caller supplies full promotion rules only when the channel permits lookup.
func AddERPLookupInstructions(input, prompt string, permissions *GroupPermissionContext, draft bool, promotionGuide string) (string, string) {
	var texts ToolTexts
	if permissions != nil {
		texts = LoadToolTexts(context.Background(), permissions.TenantID)
	}
	baseInput, basePrompt := input, prompt
	input, prompt = AddDebtLookupInstruction(input, prompt, permissions, draft)
	input, prompt = AddOrderLookupInstruction(input, prompt, permissions, draft)
	input, prompt = AddProductLookupInstruction(input, prompt, permissions, draft)
	if input != baseInput || prompt != basePrompt {
		input, prompt = AddPromotionAdvice(input, prompt, texts.Text(PromptToolRouting, nil))
	}
	input, prompt = AddPromotionAdvice(input, prompt, promotionGuide)
	if IncomingStockToolAllowed(permissions) {
		input, prompt = AddPromotionAdvice(input, prompt, IncomingStockGuide(texts))
	}
	return input, prompt
}
