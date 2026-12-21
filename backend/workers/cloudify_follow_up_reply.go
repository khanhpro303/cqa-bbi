package workers

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// captureCampaignFollowUpReply records a clear customer answer to a
// delivery-completed CRM follow-up. It never consumes the turn, so shortage or
// non-delivery reports continue through the normal complaint and handover flow.
func captureCampaignFollowUpReply(ctx context.Context, payload ZaloWebhookPayload, channel *models.Channel, group *models.CRMGroup, creds channels.ZaloOACredentials) error {
	if !eligibleOrderReply(payload, channel, group, creds) || strings.TrimSpace(payload.Message.Text) == "" || len(payload.Message.Text) > 8000 {
		return nil
	}
	ms, err := strconv.ParseInt(payload.Timestamp, 10, 64)
	if err != nil || ms <= 0 {
		return nil
	}
	reply := cloudifyorders.FollowUpReply{
		TenantID: channel.TenantID, ChannelID: channel.ID, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID,
		SenderID: payload.Sender.ID, MessageID: payload.Message.MsgID, QuoteMessageID: payload.Message.QuoteMsgID,
		Text: payload.Message.Text, SentAt: time.UnixMilli(ms).UTC(),
	}
	delivery, status, err := cloudifyorders.FindCampaignFollowUpReply(ctx, db.DB, reply)
	if err != nil || delivery == nil {
		return err
	}
	ma := strings.TrimSpace(delivery.CustomerMA)
	if ma == "" {
		return nil
	}
	if ok, err := GroupOrderCustomer(ctx, *channel, group.ID, group.ZaloGroupID, payload.Sender.ID, ma, true); err != nil || !ok {
		return err
	}
	if reply.SenderName, err = zaloSenderCRMName(db.DB.WithContext(ctx), channel.TenantID, payload.Sender.ID); err != nil {
		return err
	}
	_, err = cloudifyorders.SaveCampaignFollowUpReply(ctx, db.DB, *delivery, status, reply)
	return err
}
