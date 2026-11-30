package handlers

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Internbot does not see its drafts reach the customer, and staff answer in
// its place, so its own flow memory is not the conversation. The gateway
// sends the thread as it really happened (recent_messages); the draft reads
// it through the editable PZInternbotRecent prompt.

const (
	// internbotRecentWindow: older messages are another conversation.
	internbotRecentWindow = 6 * time.Hour
	internbotRecentTurns  = 15
	internbotRecentChars  = 500
)

// isInternbotGroupStaff is isPersonalZaloGroupStaff; replaced in tests.
var isInternbotGroupStaff = isPersonalZaloGroupStaff

// internbotConversation is the PZInternbotRecent prompt filled with the
// thread before req, or "" when there is none.
func internbotConversation(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) string {
	lines := internbotConversationLines(ctx, channel, req)
	if len(lines) == 0 {
		return ""
	}
	return engine.BuildTaskPrompt(req.TenantID, engine.PromptPZInternbotRecent, map[string]string{
		"doan_chat": html.EscapeString(strings.Join(lines, "\n")),
	})
}

func internbotConversationLines(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) []string {
	location := time.FixedZone("ICT", 7*60*60)
	since := req.SentAt.Add(-internbotRecentWindow)
	messages := req.RecentMessages
	if len(messages) > internbotRecentTurns {
		messages = messages[len(messages)-internbotRecentTurns:]
	}
	staff := map[string]bool{}
	lines := make([]string, 0, len(messages))
	for _, m := range messages {
		if m.MessageID == req.MessageID || m.SentAt.Before(since) || m.SentAt.After(req.SentAt.Add(time.Minute)) {
			continue
		}
		text := clipPersonalZaloInternbotText(strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(m.Text)), " "), internbotRecentChars)
		if text == "" {
			continue
		}
		name := strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(m.SenderName)), " ")
		var speaker string
		switch {
		case m.FromAccount || (m.SenderID != "" && m.SenderID == req.AccountExternalID):
			speaker = "Nhân viên"
		case req.ThreadType == personalZaloThreadGroup && m.SenderID != "":
			isStaff, seen := staff[m.SenderID]
			if !seen {
				isStaff, _ = isInternbotGroupStaff(ctx, channel, m.SenderID)
				staff[m.SenderID] = isStaff
			}
			speaker = "Khách"
			if isStaff {
				speaker = "Nhân viên"
			}
		default:
			speaker = "Khách"
		}
		if name != "" {
			speaker += " " + name
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s", m.SentAt.In(location).Format("15:04"), speaker, text))
	}
	return lines
}
