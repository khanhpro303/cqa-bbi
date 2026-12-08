package handlers

import (
	"context"
	"slices"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func personalZaloCartReplyModel(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) string {
	if !engine.CartReplyNeedsProduct(req.Text) || req.SentAt.IsZero() || req.SenderID == "" {
		return ""
	}
	for _, source := range req.ResolvedQuoteSources {
		if source.ReplyMessageID == req.MessageID {
			quote := source.ZaloReply
			if source.SentAt.IsZero() || !source.SentAt.Before(req.SentAt) {
				quote.Text = ""
			}
			return engine.CartReplyModel(req.Text, &quote, "")
		}
	}
	if req.ZaloReply != nil {
		return "" // The quote was unavailable. An adjacent question cannot replace it.
	}

	// Only the most recent relevant message can provide an implicit subject.
	// A group question must address this customer by a native tag or reply.
	for i := len(req.RecentMessages) - 1; i >= 0; i-- {
		m := req.RecentMessages[i]
		if m.MessageID == req.MessageID || !m.SentAt.Before(req.SentAt) || m.SentAt.Before(req.SentAt.Add(-engine.CartReplyWindow)) {
			continue
		}
		if m.SenderID == req.SenderID {
			return ""
		}
		if req.ThreadType == personalZaloThreadGroup {
			addressed := slices.ContainsFunc(m.Mentions, func(mention engine.InternalWorkMention) bool {
				return mention.UserID == req.SenderID
			})
			if !addressed && m.ZaloReply != nil {
				addressed = slices.ContainsFunc(req.RecentMessages, func(parent personalZaloRecentMessage) bool {
					return parent.MessageID == m.ZaloReply.MessageID && parent.SenderID == req.SenderID && parent.SentAt.Before(m.SentAt)
				})
			}
			if !addressed {
				continue
			}
		}
		model := engine.CartReplyModel(req.Text, nil, m.Text)
		if model == "" || m.FromAccount || m.SenderID == req.AccountExternalID {
			return model
		}
		if staff, _ := isInternbotGroupStaff(ctx, channel, m.SenderID); staff {
			return model
		}
		return ""
	}
	return ""
}
