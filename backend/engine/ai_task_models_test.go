package engine

import (
	"slices"
	"testing"
)

func TestSelectTaskAIModelRespectsInheritanceAndCredentialScope(t *testing.T) {
	fallback := AITaskModel{Provider: "claude", Model: "claude-haiku-4-5"}
	defaultModel := AITaskModel{Provider: "openai", Model: "gpt-5-mini"}
	const proxy = "https://example.com/v1"
	tests := []struct {
		name                          string
		override, tenantDefault, want AITaskModel
		wantURL                       string
		wantKeys                      []string
	}{
		{"inherits tenant settings", AITaskModel{}, defaultModel, defaultModel, proxy, []string{"ai_api_key_openai", "ai_api_key"}},
		{"inherits legacy job settings", AITaskModel{}, AITaskModel{}, fallback, proxy, []string{"ai_api_key_claude", "ai_api_key"}},
		{"same provider keeps custom endpoint", AITaskModel{"openai", "gpt-4o-mini"}, defaultModel, AITaskModel{"openai", "gpt-4o-mini"}, proxy, []string{"ai_api_key_openai", "ai_api_key"}},
		{"different vendor uses its own credentials", AITaskModel{"gemini", "gemini-2.5-flash"}, defaultModel, AITaskModel{"gemini", "gemini-2.5-flash"}, "", []string{"ai_api_key_gemini"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, baseURL, keys := selectTaskAIModel(tt.override, fallback, tt.tenantDefault, proxy)
			if got != tt.want || baseURL != tt.wantURL || !slices.Equal(keys, tt.wantKeys) {
				t.Fatalf("selection = %+v, URL = %q, keys = %v", got, baseURL, keys)
			}
		})
	}
}

func TestParseAITaskModelSettingSupportsLegacyAndOrderedFallbacks(t *testing.T) {
	legacy, err := ParseAITaskModelSetting(`{"provider":" OpenRouter ","model":" vendor/main "}`)
	if err != nil || legacy.Provider != "openrouter" || legacy.Model != "vendor/main" || legacy.Fallbacks == nil {
		t.Fatalf("legacy setting = %+v: %v", legacy, err)
	}

	setting, err := ParseAITaskModelSetting(`{
		"provider":"9ROUTER",
		"model":"gpt-5.1[1m]",
		"fallbacks":[
			{"provider":" OpenRouter ","model":" openai/gpt-5-mini "},
			{"provider":"openai","model":"gpt-5-mini"}
		]
	}`)
	wantFallbacks := []AITaskModel{
		{Provider: "openrouter", Model: "openai/gpt-5-mini"},
		{Provider: "openai", Model: "gpt-5-mini"},
	}
	if err != nil || setting.Provider != "9router" || setting.Model != "gpt-5.1[1m]" ||
		!slices.Equal(setting.Fallbacks, wantFallbacks) {
		t.Fatalf("ordered setting = %+v: %v", setting, err)
	}
}

func TestNormalizeAITaskModelSettingValidatesFallbackChain(t *testing.T) {
	tests := []struct {
		name    string
		setting AITaskModelSetting
		valid   bool
	}{
		{
			name: "inherited default with fallback",
			setting: AITaskModelSetting{Fallbacks: []AITaskModel{
				{Provider: "openrouter", Model: "openai/gpt-5-mini"},
			}},
			valid: true,
		},
		{
			name: "duplicate explicit provider",
			setting: AITaskModelSetting{
				AITaskModel: AITaskModel{Provider: "openrouter", Model: "openai/gpt-5-mini"},
				Fallbacks:   []AITaskModel{{Provider: "openrouter", Model: "google/gemini-2.5-flash"}},
			},
		},
		{
			name:    "empty fallback",
			setting: AITaskModelSetting{Fallbacks: []AITaskModel{{}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NormalizeAITaskModelSetting(tt.setting)
			if (err == nil) != tt.valid {
				t.Fatalf("validation error = %v, want valid = %t", err, tt.valid)
			}
		})
	}
}
