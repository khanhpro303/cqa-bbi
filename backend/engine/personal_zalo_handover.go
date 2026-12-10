package engine

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
)

// NotifyPersonalZaloHandover delivers one alert to a recipient already
// validated by the channel handler. The turn reservation and provider receipt
// checks are shared with the Zalo OA management handover.
func NotifyPersonalZaloHandover(ctx context.Context, sender unansweredHandoverSender, alert HandoverAlert, recipient string, isGroup bool, turnID string, onAttempt ...func(error)) bool {
	location, err := time.LoadLocation(tenantTimezone(alert.TenantID))
	if err != nil {
		location = time.Local
	}
	body := BuildHandoverAlertMessage(alert, time.Now().In(location))
	if reason := strings.TrimSpace(alert.Reason); reason != "" {
		body += "\nLý do: " + reason
	}
	attempted := false
	callback := func(err error) {
		attempted = true
		for _, observe := range onAttempt {
			observe(err)
		}
	}
	confirmed := notifyUnansweredHandoverRecipients(ctx, db.RedisClient, sender, alert.Channel, turnID, body,
		[]unansweredHandoverDestination{{id: recipient, isGroup: isGroup}}, callback)
	if confirmed && !attempted {
		callback(nil)
	}
	return confirmed
}
