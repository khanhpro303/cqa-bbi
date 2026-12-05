package handlers

import "github.com/vietbui/chat-quality-agent/engine"

// Keep the reply relationship separate from the current message, including
// each source bubble in a collected turn. A quote cannot activate commands.
func personalZaloQuotedContext(req personalZaloChatbotRequest) string {
	var replies []engine.ZaloReply
	if len(req.ResolvedQuoteSources) > 0 {
		for i := len(req.ResolvedQuoteSources) - 1; i >= 0; i-- {
			reply := req.ResolvedQuoteSources[i].ZaloReply
			reply.Text = redactPersonalZaloPairingCodes(reply.Text)
			reply.SenderName = redactPersonalZaloPairingCodes(reply.SenderName)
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
