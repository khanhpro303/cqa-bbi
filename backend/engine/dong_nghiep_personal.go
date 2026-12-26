package engine

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf16"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/tenantpath"
)

var sendDongNghiepPersonal = channels.SendPersonalZaloInternalWork

type dongNghiepPersonalSender struct {
	cfg        *config.Config
	channel    models.Channel
	deliveryID string
}

func (s dongNghiepPersonalSender) send(ctx context.Context, input channels.PersonalZaloInternalWorkMessage) (string, error) {
	if input.MentionID != "" {
		// Our other bots may sit in the staff group. The gateway still refuses
		// anyone who is neither an expected member nor a bot connected now.
		bots, err := personalzaloalerts.GroupBotChannels(ctx, s.channel)
		if err != nil {
			return "", fmt.Errorf("%w: read bot accounts: %v", channels.ErrInternalWorkUnavailable, err)
		}
		input.BotChannels = bots
	}
	return sendDongNghiepPersonal(ctx, s.cfg, s.channel, input)
}

func (s dongNghiepPersonalSender) SendTextMessage(ctx context.Context, recipientID, text string) error {
	_, err := s.send(ctx, channels.PersonalZaloInternalWorkMessage{
		RecipientID: recipientID, DeliveryID: s.deliveryID, Text: text,
	})
	return err
}

func (s *Scheduler) dongNghiepSender(channel models.Channel, deliveryID string) (dongNghiepReminderSender, error) {
	if channel.ChannelType == "personal_zalo_import" {
		return dongNghiepPersonalSender{cfg: s.cfg, channel: channel, deliveryID: deliveryID}, nil
	}
	return dongNghiepReminderSenderFor(channel)
}

// A reminder-channel edit invalidates the schedule claim. The recipient is
// checked separately against the selected channel's own identity records.
func currentDongNghiepBoundSchedule(ctx context.Context, schedule models.InternalWorkReminderSchedule, work models.CustomerCase) bool {
	var count int64
	err := db.DB.WithContext(ctx).Table("customer_cases AS c").
		Joins("JOIN internal_work_reminder_schedules AS s ON s.case_id = c.id AND s.tenant_id = c.tenant_id").
		Where("c.id = ? AND c.tenant_id = ? AND c.case_kind = ? AND c.assignee_id = ?", work.ID, schedule.TenantID, "internal_work", work.AssigneeID).
		Where("c.status IN ?", []string{"open", "in_progress"}).
		Where("s.id = ? AND s.is_active = ? AND s.version = ? AND s.claim_token = ?", schedule.ID, true, schedule.Version, schedule.ClaimToken).
		Count(&count).Error
	return err == nil && count == 1
}

// Personal chat has a smaller text budget than a card with many attachments.
// Keep a link to the full card when the message needs to be shortened.
func boundedDongNghiepPersonalText(text, tenantID, caseID string) string {
	const maxUnits = 2000
	if len(utf16.Encode([]rune(text))) <= maxUnits {
		return text
	}
	query := url.Values{"tab": {"internal-work"}, "case": {caseID}}
	base := ""
	if db.DB != nil {
		base = strings.TrimRight(notifications.AppBaseURL(tenantID), "/")
	}
	suffix := "…\nXem việc và tài liệu: " + base + "/" + url.PathEscape(tenantpath.For(tenantID)) + "/chat-memory?" + query.Encode()
	room := maxUnits - len(utf16.Encode([]rune(suffix)))
	if room <= 0 {
		suffix, room = "…", maxUnits-1
	}
	for offset, r := range text {
		room -= utf16.RuneLen(r)
		if room < 0 {
			return strings.TrimSpace(text[:offset]) + suffix
		}
	}
	return text
}
