package workers

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// zaloColleague is what the staff who write by hand in this 1:1 chat with the
// OA, in OA Manager or on the Tin nhắn page (recordZaloStaffReply), mean for
// the turn. It is asked anew each time: they may have written since.
func zaloColleague(ctx context.Context, channel models.Channel, creds channels.ZaloOACredentials, groupID string, meta ChannelMetadata, payload ZaloWebhookPayload) intake.Colleague {
	lastAt, ok := strictZaloWebhookTime(payload.Timestamp)
	if meta.ColleagueQuietMinutes <= 0 || groupID != "" || !payload.SignatureVerified || !ok || db.RedisClient == nil {
		return intake.Colleague{}
	}
	oaID := firstNonBlank(creds.OAId, channel.ExternalID)
	wrote, err := db.RedisClient.Get(ctx, zaloStaffReplyKey(payload.AppID, oaID, "direct", payload.Sender.ID)).Int64()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			log.Printf("[intake] channel %s: cannot read when staff last wrote: %v", channel.ID, err)
		}
		return intake.Colleague{}
	}
	return intake.Colleague{
		Minutes: meta.ColleagueQuietMinutes, WroteAt: time.UnixMilli(wrote), LastAt: lastAt, Waited: payload.CollectedTurn,
		Called: intake.CallsBot(payload.Message.Text, meta.GroupBotNames) || intake.StartsWith(payload.Message.Text, meta.SessionKeyword),
	}
}

// zaloTurnLeavesChoice reports whether the bot has something open with the
// person, such as a menu or an order, that its answer is needed to go on with.
func zaloTurnLeavesChoice(ctx context.Context, tenantID, workKey string) bool {
	if hasPendingOptions(ctx, workKey) || zaloTurnHasInteractiveState(ctx, workKey, "") {
		return true
	}
	_, _, open := orderactions.OpenCart(ctx, tenantID, workKey)
	return open
}
