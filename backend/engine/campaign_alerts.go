package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/plainerr"
)

// campaignAlertDedupeWindow caps how often the scheduler path sends a failure
// alert for the same campaign. Each segment fires as an independent job, so a
// burst of segments sharing one cron tick would otherwise produce one alert per
// segment; this window collapses them into roughly one message.
const campaignAlertDedupeWindow = 5 * time.Minute

// alertFail is one failed segment as shown in the alert message: a group name
// and a human-friendly reason. Kept tiny so the message builder stays pure.
type alertFail struct {
	GroupName string
	Reason    string
}

// campaignRunReasons words the codes a run stores (CampaignRun.ErrorMessage).
var campaignRunReasons = map[string]string{
	"group_not_found":                 "Nhóm không tồn tại",
	"group_archived":                  "Nhóm đã được lưu trữ",
	"group_has_no_zalo_group":         "Nhóm chưa liên kết nhóm Zalo",
	"group_not_on_channel":            "Nhóm không thuộc kênh gửi",
	"group_has_no_customer_code":      "Nhóm chưa gắn mã khách hàng",
	"group_customer_code_unavailable": "Chưa đọc được mã khách hàng của nhóm",
	"channel_inactive":                "Kênh gửi đang tắt",

	"debt_report_not_configured":        "Chưa cấu hình tác vụ Báo cáo công nợ",
	"debt_report_failed":                "Không đọc được công nợ từ Cloudify",
	"debt_group_no_customer_code":       "Nhóm chưa gắn mã khách hàng",
	"debt_group_unavailable":            "Nhóm không còn nhận được tin",
	"debt_invalid_message":              "Nội dung tin nhắc nợ không hợp lệ",
	"debt_personal_target_unavailable":  "Nhóm chưa bật Chatbot hoặc Internbot chưa sẵn sàng nhận bản nháp",
	"debt_personal_sender_unavailable":  "Tài khoản Zalo cá nhân chưa sẵn sàng gửi tin",
	"debt_personal_send_failed":         "Zalo cá nhân chưa gửi được tin",
	"debt_personal_gateway_unavailable": "Máy chủ chưa kết nối cổng Zalo cá nhân",
	"debt_zalo_outcome_unknown":         "Chưa rõ tin nhắc nợ đã gửi chưa, không gửi lại tự động",
	"debt_send_interrupted":             "Lượt gửi bị ngắt giữa chừng",
	"debt_delivery_state_failed":        "Chưa lưu được trạng thái gửi, kiểm tra nhóm trước khi gửi lại",

	"offer_group_unavailable":            "Nhóm không còn nhận được tin",
	"offer_audience_failed":              "Chưa chọn được khách phù hợp để chào hàng",
	"offer_matcher_unavailable":          "Chưa chọn được khách phù hợp để chào hàng",
	"offer_document_unavailable":         "Không đọc được tài liệu sản phẩm",
	"offer_product_content_missing":      "Sản phẩm chưa có nội dung để soạn tin",
	"offer_customer_profile_error":       "Không đọc được hồ sơ khách",
	"offer_ai_not_configured":            "Chưa chọn model AI để soạn tin",
	"offer_ai_failed":                    "AI chưa soạn được tin chào hàng",
	"offer_ai_invalid_draft":             "Tin AI soạn không đạt yêu cầu nên không gửi",
	"offer_invalid_message":              "Nội dung tin chào hàng không hợp lệ",
	"offer_image_failed":                 "Chưa gửi được ảnh sản phẩm",
	"offer_destination_changed":          "Nhóm hoặc mã khách vừa thay đổi nên chưa gửi",
	"offer_personal_target_unavailable":  "Nhóm chưa bật Chatbot hoặc Internbot chưa sẵn sàng nhận bản nháp",
	"offer_personal_sender_unavailable":  "Tài khoản Zalo cá nhân chưa sẵn sàng gửi tin",
	"offer_personal_send_failed":         "Zalo cá nhân chưa gửi được tin",
	"offer_personal_gateway_unavailable": "Máy chủ chưa kết nối cổng Zalo cá nhân",
	"offer_zalo_outcome_unknown":         "Chưa rõ tin chào hàng đã gửi chưa, không gửi lại tự động",
	"offer_send_interrupted":             "Lượt gửi bị ngắt giữa chừng",
	"offer_delivery_state_failed":        "Chưa lưu được trạng thái gửi, kiểm tra nhóm trước khi gửi lại",

	"broadcast_empty_message":               "Tin không có nội dung",
	"broadcast_personal_target_unavailable": "Nhóm chưa bật Chatbot hoặc Internbot chưa sẵn sàng nhận bản nháp",
	"broadcast_personal_sender_unavailable": "Tài khoản Zalo cá nhân chưa sẵn sàng gửi tin",
	"broadcast_personal_send_failed":        "Zalo cá nhân chưa gửi được tin",
	"broadcast_zalo_outcome_unknown":        "Chưa rõ tin đã gửi chưa, không gửi lại tự động",
}

// friendlyRunError maps a CampaignRun.ErrorMessage (sentinel code or raw error)
// to a Vietnamese reason for the alert message.
func friendlyRunError(code string) string {
	code = strings.TrimSpace(code)
	if reason := campaignRunReasons[code]; reason != "" {
		return reason
	}
	// "text sent but N/M image(s) failed: ..." -> "Đã gửi tin nhưng N/M ảnh chưa gửi được"
	if strings.HasPrefix(code, "text sent but ") {
		var n, m int
		if _, err := fmt.Sscanf(code, "text sent but %d/%d image(s) failed", &n, &m); err == nil {
			return fmt.Sprintf("Đã gửi tin nhưng %d/%d ảnh chưa gửi được", n, m)
		}
	}
	if code == "" {
		return "Lỗi không xác định"
	}
	if kind, _, found := strings.Cut(code, " ("); found && (kind == "offer_zalo_rejected" || kind == "debt_zalo_rejected") {
		code = "zalo api error " + strings.Trim(strings.TrimPrefix(code, kind), " ()")
	}
	return plainerr.Sentence(plainerr.Reason(code))
}

// buildCampaignAlertMessage renders the aggregated failure alert. Pure (no I/O)
// so it is unit-testable; the caller passes an already tenant-localized time.
func buildCampaignAlertMessage(campaignName string, fails []alertFail, at time.Time) string {
	var b strings.Builder
	name := strings.TrimSpace(campaignName)
	if name == "" {
		name = "(không tên)"
	}
	fmt.Fprintf(&b, "⚠️ Chiến dịch \"%s\" có %d nhóm gửi lỗi\n", name, len(fails))
	for _, f := range fails {
		g := strings.TrimSpace(f.GroupName)
		if g == "" {
			g = "(không rõ nhóm)"
		}
		fmt.Fprintf(&b, "• %s: %s\n", g, f.Reason)
	}
	fmt.Fprintf(&b, "Thời điểm: %s", at.Format("15:04 02/01/2006"))
	return b.String()
}

// parseCampaignAlertConfig reads the alert config from a channel's metadata JSON.
// Returns (false, "") for any missing/malformed value so callers no-op safely.
func parseCampaignAlertConfig(metadata string) (enabled bool, groupID string) {
	if strings.TrimSpace(metadata) == "" {
		return false, ""
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(metadata), &m); err != nil {
		return false, ""
	}
	if v, ok := m["campaign_alerts_enabled"].(bool); ok {
		enabled = v
	}
	if v, ok := m["campaign_alert_group_id"].(string); ok {
		groupID = strings.TrimSpace(v)
	}
	return enabled, groupID
}

// parseCampaignAlertOutputs reads optional Telegram/Email alert destinations from
// the channel metadata key `campaign_alert_outputs` (same shape as job outputs).
// Malformed or incomplete entries are dropped so the caller no-ops safely.
func parseCampaignAlertOutputs(metadata string) []notifications.OutputConfig {
	if strings.TrimSpace(metadata) == "" {
		return nil
	}
	var m struct {
		Outputs []notifications.OutputConfig `json:"campaign_alert_outputs"`
	}
	if err := json.Unmarshal([]byte(metadata), &m); err != nil {
		return nil
	}
	out := make([]notifications.OutputConfig, 0, len(m.Outputs))
	for _, o := range m.Outputs {
		switch o.Type {
		case "telegram":
			if o.RouteID != "" || (strings.TrimSpace(o.BotToken) != "" && strings.TrimSpace(o.ChatID) != "") {
				out = append(out, o)
			}
		case "email":
			hasSMTP := strings.TrimSpace(o.SMTPHost) != "" && strings.TrimSpace(o.From) != "" && strings.TrimSpace(o.To) != ""
			if o.RouteID != "" || hasSMTP {
				out = append(out, o)
			}
		}
	}
	return out
}

// shouldSendCampaignAlert reports whether the scheduler path may send a failure
// alert for this campaign now, i.e. no alert was successfully sent within
// campaignAlertDedupeWindow. Only "sent" rows suppress; a failed attempt does
// not block a retry. The manual ("Gửi ngay") path skips this — it already
// aggregates one alert per broadcast.
func shouldSendCampaignAlert(tenantID, campaignID string) bool {
	var n int64
	cutoff := time.Now().Add(-campaignAlertDedupeWindow)
	// Campaign-wide dedupe across all alert channels (zalo/telegram/email): any
	// successful alert for this campaign within the window suppresses the next.
	db.DB.Model(&models.NotificationLog{}).
		Where("tenant_id = ? AND job_id = ? AND source = ? AND status = ? AND sent_at > ?",
			tenantID, campaignID, "campaign", "sent", cutoff).
		Limit(1).Count(&n)
	return n == 0
}

// recordCampaignAlertLog writes a NotificationLog row for a campaign alert. The
// campaign id is stored in JobID (reused as the dedupe key); the destination in
// Recipient. channelType identifies the selected Zalo surface, or telegram|email for
// extra outputs. Best-effort: a logging failure never affects the send.
func recordCampaignAlertLog(tenantID, campaignID, channelType, recipient, subject, body, status, errMsg string) {
	now := time.Now()
	if err := createCampaignRow(db.DB, campaignID, &models.NotificationLog{
		ID:           uuid.New().String(),
		TenantID:     tenantID,
		JobID:        campaignID,
		ChannelType:  channelType,
		Source:       "campaign",
		Recipient:    recipient,
		Subject:      subject,
		Body:         body,
		Status:       status,
		ErrorMessage: errMsg,
		SentAt:       now,
		CreatedAt:    now,
	}); err != nil {
		log.Printf("[campaign-alert] failed to write notification log (campaign %s): %v", campaignID, err)
	}
}

// notifyFailures sends one aggregated alert for the given failed runs to every
// destination the channel has configured: the Zalo group and/or extra
// Telegram/Email outputs. No-op when alerts are disabled or nothing is
// configured. Never returns an error — alerting must never fail a broadcast;
// outcomes are logged and recorded in NotificationLog.
func (b *campaignBroadcast) notifyFailures(ctx context.Context, failedRuns []models.CampaignRun) {
	if len(failedRuns) == 0 || campaignDeleted(b.campaign.ID) {
		return
	}
	enabled, groupID := parseCampaignAlertConfig(b.channel.Metadata)
	if !enabled {
		return
	}
	extraOutputs := parseCampaignAlertOutputs(b.channel.Metadata)
	if groupID == "" && len(extraOutputs) == 0 {
		return // alerts on, but no destination configured
	}

	// Build the shared alert message once.
	names := b.resolveSegmentGroupNames(failedRuns)
	fails := make([]alertFail, 0, len(failedRuns))
	for _, r := range failedRuns {
		fails = append(fails, alertFail{GroupName: names[r.SegmentID], Reason: friendlyRunError(r.ErrorMessage)})
	}
	loc, err := time.LoadLocation(tenantTimezone(b.tenantID))
	if err != nil || loc == nil {
		loc = time.Local
	}
	msg := buildCampaignAlertMessage(b.campaign.Name, fails, time.Now().In(loc))

	if groupID != "" {
		out := notifications.OutputConfig{Type: "zalo", ChannelID: b.channel.ID, GroupID: groupID, DeliveryKey: "campaign-alert:" + b.campaign.ID + ":" + failedRuns[0].ID}
		dest, sendErr := notifications.ResolveDestination(ctx, b.tenantID, out)
		if sendErr == nil {
			sendErr = dest.Notifier.Send(ctx, "", msg)
		}
		status, detail := "sent", ""
		if sendErr != nil {
			status, detail = "failed", sendErr.Error()
			log.Printf("[campaign-alert] campaign %s alert send failed: %s", b.campaign.ID, personalzaloalerts.LogReason(sendErr))
		}
		recordCampaignAlertLog(b.tenantID, b.campaign.ID, b.channel.ChannelType, groupID, b.campaign.Name, msg, status, detail)
	}

	// 2) Extra Telegram/Email outputs.
	const subject = "[CQA] Cảnh báo lỗi gửi chiến dịch"
	for _, out := range extraOutputs {
		if campaignDeleted(b.campaign.ID) {
			return // during the send before this one
		}
		destination, nErr := notifications.ResolveDestination(ctx, b.tenantID, out)
		if nErr != nil {
			log.Printf("[campaign-alert] campaign %s build %s notifier failed: %v", b.campaign.ID, out.Type, nErr)
			recordCampaignAlertLog(b.tenantID, b.campaign.ID, out.Type, destination.Recipient, subject, "", "failed", nErr.Error())
			continue
		}
		body := campaignAlertContent(out.Type, msg)
		status, errMsg := "sent", ""
		if sErr := destination.Notifier.Send(ctx, subject, body); sErr != nil {
			status, errMsg = "failed", sErr.Error()
			log.Printf("[campaign-alert] campaign %s %s alert send failed: %s", b.campaign.ID, out.Type, personalzaloalerts.LogReason(sErr))
		}
		recordCampaignAlertLog(b.tenantID, b.campaign.ID, out.Type, destination.Recipient, subject, body, status, errMsg)
	}
}

func campaignAlertContent(channelType, message string) string {
	if channelType == "email" {
		return strings.ReplaceAll(html.EscapeString(message), "\n", "<br>")
	}
	return message
}

// resolveSegmentGroupNames maps each failed run's SegmentID to its group's name,
// using the broadcast's preloaded segments and one CRMGroup lookup.
func (b *campaignBroadcast) resolveSegmentGroupNames(runs []models.CampaignRun) map[string]string {
	segToGroup := make(map[string]string, len(b.campaign.Segments))
	for _, s := range b.campaign.Segments {
		segToGroup[s.ID] = s.GroupID
	}

	groupIDs := make([]string, 0, len(runs))
	seen := map[string]bool{}
	for _, r := range runs {
		if gid := segToGroup[r.SegmentID]; gid != "" && !seen[gid] {
			seen[gid] = true
			groupIDs = append(groupIDs, gid)
		}
	}

	nameByGroup := make(map[string]string, len(groupIDs))
	if len(groupIDs) > 0 {
		var groups []models.CRMGroup
		db.DB.Where("id IN ? AND tenant_id = ?", groupIDs, b.tenantID).Find(&groups)
		for _, g := range groups {
			nameByGroup[g.ID] = g.Name
		}
	}

	out := make(map[string]string, len(runs))
	for _, r := range runs {
		out[r.SegmentID] = nameByGroup[segToGroup[r.SegmentID]]
	}
	return out
}
