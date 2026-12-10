package caselink

import (
	"slices"
	"strings"
	"testing"
)

func TestEvidenceUsesExactReferencesAndNativeIDs(t *testing.T) {
	evidence := Evidence{Messages: []Message{
		{ID: "a", Text: "Bổ sung (#kh12345) và #T23456.", QuoteID: "old-1"},
		{ID: "b", Text: "#KH12345 · #T1-A · #KH123á · #KH60_more", QuoteID: "old-1"},
		{ID: "c", Text: "#kh99", QuoteID: "c"},
	}}
	if got, want := evidence.Codes(), []string{"KH12345", "T23456", "KH99"}; !slices.Equal(got, want) {
		t.Fatalf("codes = %v, want %v", got, want)
	}
	if got, want := evidence.MessageIDs(), []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Fatalf("source messages = %v, want %v", got, want)
	}
	if got, want := evidence.QuoteIDs(), []string{"old-1"}; !slices.Equal(got, want) {
		t.Fatalf("quotes = %v, want %v", got, want)
	}
}

func TestCaseMessageKeyBindsTenantChannelConversationAndCaseSensitiveMessage(t *testing.T) {
	base := Scope{TenantID: "tenant", ChannelID: "channel", ThreadType: "user", ThreadID: "source"}
	key := base.messageKey("MSG")
	for _, s := range []Scope{
		{TenantID: "another", ChannelID: "channel", ThreadType: "user", ThreadID: "source"},
		{TenantID: "tenant", ChannelID: "another", ThreadType: "user", ThreadID: "source"},
		{TenantID: "tenant", ChannelID: "channel", ThreadType: "group", ThreadID: "source"},
		{TenantID: "tenant", ChannelID: "channel", ThreadType: "user", ThreadID: "another"},
	} {
		if s.messageKey("MSG") == key {
			t.Fatalf("message key leaked into scope %+v", s)
		}
	}
	if base.messageKey("msg") == key {
		t.Fatal("provider message ID lost case sensitivity")
	}
}

func TestReceiptCodeCanBeUsedAsEvidence(t *testing.T) {
	for kind, prefix := range map[string]string{"complaint": "KH", "internal_work": "T"} {
		code := *NewReceiptCode(kind)
		ev := Evidence{Messages: []Message{{Text: "Bổ sung #" + code}}}
		if got := ev.Codes(); !strings.HasPrefix(code, prefix) || !slices.Equal(got, []string{code}) {
			t.Fatalf("%s receipt = %q, parsed codes = %v", kind, code, got)
		}
	}
}

func TestPermissionEvidenceDropsOversizedProofWithoutTruncatingReferences(t *testing.T) {
	evidence := Evidence{Messages: []Message{{ID: "native", QuoteID: "quoted", Text: "#KH12345 " + strings.Repeat("á", 2000) + " #KH67890"}}}
	bounded := evidence.ForPermissionToken()
	if len(bounded.Codes()) != 0 || len(bounded.QuoteIDs()) != 0 || !slices.Equal(bounded.MessageIDs(), []string{"native"}) {
		t.Fatalf("oversized proof became a partial match: %+v", bounded)
	}
}
