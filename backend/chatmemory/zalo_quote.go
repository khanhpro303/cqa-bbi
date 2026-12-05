package chatmemory

import (
	"encoding/json"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Add the relationship to the transcript supplied to the summarizer. Resolve
// content only among records already in scope for this session.
func summaryZaloReplyContext(msgs []models.Message, subjectID string) map[int]string {
	type messageKey struct{ conversationID, externalID string }
	originals := make(map[messageKey]models.Message)
	recalled := make(map[messageKey]bool)
	recallPrefix := "recall:" + subjectID + ":"
	for _, message := range msgs {
		key := messageKey{message.ConversationID, message.ExternalMessageID}
		if target, ok := strings.CutPrefix(message.ExternalMessageID, recallPrefix); subjectID != "" && ok {
			recalled[messageKey{message.ConversationID, target}] = true
		}
		if message.ContentType == "" || message.ContentType == "text" {
			originals[key] = message
		}
	}

	lines := make(map[int]string)
	for i, message := range msgs {
		originalID := engine.ZaloReplyFromRaw(message.RawData)
		if originalID == "" || originalID == message.ExternalMessageID {
			continue
		}
		reply := engine.ZaloReply{MessageID: originalID, ReplyMessageID: message.ExternalMessageID}
		key := messageKey{message.ConversationID, originalID}
		if original, found := originals[key]; found && !recalled[key] && !original.SentAt.After(message.SentAt) {
			var raw struct {
				Deleted bool `json:"deleted"`
			}
			_ = json.Unmarshal([]byte(original.RawData), &raw)
			if !raw.Deleted {
				reply.Text = original.Content
				reply.SenderName = original.SenderName
			}
		}
		lines[i] = engine.ZaloReplyContextLine(reply)
	}
	return lines
}
