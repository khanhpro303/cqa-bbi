package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

// capturePersonalZaloFollowUpReply records the group customer's answers in
// approved Chatbot groups. Internbot requests finish before this hook, so a supervisor's
// internal simulation can never become a customer delivery response.
func capturePersonalZaloFollowUpReply(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) error {
	if req.ThreadType != personalZaloThreadGroup || req.MessageID == "" || req.DeliveryReceipt != "" || cloudifyorders.FollowUpReplyStatus(req.Text) == "" {
		return nil
	}
	identity, err := personalZaloGroupIdentity(ctx, channel, req)
	if err != nil || identity.CRMGroupID == "" {
		return err
	}
	reply := cloudifyorders.FollowUpReply{
		TenantID: req.TenantID, ChannelID: req.ChannelID, GroupID: identity.CRMGroupID, ZaloGroupID: req.ThreadID,
		SenderID: req.SenderID, SenderName: req.SenderName, MessageID: req.MessageID,
		Text: req.Text, SentAt: req.SentAt,
	}
	if req.ZaloReply != nil {
		reply.QuoteMessageID = req.ZaloReply.MessageID
		reply.QuoteText = personalZaloFollowUpQuoteText(ctx, channel, req, reply.QuoteMessageID)
	}
	delivery, status, err := cloudifyorders.FindCampaignFollowUpReply(ctx, db.DB, reply)
	if err != nil || delivery == nil || strings.TrimSpace(delivery.CustomerMA) == "" {
		return err
	}
	// The same check as on the OA: any member who is not staff answers for
	// the group's customer.
	if ok, err := workers.GroupOrderCustomer(ctx, channel, identity.CRMGroupID, req.ThreadID, req.SenderID, delivery.CustomerMA, true); err != nil || !ok {
		return err
	}
	_, err = cloudifyorders.SaveCampaignFollowUpReply(ctx, db.DB, *delivery, status, reply)
	return err
}

// The signed request carries a preview and display name, which do not prove
// who sent the quoted message. Only use the same-thread archived original
// when the connected Zalo account is its sender.
func personalZaloFollowUpQuoteText(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, quoteID string) string {
	if !engine.ValidZaloReplyID(quoteID) || quoteID == req.MessageID || channel.ExternalID == "" {
		return ""
	}
	row, found := personalZaloQuoteArchive(ctx, req)(quoteID)
	if !found || row.SentAt.IsZero() || row.SentAt.After(req.SentAt) || row.ContentType != "text" || personalZaloQuoteDeleted(row) {
		return ""
	}
	var metadata struct {
		SenderUID string `json:"sender_uid"`
	}
	if json.Unmarshal([]byte(row.RawData), &metadata) != nil || metadata.SenderUID != channel.ExternalID {
		return ""
	}
	return row.Content
}
