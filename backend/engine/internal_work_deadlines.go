package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/workdeadline"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
)

// internalWorkLevelRules tells every model that picks a level what the levels
// mean. It stays out of the editable instructions: a company that edited those
// would otherwise never get it.
const internalWorkLevelRules = `khan: khách đang chờ, sai đơn, sai tiền, giao trong ngày.
trong_ngay: báo giá, kiểm tồn, xác nhận đơn, gọi lại khách.
thuong: đổi hàng, chứng từ, phối hợp bộ phận. Không chắc thì chọn mức này.
dai: kế hoạch, thiết kế, việc nhiều bước.
khong_han: chỉ ghi nhớ hoặc theo dõi lâu dài.`

const internalWorkDueRulesText = `
Hạn của việc, điền với create và update. Chỉ chọn mức gấp; hệ thống tính ngày giờ theo lịch làm việc của công ty, không tự nghĩ ra ngày giờ.
- due_level: đúng một trong các mức sau.
` + internalWorkLevelRules + `
- due_reason: một câu ngắn nói vì sao chọn mức đó.
- due_stated: chỉ điền khi lượt hiện tại nói rõ phải xong lúc nào ("trước 3h chiều mai", "trong sáng thứ Sáu"). Đổi ra "YYYY-MM-DD HH:MM" tính từ dòng "Thời điểm của lượt hiện tại"; chỉ nói ngày thì ghi "YYYY-MM-DD". "Gấp", "sớm nhé" không phải là hạn. Giờ của chuyện khác (giờ khách đặt, giờ mở cửa, hạn trong hội thoại cũ) cũng không phải. Không nói thì để "".
- due_quote: đoạn trong lượt hiện tại nói về hạn đó.
- Lượt đặt hoặc đổi hạn của đúng một việc đang mở là dữ kiện mới: chọn update cho việc đó.`

const internalWorkDueFieldsText = `,"due_level":"","due_reason":"","due_stated":"","due_quote":""`

// internalWorkDue is what the model read about time in a message.
type internalWorkDue struct {
	Level, Reason, Stated, Quote string
}

// internalWorkDueRules gives the work of one turn its due time. nil means the
// channel does not: every method then leaves things as they were.
type internalWorkDueRules struct {
	now      time.Time
	remind   bool
	ready    chan struct{}
	calendar workdeadline.Calendar
	settings workdeadline.Settings
}

// loadInternalWorkDueRules reads the channel's switch and, next to the
// classification, the work calendar.
func loadInternalWorkDueRules(ctx context.Context, turn InternalWorkTurn) *internalWorkDueRules {
	var channel models.Channel
	if db.DB == nil || db.DB.WithContext(ctx).Select("id", "metadata").
		Where("id = ? AND tenant_id = ?", turn.ChannelID, turn.TenantID).Take(&channel).Error != nil {
		return nil
	}
	settings := ParseInternalWorkAlertSettings(channel.Metadata)
	if !settings.AutoDeadline {
		return nil
	}
	rules := &internalWorkDueRules{now: turn.At, ready: make(chan struct{}),
		// Internbot never messages staff first.
		remind: settings.Enabled && (!turn.Handover || settings.IncludeHandover) && turn.Source != "internbot"}
	if rules.now.IsZero() {
		rules.now = time.Now()
	}
	conn := db.DB
	go func() {
		defer close(rules.ready)
		rules.calendar, rules.settings = LoadWorkDeadlineRules(ctx, turn.TenantID, conn)
	}()
	return rules
}

// LoadWorkDeadlineRules reads what turns a level into a time for a company.
// Call it outside a transaction: the holiday sheet is read over the network.
func LoadWorkDeadlineRules(ctx context.Context, tenantID string, conn *gorm.DB) (workdeadline.Calendar, workdeadline.Settings) {
	settings, err := workdeadline.LoadSettings(ctx, conn, tenantID)
	if err != nil {
		log.Printf("[work-deadline] level lengths of tenant %s: %v; using the defaults", tenantID, err)
	}
	return workdeadline.LoadCalendar(ctx, conn, tenantID), settings
}

// promptVars always fills both slots, so that the switch off gives exactly the
// prompt without them.
func (r *internalWorkDueRules) promptVars() map[string]string {
	if r == nil {
		return map[string]string{"deadline_rules": "", "deadline_fields": ""}
	}
	return map[string]string{"deadline_rules": internalWorkDueRulesText, "deadline_fields": internalWorkDueFieldsText}
}

func (r *internalWorkDueRules) promptInput(tenantID string) string {
	if r == nil {
		return ""
	}
	now, zone := DongNghiepNow(tenantID, r.now)
	return fmt.Sprintf("Thời điểm của lượt hiện tại: %s (múi giờ %s)\n", now, zone)
}

// parseInternalWorkDue reads the deadline fields leniently: a wrong type only
// loses that field.
func parseInternalWorkDue(object string) internalWorkDue {
	var fields map[string]any
	if json.Unmarshal([]byte(object), &fields) != nil {
		return internalWorkDue{}
	}
	text := func(key string) string {
		value, _ := fields[key].(string)
		return strings.TrimSpace(norm.NFC.String(value))
	}
	return internalWorkDue{Level: text("due_level"), Reason: text("due_reason"), Stated: text("due_stated"), Quote: text("due_quote")}
}

// deadline is the due time of the turn's work: the one the message states, else
// the one its level gives. guessed marks a turn that the model put on an open
// work by itself: only staff move that work's due time.
func (r *internalWorkDueRules) deadline(ctx context.Context, turn InternalWorkTurn, due internalWorkDue, guessed bool) *casework.RecordedDeadline {
	if r == nil {
		return nil
	}
	<-r.ready
	out := casework.RecordedDeadline{Calendar: r.calendar, Remind: r.remind, Handover: turn.Handover}
	location, _ := dongNghiepLocation(turn.TenantID)
	if at, ok := workdeadline.Stated(due.Stated, r.now, location, r.calendar); ok && dueQuoteFromTurn(turn.Text, due.Quote) {
		byStaff := internalWorkSenderIsStaff(ctx, turn)
		if guessed && !byStaff {
			return nil
		}
		out.Deadline = workdeadline.Deadline{DueAt: &at, Source: workdeadline.SourceStated, ByStaff: byStaff,
			Reason: workdeadline.ClipReason("Tin nhắn nêu hạn: " + RedactPersonalZaloSecrets(due.Quote))}
		return &out
	}
	reason := RedactPersonalZaloSecrets(due.Reason)
	if workdeadline.NormalLevel(due.Level) != strings.ToLower(due.Level) {
		reason = "AI chưa xếp được mức, dùng mức việc thường"
	}
	out.Deadline = workdeadline.Suggest(due.Level, reason, r.now, r.calendar, r.settings)
	return &out
}

// dueQuoteFromTurn reports whether the words about the due time come from the
// current message, not from earlier ones or from nowhere. The model may shorten
// or tidy them: half of them is enough.
func dueQuoteFromTurn(text, quote string) bool {
	words := func(value string) []string {
		return strings.FieldsFunc(normalizeInternalWorkMatch(value), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	}
	said := map[string]bool{}
	for _, word := range words(text) {
		said[word] = true
	}
	quoted, found := words(quote), 0
	for _, word := range quoted {
		if said[word] {
			found++
		}
	}
	return found > 0 && 2*found >= len(quoted)
}

func internalWorkSenderIsStaff(ctx context.Context, turn InternalWorkTurn) bool {
	staff, err := verifyInternalWorkStaff(ctx, turn.TenantID, turn.ChannelID, turn.Source,
		[]casework.AssigneeCandidate{{ZaloID: turn.SenderID, Name: turn.ReporterName}})
	return err == nil && len(staff) > 0
}

// AutoDeadlineOn reports whether work given through a chat gets a due time when
// the person names none: the channel's switch, or without a channel (the app,
// Telegram) the switch of any channel whose bot delivers work.
func AutoDeadlineOn(ctx context.Context, tenantID, channelID string) bool {
	if db.DB == nil || tenantID == "" {
		return false
	}
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND is_active = ?", tenantID, true)
	if channelID != "" {
		query = query.Where("id = ?", channelID)
	} else {
		query = query.Where("JSON_EXTRACT(metadata, '$." + MetaInternalWorkAlerts + ".auto_deadline') = TRUE")
	}
	var found []models.Channel
	if err := query.Find(&found).Error; err != nil {
		log.Printf("[work-deadline] read the switch of tenant %s: %v", tenantID, err)
		return false
	}
	for _, channel := range found {
		if ParseInternalWorkAlertSettings(channel.Metadata).AutoDeadline &&
			(channelID != "" || casework.ManagedWorkDeliveryChannelEligible(channel)) {
			return true
		}
	}
	return false
}

// SuggestWorkDue has a model pick the level of a work a person is typing and
// returns its due time. Without an answer the level is the normal one.
// The second time is when to remind of it; nil when that has passed.
func SuggestWorkDue(ctx context.Context, tenantID, title, detail string) (workdeadline.Deadline, *time.Time) {
	level, reason := pickWorkLevel(ctx, tenantID, title, detail)
	calendar, settings := LoadWorkDeadlineRules(ctx, tenantID, db.DB)
	now := time.Now()
	due := workdeadline.Suggest(level, reason, now, calendar, settings)
	if due.DueAt == nil {
		return due, nil
	}
	if remind := workdeadline.ReminderBefore(*due.DueAt, calendar); remind.After(now) {
		return due, &remind
	}
	return due, nil
}

var pickWorkLevel = func(ctx context.Context, tenantID, title, detail string) (level, reason string) {
	const unread = "AI chưa xếp được mức, dùng mức việc thường"
	provider, err := ResolveTaskClient(tenantID, PromptInternalWorkDueLevel)
	if err != nil || provider.Client == nil {
		log.Printf("[work-deadline] level model unavailable: %v", err)
		return workdeadline.LevelNormal, unread
	}
	input := fmt.Sprintf("<viec>\nTên việc: %s\nLời dặn: %s\n</viec>",
		UntrustedText(clipRunes(title, 250)), UntrustedText(clipRunes(detail, 1500)))
	modelCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(modelCtx, BuildTaskPrompt(tenantID, PromptInternalWorkDueLevel, nil), input)
	RecordAITask(ctx, tenantID, PromptInternalWorkDueLevel, provider, response, err)
	if err != nil {
		log.Printf("[work-deadline] pick a level: %v", err)
		return workdeadline.LevelNormal, unread
	}
	due := parseInternalWorkDue(extractJSONObject(response.Content))
	if workdeadline.NormalLevel(due.Level) != strings.ToLower(due.Level) {
		return workdeadline.LevelNormal, unread
	}
	return due.Level, due.Reason
}

// ChangeWorkDeadline is casework.ChangeDeadline with the company's calendar and
// the channel's choice to message staff about recorded work.
func ChangeWorkDeadline(ctx context.Context, change casework.DeadlineChange) (casework.ManagedWorkView, error) {
	change.Calendar = workdeadline.LoadCalendar(ctx, db.DB, change.TenantID)
	var work models.CustomerCase
	if err := db.DB.WithContext(ctx).Select("channel_id", "work_source").
		Where("tenant_id = ? AND id = ? AND case_kind = ?", change.TenantID, change.CaseID, casework.Kind).Take(&work).Error; err != nil {
		return casework.ManagedWorkView{}, err
	}
	if work.WorkSource != casework.ManagedWorkSource && work.WorkSource != "internbot" {
		var deadline models.InternalWorkDeadline
		if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND case_id = ?", change.TenantID, change.CaseID).
			Limit(1).Find(&deadline).Error; err != nil {
			return casework.ManagedWorkView{}, err
		}
		change.Handover = deadline.Handover
		_, _, change.Remind = internalWorkAlertsFor(ctx, change.TenantID, work.ChannelID, change.Handover)
	}
	return casework.ChangeDeadline(ctx, change)
}
