package handlers

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/workers"
)

// personalZaloOrderReply describes a group message for order-notice
// confirmation: the account's message just before it and the account
// message it quotes come from the gateway's recent history.
func personalZaloOrderReply(channel models.Channel, req personalZaloChatbotRequest, crmGroupID string) workers.PersonalOrderReply {
	reply := workers.PersonalOrderReply{
		Channel: channel, CRMGroupID: crmGroupID, ZaloGroupID: req.ThreadID,
		SenderID: req.SenderID, SenderName: req.SenderName, MessageID: req.MessageID,
		Text: strings.TrimSpace(req.Text), At: req.SentAt,
	}
	if req.ZaloReply != nil {
		reply.QuoteMessageID = req.ZaloReply.MessageID
	}
	anchor := func(m personalZaloRecentMessage) *workers.PersonalOrderAnchor {
		if !m.FromAccount {
			return nil
		}
		return &workers.PersonalOrderAnchor{Text: m.Text, SentAt: m.SentAt}
	}
	current := -1
	for i, m := range req.RecentMessages {
		if m.MessageID == req.MessageID {
			current = i
		}
		if reply.QuoteMessageID != "" && m.MessageID == reply.QuoteMessageID {
			reply.Quoted = anchor(m)
		}
	}
	previous := len(req.RecentMessages) - 1
	if current >= 0 {
		previous = current - 1
	}
	if previous >= 0 && !req.RecentMessages[previous].SentAt.After(req.SentAt) {
		reply.Previous = anchor(req.RecentMessages[previous])
	}
	return reply
}
