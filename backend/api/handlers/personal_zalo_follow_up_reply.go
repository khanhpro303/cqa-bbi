package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// capturePersonalZaloFollowUpReply records customer answers in approved
// Chatbot groups. Internbot requests finish before this hook, so a supervisor's
// internal simulation can never become a customer delivery response.
func capturePersonalZaloFollowUpReply(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) error {
	if req.ThreadType != personalZaloThreadGroup || req.MessageID == "" || req.DeliveryReceipt != "" || cloudifyorders.FollowUpReplyStatus(req.Text) == "" {
		return nil
	}
	identity, err := personalZaloGroupIdentity(ctx, channel, req)
	if err != nil || identity.CRMGroupID == "" {
		return err
	}
	staff, err := isPersonalZaloGroupStaff(ctx, channel, req.SenderID)
	if err != nil || staff {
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
	database := db.DB.WithContext(ctx)
	var linked int64
	err = cloudifyorders.OrderCustomerGroups(database, req.TenantID, delivery.CustomerMA).
		Where("id = ? AND channel_id = ? AND zalo_group_id = ?", identity.CRMGroupID, channel.ID, req.ThreadID).
		Count(&linked).Error
	if err != nil || linked != 1 {
		return err
	}
	verified := personalZaloIdentityLinks(database, channel).Select("target_id").
		Where("kind = ? AND sender_id = ? AND verified_at IS NOT NULL", personalZaloCustomerIdentity, req.SenderID)
	members := database.Model(&models.CRMGroupCustomer{}).Select("zalo_customer_id").Where("group_id = ?", identity.CRMGroupID)
	extraCodes := database.Model(&models.ZaloCustomerCode{}).Select("zalo_customer_id").
		Where("tenant_id = ? AND CAST(TRIM(customer_code) AS BINARY) = CAST(? AS BINARY)", req.TenantID, delivery.CustomerMA)
	var customers []models.ZaloCustomer
	err = personalZaloCustomerOptions(database, req.TenantID).
		Where("id IN (?) AND id IN (?)", verified, members).
		Where("CAST(TRIM(customer_code) AS BINARY) = CAST(? AS BINARY) OR id IN (?)", delivery.CustomerMA, extraCodes).
		Select("name").Limit(2).Find(&customers).Error
	if err != nil || len(customers) != 1 {
		return err
	}
	reply.SenderName = customers[0].Name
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
