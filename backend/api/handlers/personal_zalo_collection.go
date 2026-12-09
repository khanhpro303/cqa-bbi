package handlers

import (
	"context"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func personalZaloCollectionWait(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) time.Duration {
	lines := internbotConversationLines(ctx, channel, req)
	conversation := personalZaloReplyConversation(req, false, personalZaloGroupClassifierHistory(lines), nil)
	hasAttachment := personalZaloTurnHasPhoto(req) || len(req.SourceAttachments) > 0
	return engine.ZaloCollectionWait(ctx, req.TenantID, conversation, redactPersonalZaloPairingCodes(req.Text), hasAttachment)
}
