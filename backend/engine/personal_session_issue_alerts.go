package engine

import (
	"context"
	"log"
	"time"
)

// NotifyPersonalSessionIssues sends a personal Zalo or Internbot session's
// serious issues to the channel's handover recipient: the handover alert
// group, or else the handover employee, through the Zalo OA that reaches
// them (the same destination as the "AI đang lỗi" alert). It reports
// whether the alert was sent.
func NotifyPersonalSessionIssues(ctx context.Context, a SessionIssueAlert) bool {
	if len(a.Issues) == 0 {
		return false
	}
	oa, recipient, isGroup, err := aiFailureZaloDestination(ctx, a.Channel)
	if err != nil {
		log.Printf("[issue-alert] personal channel %s: session %s not alerted: %v", a.Channel.ID, a.SessionID, err)
		return false
	}
	if isGroup && a.SubjectType == "group" && recipient == a.SubjectID {
		log.Printf("[issue-alert] personal channel %s: alert group is the session's own chat; session %s not alerted", a.Channel.ID, a.SessionID)
		return false
	}
	loc, err := time.LoadLocation(tenantTimezone(a.TenantID))
	if err != nil || loc == nil {
		loc = time.Local
	}
	msg := BuildSessionIssueAlertMessage(a, time.Now().In(loc))
	if err := sendAIFailureZalo(ctx, oa, recipient, isGroup, msg); err != nil {
		log.Printf("[issue-alert] personal channel %s: send failed: %v", a.Channel.ID, err)
		recordHandoverAlertLog(HandoverAlert{TenantID: a.TenantID}, recipient, msg, "failed", err.Error())
		return false
	}
	recordHandoverAlertLog(HandoverAlert{TenantID: a.TenantID}, recipient, msg, "sent", "")
	return true
}
