package workers

import (
	"context"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func withSePayCollectedOAInbox(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel,
	credentials channels.ZaloOACredentials, activeSessionID string,
) context.Context {
	if verifiedCollectedZaloOAInbox(payload, channel, credentials, activeSessionID) {
		return sepay.WithVerifiedOAInbox(ctx, channel.TenantID, channel.ID, payload.Sender.ID)
	}
	return ctx
}

// Send only to the sender bound to the original turn. The OA adapter
// checks authorization before upload and again before the provider sends.
func sendZaloOASePayReport(ctx context.Context, adapter *channels.ZaloOAAdapter, runtime agents.Runtime, in agents.RunInput, groupID string, data []byte) error {
	authorizer, ok := runtime.(interface {
		AuthorizeSePayReport(context.Context, agents.RunInput) bool
	})
	if !ok || groupID != "" || in.Tier != agents.TierPrivate || in.SenderID == "" || len(data) == 0 {
		return channels.ErrInternalWorkUnavailable
	}
	_, err := adapter.SendInternalWorkMedia(ctx, in.SenderID, false, "bao-cao-sepay.png", data, func(ctx context.Context) error {
		if !authorizer.AuthorizeSePayReport(ctx, in) {
			return channels.ErrInternalWorkUnavailable
		}
		return nil
	})
	return err
}
