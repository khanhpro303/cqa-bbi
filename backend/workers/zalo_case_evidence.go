package workers

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/engine"
)

func zaloOACaseEvidence(payload ZaloWebhookPayload) caselink.Evidence {
	if !payload.SignatureVerified {
		return caselink.Evidence{}
	}
	messages := payload.CollectedCaseMessages
	if !payload.CollectedTurn {
		messages = []caselink.Message{{
			ID:   firstNonBlank(payload.Message.MsgID, payload.Message.AlternateID),
			Text: payload.Message.Text, QuoteID: payload.Message.QuoteMsgID,
		}}
	}
	resolved := make(map[[2]string]bool, len(payload.ResolvedReplies))
	for _, reply := range payload.ResolvedReplies {
		resolved[[2]string{reply.ReplyMessageID, reply.MessageID}] = true
	}
	evidence := caselink.Evidence{Messages: make([]caselink.Message, 0, len(messages))}
	for _, message := range messages {
		message.ID = strings.TrimSpace(message.ID)
		message.QuoteID = strings.TrimSpace(message.QuoteID)
		if !engine.ValidZaloReplyID(message.ID) {
			message.ID = ""
		}
		if !engine.ValidZaloReplyID(message.QuoteID) || message.ID == message.QuoteID ||
			!resolved[[2]string{message.ID, message.QuoteID}] {
			message.QuoteID = ""
		}
		message.Text = engine.RedactPersonalZaloSecrets(message.Text)
		if message.ID != "" || strings.TrimSpace(message.Text) != "" {
			evidence.Messages = append(evidence.Messages, message)
		}
	}
	return evidence
}
