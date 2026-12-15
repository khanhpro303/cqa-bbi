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
	if req.ThreadType == personalZaloThreadGroup {
		// The collection prompt waits for a caption after an uncaptioned
		// photo in a group, which another member may write.
		conversation = "Loại cuộc trò chuyện: nhóm Zalo nhiều người.\n" + conversation
	}
	return engine.ZaloCollectionWait(ctx, req.TenantID, conversation, redactPersonalZaloPairingCodes(req.Text), hasAttachment)
}
