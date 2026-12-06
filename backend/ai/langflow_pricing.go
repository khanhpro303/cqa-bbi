package ai

import "strings"

const openAIGPT54CachedInputRate = 0.25

// CalculateLangflowCallCostUSD estimates one Langflow LLM call and applies a
// cached-input discount when the trace exposes a supported cache counter.
// The bool is false when the counters are invalid or the model has no known
// standard price.
func CalculateLangflowCallCostUSD(provider, model string, inputTokens, outputTokens int, cachedInputTokens *int) (float64, bool) {
	if inputTokens < 0 || outputTokens < 0 ||
		(cachedInputTokens != nil && (*cachedInputTokens < 0 || *cachedInputTokens > inputTokens)) {
		return 0, false
	}

	rates, ok := lookupTokenRates(provider, model)
	if !ok {
		return 0, false
	}
	cost := CalculateCostUSD(provider, model, inputTokens, outputTokens)
	if cachedInputTokens == nil || *cachedInputTokens == 0 ||
		NormalizeProvider(provider) != "openai" || !modelMatchesRate(strings.ToLower(strings.TrimSpace(model)), "gpt-5.4") {
		return cost, true
	}

	cachedRate := openAIGPT54CachedInputRate
	if inputTokens > 272_000 && openAIUsesLongContextPricing(model) {
		rates.input *= 2
		cachedRate *= 2
	}
	cost -= float64(*cachedInputTokens) * (rates.input - cachedRate) / 1_000_000
	return cost, true
}
