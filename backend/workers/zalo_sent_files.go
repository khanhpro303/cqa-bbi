package workers

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// noteZaloOASentFiles remembers the files of a verified 1:1 message from
// staffUser for their assistants (agents.NoteSentFiles). A failure is only
// logged: the message is answered all the same.
func noteZaloOASentFiles(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, staffUser, messageID string, sentAt time.Time) {
	files := zaloOAWorkAttachments(payload)
	if len(files) == 0 {
		return
	}
	if err := agents.NoteSentFiles(ctx, agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID,
		SenderID: payload.Sender.ID, UserID: staffUser}, messageID, sentAt, files); err != nil {
		log.Printf("[my-assistants] channel %s: remember sent files: %v", channel.ID, err)
	}
}
