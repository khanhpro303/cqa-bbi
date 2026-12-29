package engine

// AddERPLookupInstructions composes the rules for the active permissions. The
// caller supplies full promotion rules only when the channel permits lookup.
func AddERPLookupInstructions(input, prompt string, permissions *GroupPermissionContext, draft bool, promotionGuide string) (string, string) {
	texts := toolTextsFor(permissions)
	baseInput, basePrompt := input, prompt
	input, prompt = addDebtLookup(input, prompt, permissions, draft, texts)
	input, prompt = addOrderLookup(input, prompt, permissions, draft, texts)
	input, prompt = addProductLookup(input, prompt, permissions, draft, texts)
	if input != baseInput || prompt != basePrompt {
		input, prompt = AddPromotionAdvice(input, prompt, texts.Text(PromptToolRouting, nil))
	}
	input, prompt = AddPromotionAdvice(input, prompt, promotionGuide)
	if IncomingStockToolAllowed(permissions) {
		input, prompt = AddPromotionAdvice(input, prompt, IncomingStockGuide(texts))
	}
	return input, prompt
}
