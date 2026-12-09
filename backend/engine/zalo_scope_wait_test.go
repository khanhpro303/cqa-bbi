package engine

import (
	"strings"
	"testing"
)

func TestIsZaloScopeWaitReply(t *testing.T) {
	for _, reply := range []string{ZaloScopeWaitMarker, "\n**" + ZaloScopeWaitMarker + "**", "`" + ZaloScopeWaitMarker + "` "} {
		if !IsZaloScopeWaitReply(reply) {
			t.Errorf("did not recognize scope wait marker in %q", reply)
		}
	}
	if IsZaloScopeWaitReply("Dạ, " + ZaloScopeWaitMarker) {
		t.Fatal("prose containing a marker must not authorize a wait message")
	}
}

func TestZaloScopeWaitMessageIsAnEditablePlainTextTemplate(t *testing.T) {
	prompt, ok := LookupTaskPrompt(PromptZaloScopeWaitMessage)
	if !ok || prompt.Kind != TaskKindMessage || prompt.AllowsCustomRules() || len(prompt.Placeholders) != 0 {
		t.Fatalf("unexpected wait message definition: %+v", prompt)
	}
	message, err := ResolveZaloScopeWaitMessage(t.Context(), "")
	if err != nil || message != prompt.Instructions || message == "" {
		t.Fatalf("default wait message = %q, %v", message, err)
	}
	if !ValidZaloScopeWaitMessageLength(strings.Repeat("🙂", 900)) || ValidZaloScopeWaitMessageLength(strings.Repeat("🙂", 901)) {
		t.Fatal("message length must count supplementary characters as two UTF-16 code units")
	}
}
