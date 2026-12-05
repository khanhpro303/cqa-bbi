package casework

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestMessageLinkIDIsExactAndScopeBound(t *testing.T) {
	base := messageLinkID("tenant", "channel", "group", "thread", "Message-A")
	for name, got := range map[string]string{
		"message case": messageLinkID("tenant", "channel", "group", "thread", "message-a"),
		"thread":       messageLinkID("tenant", "channel", "group", "other", "Message-A"),
		"channel":      messageLinkID("tenant", "other", "group", "thread", "Message-A"),
		"tenant":       messageLinkID("other", "channel", "group", "thread", "Message-A"),
	} {
		if got == base {
			t.Fatalf("%s did not change the exact scoped digest", name)
		}
	}
}

func TestNormalizeReplyInputKeepsNativeAliasesAndLegacyTurn(t *testing.T) {
	at := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	got := normalizeReplyInput(ReplyInput{
		TenantID: " tenant ", ChannelID: " channel ", ThreadType: "group", ThreadID: "thread",
		SenderID: "customer", TurnID: "reply-now", Source: "zalo_oa", Text: " thêm thông tin ",
		OriginalMessageID: "native-old", OriginalTurnID: "oa-derived-old",
		MessageIDs: []string{"bubble-one", "reply-now", "bad id", "bubble-one"}, At: at,
	})
	if got.OriginalMessageID != "native-old" || got.OriginalTurnID != "oa-derived-old" || got.Text != "thêm thông tin" {
		t.Fatalf("normalized reply = %+v", got)
	}
	if len(got.MessageIDs) != 2 || got.MessageIDs[0] != "bubble-one" || got.MessageIDs[1] != "reply-now" {
		t.Fatalf("native aliases = %#v", got.MessageIDs)
	}
	if normalizedReplyTurn(got) == normalizeTurnID(got.TurnID) {
		t.Fatal("reply event identity was not bound to its exact conversation scope")
	}
}

func TestLegacyReplyRowsRequireExactScopedEventIdentity(t *testing.T) {
	input := ReplyInput{
		TenantID: "tenant", ChannelID: "channel", ThreadType: "group", ThreadID: "thread",
		OriginalTurnID: "oa-derived-old",
	}
	want := legacyReplyTurn(input, "customer")
	rows := []legacyReplyRow{
		{CaseID: "right", ChannelID: "channel", SubjectType: "group", SubjectID: "thread", TurnID: want},
		{CaseID: "wrong-case", ChannelID: "CHANNEL", SubjectType: "group", SubjectID: "thread", TurnID: want},
		{CaseID: "wrong-turn", ChannelID: "channel", SubjectType: "group", SubjectID: "thread", TurnID: "other"},
	}
	caseID, err := matchLegacyReplyRows(input, rows, []string{want})
	if err != nil || caseID != "right" {
		t.Fatalf("legacy match = %q, %v", caseID, err)
	}
	rows = append(rows, legacyReplyRow{CaseID: "duplicate", ChannelID: "channel", SubjectType: "group", SubjectID: "thread", TurnID: want})
	if _, err := matchLegacyReplyRows(input, rows, []string{want}); err == nil {
		t.Fatal("ambiguous legacy work was accepted")
	}
}

func TestSameMessageScopeUsesCaseSensitiveValues(t *testing.T) {
	link := models.InternalWorkMessageLink{TenantID: "tenant", ChannelID: "Channel", ThreadType: "group", ThreadID: "Thread", MessageID: "Message"}
	if !sameMessageScope(link, "tenant", "Channel", "group", "Thread", "Message") ||
		sameMessageScope(link, "tenant", "channel", "group", "Thread", "Message") {
		t.Fatal("message link scope comparison is not exact")
	}
}
