package engine

import "testing"

func TestResolveLangflowPricingUsesResponseThenActualFlow(t *testing.T) {
	tests := []struct {
		name, flowProvider, flowModel, wantProvider, wantModel string
		result                                                 LangflowResult
	}{
		{"usage-less inherits actual graph", "OpenAI", "gpt-5.4", "openai", "gpt-5.4", LangflowResult{}},
		{"reported model wins without counters", "OpenAI", "gpt-5.4", "openai", "gpt-4o-mini-2024-07-18", LangflowResult{Model: "gpt-4o-mini-2024-07-18"}},
		{"missing provider inferred from actual model", "OpenAI", "gpt-5-mini", "claude", "claude-haiku-4-5", LangflowResult{Model: "claude-haiku-4-5", HasUsage: true}},
		{"OpenRouter flow keeps gateway label", "OpenRouter", "gpt-4o-mini", "openrouter", "gpt-4o-mini-2024-07-18", LangflowResult{Model: "gpt-4o-mini-2024-07-18"}},
		{"missing graph and identity stays unknown", "", "", "", "", LangflowResult{HasUsage: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider, model := ResolveLangflowPricing(tt.result, tt.flowProvider, tt.flowModel)
			if provider != tt.wantProvider || model != tt.wantModel {
				t.Fatalf("pricing labels = %s/%s, want %s/%s", provider, model, tt.wantProvider, tt.wantModel)
			}
		})
	}
}
