package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/plainerr"
)

// Channel metadata keys of the "AI is failing" alert. Both switches are on
// when the key is missing: a failing bot must reach a person by default.
const (
	MetaAIFailureAlerts   = "ai_failure_alerts_enabled"
	MetaAIFailureHandover = "ai_failure_handover_enabled"
	MetaAIFailureOutputs  = "ai_failure_alert_outputs"
)

const (
	// aiFailureWindow is the least time between two alerts about the same
	// task on the same channel. Failures in between are counted and the
	// count goes in the next alert.
	aiFailureWindow = 15 * time.Minute
	// aiFailureThreshold is how many failures of a side task (classifier,
	// image reader...) within the window raise an alert. A side task falls
	// back on its own, so one blip is not worth paging staff for.
	aiFailureThreshold = 3
	// aiBackgroundFailureWindow is the same for work without a channel, which
	// may run every few minutes with nobody waiting for it.
	aiBackgroundFailureWindow = 6 * time.Hour
	// aiFailureRetryAfter is when to try again an alert nobody received.
	aiFailureRetryAfter = 10 * time.Minute

	aiFailureSource  = "ai_failure"
	aiFailureSubject = "[CQA] AI đang gặp trục trặc"
	aiFailureMaxErr  = 300
)

// AIFailureBotTask names the answering bot (Langflow flow or native agent) in
// an alert; other failures carry their task prompt key.
const AIFailureBotTask = "chatbot_reply"

// AIFailure is one failed AI call.
type AIFailure struct {
	TenantID  string
	ChannelID string
	// Task is a task prompt key, AIFailureBotTask for the answering bot, or
	// a job type.
	Task     string
	Provider string
	Model    string
	Err      error
	// Empty: the call worked but the model answered nothing usable.
	Empty bool
	// Urgent alerts on the first failure instead of after
	// aiFailureThreshold: the customer was left without an answer, or the
	// error will not go away by itself (refused key, unknown model).
	Urgent bool
	// Customer is who was waiting for the answer, when there was someone.
	Customer      string
	SourceGroupID string
}

// aiFailureSender is the slice of the Zalo OA adapter the alert needs.
type aiFailureSender interface {
	SendGroupMessage(ctx context.Context, groupID, text string) error
	SendTextMessage(ctx context.Context, userID, content string) error
}

// aiFailureSenderFor builds the OA sender for an alert; tests replace it.
var aiFailureSenderFor = func(oa models.Channel) (aiFailureSender, error) {
	return newZaloStaffSender(oa)
}

func newZaloStaffSender(oa models.Channel) (*channels.ZaloOAAdapter, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	return newZaloStaffAdapter(oa, cfg.EncryptionKey)
}

func newZaloStaffAdapter(oa models.Channel, key string) (*channels.ZaloOAAdapter, error) {
	raw, err := pkg.Decrypt(oa.CredentialsEncrypted, key)
	if err != nil {
		return nil, errors.New("cannot decrypt the Zalo OA credentials")
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		return nil, errors.New("invalid Zalo OA credentials")
	}
	adapter := zalotoken.NewAdapter(oa.ID, creds, key)
	// Staff alerts are not part of any customer's conversation.
	adapter.SetSentObserver(nil)
	return adapter, nil
}

var aiFailureDestinationFor = notifications.ResolveDestination

// metaSwitch reads a boolean metadata key that is on when missing.
func metaSwitch(metadata, key string) bool {
	if strings.TrimSpace(metadata) == "" {
		return true
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(metadata), &m); err != nil {
		return true
	}
	v, ok := m[key].(bool)
	return !ok || v
}

// AIFailureAlertsEnabled reports whether the channel alerts staff when its AI
// fails (on by default).
func AIFailureAlertsEnabled(metadata string) bool { return metaSwitch(metadata, MetaAIFailureAlerts) }

// AIFailureHandoverEnabled reports whether a customer turn the bot failed to
// answer goes to staff (on by default).
func AIFailureHandoverEnabled(metadata string) bool {
	return metaSwitch(metadata, MetaAIFailureHandover)
}

// parseAlertOutputs reads Telegram/email destinations stored under key in
// channel metadata (same shape as job outputs), dropping incomplete entries.
func parseAlertOutputs(metadata, key string) []notifications.OutputConfig {
	if strings.TrimSpace(metadata) == "" {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(metadata), &m); err != nil {
		return nil
	}
	var outputs []notifications.OutputConfig
	if err := json.Unmarshal(m[key], &outputs); err != nil {
		return nil
	}
	out := make([]notifications.OutputConfig, 0, len(outputs))
	for _, o := range outputs {
		switch o.Type {
		case "telegram":
			if strings.TrimSpace(o.RouteID) != "" || strings.TrimSpace(o.BotToken) != "" && strings.TrimSpace(o.ChatID) != "" {
				out = append(out, o)
			}
		case "email":
			if strings.TrimSpace(o.RouteID) != "" || strings.TrimSpace(o.SMTPHost) != "" && strings.TrimSpace(o.From) != "" && strings.TrimSpace(o.To) != "" {
				out = append(out, o)
			}
		}
	}
	return out
}

// IsPermanentAIError reports whether trying again will not fix err: a refused
// key, an account without credit, a model the provider does not know.
func IsPermanentAIError(err error) bool {
	if err == nil {
		return false
	}
	return IsPermanentLangflowError(err) || plainerr.Lasting(err.Error(), ai.HTTPStatus(err))
}

// aiFailureErrorText is the error in its own words, secrets hidden and
// clipped: for the server log and templates that print {loi}.
func aiFailureErrorText(f AIFailure) string {
	if f.Err == nil {
		if f.Empty {
			return "AI trả lời rỗng"
		}
		return "Không rõ"
	}
	return plainerr.Clean(f.Err.Error(), aiFailureMaxErr)
}

// aiFailureWords explains f to staff: why it failed, what to do, and the
// short code support asks for.
func aiFailureWords(f AIFailure) (cause, action, code string) {
	var found plainerr.Diagnosis
	if f.Err != nil {
		found = plainerr.Diagnose(f.Err.Error(), f.Provider, f.Model, ai.HTTPStatus(f.Err))
	} else {
		code := strings.Trim(strings.TrimSpace(f.Provider)+" / "+strings.TrimSpace(f.Model)+": trả lời rỗng", " /:")
		found = plainerr.Diagnosis{Known: true, Codes: []string{code}, Causes: []string{plainerr.ServiceName(f.Provider) + " không đưa ra câu trả lời"}}
	}
	switch {
	case len(found.Fixes) > 0:
		action = "Nhờ quản trị viên " + strings.Join(found.Fixes, ", ") + "."
	case found.Known:
		action = "Lỗi này thường tự hết sau ít phút. Nếu còn nhận thêm tin này, nhờ quản trị viên kiểm tra."
	default:
		action = "Nhờ quản trị viên kiểm tra theo mã lỗi bên dưới."
	}
	if strings.TrimSpace(f.Customer) != "" {
		action = "Anh/chị xem và trả lời giúp người đang chờ. " + action
	}
	return plainerr.Sentence(strings.Join(found.Causes, "; ")), action, strings.Join(found.Codes, "; ")
}

// aiFailureImpact is what staff may notice while the task fails.
func aiFailureImpact(task string) string {
	if task == "" || task == AIFailureBotTask {
		return "Bot chưa trả lời được tin nhắn này."
	}
	return "Phần này có thể bị bỏ sót hoặc kém chính xác cho tới khi AI chạy lại."
}

// aiFailureTaskLabel is the task's title in the AI Engine registry.
func aiFailureTaskLabel(task string) string {
	switch task {
	case "", AIFailureBotTask:
		return "Bot trả lời khách"
	}
	if p, ok := LookupTaskPrompt(task); ok && p.Title != "" {
		return p.Title
	}
	return task
}

// ReportAIFailure logs a failed AI call and, when the call belongs to a
// channel that alerts on AI failures, tells the channel's alert group (and
// any Telegram/email outputs) without slowing the caller down. Alerts about
// one task on one channel are at most one per aiFailureWindow. Work without a
// channel alerts only for an error that stays until someone acts on it.
func ReportAIFailure(ctx context.Context, f AIFailure) {
	if errors.Is(f.Err, context.Canceled) {
		return // the caller gave up (request closed); not an AI fault
	}
	log.Printf("[ai-failure] tenant=%s channel=%s task=%s provider=%s model=%s empty=%v: %s",
		f.TenantID, f.ChannelID, f.Task, f.Provider, f.Model, f.Empty, aiFailureErrorText(f))
	if f.TenantID == "" || db.DB == nil || (f.ChannelID == "" && !IsPermanentAIError(f.Err)) {
		return
	}
	go func() {
		alertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		if f.ChannelID == "" {
			deliverBackgroundAIFailureAlert(alertCtx, f)
			return
		}
		deliverAIFailureAlert(alertCtx, f)
	}()
}

// deliverAIFailureAlert sends the alert now when the channel wants it and the
// throttle allows. It reports whether any destination accepted it.
func deliverAIFailureAlert(ctx context.Context, f AIFailure) bool {
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", f.ChannelID, f.TenantID).Take(&channel).Error; err != nil {
		return false
	}
	if !AIFailureAlertsEnabled(channel.Metadata) {
		return false
	}
	task := f.Task
	if task == "" {
		task = AIFailureBotTask
	}
	count, ok := aiFailureGate(ctx, f.TenantID+":"+f.ChannelID+":"+task, f.Urgent, aiFailureWindow)
	if !ok {
		return false
	}
	return sendAIFailureAlert(ctx, channel, f, channel.Name, task, count, aiFailureWindow)
}

// deliverBackgroundAIFailureAlert tells staff about work that belongs to no
// channel (memory, product sync, reports) through the first channel whose
// alert reaches someone. One cause alerts once per aiBackgroundFailureWindow,
// whichever jobs it stops.
func deliverBackgroundAIFailureAlert(ctx context.Context, f AIFailure) bool {
	cause, _, _ := aiFailureWords(f)
	key := f.TenantID + ":background:" + cause
	count, ok := aiFailureGate(ctx, key, true, aiBackgroundFailureWindow)
	if !ok {
		return false
	}
	var channels []models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", f.TenantID, true,
		[]string{"zalo_oa", "personal_zalo_import"}).Order("created_at, id").Find(&channels).Error; err != nil {
		log.Printf("[ai-failure] channels of tenant %s: %v", f.TenantID, err)
		aiFailureReopen(ctx, key, aiBackgroundFailureWindow)
		return false
	}
	for _, channel := range channels {
		// The company sends no notices as a staff member.
		if channel.StaffZalo() || !AIFailureAlertsEnabled(channel.Metadata) {
			continue
		}
		if sendAIFailureAlert(ctx, channel, f, "Việc chạy nền", f.Task, count, aiBackgroundFailureWindow) {
			return true
		}
	}
	aiFailureReopen(ctx, key, aiBackgroundFailureWindow)
	return false
}

// sendAIFailureAlert sends the alert about f to the destinations of channel.
func sendAIFailureAlert(ctx context.Context, channel models.Channel, f AIFailure, place, task string, count int, window time.Duration) bool {
	location, err := time.LoadLocation(tenantTimezone(f.TenantID))
	if err != nil || location == nil {
		location = time.Local
	}
	model := strings.Trim(strings.TrimSpace(f.Provider)+" / "+strings.TrimSpace(f.Model), " /")
	if model == "" {
		model = "(không rõ)"
	}
	cause, action, code := aiFailureWords(f)
	body := FillMessageTemplate(TaskPromptText(f.TenantID, PromptAIFailureAlert), map[string]string{
		"kenh":        place,
		"tac_vu":      AITaskLabel(task),
		"model":       model,
		"loi":         aiFailureErrorText(f),
		"nguyen_nhan": cause,
		"anh_huong":   aiFailureImpact(task),
		"can_lam":     action,
		"ma_loi":      code,
		"khach":       strings.TrimSpace(f.Customer),
		"so_lan":      fmt.Sprint(count),
		"phut":        fmt.Sprint(int(window.Minutes())),
		"gio":         time.Now().In(location).Format("15:04 02/01/2006"),
	}, map[string]bool{"neu_khach": strings.TrimSpace(f.Customer) != "", "neu_nhieu_lan": count > 1})

	delivered := false
	selection, configured := ReadZaloStaffRecipient(channel.Metadata, MetaAIFailureZaloRecipient)
	if !configured || selection.Kind != "none" {
		var recipient string
		var err error
		if configured {
			recipient, err = sendConfiguredZaloAlert(ctx, channel, selection, f.SourceGroupID, "", body)
		} else {
			recipient, err = sendChannelHandoverAlert(ctx, channel, []string{f.SourceGroupID}, "ai-failure:"+uuid.NewString(), body)
		}
		if recipient == "" {
			log.Printf("[ai-failure] channel %s: no Zalo alert destination: %v", channel.ID, err)
		} else {
			recordAIFailureLog(ctx, f.TenantID, "zalo", recipient, body, err)
			delivered = err == nil
		}
	}
	for _, out := range parseAlertOutputs(channel.Metadata, MetaAIFailureOutputs) {
		// Both read HTML: a "<" in an error or a name must not break it.
		text := html.EscapeString(body)
		if out.Type == "email" {
			text = strings.ReplaceAll(text, "\n", "<br>")
		}
		destination, err := aiFailureDestinationFor(ctx, f.TenantID, out)
		if err == nil {
			err = destination.Notifier.Send(ctx, aiFailureSubject, text)
		}
		recordAIFailureLog(ctx, f.TenantID, out.Type, destination.Recipient, text, err)
		delivered = delivered || err == nil
	}
	return delivered
}

// sendChannelHandoverAlert routes operational notices that share the
// channel's handover destination. sourceGroupIDs are the Zalo groups the notice
// is about; it never goes to one of them.
func sendChannelHandoverAlert(ctx context.Context, channel models.Channel, sourceGroupIDs []string, deliveryKey, body string) (string, error) {
	if groupID := personalzaloalerts.HandoverGroup(channel.Metadata); channel.ChannelType == "personal_zalo_import" && groupID != "" {
		if slices.Contains(sourceGroupIDs, groupID) {
			return "", errors.New("handover alert group is the source chat")
		}
		if _, err := personalzaloalerts.ValidateGroup(ctx, channel, groupID, nil); err != nil {
			return "", err
		}
		cfg, err := config.Load()
		if err != nil {
			return groupID, err
		}
		return groupID, personalzaloalerts.SendGroupNotice(ctx, cfg, channel, groupID, deliveryKey, body)
	}
	oa, recipient, isGroup, err := aiFailureZaloDestination(ctx, channel)
	if err != nil {
		return "", err
	}
	if isGroup && slices.Contains(sourceGroupIDs, recipient) {
		return "", errors.New("handover alert group is the source chat")
	}
	return recipient, sendInternalWorkAlert(ctx, oa, recipient, isGroup, deliveryKey, body)
}

func sendAIFailureZalo(ctx context.Context, oa models.Channel, recipient string, isGroup bool, body string) error {
	sender, err := aiFailureSenderFor(oa)
	if err != nil {
		return err
	}
	if isGroup {
		return sender.SendGroupMessage(ctx, recipient, body)
	}
	return sender.SendTextMessage(ctx, recipient, body)
}

// Use the same validated fallback as staff requests, including legacy unbound OA groups.
func aiFailureZaloDestination(ctx context.Context, channel models.Channel) (models.Channel, string, bool, error) {
	groupID := ParseHandoverAlertGroupID(channel.Metadata)
	if groupID != "" {
		inheritedOA := ""
		if channel.ChannelType == "zalo_oa" {
			inheritedOA = channel.ID
		}
		return resolveZaloStaffRecipientChannel(ctx, channel.TenantID, ZaloStaffRecipient{Kind: "group", ID: groupID}, inheritedOA)
	}
	var meta struct {
		StaffID string `json:"personal_zalo_handover_staff_id"`
	}
	if channel.ChannelType == "personal_zalo_import" && json.Unmarshal([]byte(channel.Metadata), &meta) == nil && strings.TrimSpace(meta.StaffID) != "" {
		return ResolveZaloStaffRecipientChannel(ctx, channel.TenantID, ZaloStaffRecipient{Kind: "staff", ID: strings.TrimSpace(meta.StaffID)})
	}
	return models.Channel{}, "", false, errors.New("no handover alert group configured")
}

var aiFailureLocal = struct {
	sync.Mutex
	last  map[string]time.Time
	count map[string]int
}{last: map[string]time.Time{}, count: map[string]int{}}

// aiFailureReopen lets the next failure for key alert soon, as the alert that
// closed the gate for window reached nobody.
func aiFailureReopen(ctx context.Context, key string, window time.Duration) {
	if client := db.RedisClient; client != nil {
		client.Expire(context.WithoutCancel(ctx), "ai_failure:gate:"+key, aiFailureRetryAfter)
	}
	aiFailureLocal.Lock()
	defer aiFailureLocal.Unlock()
	if _, ok := aiFailureLocal.last[key]; ok {
		aiFailureLocal.last[key] = time.Now().Add(aiFailureRetryAfter - window)
	}
}

// aiFailureGate counts one failure for key and reports whether to alert now,
// with the failures counted since the last alert (this one included).
func aiFailureGate(ctx context.Context, key string, urgent bool, window time.Duration) (int, bool) {
	countKey, gateKey := "ai_failure:count:"+key, "ai_failure:gate:"+key
	if client := db.RedisClient; client != nil {
		n, err := client.Incr(ctx, countKey).Result()
		if err == nil {
			if n == 1 {
				client.Expire(ctx, countKey, window)
			}
			if !urgent && n < aiFailureThreshold {
				return 0, false
			}
			fresh, err := client.SetNX(ctx, gateKey, "1", window).Result()
			if err != nil || !fresh {
				return 0, false
			}
			total, err := client.GetDel(ctx, countKey).Int()
			if err != nil || total < 1 {
				total = int(n)
			}
			return total, true
		}
		log.Printf("[ai-failure] throttle unavailable, using this process only: %v", err)
	}
	aiFailureLocal.Lock()
	defer aiFailureLocal.Unlock()
	aiFailureLocal.count[key]++
	n := aiFailureLocal.count[key]
	if (!urgent && n < aiFailureThreshold) || time.Since(aiFailureLocal.last[key]) < window {
		return 0, false
	}
	aiFailureLocal.last[key] = time.Now()
	aiFailureLocal.count[key] = 0
	return n, true
}

func recordAIFailureLog(ctx context.Context, tenantID, channelType, recipient, body string, sendErr error) {
	now := time.Now()
	entry := models.NotificationLog{
		ID: uuid.NewString(), TenantID: tenantID, ChannelType: channelType, Source: aiFailureSource,
		Recipient: recipient, Subject: aiFailureSubject, Body: body, Status: "sent", SentAt: now, CreatedAt: now,
	}
	if sendErr != nil {
		entry.Status, entry.ErrorMessage = "failed", sendErr.Error()
		log.Printf("[ai-failure] alert to %s %s failed: %s", channelType, recipient, personalzaloalerts.LogReason(sendErr))
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := db.DB.WithContext(logCtx).Create(&entry).Error; err != nil {
		log.Printf("[ai-failure] failed to write notification log: %v", err)
	}
}
