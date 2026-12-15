package customercases

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const alertTimeout = 10 * time.Second

// MetaEnabled is the channel metadata switch for complaint cases: the bot
// gets the complaint guide and the customer's open cases, a HANDOVER turn
// goes to the bot so it can record the case, and staff are alerted about
// cases. Unset means off: turn it on once the Langflow MCP Tools node lists
// complaint_record, or complaints would reach a bot that cannot record them.
const MetaEnabled = "complaint_cases"

// EnabledFor reads the switch from channel metadata JSON.
func EnabledFor(metadata string) bool {
	var m map[string]interface{}
	if json.Unmarshal([]byte(metadata), &m) != nil {
		return false
	}
	v, _ := m[MetaEnabled].(bool)
	return v
}

// Both Zalo surfaces use this single route, under the report's delivery lock.
// Only a definite rejection permits another send. The gateway may already
// have delivered a notice whose receipt was lost.
var sendAlert = func(ctx context.Context, ch models.Channel, a engine.CaseAlert) bool {
	settings := ParseSettings(ch.Metadata)
	type recipient struct{ crm, personal string }
	primary := recipient{a.GroupID, a.PersonalZaloGroupID}
	fallback := recipient{settings.FallbackGroupID, settings.FallbackPersonalZaloGroupID}
	code := ""
	for i, dest := range []recipient{primary, fallback} {
		if dest == (recipient{}) || (i == 1 && dest == primary) {
			continue
		}
		a.GroupID, a.PersonalZaloGroupID = dest.crm, dest.personal
		if i == 0 && fallback != (recipient{}) && fallback != primary {
			first, cancel := context.WithTimeout(ctx, alertTimeout/2)
			code = sendComplaintNotice(first, ch, a)
			cancel()
		} else {
			code = sendComplaintNotice(ctx, ch, a)
		}
		if code == "" {
			return true
		}
		if code == engine.PersonalZaloCaseDeliveryUnconfirmed {
			break
		}
	}
	if code == "" {
		code = "alert_group_not_configured"
		engine.RecordCaseAlertAttempt(a, "", "", "failed", code)
	}
	logComplaintFailure(a, code)
	return false
}

func logComplaintFailure(a engine.CaseAlert, code string) {
	ref := a.ReceiptCode
	if ref == "" {
		ref = a.CaseID
	}
	detail := fmt.Sprintf("Không gửi được thông báo khiếu nại #%s (kênh %s)", ref, a.Channel.ID)
	db.LogActivity(a.TenantID, "", "", "notification.complaint_error", "customer_case", a.CaseID, detail, code, "")
}

// A nonempty result is a safe, staff-facing failure code, never a provider response.
func sendComplaintNotice(ctx context.Context, ch models.Channel, a engine.CaseAlert) string {
	destination, err := ResolveComplaintGroup(ctx, ch, a.GroupID, a.PersonalZaloGroupID, a.SourceGroupID, nil)
	if err != nil {
		engine.RecordCaseAlertAttempt(a, a.GroupID, a.PersonalZaloGroupID, "failed", "destination_unavailable")
		return "destination_unavailable"
	}
	if destination.personal.ID != "" {
		cfg, err := config.Load()
		if err != nil {
			a.AlertGroupName = destination.personal.Name
			engine.RecordCaseAlertAttempt(a, "", destination.personal.ID, "failed", "sender_unavailable")
			return "sender_unavailable"
		}
		deliveryKey := a.EventID
		if deliveryKey == "" {
			// A manual move can re-enter a stream and needs a separate notice each time.
			deliveryKey = uuid.NewString()
		}
		return engine.NotifyPersonalZaloCaseAlert(ctx, cfg, a, destination.personal, deliveryKey)
	}
	adapter, err := channelAdapter(destination.oa)
	if err != nil {
		engine.RecordCaseAlertAttempt(a, destination.groupID, destination.zaloGroupID, "failed", "sender_unavailable")
		return "sender_unavailable"
	}
	return engine.NotifyCaseToGroup(ctx, adapter, a, destination.groupID, destination.zaloGroupID)
}

// alertStaff reports whether the event is covered by an actual staff send
// or by the existing policy for routine progress reminders and summaries.
func alertStaff(ctx context.Context, out *Outcome, r Report) bool {
	c := out.Case
	if out.repeated && out.EventID != "" {
		// If transmission succeeded but recording it on the case event
		// was interrupted, recover the durable send receipt before retrying.
		var attempts []models.CustomerCaseAlert
		err := db.DB.WithContext(ctx).Table("customer_case_alerts AS attempt").
			Where("attempt.tenant_id = ? AND attempt.event_id = ? AND (attempt.status IN ? OR ("+unconfirmedComplaintAlert+"))",
				c.TenantID, out.EventID, []string{"sent", "suppressed"}, engine.PersonalZaloCaseDeliveryUnconfirmed).
			Order("attempt.created_at DESC, attempt.id DESC").Limit(1).Select("attempt.status, attempt.error").Find(&attempts).Error
		if err != nil {
			log.Printf("[cases] check event delivery %s: %v", out.EventID, err)
			out.DeliveryStatus = "pending"
			return false
		}
		if len(attempts) != 0 {
			attempt := attempts[0]
			out.DeliveryStatus = attempt.Status
			return attempt.Error != engine.PersonalZaloCaseDeliveryUnconfirmed
		}
	}
	trace := engine.CaseAlert{TenantID: c.TenantID, CaseID: c.ID, ReceiptCode: c.DisplayRef(), Channel: models.Channel{ID: c.ChannelID}, EventID: out.EventID, Kind: out.Action}
	switch out.Action {
	case ActionCreated, ActionReopened:
	case ActionFollowup:
		if !out.MaterialUpdate && c.LastAlertAt != nil && time.Since(*c.LastAlertAt) < followupAlertGap {
			engine.RecordCaseAlertAttempt(trace, "", "", "suppressed", "routine_followup_cooldown")
			out.DeliveryStatus = "suppressed"
			return true
		}
	case ActionLinked:
		out.DeliveryStatus = "pending"
		if out.linkedNotified {
			out.DeliveryStatus = "covered"
		}
		return out.linkedNotified
	default:
		return false
	}
	out.DeliveryStatus = "failed"
	if c.ChannelID == "" {
		engine.RecordCaseAlertAttempt(trace, "", "", "failed", "case_channel_missing")
		logComplaintFailure(trace, "case_channel_missing")
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertTimeout)
	defer cancel()
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", c.ChannelID, c.TenantID).First(&ch).Error; err != nil {
		log.Printf("[cases] alert: load channel %s: %v", c.ChannelID, err)
		engine.RecordCaseAlertAttempt(trace, "", "", "failed", "case_channel_unavailable")
		logComplaintFailure(trace, "case_channel_unavailable")
		return false
	}
	if !EnabledFor(ch.Metadata) {
		engine.RecordCaseAlertAttempt(trace, "", "", "failed", "complaint_alerts_disabled")
		return false
	}
	group := ""
	if c.SubjectType == "group" || ch.ChannelType == "personal_zalo_import" {
		group = r.ChatGroup
		if strings.TrimSpace(group) == "" {
			group = c.CustomerName
			if ch.ChannelType == "personal_zalo_import" {
				group = r.ZaloGroupID
			}
		}
	}
	a := engine.CaseAlert{
		TenantID: c.TenantID, CaseID: c.ID, EventID: out.EventID, Channel: ch, Kind: out.Action, ZaloUserID: c.ZaloUserID,
		ReceiptCode: c.DisplayRef(), MaterialUpdate: out.MaterialUpdate,
		ReporterName: r.ReporterName, CustomerName: c.CustomerName, CustomerCode: c.CustomerCode, ChatGroup: group,
		TypeLabel: TypeLabel(c.Type), Severity: c.Severity, Title: c.Title, StatusLabel: StatusLabel(c.Status),
		FollowupCount: c.FollowupCount, ImageCount: len(parseImages(c.Images)), FromSummary: r.Source == SourceSummary,
		SourceGroupID: r.ZaloGroupID,
		AssigneeName:  c.AssigneeName,
	}
	if st, ok := ParseSettings(ch.Metadata).Stream(c.Stream); ok {
		a.StreamName, a.GroupID, a.PersonalZaloGroupID = st.Name, st.AlertGroupID, st.PersonalZaloGroupID
	}
	if out.Action == ActionCreated {
		a.Detail, a.Evidence = c.Detail, c.Evidence
	} else if out.repeated {
		a.Detail = out.savedDetail
	} else {
		// What the customer said this time.
		a.Detail, a.Evidence = r.Detail, r.Evidence
		if r.Title != c.Title {
			a.Detail = joinNonEmpty(r.Title, r.Detail)
		}
	}
	if !sendAlert(ctx, ch, a) {
		log.Printf("[cases] alert for case %s (%s) was not delivered", c.ID, out.Action)
		return false
	}
	now := time.Now()
	db.DB.WithContext(ctx).Model(&models.CustomerCase{}).Where("id = ?", c.ID).Update("last_alert_at", now)
	out.Case.LastAlertAt = &now
	out.DeliveryStatus = "sent"
	return true
}

// AlertStreamMoved tells a stream's group that staff moved an open case to
// it. Best effort: the move stands even if the alert fails.
func AlertStreamMoved(ctx context.Context, c models.CustomerCase, actor string) {
	if c.Stream == "" {
		return
	}
	baseAlert := engine.CaseAlert{TenantID: c.TenantID, CaseID: c.ID, ReceiptCode: c.DisplayRef(), Channel: models.Channel{ID: c.ChannelID}, Kind: "moved"}
	if c.ChannelID == "" {
		engine.RecordCaseAlertAttempt(baseAlert, "", "", "failed", "case_channel_missing")
		logComplaintFailure(baseAlert, "case_channel_missing")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertTimeout)
	defer cancel()
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", c.ChannelID, c.TenantID).First(&ch).Error; err != nil {
		engine.RecordCaseAlertAttempt(baseAlert, "", "", "failed", "case_channel_unavailable")
		logComplaintFailure(baseAlert, "case_channel_unavailable")
		return
	}
	if !EnabledFor(ch.Metadata) {
		engine.RecordCaseAlertAttempt(baseAlert, "", "", "failed", "complaint_alerts_disabled")
		return
	}
	st, _ := ParseSettings(ch.Metadata).Stream(c.Stream)
	a := engine.CaseAlert{
		TenantID: c.TenantID, CaseID: c.ID, Channel: ch, Kind: "moved", ReceiptCode: c.DisplayRef(), ZaloUserID: c.ZaloUserID,
		ReporterName: c.ReporterName, CustomerName: c.CustomerName, CustomerCode: c.CustomerCode,
		TypeLabel: TypeLabel(c.Type), Severity: c.Severity, Title: c.Title, Detail: c.Detail, Evidence: c.Evidence,
		StatusLabel: StatusLabel(c.Status), ImageCount: len(parseImages(c.Images)),
		StreamName: st.Name, GroupID: st.AlertGroupID, PersonalZaloGroupID: st.PersonalZaloGroupID, MovedBy: actor,
		SourceGroupID: c.ZaloGroupID,
		AssigneeName:  c.AssigneeName,
	}
	if c.SubjectType == "group" {
		a.ChatGroup = c.CustomerName
	}
	if !sendAlert(ctx, ch, a) {
		log.Printf("[cases] stream move alert for case %s was not delivered", c.ID)
	}
}

// CaseAlerts returns a case's alert attempts, newest first. Missing historical
// rows simply mean the case predates alert outcome tracking.
func CaseAlerts(ctx context.Context, tenantID, caseID string) ([]models.CustomerCaseAlert, error) {
	rows := make([]models.CustomerCaseAlert, 0)
	err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND case_id = ?", tenantID, caseID).
		Order("created_at DESC, id DESC").Limit(100).Find(&rows).Error
	return rows, err
}

// PendingComplaintStaffAction references the saved complaints still waiting
// for a staff notice on this turn.
func PendingComplaintStaffAction(ctx context.Context, tenantID, turnID string) string {
	if db.DB == nil || turnID == "" {
		return ""
	}
	var rows []struct {
		models.CustomerCase
		EventKind string
	}
	err := pendingComplaintAlerts(ctx, tenantID, turnID).
		Select("customer_cases.id, customer_cases.receipt_code, customer_cases.assignee_name, customer_case_events.kind AS event_kind").
		Order("customer_case_events.created_at, customer_case_events.id").Scan(&rows).Error
	if err != nil {
		log.Printf("[cases] load references for fallback notice: %v", err)
		return ""
	}
	actions := make([]string, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		out := complaintEventOutcome(row.CustomerCase, models.CustomerCaseEvent{Kind: row.EventKind}, false)
		actions = append(actions, out.StaffAction())
	}
	return strings.Join(actions, "\n")
}

// CaseFallbackObserver associates an actual handover result with the cases
// whose original alert failed on this turn.
func CaseFallbackObserver(ctx context.Context, tenantID, turnID string) engine.HandoverDeliveryObserver {
	if turnID == "" {
		return nil
	}
	return func(groupID, zaloGroupID, kind, status, errorCode string) {
		traceCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		var events []models.CustomerCaseEvent
		if err := pendingComplaintAlerts(traceCtx, tenantID, turnID).
			Select("customer_case_events.id, customer_case_events.case_id").
			Find(&events).Error; err != nil {
			log.Printf("[cases] load fallback trace events: %v", err)
			return
		}
		if status == "sent" && len(events) != 0 {
			ids := make([]string, 0, len(events))
			for _, event := range events {
				ids = append(ids, event.ID)
			}
			if err := db.DB.WithContext(traceCtx).Model(&models.CustomerCaseEvent{}).
				Where("tenant_id = ? AND id IN ?", tenantID, ids).Update("staff_notified", true).Error; err != nil {
				log.Printf("[cases] acknowledge fallback events: %v", err)
			}
		}
		for _, event := range events {
			trace := engine.CaseAlert{TenantID: tenantID, CaseID: event.CaseID, EventID: event.ID, Kind: kind}
			engine.RecordCaseAlertAttempt(trace, groupID, zaloGroupID, status, errorCode)
		}
	}
}

func joinNonEmpty(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "" || b == a:
		return a
	}
	return a + ". " + b
}

type complaintDestination struct {
	oa          models.Channel
	groupID     string
	zaloGroupID string
	personal    personalzaloalerts.Group
}

// ResolveComplaintGroup applies the same internal-group policy when saving a
// channel and immediately before sending. Only the transport needs credentials.
func ResolveComplaintGroup(ctx context.Context, ch models.Channel, groupID, personalID, sourceGroupID string, pending map[string]any) (complaintDestination, error) {
	if personalID != "" {
		if groupID != "" || ch.ChannelType != "personal_zalo_import" || personalID == strings.TrimSpace(sourceGroupID) {
			return complaintDestination{}, personalzaloalerts.ErrGroupUnavailable
		}
		group, err := personalzaloalerts.ValidateGroup(ctx, ch, personalID, pending)
		return complaintDestination{personal: group}, err
	}
	oa, zaloID, err := engine.ResolveInternalOAGroup(ctx, ch, groupID, pending != nil)
	if err != nil {
		return complaintDestination{}, err
	}
	if strings.TrimSpace(sourceGroupID) == zaloID {
		return complaintDestination{}, fmt.Errorf("complaint alert group is the source customer chat")
	}
	return complaintDestination{oa: oa, groupID: groupID, zaloGroupID: zaloID}, nil
}

func channelAdapter(ch models.Channel) (*channels.ZaloOAAdapter, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	credBytes, err := pkg.Decrypt(ch.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &creds); err != nil {
		return nil, err
	}
	return zalotoken.NewAdapter(ch.ID, creds, cfg.EncryptionKey), nil
}
