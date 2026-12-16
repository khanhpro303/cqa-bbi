package workers

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func isZaloOAOwnerNoticeReply(ctx context.Context, channel models.Channel, oaID string, payload ZaloWebhookPayload) (bool, error) {
	at, ok := strictZaloWebhookTime(payload.Timestamp)
	if !ok {
		return false, nil
	}
	quoteID := strings.TrimSpace(payload.Message.QuoteMsgID)
	matched, err := cloudifyorders.IsOwnerNoticeReply(ctx, db.DB, channel, payload.Sender.ID, quoteID, at)
	if matched || err != nil || !engine.ValidZaloReplyID(quoteID) {
		return matched, err
	}
	// Older notices may only be present in the same-thread quote archive.
	message, _, safeText := archivedZaloOAReply(ctx, channel, payload.Sender.ID, quoteID, payload.Message.MsgID, at, true)
	return safeText && message.SenderExternalID == oaID && strings.HasPrefix(strings.TrimSpace(message.Content), cloudifyorders.OwnerNoticePrefix), nil
}
