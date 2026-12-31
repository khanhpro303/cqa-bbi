package engine

import (
	"context"
	"log"
	"time"
)

// NotifyPersonalSessionIssues sends a personal Zalo or Internbot session's
// serious issues to the configured recipient or the channel's handover destination.
func NotifyPersonalSessionIssues(ctx context.Context, a SessionIssueAlert) bool {
	if len(a.Issues) == 0 {
		return false
	}
	if sent, configured := NotifyConfiguredZaloSessionIssues(ctx, a); configured {
		return sent
	}
	return notifyZaloSessionIssues(ctx, a, nil)
}

// NotifyConfiguredZaloSessionIssues resolves an explicit selection through its
// own OA so the caller only needs the source channel's adapter for legacy routes.
func NotifyConfiguredZaloSessionIssues(ctx context.Context, a SessionIssueAlert) (sent, configured bool) {
	selection, configured := ReadZaloStaffRecipient(a.Channel.Metadata, MetaSessionIssueZaloRecipient)
	if !configured || selection.Kind == "none" || len(a.Issues) == 0 {
		return false, configured
	}
	return notifyZaloSessionIssues(ctx, a, &selection), true
}

func notifyZaloSessionIssues(ctx context.Context, a SessionIssueAlert, selection *ZaloStaffRecipient) bool {
	sourceGroupID := ""
	if a.SubjectType == "group" {
		sourceGroupID = a.SubjectID
	}
	loc, err := time.LoadLocation(tenantTimezone(a.TenantID))
	if err != nil || loc == nil {
		loc = time.Local
	}
	msg := BuildSessionIssueAlertMessage(a.identified(ctx), time.Now().In(loc))
	var recipient string
	if selection != nil {
		recipient, err = sendConfiguredZaloAlert(ctx, a.Channel, *selection, sourceGroupID, a.ZaloUserID, msg)
	} else {
		recipient, err = sendChannelHandoverAlert(ctx, a.Channel, []string{sourceGroupID}, "session-issues:"+a.SessionID, msg)
	}
	if err != nil {
		log.Printf("[issue-alert] channel %s: session %s not alerted: %v", a.Channel.ID, a.SessionID, err)
		if recipient != "" {
			recordHandoverAlertLog(HandoverAlert{TenantID: a.TenantID}, recipient, msg, "failed", err.Error())
		}
		return false
	}
	recordHandoverAlertLog(HandoverAlert{TenantID: a.TenantID}, recipient, msg, "sent", "")
	return true
}
