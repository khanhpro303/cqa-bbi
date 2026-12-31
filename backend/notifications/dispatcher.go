package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"github.com/vietbui/chat-quality-agent/tenantpath"
)

// OutputConfig represents a single output destination from job.outputs JSON.
type OutputConfig struct {
	Type           string `json:"type"`            // "telegram" | "email"
	RouteID        string `json:"route_id"`        // reusable tenant notification route
	BotToken       string `json:"bot_token"`       // telegram
	ChatID         string `json:"chat_id"`         // telegram
	SMTPHost       string `json:"smtp_host"`       // email
	SMTPPort       int    `json:"smtp_port"`       // email
	SMTPUser       string `json:"smtp_user"`       // email
	SMTPPass       string `json:"smtp_pass"`       // email
	From           string `json:"from"`            // email
	To             string `json:"to"`              // email (comma-separated)
	Template       string `json:"template"`        // "default" | "custom"
	CustomTemplate string `json:"custom_template"` // user-defined template (HTML)
	ChannelID      string `json:"channel_id"`      // zalo: sending channel
	GroupID        string `json:"group_id"`        // OA CRM group ID or personal thread ID
	DeliveryKey    string `json:"-"`               // server-issued retry identity
}

// UnmarshalJSON accepts numeric SMTP ports saved by older job forms as strings.
func (cfg *OutputConfig) UnmarshalJSON(data []byte) error {
	type outputConfig OutputConfig
	fields := struct {
		*outputConfig
		SMTPPort json.RawMessage `json:"smtp_port"`
	}{outputConfig: (*outputConfig)(cfg)}
	if err := json.Unmarshal(data, &fields); err != nil || len(fields.SMTPPort) == 0 {
		return err
	}
	if fields.SMTPPort[0] != '"' {
		return json.Unmarshal(fields.SMTPPort, &cfg.SMTPPort)
	}
	var port string
	if err := json.Unmarshal(fields.SMTPPort, &port); err != nil {
		return err
	}
	if port == "" {
		cfg.SMTPPort = 0
		return nil
	}
	parsed, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("smtp_port must be an integer: %w", err)
	}
	cfg.SMTPPort = parsed
	return nil
}

// Dispatcher sends notifications for job results and logs every send.
type Dispatcher struct{}

func NewDispatcher() *Dispatcher {
	return &Dispatcher{}
}

// SendJobResults sends notifications for a job run based on the job's output config.
func (d *Dispatcher) SendJobResults(ctx context.Context, job models.Job, run models.JobRun) error {
	outputs, err := parseOutputs(job.Outputs)
	if err != nil {
		return err
	}

	// Get unnotified results for this run
	var results []models.JobResult
	db.DB.Where("job_run_id = ? AND notified_at IS NULL", run.ID).Find(&results)

	if len(results) == 0 {
		return nil
	}

	// Count pass/fail from run summary
	var summary map[string]interface{}
	json.Unmarshal([]byte(run.Summary), &summary)
	total := int(getFloat(summary, "conversations_analyzed"))
	passed := int(getFloat(summary, "conversations_passed"))
	failed := total - passed
	issues := int(getFloat(summary, "issues_found"))

	subject := fmt.Sprintf("[CQA] %s: %d vấn đề cần xem", job.Name, issues)

	for i, output := range outputs {
		output.DeliveryKey = fmt.Sprintf("job:results:%s:%d", run.ID, i)
		destination, err := ResolveDestination(ctx, job.TenantID, output)
		if err != nil {
			log.Printf("[dispatcher] create notifier failed for %s: %v", output.Type, err)
			d.writeNotificationLog(job, run.ID, OutputChannelType(ctx, job.TenantID, output), destination.Recipient, subject, "", "failed", err.Error())
			continue
		}

		// Build default body per output type (telegram uses plain link, email uses HTML <a>)
		defaultBody := d.buildNotificationBody(job, results, output.Type)

		// Use custom template if configured
		body := defaultBody
		link := fmt.Sprintf("%s/%s/jobs/%s", d.getBaseURL(job.TenantID), tenantpath.For(job.TenantID), job.ID)
		if output.Template == "custom" && output.CustomTemplate != "" {
			body = d.renderCustomTemplate(output.CustomTemplate, job.Name, total, passed, failed, issues, defaultBody, link)
		}

		sendErr := destination.Notifier.Send(ctx, subject, body)
		status := "sent"
		errMsg := ""
		if sendErr != nil {
			status = "failed"
			errMsg = sendErr.Error()
			log.Printf("[dispatcher] send failed for %s: %s", output.Type, personalzaloalerts.LogReason(sendErr))
		}

		d.writeNotificationLog(job, run.ID, OutputChannelType(ctx, job.TenantID, output), destination.Recipient, subject, body, status, errMsg)
	}

	// Mark results as notified
	now := time.Now()
	db.DB.Model(&models.JobResult{}).Where("job_run_id = ? AND notified_at IS NULL", run.ID).
		Update("notified_at", &now)

	return nil
}

// SendJobError sends a failure alert for a job run that ended in error, to all
// of the job's configured outputs (telegram/email/zalo), and logs every send.
// Called for hard failures only (run.Status == "error"). No-ops when the job has
// no outputs configured.
func (d *Dispatcher) SendJobError(ctx context.Context, job models.Job, run models.JobRun) error {
	outputs, err := parseOutputs(job.Outputs)
	if err != nil {
		return err
	}
	if len(outputs) == 0 {
		return nil
	}

	subject := fmt.Sprintf("[CQA] Tác vụ chạy lỗi: %s", job.Name)
	link := fmt.Sprintf("%s/%s/jobs/%s", d.getBaseURL(job.TenantID), tenantpath.For(job.TenantID), job.ID)

	for i, output := range outputs {
		output.DeliveryKey = fmt.Sprintf("job:error:%s:%d", run.ID, i)
		destination, nErr := ResolveDestination(ctx, job.TenantID, output)
		if nErr != nil {
			log.Printf("[dispatcher] create notifier failed for %s: %v", output.Type, nErr)
			d.writeNotificationLog(job, run.ID, OutputChannelType(ctx, job.TenantID, output), destination.Recipient, subject, "", "failed", nErr.Error())
			continue
		}

		defaultBody := d.buildErrorBody(job, run, output.Type)
		body := defaultBody
		if output.Template == "custom" && output.CustomTemplate != "" {
			// Reuse the same template renderer; counts are 0 for an errored run,
			// {{content}} carries the error detail.
			body = d.renderCustomTemplate(output.CustomTemplate, job.Name, 0, 0, 0, 0, defaultBody, link)
		}

		sendErr := destination.Notifier.Send(ctx, subject, body)
		status, errMsg := "sent", ""
		if sendErr != nil {
			status, errMsg = "failed", sendErr.Error()
			log.Printf("[dispatcher] error-alert send failed for %s: %s", output.Type, personalzaloalerts.LogReason(sendErr))
		}
		d.writeNotificationLog(job, run.ID, OutputChannelType(ctx, job.TenantID, output), destination.Recipient, subject, body, status, errMsg)
	}
	return nil
}

// buildErrorBody renders the failure-alert body: the cause in plain words,
// what to do, and a short code; the run keeps the full error. Zalo gets plain text; telegram
// and email get HTML (<b>), matching buildNotificationBody.
func (d *Dispatcher) buildErrorBody(job models.Job, run models.JobRun, outputType string) string {
	words := func(s string) string {
		if outputType == "zalo" {
			return s
		}
		return html.EscapeString(s)
	}
	cause, action, code := "Không có thông tin lỗi chi tiết", "Mở Lịch sử chạy của tác vụ trong app để xem, rồi chạy lại.", ""
	if msg := strings.TrimSpace(run.ErrorMessage); msg != "" {
		cause = plainerr.Sentence(strings.TrimRight(plainerr.Reason(msg), "."))
		if !plainerr.Written(msg) {
			found := plainerr.Diagnose(msg, "", "", 0)
			if len(found.Fixes) > 0 {
				action = "Nhờ quản trị viên " + strings.Join(found.Fixes, ", ") + ", rồi chạy lại tác vụ."
			} else if found.Known {
				action = "Thử chạy lại sau ít phút. Nếu vẫn lỗi, nhờ quản trị viên xem Lịch sử chạy của tác vụ."
			}
			code = strings.Join(found.Codes, "; ")
		}
	}
	body := htmlBold(outputType, words("⚠️ Tác vụ chạy lỗi: "+job.Name)) + "\n\n"
	body += words("Nguyên nhân: "+cause+".") + "\n"
	body += words("Cần làm: "+action) + "\n"
	if run.FinishedAt != nil {
		body += "Thời điểm: " + run.FinishedAt.Format("15:04 02/01/2006") + "\n"
	}
	if code != "" {
		body += words("Mã cho kỹ thuật: "+code) + "\n"
	}
	if outputType == "email" {
		body = strings.ReplaceAll(body, "\n", "<br>\n")
	}
	return body
}

// parseOutputs unmarshals job.Outputs, tolerating a double-encoded (string-wrapped)
// JSON array.
// ParseOutputs reads a job's outputs JSON.
func ParseOutputs(raw string) ([]OutputConfig, error) { return parseOutputs(raw) }

// AppBaseURL is the app address used for links in notifications.
func AppBaseURL(tenantID string) string { return (&Dispatcher{}).getBaseURL(tenantID) }

// ConfiguredAppBaseURL is the tenant's app URL setting, else the APP_URL
// environment variable, else "": callers that know the request can then use
// the address the user is on instead of the localhost fallback.
func ConfiguredAppBaseURL(tenantID string) string {
	if db.DB != nil {
		var setting models.AppSetting
		if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "app_url").First(&setting).Error; err == nil && strings.TrimSpace(setting.ValuePlain) != "" {
			return strings.TrimSpace(setting.ValuePlain)
		}
	}
	return strings.TrimSpace(os.Getenv("APP_URL"))
}

// OutputChannelType reports the bound transport without trusting a client label.
func OutputChannelType(ctx context.Context, tenantID string, output OutputConfig) string {
	if output.Type != "zalo" || output.ChannelID == "" || db.DB == nil {
		return output.Type
	}
	var ch models.Channel
	if db.DB.WithContext(ctx).Select("channel_type").Where("tenant_id=? AND id=?", tenantID, output.ChannelID).Take(&ch).Error == nil && (ch.ChannelType == "zalo_oa" || ch.ChannelType == "personal_zalo_import") {
		return ch.ChannelType
	}
	return output.Type
}

// LogJobNotification records one job output send in the notification logs.
func LogJobNotification(job models.Job, runID, channelType, recipient, subject, body, status, errMsg string) {
	(&Dispatcher{}).writeNotificationLog(job, runID, channelType, recipient, subject, body, status, errMsg)
}

func parseOutputs(raw string) ([]OutputConfig, error) {
	var outputs []OutputConfig
	if err := json.Unmarshal([]byte(raw), &outputs); err != nil {
		var s string
		if err2 := json.Unmarshal([]byte(raw), &s); err2 == nil {
			if err3 := json.Unmarshal([]byte(s), &outputs); err3 != nil {
				return nil, fmt.Errorf("invalid outputs config: %w", err)
			}
		} else {
			return nil, fmt.Errorf("invalid outputs config: %w", err)
		}
	}
	return outputs, nil
}

// recipientFor returns the human-facing destination for a NotificationLog row.
func recipientFor(cfg OutputConfig) string {
	switch cfg.Type {
	case "email":
		return cfg.To
	case "zalo":
		return cfg.GroupID
	default:
		return cfg.ChatID
	}
}

// writeNotificationLog persists a single send outcome (best-effort).
func (d *Dispatcher) writeNotificationLog(job models.Job, runID, channelType, recipient, subject, body, status, errMsg string) {
	now := time.Now()
	db.DB.Create(&models.NotificationLog{
		ID:           pkg.NewUUID(),
		TenantID:     job.TenantID,
		JobID:        job.ID,
		JobRunID:     runID,
		ChannelType:  channelType,
		Source:       "job",
		Recipient:    recipient,
		Subject:      subject,
		Body:         body,
		Status:       status,
		ErrorMessage: errMsg,
		SentAt:       now,
		CreatedAt:    now,
	})
}

func (d *Dispatcher) createNotifier(ctx context.Context, tenantID string, cfg OutputConfig) (Notifier, error) {
	switch cfg.Type {
	case "telegram":
		return NewTelegramNotifier(cfg.BotToken, cfg.ChatID), nil
	case "email":
		return NewEmailNotifier(
			cfg.SMTPHost, cfg.SMTPPort,
			cfg.SMTPUser, cfg.SMTPPass,
			cfg.From, splitComma(cfg.To),
		), nil
	case "zalo":
		return resolveZaloOutput(ctx, tenantID, cfg)
	default:
		return nil, fmt.Errorf("unsupported output type: %s", cfg.Type)
	}
}

// htmlBold wraps s in <b> for telegram (HTML parse mode) and email (HTML), but
// returns plain text for zalo group messages (no HTML rendering).
func htmlBold(outputType, s string) string {
	if outputType == "zalo" {
		return s
	}
	return "<b>" + s + "</b>"
}

func (d *Dispatcher) buildNotificationBody(job models.Job, results []models.JobResult, outputType string) string {
	body := htmlBold(outputType, "Kết quả phân tích: "+job.Name) + "\n\n"

	for i, r := range results {
		if i >= 10 {
			body += fmt.Sprintf("\n... và %d vấn đề khác\n", len(results)-10)
			break
		}
		switch r.ResultType {
		case "qc_violation":
			emoji := "⚠️"
			if r.Severity == "NGHIEM_TRONG" {
				emoji = "🔴"
			}
			body += fmt.Sprintf("%s %s — %s\n📌 %s\n\n", emoji, htmlBold(outputType, severityLabel(r.Severity)), r.RuleName, r.Evidence)
		case "classification_tag":
			body += fmt.Sprintf("🏷 %s (%.0f%%)\n📌 %s\n\n", htmlBold(outputType, r.RuleName), r.Confidence*100, r.Evidence)
		}
	}

	return body
}

// severityLabel is a QC severity as the app's pages name it.
func severityLabel(severity string) string {
	switch severity {
	case "NGHIEM_TRONG":
		return "Nghiêm trọng"
	case "CAN_CAI_THIEN":
		return "Cần cải thiện"
	}
	return severity
}

func splitComma(s string) []string {
	var result []string
	for _, p := range splitBy(s, ',') {
		p = trimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func splitBy(s string, sep byte) []string {
	var parts []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == sep {
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}

func (d *Dispatcher) getBaseURL(tenantID string) string {
	if base := ConfiguredAppBaseURL(tenantID); base != "" {
		return base
	}
	return "http://localhost:8080"
}

func (d *Dispatcher) renderCustomTemplate(tmpl, jobName string, total, passed, failed, issues int, content, link string) string {
	result := tmpl
	replacements := map[string]string{
		"{{job_name}}": jobName,
		"{{total}}":    fmt.Sprintf("%d", total),
		"{{passed}}":   fmt.Sprintf("%d", passed),
		"{{failed}}":   fmt.Sprintf("%d", failed),
		"{{issues}}":   fmt.Sprintf("%d", issues),
		"{{content}}":  content,
		"{{link}}":     link,
	}
	for k, v := range replacements {
		for {
			idx := -1
			for i := 0; i <= len(result)-len(k); i++ {
				if result[i:i+len(k)] == k {
					idx = i
					break
				}
			}
			if idx < 0 {
				break
			}
			result = result[:idx] + v + result[idx+len(k):]
		}
	}
	return result
}

func getFloat(m map[string]interface{}, key string) float64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok {
		return 0
	}
	f, ok := v.(float64)
	if !ok {
		return 0
	}
	return f
}
