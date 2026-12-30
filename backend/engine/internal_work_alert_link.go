package engine

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// linkWorkAlertMessage ties a delivered message about a work (an alert, an
// assignment, a reminder) to that work, so staff can answer by replying to it:
// the recipient, or anyone in the group it went to (toGroup). The message has
// already arrived: a failure here only costs that shortcut, never the delivery.
func linkWorkAlertMessage(ctx context.Context, work models.CustomerCase, channelID, recipient string, toGroup bool, messageID string) {
	save := casework.SaveAlertMessage
	if toGroup {
		save = casework.SaveGroupAlertMessage
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := save(saveCtx, work, channelID, recipient, messageID); err != nil {
		log.Printf("[internal-work-alert] work %s: replies to this alert will not be recognized: %v", work.ID, err)
	}
}

// observeWorkAlertMessages links what an OA sender delivers to recipient, a
// person or a group. A long text goes out as several messages, and any of them
// can be quoted. Senders that report the message ID themselves are left alone.
func observeWorkAlertMessages(sender any, work models.CustomerCase, channelID, recipient string, toGroup bool) {
	observed, ok := sender.(interface {
		SetSentObserver(func(context.Context, channels.SentMessage))
	})
	if !ok {
		return
	}
	observed.SetSentObserver(func(ctx context.Context, sent channels.SentMessage) {
		to := sent.UserID
		if toGroup {
			to = sent.GroupID
		}
		if to == recipient {
			linkWorkAlertMessage(ctx, work, channelID, recipient, toGroup, sent.MessageID)
		}
	})
}

// linkDongNghiepMessage links an assignment, a reminder or a file about one
// work that a sender delivered and returned the ID of.
func linkDongNghiepMessage(ctx context.Context, work models.CustomerCase, destination dongNghiepDestination, messageID string) {
	if messageID != "" {
		linkWorkAlertMessage(ctx, work, destination.channel.ID, destination.id, destination.isGroup(), messageID)
	}
}
