package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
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

	aiFailureSource  = "ai_failure"
	aiFailureSubject = "[CQA] AI đang lỗi"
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

var aiFailurePermanentHints = []string{
	"unauthorized", "forbidden", "invalid api key", "invalid_api_key", "incorrect api key",
	"api key not", "no api key", "insufficient_quota", "quota", "billing", "credit",
	"model not found", "model_not_found", "does not exist", "unknown model", "no such model",
}

var aiFailureAuthStatus = regexp.MustCompile(`\b40[13]\b`)

// IsPermanentAIError guesses whether trying again will not fix err: a refused
// key, an exhausted quota, a model the provider does not know.
func IsPermanentAIError(err error) bool {
	if err == nil {
		return false
	}
	if IsPermanentLangflowError(err) {
		return true
	}
	text := strings.ToLower(err.Error())
	if aiFailureAuthStatus.MatchString(text) {
		return true
	}
	for _, hint := range aiFailurePermanentHints {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}

var aiFailureSecret = regexp.MustCompile(`(?i)(bearer\s+[A-Za-z0-9._~+/=-]{8,}|\b(?:sk|pk|rk|xai|gsk|AIza)[-_A-Za-z0-9]{12,}|(?:api[_-]?key|token|key|password)=[^\s&"]+)`)

// aiFailureErrorText is the error as staff read it: secrets hidden, clipped.
func aiFailureErrorText(f AIFailure) string {
	if f.Err == nil {
		if f.Empty {
			return "AI trả lời rỗng"
		}
		return "Không rõ"
	}
	text := strings.Join(strings.Fields(aiFailureSecret.ReplaceAllString(f.Err.Error(), "[đã ẩn]")), " ")
	if r := []rune(text); len(r) > aiFailureMaxErr {
		text = string(r[:aiFailureMaxErr]) + "…"
	}
	return text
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
// one task on one channel are at most one per aiFailureWindow.
func ReportAIFailure(ctx context.Context, f AIFailure) {
	if errors.Is(f.Err, context.Canceled) {
		return // the caller gave up (request closed); not an AI fault
	}
	log.Printf("[ai-failure] tenant=%s channel=%s task=%s provider=%s model=%s empty=%v: %s",
		f.TenantID, f.ChannelID, f.Task, f.Provider, f.Model, f.Empty, aiFailureErrorText(f))
	if f.TenantID == "" || f.ChannelID == "" || db.DB == nil {
		return // background work: its own page shows the error
	}
	go func() {
		alertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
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
	count, ok := aiFailureGate(ctx, f.TenantID+":"+f.ChannelID+":"+task, f.Urgent)
	if !ok {
		return false
	}

	location, err := time.LoadLocation(tenantTimezone(f.TenantID))
	if err != nil || location == nil {
		location = time.Local
	}
	model := strings.Trim(strings.TrimSpace(f.Provider)+" / "+strings.TrimSpace(f.Model), " /")
	if model == "" {
		model = "(không rõ)"
	}
	body := FillMessageTemplate(TaskPromptText(f.TenantID, PromptAIFailureAlert), map[string]string{
		"kenh":   channel.Name,
		"tac_vu": aiFailureTaskLabel(task),
		"model":  model,
		"loi":    aiFailureErrorText(f),
		"khach":  strings.TrimSpace(f.Customer),
		"so_lan": fmt.Sprint(count),
		"phut":   fmt.Sprint(int(aiFailureWindow.Minutes())),
		"gio":    time.Now().In(location).Format("15:04 02/01/2006"),
	}, map[string]bool{"neu_khach": strings.TrimSpace(f.Customer) != ""})

	delivered := false
	selection, configured := ReadZaloStaffRecipient(channel.Metadata, MetaAIFailureZaloRecipient)
	if !configured || selection.Kind != "none" {
		var recipient string
		var err error
		if configured {
			recipient, err = sendConfiguredZaloAlert(ctx, channel, selection, f.SourceGroupID, "", body)
		} else {
			recipient, err = sendChannelHandoverAlert(ctx, channel, f.SourceGroupID, "ai-failure:"+uuid.NewString(), body)
		}
		if recipient == "" {
			log.Printf("[ai-failure] channel %s: no Zalo alert destination: %v", channel.ID, err)
		} else {
			recordAIFailureLog(ctx, f.TenantID, "zalo", recipient, body, err)
			delivered = err == nil
		}
	}
	for _, out := range parseAlertOutputs(channel.Metadata, MetaAIFailureOutputs) {
		text := body
		if out.Type == "email" {
			text = strings.ReplaceAll(body, "\n", "<br>")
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
// channel's handover destination.
func sendChannelHandoverAlert(ctx context.Context, channel models.Channel, sourceGroupID, deliveryKey, body string) (string, error) {
	if groupID := personalzaloalerts.HandoverGroup(channel.Metadata); channel.ChannelType == "personal_zalo_import" && groupID != "" {
		if groupID == sourceGroupID {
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
	if isGroup && recipient == sourceGroupID {
		return "", errors.New("handover alert group is the source chat")
	}
	return recipient, sendAIFailureZalo(ctx, oa, recipient, isGroup, body)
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

// aiFailureZaloDestination is where staff hear about the channel's failures:
// the channel's handover alert group, sent by the Zalo OA the group belongs
// to. A personal Zalo channel without a group falls back to its handover
// employee, messaged by the OA they follow.
func aiFailureZaloDestination(ctx context.Context, channel models.Channel) (oa models.Channel, recipient string, isGroup bool, err error) {
	var meta struct {
		StaffID string `json:"personal_zalo_handover_staff_id"`
	}
	_ = json.Unmarshal([]byte(channel.Metadata), &meta)
	groupID := ParseHandoverAlertGroupID(channel.Metadata)
	oaID := ""
	switch {
	case groupID != "":
		var group models.CRMGroup
		if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", groupID, channel.TenantID).
			Where("COALESCE(TRIM(zalo_group_id), '') <> ''").Take(&group).Error; err != nil {
			return oa, "", false, fmt.Errorf("alert group %s is not linked to a Zalo group", groupID)
		}
		oaID, recipient, isGroup = strings.TrimSpace(group.ChannelID), strings.TrimSpace(group.ZaloGroupID), true
	case channel.ChannelType == "personal_zalo_import" && strings.TrimSpace(meta.StaffID) != "":
		var staff models.ZaloWhitelist
		if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND status = ?", strings.TrimSpace(meta.StaffID), channel.TenantID, "active").
			Where("COALESCE(TRIM(zalo_user_id), '') <> ''").Take(&staff).Error; err != nil {
			return oa, "", false, errors.New("handover employee is not active")
		}
		oaID, recipient = strings.TrimSpace(staff.ChannelID), strings.TrimSpace(staff.ZaloUserID)
	default:
		return oa, "", false, errors.New("no handover alert group configured")
	}
	if oaID == "" && channel.ChannelType == "zalo_oa" {
		oaID = channel.ID
	}
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_type = ? AND is_active = ?", channel.TenantID, "zalo_oa", true)
	if oaID != "" {
		query = query.Where("id = ?", oaID)
	}
	var oas []models.Channel
	if err := query.Limit(2).Find(&oas).Error; err != nil || len(oas) != 1 {
		return oa, "", false, errors.New("the alert must resolve to one active Zalo OA")
	}
	return oas[0], recipient, isGroup, nil
}

var aiFailureLocal = struct {
	sync.Mutex
	last  map[string]time.Time
	count map[string]int
}{last: map[string]time.Time{}, count: map[string]int{}}

// aiFailureGate counts one failure for key and reports whether to alert now,
// with the failures counted since the last alert (this one included).
func aiFailureGate(ctx context.Context, key string, urgent bool) (int, bool) {
	countKey, gateKey := "ai_failure:count:"+key, "ai_failure:gate:"+key
	if client := db.RedisClient; client != nil {
		n, err := client.Incr(ctx, countKey).Result()
		if err == nil {
			if n == 1 {
				client.Expire(ctx, countKey, aiFailureWindow)
			}
			if !urgent && n < aiFailureThreshold {
				return 0, false
			}
			fresh, err := client.SetNX(ctx, gateKey, "1", aiFailureWindow).Result()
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
	if (!urgent && n < aiFailureThreshold) || time.Since(aiFailureLocal.last[key]) < aiFailureWindow {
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
		log.Printf("[ai-failure] alert to %s %s failed: %v", channelType, recipient, sendErr)
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := db.DB.WithContext(logCtx).Create(&entry).Error; err != nil {
		log.Printf("[ai-failure] failed to write notification log: %v", err)
	}
}
