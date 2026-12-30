package engine

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

type personalZaloHandoverSender struct {
	cfg         *config.Config
	channel     models.Channel
	deliveryKey string
}

func (sender personalZaloHandoverSender) SendTrackedGroupMessage(ctx context.Context, groupID, text string) (string, error) {
	if _, err := personalzaloalerts.ValidateGroup(ctx, sender.channel, groupID, nil); err != nil {
		return "", err
	}
	if err := personalzaloalerts.SendGroupNotice(ctx, sender.cfg, sender.channel, groupID, "handover:"+sender.deliveryKey, text); err != nil {
		return "", err
	}
	// The gateway confirms its durable delivery key instead of returning a provider message ID.
	return sender.deliveryKey, nil
}

func (sender personalZaloHandoverSender) SendTextMessage(context.Context, string, string) error {
	return errors.New("personal Zalo handover alerts require an internal group")
}

const PersonalZaloCaseDeliveryUnconfirmed = "delivery_unconfirmed"

func NotifyPersonalZaloCaseAlert(ctx context.Context, cfg *config.Config, alert CaseAlert, group personalzaloalerts.Group, deliveryKey string, target models.Channel) string {
	if target.TenantID != alert.TenantID {
		return "destination_unavailable"
	}
	alert.AlertGroupName = group.Name
	if group.ID == "" || group.ID == strings.TrimSpace(alert.SourceGroupID) {
		RecordCaseAlertAttempt(alert, "", group.ID, "failed", "alert_group_is_source_chat")
		return "alert_group_is_source_chat"
	}
	location, err := time.LoadLocation(tenantTimezone(alert.TenantID))
	if err != nil || location == nil {
		location = time.Local
	}
	body := BuildCaseAlertMessage(alert.identified(ctx), time.Now().In(location))
	err = personalzaloalerts.SendGroupNotice(ctx, cfg, target, group.ID, "complaint:"+deliveryKey, body)
	if err != nil {
		code := "delivery_failed"
		if errors.Is(err, personalzaloalerts.ErrUnconfirmed) {
			code = PersonalZaloCaseDeliveryUnconfirmed
		}
		recordHandoverAlertLog(HandoverAlert{TenantID: alert.TenantID}, group.ID, body, "failed", err.Error())
		RecordCaseAlertAttempt(alert, "", group.ID, "failed", code)
		return code
	}
	recordHandoverAlertLog(HandoverAlert{TenantID: alert.TenantID}, group.ID, body, "sent", "")
	RecordCaseAlertAttempt(alert, "", group.ID, "sent", "")
	return ""
}

func NotifyPersonalZaloGroupHandover(ctx context.Context, cfg *config.Config, alert HandoverAlert, groupID, deliveryKey string, onAttempt ...func(error)) bool {
	sender := personalZaloHandoverSender{cfg: cfg, channel: alert.Channel, deliveryKey: deliveryKey}
	return NotifyPersonalZaloHandover(ctx, sender, alert, groupID, true, deliveryKey, onAttempt...)
}

// NotifyPersonalZaloHandover delivers one alert to a recipient already
// validated by the channel handler. The turn reservation and provider receipt
// checks are shared with the Zalo OA management handover.
func NotifyPersonalZaloHandover(ctx context.Context, sender unansweredHandoverSender, alert HandoverAlert, recipient string, isGroup bool, turnID string, onAttempt ...func(error)) bool {
	location, err := time.LoadLocation(tenantTimezone(alert.TenantID))
	if err != nil {
		location = time.Local
	}
	body := BuildHandoverAlertMessage(alert.identified(ctx), time.Now().In(location))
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
