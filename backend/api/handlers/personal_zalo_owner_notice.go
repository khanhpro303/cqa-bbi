package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

// filterPersonalZaloOwnerNoticeReplies removes only the bubbles tied to an
// automated notice so a separate request in the same turn still reaches the bot.
func filterPersonalZaloOwnerNoticeReplies(ctx context.Context, channel models.Channel, req *personalZaloChatbotRequest) (bool, error) {
	matches := func(id string, at time.Time, quote *engine.ZaloReply) (bool, error) {
		var quoteID string
		if quote != nil && quote.MessageID != id {
			quoteID = quote.MessageID
		}
		matched, err := cloudifyorders.IsOwnerNoticeReply(ctx, db.DB, channel, req.SenderID, quoteID, at)
		if matched || err != nil || quoteID == "" {
			return matched, err
		}
		message := *req
		message.MessageID, message.SentAt = id, at
		return strings.HasPrefix(strings.TrimSpace(personalZaloFollowUpQuoteText(ctx, channel, message, quoteID)), cloudifyorders.OwnerNoticePrefix), nil
	}
	if len(req.InternbotTurnMessages) == 0 {
		return matches(req.MessageID, req.SentAt, req.ZaloReply)
	}
	remaining := make([]personalZaloRecentMessage, 0, len(req.InternbotTurnMessages))
	anchorIgnored := false
	for _, message := range req.InternbotTurnMessages {
		quote := message.ZaloReply
		if message.MessageID == req.MessageID && req.ZaloReply != nil {
			quote = req.ZaloReply
		}
		matched, err := matches(message.MessageID, message.SentAt, quote)
		if err != nil {
			return false, err
		}
		if matched {
			anchorIgnored = anchorIgnored || message.MessageID == req.MessageID
			continue
		}
		remaining = append(remaining, message)
	}
	if len(remaining) == 0 {
		return true, nil
	}
	if len(remaining) != len(req.InternbotTurnMessages) {
		req.InternbotTurnMessages, req.TurnMessages = remaining, remaining
		parts := make([]string, 0, len(remaining))
		for _, message := range remaining {
			if text := strings.TrimSpace(message.Text); text != "" {
				parts = append(parts, text)
			}
		}
		req.Text = strings.Join(parts, "\n")
		if anchorIgnored {
			last := remaining[len(remaining)-1]
			// The gateway still authorizes delivery using its original signed anchor.
			req.replyBindingMessageID, req.replyBindingSentAt = req.MessageID, req.SentAt
			req.MessageID, req.SentAt = last.MessageID, last.SentAt
			req.ZaloReply, req.ZaloReplyChain = last.ZaloReply, last.ZaloReplyChain
			req.Mentions, req.ImageAttachments, req.SourceAttachments = last.Mentions, last.ImageAttachments, last.SourceAttachments
			req.InternbotText = ""
		}
	}
	return false, nil
}

func classifyPersonalZaloOwnerNoticeReply(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) bool {
	if req.ZaloReply != nil || personalZaloTurnHasPhoto(req) || len(personalZaloWorkAttachments(req)) > 0 {
		return false
	}
	for _, message := range req.InternbotTurnMessages {
		if message.ZaloReply != nil {
			return false
		}
	}
	history := make([]workers.ZaloOwnerNoticeTurn, 0, len(req.RecentMessages))
	for _, recent := range req.RecentMessages {
		senderType := "customer"
		if recent.FromAccount {
			senderType = "agent"
		} else if recent.SenderID != req.SenderID {
			continue
		}
		history = append(history, workers.ZaloOwnerNoticeTurn{
			MessageID: recent.MessageID, SenderType: senderType, Text: recent.Text, SentAt: recent.SentAt,
		})
	}
	return workers.ClassifyZaloOwnerNoticeReply(ctx, channel, req.SenderID, req.Text, req.SentAt, history)
}
