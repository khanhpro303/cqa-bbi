package ai

import "testing"

func TestCalculateLangflowCallCostUSD(t *testing.T) {
	integer := func(value int) *int { return &value }
	tests := []struct {
		name            string
		provider, model string
		input, output   int
		cached          *int
		want            float64
		wantKnown       bool
	}{
		{
			name: "standard GPT-5.4 estimate without cache metadata", provider: "OpenAI", model: "gpt-5.4-2026-03-05",
			input: 100_000, output: 100_000, want: 1.75, wantKnown: true,
		},
		{
			name: "GPT-5.4 snapshot applies cached input rate", provider: "openai", model: "gpt-5.4-2026-03-05",
			input: 200_000, output: 10_000, cached: integer(120_000), want: 0.38, wantKnown: true,
		},
		{
			name: "GPT-5.4 long context multiplies standard and cached input", provider: "openai", model: "gpt-5.4",
			input: 300_000, output: 10_000, cached: integer(200_000), want: 0.825, wantKnown: true,
		},
		{
			name: "unsupported cache tariff keeps standard estimate", provider: "openai", model: "gpt-5-mini",
			input: 1_000_000, output: 1_000_000, cached: integer(900_000), want: 2.25, wantKnown: true,
		},
		{
			name: "unknown model has no price", provider: "openai", model: "future-model",
			input: 10, output: 5, wantKnown: false,
		},
		{
			name: "negative input is invalid", provider: "openai", model: "gpt-5.4",
			input: -1, output: 5, wantKnown: false,
		},
		{
			name: "negative output is invalid", provider: "openai", model: "gpt-5.4",
			input: 5, output: -1, wantKnown: false,
		},
		{
			name: "negative cached input is invalid", provider: "openai", model: "gpt-5.4",
			input: 5, output: 1, cached: integer(-1), wantKnown: false,
		},
		{
			name: "cached input cannot exceed total input", provider: "openai", model: "gpt-5.4",
			input: 5, output: 1, cached: integer(6), wantKnown: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := CalculateLangflowCallCostUSD(tt.provider, tt.model, tt.input, tt.output, tt.cached)
			if known != tt.wantKnown {
				t.Fatalf("known = %t, want %t (cost %v)", known, tt.wantKnown, got)
			}
			const epsilon = 1e-12
			if known && (got < tt.want-epsilon || got > tt.want+epsilon) {
				t.Fatalf("cost = %v, want %v", got, tt.want)
			}
		})
	}
}
