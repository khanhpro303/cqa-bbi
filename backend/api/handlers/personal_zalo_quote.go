package handlers

import (
	"slices"

	"github.com/vietbui/chat-quality-agent/engine"
)

// Keep the reply relationship separate from the current message, including
// each source bubble in a collected turn. A quote cannot activate commands.
// In a staff member's own chat what they quote themselves is given whole: they
// ask for things to be done with it. So is what a customer quotes in a 1:1 chat
// where the shared history is on.
func personalZaloQuotedContext(req personalZaloChatbotRequest) string {
	var replies []engine.ZaloReply
	whole := func(replyID string) bool {
		return (req.staffSender || req.sharedHistory) && req.ThreadType == personalZaloThreadUser && (replyID == req.MessageID ||
			slices.ContainsFunc(req.InternbotTurnMessages, func(member personalZaloRecentMessage) bool { return member.MessageID == replyID }))
	}
	if len(req.ResolvedQuoteSources) > 0 {
		for i := len(req.ResolvedQuoteSources) - 1; i >= 0; i-- {
			reply := req.ResolvedQuoteSources[i].ZaloReply
			reply.Text = redactPersonalZaloPairingCodes(reply.Text)
			reply.SenderName = redactPersonalZaloPairingCodes(reply.SenderName)
			reply.Whole = whole(reply.ReplyMessageID)
			replies = append(replies, reply)
		}
		return engine.FormatZaloReplyContext(replies...)
	}
	appendReply := func(quote *engine.ZaloReply, replyID string) {
		if quote == nil {
			return
		}
		reply := *quote
		reply.ReplyMessageID = replyID
		reply.Text = redactPersonalZaloPairingCodes(reply.Text)
		reply.SenderName = redactPersonalZaloPairingCodes(reply.SenderName)
		reply.Whole = whole(replyID)
		replies = append(replies, reply)
	}
	anchor := req.ZaloReply
	for _, message := range req.InternbotTurnMessages {
		if message.MessageID == req.MessageID {
			if anchor == nil {
				anchor = message.ZaloReply
			}
			continue
		}
		appendReply(message.ZaloReply, message.MessageID)
	}
	appendReply(anchor, req.MessageID)
	return engine.FormatZaloReplyContext(replies...)
}
