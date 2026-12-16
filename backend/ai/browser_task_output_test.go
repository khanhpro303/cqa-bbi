package ai

import "testing"

func TestToolOutputLimit(t *testing.T) {
	req := ToolChatRequest{MaxOutputTokens: 123}
	if got := (&OpenAIProvider{}).toolChatBody(req)["max_completion_tokens"]; got != 123 {
		t.Fatalf("OpenAI output limit=%v", got)
	}
	if got := (&ClaudeProvider{maxTokens: 200}).toolChatParams(req).MaxTokens; got != 123 {
		t.Fatalf("Claude output limit=%d", got)
	}
	if got := geminiToolConfig(req).MaxOutputTokens; got != 123 {
		t.Fatalf("Gemini output limit=%d", got)
	}
}
