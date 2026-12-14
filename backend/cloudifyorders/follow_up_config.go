package cloudifyorders

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var followUpVariable = regexp.MustCompile(`\{[^{}]*\}`)

func ValidateFollowUpConfig(cfg *models.CampaignFollowUpConfig, template string) error {
	if cfg == nil {
		return errors.New("missing follow-up configuration")
	}
	switch cfg.Trigger {
	case KindCreated, KindStatusChanged, KindUpdated, KindOrderApproved, KindOrderPacked, KindDeliveryListCreated:
	default:
		if !IsDeliveryKind(cfg.Trigger) {
			return errors.New("invalid Cloudify trigger")
		}
	}
	if cfg.Trigger == KindDeliveryListCreated {
		if strings.TrimSpace(cfg.InternalGroupID) == "" || utf8.RuneCountInString(cfg.InternalGroupID) > 80 || cfg.Days != 0 || cfg.Time != "" {
			return errors.New("new delivery lists require one internal group and immediate delivery")
		}
	} else {
		if cfg.InternalGroupID != "" || cfg.InternalGroupConfirmed {
			return errors.New("internal groups require the new delivery list trigger")
		}
		if cfg.Days < 1 || cfg.Days > 365 {
			return errors.New("days must be between 1 and 365")
		}
		at, err := time.Parse("15:04", cfg.Time)
		if err != nil || at.Format("15:04") != cfg.Time {
			return errors.New("invalid send time")
		}
	}
	for _, value := range []string{cfg.FromStatus, cfg.ToStatus} {
		if value == "" {
			continue
		}
		switch cfg.Trigger {
		case KindStatusChanged:
			if _, valid := statusNames[value]; valid {
				continue
			}
		case KindDeliveryStatus:
			if _, valid := deliveryStatusNames[value]; valid {
				continue
			}
		}
		return errors.New("invalid status filter")
	}
	template = strings.TrimSpace(template)
	if template == "" || utf8.RuneCountInString(template) > 1800 {
		return errors.New("follow-up text must contain 1 to 1800 characters")
	}
	allowed := []string{"{ma_don}", "{khach_hang}", "{ngay_moc}", "{ngay}", "{trang_thai}", "{trang_thai_cu}"}
	if cfg.Trigger == KindDeliveryListCreated {
		allowed = []string{"{so_bang_ke}", "{ngay}"}
	} else if IsDeliveryKind(cfg.Trigger) {
		allowed = append(allowed, "{so_bang_ke}", "{phieu_xuat}")
	} else if cfg.Trigger == KindOrderPacked {
		allowed = append(allowed, "{phieu_xuat}")
	}
	for _, variable := range followUpVariable.FindAllString(template, -1) {
		if !slices.Contains(allowed, variable) {
			return fmt.Errorf("invalid follow-up variable %s", variable)
		}
	}
	return nil
}

// HasActiveFollowUp lets the watcher capture a milestone even when its original
// customer notice is disabled. The watcher itself still requires tenant opt-in.
func HasActiveFollowUp(ctx context.Context, database *gorm.DB, tenantID, trigger string) bool {
	var count int64
	err := database.WithContext(ctx).Model(&models.Campaign{}).
		Where("tenant_id = ? AND status = ? AND JSON_UNQUOTE(JSON_EXTRACT(follow_up, '$.trigger')) = ?", tenantID, "active", trigger).
		Limit(1).Count(&count).Error
	return err == nil && count > 0
}

func followUpDueAt(cfg models.CampaignFollowUpConfig, observedAt time.Time) time.Time {
	if cfg.Trigger == KindDeliveryListCreated {
		return observedAt
	}
	clock, _ := time.Parse("15:04", cfg.Time)
	date := observedAt.In(vietnamTime).AddDate(0, 0, cfg.Days)
	return time.Date(date.Year(), date.Month(), date.Day(), clock.Hour(), clock.Minute(), 0, 0, vietnamTime).UTC()
}

func followUpMatches(cfg models.CampaignFollowUpConfig, event models.CloudifyOrderEvent) bool {
	if cfg.Trigger != event.Kind {
		return false
	}
	switch cfg.Trigger {
	case KindDeliveryStatus:
		if lines := DeliveryEventLines(event); len(lines) > 0 {
			return slices.ContainsFunc(lines, func(line DeliveryLine) bool {
				return matchesFollowUpTransition(cfg, deliveryPreviousStatus(event, line), line.Status)
			})
		}
	case KindStatusChanged:
	default:
		return true
	}
	return matchesFollowUpTransition(cfg, event.PrevStatus, event.Status)
}

// followUpDeliveryLines applies status filters to each line of a batched notice.
func followUpDeliveryLines(cfg models.CampaignFollowUpConfig, event models.CloudifyOrderEvent) []DeliveryLine {
	lines := DeliveryEventLines(event)
	if cfg.Trigger != KindDeliveryStatus {
		return lines
	}
	return slices.DeleteFunc(lines, func(line DeliveryLine) bool {
		return !matchesFollowUpTransition(cfg, deliveryPreviousStatus(event, line), line.Status)
	})
}

func deliveryPreviousStatus(event models.CloudifyOrderEvent, line DeliveryLine) string {
	if line.previousStatus != nil {
		return *line.previousStatus
	}
	return event.PrevStatus
}

func matchesFollowUpTransition(cfg models.CampaignFollowUpConfig, previous, current string) bool {
	before, after := followUpStatusCode(cfg.Trigger, previous), followUpStatusCode(cfg.Trigger, current)
	return before != after && (cfg.FromStatus == "" || cfg.FromStatus == before) && (cfg.ToStatus == "" || cfg.ToStatus == after)
}

func followUpStatusCode(kind, status string) string {
	if !IsDeliveryKind(kind) {
		return NormalizeStatus(status)
	}
	status = strings.ToUpper(strings.TrimSpace(status))
	for code, label := range deliveryStatusNames {
		if strings.EqualFold(label, status) {
			return code
		}
	}
	return status
}

func renderFollowUp(template string, event models.CloudifyOrderEvent, orderCode string, lines []DeliveryLine) string {
	statusLabel, date := StatusName, FormatDate(event.OrderDate)
	slips := event.ExportSlipCodes
	if IsDeliveryKind(event.Kind) {
		statusLabel, date = DeliveryStatusName, FormatListDate(event.OrderDate)
		slips = strings.Join(distinct(lines, func(line DeliveryLine) string { return line.SlipCode }), ", ")
	}
	previous := statusLabel(event.PrevStatus)
	if event.Kind == KindDeliveryStatus && len(lines) > 0 {
		previous = strings.Join(distinct(lines, func(line DeliveryLine) string {
			return statusLabel(deliveryPreviousStatus(event, line))
		}), ", ")
	}
	return strings.TrimSpace(strings.NewReplacer(
		"{ma_don}", orderCode,
		"{khach_hang}", event.CustomerName,
		"{ngay_moc}", event.CreatedAt.In(vietnamTime).Format("02/01/2006"),
		"{ngay}", date,
		"{trang_thai}", statusLabel(event.Status),
		"{trang_thai_cu}", previous,
		"{so_bang_ke}", event.DeliveryListCode,
		"{phieu_xuat}", slips,
	).Replace(template))
}
