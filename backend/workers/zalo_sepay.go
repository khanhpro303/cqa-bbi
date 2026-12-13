package workers

import (
	"context"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func withSePayCollectedOAInbox(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel,
	credentials channels.ZaloOACredentials, activeSessionID string,
) context.Context {
	if !payload.CollectedTurn || activeSessionID == "" || activeSessionID != payload.CollectedSessionID || len(payload.CollectedMsgIDs) == 0 {
		return ctx
	}
	// Only eligible signed messages enter the collection queue. Reuse the
	// original inbox checks on the copy while keeping this grant native-only.
	payload.CollectedTurn = false
	if _, _, ok := verifiedZaloOAInboxTurn(payload, channel, credentials); ok {
		return sepay.WithVerifiedOAInbox(ctx, channel.TenantID, channel.ID, payload.Sender.ID)
	}
	return ctx
}
