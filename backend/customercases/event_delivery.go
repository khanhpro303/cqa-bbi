package customercases

import (
	"context"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func complaintEventOutcome(c models.CustomerCase, event models.CustomerCaseEvent, replay bool) Outcome {
	action := ActionFollowup
	switch event.Kind {
	case "opened":
		action = ActionCreated
	case "reopened":
		action = ActionReopened
	case "linked":
		action = ActionLinked
	}
	return Outcome{
		Action: action, Case: c, EventID: event.ID, MaterialUpdate: event.MaterialUpdate,
		StaffNotified: event.StaffNotified, repeated: replay, savedDetail: event.Text,
	}
}

// StaffAction describes a persisted complaint for the existing staff-only notice.
func (out Outcome) StaffAction() string {
	if out.Case.ID == "" {
		return ""
	}
	if out.Action == ActionFollowup || out.Action == ActionReopened {
		text := "Đã cập nhật khiếu nại #" + out.Case.DisplayRef() + "."
		if name := strings.Join(strings.Fields(out.Case.AssigneeName), " "); name != "" {
			text += " Phụ trách: " + name + "."
		}
		return text
	}
	return engine.ComplaintStaffAction(out.Case.DisplayRef(), out.Case.AssigneeName)
}

// A legacy personal group alert records ambiguity using an unbound Zalo
// group ID. One-attempt handovers record it explicitly, including direct
// messages with no group ID. A definite rejection remains eligible for replay.
const unconfirmedComplaintAlert = `attempt.error = ? AND (
	(attempt.group_id = '' AND attempt.zalo_group_id <> '') OR
	(attempt.status = 'unconfirmed' AND attempt.kind IN ('tagged_staff', 'fallback_staff', 'fallback'))
)`

// An unconfirmed send may have reached staff. Keep other pending events on
// the same turn eligible for fallback.
func pendingComplaintAlerts(ctx context.Context, tenantID, turnID string) *gorm.DB {
	return db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).
		Joins("JOIN customer_cases ON customer_cases.id = customer_case_events.case_id AND customer_cases.tenant_id = customer_case_events.tenant_id").
		Where("customer_case_events.tenant_id = ? AND customer_case_events.turn_id = ? AND customer_case_events.actor = ? AND customer_case_events.staff_notified = ? AND customer_cases.case_kind = ?",
			tenantID, turnID, SourceBot, false, CaseKindComplaint).
		Where(`NOT EXISTS (
            SELECT 1 FROM customer_case_alerts AS attempt
            WHERE attempt.tenant_id = customer_case_events.tenant_id AND attempt.event_id = customer_case_events.id
                AND `+unconfirmedComplaintAlert+`
        )`, engine.PersonalZaloCaseDeliveryUnconfirmed)
}

// A native turn can file more than one complaint. The most recent record is
// used for the tool result, while earlier undelivered notices still need retry.
func replayPendingComplaintAlerts(ctx context.Context, r Report, latestEventID string) {
	var events []models.CustomerCaseEvent
	err := pendingComplaintAlerts(ctx, r.TenantID, r.TurnID).
		Where("customer_case_events.id <> ?", latestEventID).
		Select("customer_case_events.*").Order("customer_case_events.created_at").Find(&events).Error
	if err != nil {
		log.Printf("[cases] load pending alerts for turn %s: %v", r.TurnID, err)
		return
	}
	for _, event := range events {
		var c models.CustomerCase
		if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", r.TenantID, event.CaseID).First(&c).Error; err != nil {
			log.Printf("[cases] load case for pending alert %s: %v", event.ID, err)
			continue
		}
		out := complaintEventOutcome(c, event, true)
		if alertStaff(ctx, &out, r) {
			rememberComplaintAlert(ctx, r.TenantID, event.ID)
		}
	}
}

func rememberComplaintAlert(ctx context.Context, tenantID, eventID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).
		Where("tenant_id = ? AND id = ?", tenantID, eventID).Update("staff_notified", true).Error; err != nil {
		log.Printf("[cases] mark event %s delivered: %v", eventID, err)
	}
}

// TurnReceiptCode returns the saved, public receipt for a direct customer
// delivery. Multiple complaints on the same turn leave the choice ambiguous.
func TurnReceiptCode(ctx context.Context, tenantID, channelID, subjectID, turnID string) string {
	if db.DB == nil || tenantID == "" || channelID == "" || subjectID == "" || turnID == "" {
		return ""
	}
	var codes []string
	err := db.DB.WithContext(ctx).Model(&models.CustomerCase{}).
		Joins("JOIN customer_case_events ON customer_case_events.case_id = customer_cases.id AND customer_case_events.tenant_id = customer_cases.tenant_id").
		Where("customer_cases.tenant_id = ? AND customer_cases.channel_id = ? AND customer_cases.subject_type = ? AND customer_cases.subject_id = ? AND customer_cases.private = ? AND customer_cases.case_kind = ?",
			tenantID, channelID, "user", subjectID, false, CaseKindComplaint).
		Where("customer_case_events.actor = ? AND customer_case_events.turn_id = ? AND customer_cases.receipt_code IS NOT NULL", SourceBot, turnID).
		Distinct().Limit(2).Pluck("customer_cases.receipt_code", &codes).Error
	if err != nil || len(codes) != 1 {
		return ""
	}
	return codes[0]
}
