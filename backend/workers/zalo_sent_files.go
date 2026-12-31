package workers

import (
	"context"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// noteZaloOASentFiles remembers the files of a verified 1:1 message from
// staffUser for what they may do with them (agents.NoteSentFiles).
func noteZaloOASentFiles(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, staffUser, messageID string, sentAt time.Time) error {
	files := casework.StaffAttachments(zaloOAWorkAttachments(payload))
	if len(files) == 0 {
		return nil
	}
	return agents.NoteSentFiles(ctx, agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: payload.Sender.ID, UserID: staffUser},
		messageID, []agents.SentMessage{{ID: messageID, SentAt: sentAt, Files: files}})
}
