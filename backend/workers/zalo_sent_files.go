package workers

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// noteZaloOASentFiles remembers the files of a verified 1:1 message from
// staffUser for their assistants (agents.NoteSentFiles). The message is
// answered all the same after a failure, but is shown no files.
func noteZaloOASentFiles(ctx context.Context, payload *ZaloWebhookPayload, channel models.Channel, staffUser, messageID string, sentAt time.Time) {
	files := zaloOAWorkAttachments(*payload)
	if len(files) == 0 {
		return
	}
	if err := agents.NoteSentFiles(ctx, agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: payload.Sender.ID, UserID: staffUser},
		messageID, files, func(string) time.Time { return sentAt }); err != nil {
		payload.sentFilesLost = true
		log.Printf("[my-assistants] channel %s: remember sent files: %v", channel.ID, err)
	}
}

// zaloOASentFilesLost reports whether a file of a turn in chat is not among
// those remembered. The messages of a collected turn were noted one by one, as
// they arrived.
func zaloOASentFilesLost(ctx context.Context, payload ZaloWebhookPayload, chat agents.PersonalChat) bool {
	if !payload.CollectedTurn {
		return payload.sentFilesLost
	}
	claimed, err := agents.SentFilesClaimed(ctx, chat, zaloOAWorkAttachments(payload))
	if err != nil {
		log.Printf("[my-assistants] channel %s: check sent files: %v", chat.ChannelID, err)
	}
	return err != nil || !claimed
}
