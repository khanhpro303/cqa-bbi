package engine

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// linkWorkAlertMessage ties a delivered private message about a work (an alert,
// an assignment, a reminder) to that work, so the recipient can answer by
// replying to it. The message has already arrived: a failure here only costs
// that shortcut, never the delivery.
func linkWorkAlertMessage(ctx context.Context, work models.CustomerCase, channelID, recipient, messageID string) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := casework.SaveAlertMessage(saveCtx, work, channelID, recipient, messageID); err != nil {
		log.Printf("[internal-work-alert] work %s: replies to this alert will not be recognized: %v", work.ID, err)
	}
}

// observeWorkAlertMessages links what an OA sender delivers to recipient. A
// long text goes out as several messages, and any of them can be quoted.
// Senders that report the message ID themselves are left alone.
func observeWorkAlertMessages(sender any, work models.CustomerCase, channelID, recipient string) {
	observed, ok := sender.(interface {
		SetSentObserver(func(context.Context, channels.SentMessage))
	})
	if !ok {
		return
	}
	observed.SetSentObserver(func(ctx context.Context, sent channels.SentMessage) {
		if sent.UserID == recipient {
			linkWorkAlertMessage(ctx, work, channelID, recipient, sent.MessageID)
		}
	})
}

// linkDongNghiepMessage links an assignment, a reminder or one of its files
// that a sender delivered to the assignee in private and returned the ID of.
// Messages in a group belong to everyone there and are found by their receipt.
func linkDongNghiepMessage(ctx context.Context, work models.CustomerCase, destination dongNghiepDestination, messageID string) {
	if messageID != "" && !destination.isGroup() {
		linkWorkAlertMessage(ctx, work, destination.channel.ID, destination.id, messageID)
	}
}
