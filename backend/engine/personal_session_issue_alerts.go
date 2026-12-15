package engine

import (
	"context"
	"log"
	"time"
)

// NotifyPersonalSessionIssues sends a personal Zalo or Internbot session's
// serious issues to the channel's handover recipient, using the same
// destination as the "AI đang lỗi" alert.
func NotifyPersonalSessionIssues(ctx context.Context, a SessionIssueAlert) bool {
	if len(a.Issues) == 0 {
		return false
	}
	sourceGroupID := ""
	if a.SubjectType == "group" {
		sourceGroupID = a.SubjectID
	}
	loc, err := time.LoadLocation(tenantTimezone(a.TenantID))
	if err != nil || loc == nil {
		loc = time.Local
	}
	msg := BuildSessionIssueAlertMessage(a, time.Now().In(loc))
	recipient, err := sendChannelHandoverAlert(ctx, a.Channel, sourceGroupID, "session-issues:"+a.SessionID, msg)
	if err != nil {
		log.Printf("[issue-alert] personal channel %s: session %s not alerted: %v", a.Channel.ID, a.SessionID, err)
		if recipient != "" {
			recordHandoverAlertLog(HandoverAlert{TenantID: a.TenantID}, recipient, msg, "failed", err.Error())
		}
		return false
	}
	recordHandoverAlertLog(HandoverAlert{TenantID: a.TenantID}, recipient, msg, "sent", "")
	return true
}
