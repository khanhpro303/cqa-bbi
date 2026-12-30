package engine

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// linkWorkAlertMessage ties a delivered private alert to its work, so the
// recipient can answer by replying to it. The alert has already arrived: a
// failure here only costs that shortcut, never the delivery.
func linkWorkAlertMessage(ctx context.Context, work models.CustomerCase, channelID, recipient, messageID string) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := casework.SaveAlertMessage(saveCtx, work, channelID, recipient, messageID); err != nil {
		log.Printf("[internal-work-alert] work %s: replies to this alert will not be recognized: %v", work.ID, err)
	}
}

// observeWorkAlertMessages links what an OA sender delivers to recipient. A
// long alert goes out as several messages, and any of them can be quoted.
func observeWorkAlertMessages(sender aiFailureSender, work models.CustomerCase, channelID, recipient string) {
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
