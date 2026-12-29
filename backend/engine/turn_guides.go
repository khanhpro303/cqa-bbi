package engine

import "strings"

// ruleBlock returns only what add appends to a non-empty prompt: one rule
// block rendered alone, for an agent that reads it on demand.
func ruleBlock(add func(input, prompt string) (string, string)) string {
	const base = "\x00"
	_, prompt := add("", base)
	return strings.TrimSpace(strings.TrimPrefix(prompt, base))
}

// DebtLookupGuide is the block AddDebtLookupInstruction adds for permissions.
func DebtLookupGuide(permissions *GroupPermissionContext, draft bool) string {
	return ruleBlock(func(in, p string) (string, string) { return AddDebtLookupInstruction(in, p, permissions, draft) })
}

// OrderLookupGuide is the block AddOrderLookupInstruction adds for permissions.
func OrderLookupGuide(permissions *GroupPermissionContext, draft bool) string {
	return ruleBlock(func(in, p string) (string, string) { return AddOrderLookupInstruction(in, p, permissions, draft) })
}

// ProductLookupGuide is the block AddProductLookupInstruction adds for
// permissions, with the incoming stock rules when that tool is allowed.
func ProductLookupGuide(permissions *GroupPermissionContext, draft bool) string {
	texts := toolTextsFor(permissions)
	parts := []string{ruleBlock(func(in, p string) (string, string) { return addProductLookup(in, p, permissions, draft, texts) })}
	if IncomingStockToolAllowed(permissions) {
		parts = append(parts, IncomingStockGuide(texts))
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}
