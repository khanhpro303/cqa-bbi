package appchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A work the member gave an agent from a chat is reported in that chat: when
// the agent asks something, and when the work ends. A report is a message of
// the chat (RoleReport), written by no model.

// Kinds of reports.
const (
	ReportDone      = "done"
	ReportFailed    = "failed"
	ReportCancelled = "cancelled"
	ReportQuestion  = "question"
	ReportApproval  = "approval"
	ReportBudget    = "budget"
)

const (
	// MaxReport bounds the text of a report; the task's page has the rest.
	MaxReport = 6000
	// The model reads the last reports, each cut to messageRunes.
	promptReports = 3
	newsLimit     = 20
	// linkOrphan is how long a chat waits for its work to be given.
	linkOrphan = time.Hour
)

// Report is what a report shows besides its text.
type Report struct {
	Kind  string `json:"kind"`
	Agent string `json:"agent"`
	Title string `json:"title"`
	// Personal: the work of one of the member's own assistants, which has
	// another page than the company's.
	Personal bool         `json:"personal"`
	Options  []string     `json:"options,omitempty"`
	Files    []ReportFile `json:"files,omitempty"`
	// Cut: the text is only the beginning.
	Cut bool `json:"cut,omitempty"`
	// Hidden: the member may no longer read the work, so nothing of it is here.
	Hidden bool `json:"hidden,omitempty"`
	// Private: the work read customers' data, so the chat is closed to the web.
	Private bool `json:"private,omitempty"`
}

// ReportFile is a file the work made; the task's page serves it.
type ReportFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
}

// ReportOf reads the report of a message.
func ReportOf(message models.AppChatMessage) (Report, bool) {
	var report Report
	return report, message.Role == RoleReport && json.Unmarshal(message.Report, &report) == nil
}

// News is one piece of news of a work given from a chat.
type News struct {
	TenantID, UserID, ChatID string
	RootID, TaskID           string
	Runs                     int
	Status                   string
	// Last: the work ended, so no more news follows.
	Last bool
}

var reportNamespace = uuid.MustParse("0f3c1f0e-5a0b-4c55-9b0a-1f7f8a4f1d11")

func (n News) messageID() string {
	return uuid.NewSHA1(reportNamespace, fmt.Appendf(nil, "%s\x00%d\x00%s", n.TaskID, n.Runs, n.Status)).String()
}

// Follow has the chat hear of the work rootID, which is given right after.
func (s Store) Follow(ctx context.Context, owner Owner, chatID, rootID string) error {
	return s.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).
		Create(&models.AppChatTask{RootID: rootID, TenantID: owner.TenantID, UserID: owner.UserID, ChatID: chatID, CreatedAt: time.Now().UTC()}).Error
}

// Unfollow ends that.
func (s Store) Unfollow(ctx context.Context, tenantID, rootID string) error {
	return s.DB.WithContext(ctx).Where("tenant_id = ? AND root_id = ?", tenantID, rootID).Delete(&models.AppChatTask{}).Error
}

// Due lists the news the chats have not told yet, oldest first: every question
// of a work's tasks, and the end of the whole, which a part's end is not. A
// question that is too late to answer ends the work, which is the next news.
func (s Store) Due(ctx context.Context, now time.Time, limit int) ([]News, error) {
	var due []News
	err := s.DB.WithContext(ctx).Table("app_chat_tasks AS c").
		Select("c.tenant_id, c.user_id, c.chat_id, c.root_id, t.id AS task_id, t.runs, t.status, t.status <> ? AS last", agenttask.WaitingHuman).
		Joins("JOIN agent_tasks t ON t.tenant_id = c.tenant_id AND t.root_id = c.root_id").
		Joins("LEFT JOIN app_chat_messages m ON m.task_id = t.id AND m.task_run = t.runs AND m.task_status = t.status").
		Where("(t.status = ? AND (t.wait_until IS NULL OR t.wait_until > ?)) OR (t.id = c.root_id AND t.status IN ?)", agenttask.WaitingHuman, now, agenttask.Ended).
		Where("m.id IS NULL").Order("t.updated_at, t.id").Limit(limit).Scan(&due).Error
	return due, err
}

// AskedToRaise reports whether the member was already told that another task of
// the work asks for more budget: one raise lets all of them go on.
func (s Store) AskedToRaise(ctx context.Context, news News) (bool, error) {
	var told []models.AppChatMessage
	err := s.DB.WithContext(ctx).Table("app_chat_messages AS m").Select("m.role, m.report").
		Joins("JOIN agent_tasks t ON t.id = m.task_id AND t.runs = m.task_run AND t.status = m.task_status").
		Where("m.tenant_id = ? AND m.task_root_id = ? AND m.task_id <> ? AND m.task_status = ?", news.TenantID, news.RootID, news.TaskID, agenttask.WaitingHuman).
		Scan(&told).Error
	return slices.ContainsFunc(told, func(m models.AppChatMessage) bool {
		report, ok := ReportOf(m)
		return ok && report.Kind == ReportBudget
	}), err
}

// Used lists the tools behind what a chat holds: those its answers used and
// those of its cards. private: one of its reports is of a work that read
// customers' data.
func (s Store) Used(ctx context.Context, owner Owner, chatID string) (tools []string, private bool, err error) {
	var messages []models.AppChatMessage
	if err := owner.scope(s.DB.WithContext(ctx)).Select("role", "steps", "report").
		Where("chat_id = ? AND role <> ?", chatID, RoleUser).Find(&messages).Error; err != nil {
		return nil, false, err
	}
	for _, message := range messages {
		if message.Role == RoleReport {
			report, ok := ReportOf(message)
			private = private || !ok || report.Private
			continue
		}
		var steps []Step
		if len(message.Steps) > 0 {
			if err := json.Unmarshal(message.Steps, &steps); err != nil {
				return nil, false, err
			}
		}
		for _, step := range steps {
			tools = append(tools, step.Tool)
		}
	}
	var cards []string
	err = owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatAction{})).Where("chat_id = ?", chatID).Distinct().Pluck("tool", &cards).Error
	return append(tools, cards...), private, err
}

// Shown are the texts of a chat that its member did not write.
func (s Store) Shown(ctx context.Context, owner Owner, chatID string) ([]string, error) {
	var texts []string
	err := owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatMessage{})).
		Where("chat_id = ? AND role <> ? AND text <> ''", chatID, RoleUser).Pluck("text", &texts).Error
	return texts, err
}

// AddReport writes the report of news to its chat, once whoever else tries.
// ErrBusy: an answer is being written there, which it must not cut into.
func (s Store) AddReport(ctx context.Context, news News, report Report, text string) error {
	owner := Owner{TenantID: news.TenantID, UserID: news.UserID}
	if utf8.RuneCountInString(text) > MaxReport {
		text, report.Cut = clip(text, MaxReport), true
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return err
	}
	err = db.TransactionRetryingDeadlock(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		now := time.Now().UTC().Truncate(time.Millisecond)
		// In line with Ask, which takes the same rows in this order.
		var member models.UserTenant
		if err := found(owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Take(&member).Error); err != nil {
			return err
		}
		var chat models.AppChat
		if err := found(owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Where("id = ?", news.ChatID).Take(&chat).Error); err != nil {
			return err
		}
		var running int64
		if err := owner.scope(tx.Model(&models.AppChatMessage{})).
			Where("chat_id = ? AND role = ? AND status = ? AND created_at > ?", chat.ID, RoleAssistant, Running, now.Add(-TurnTimeout-turnGrace)).Count(&running).Error; err != nil {
			return err
		}
		if running > 0 {
			return ErrBusy
		}
		at, err := after(tx, owner, chat.ID, now)
		if err != nil {
			return err
		}
		written := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.AppChatMessage{
			ID: news.messageID(), TenantID: owner.TenantID, UserID: owner.UserID, ChatID: chat.ID, Role: RoleReport, Status: Done, Text: text, Report: encoded,
			TaskRootID: news.RootID, TaskID: news.TaskID, TaskRun: news.Runs, TaskStatus: news.Status, CreatedAt: at, UpdatedAt: at,
		})
		if written.Error != nil {
			return written.Error
		}
		if written.RowsAffected > 0 {
			if err := tx.Model(&chat).UpdateColumns(map[string]any{"updated_at": now, "news_at": at}).Error; err != nil {
				return err
			}
		}
		if !news.Last {
			return nil
		}
		return tx.Where("root_id = ?", news.RootID).Delete(&models.AppChatTask{}).Error
	})
	if errors.Is(err, ErrNotFound) { // the chat or its member is gone
		return s.Unfollow(ctx, news.TenantID, news.RootID)
	}
	return err
}

// after is a time for the next message of a chat: now, or later when a message
// is as late, even within one millisecond.
func after(tx *gorm.DB, owner Owner, chatID string, now time.Time) (time.Time, error) {
	var last models.AppChatMessage
	err := owner.scope(tx).Select("created_at").Where("chat_id = ?", chatID).Order("created_at DESC").Limit(1).Find(&last).Error
	if !last.CreatedAt.Before(now) {
		now = last.CreatedAt.Add(time.Millisecond)
	}
	return now, err
}

// Unseen is a chat with a report its member has not seen.
type Unseen struct {
	models.AppChat
	Last models.AppChatMessage
}

// Unseen lists the member's chats with news, newest first, and counts the
// works their chats still wait for.
func (s Store) Unseen(ctx context.Context, owner Owner) ([]Unseen, int64, error) {
	conn := s.DB.WithContext(ctx)
	var waiting int64
	if err := conn.Table("app_chat_tasks AS c").Joins("JOIN agent_tasks t ON t.id = c.root_id AND t.tenant_id = c.tenant_id").
		Where("c.tenant_id = ? AND c.user_id = ?", owner.TenantID, owner.UserID).Count(&waiting).Error; err != nil {
		return nil, 0, err
	}
	var chats []models.AppChat
	if err := owner.scope(conn).Where("news_at IS NOT NULL").Order("news_at DESC").Limit(newsLimit).Find(&chats).Error; err != nil || len(chats) == 0 {
		return nil, waiting, err
	}
	out := make([]Unseen, 0, len(chats))
	for _, chat := range chats {
		var last models.AppChatMessage
		if err := owner.scope(conn).Where("chat_id = ? AND role = ? AND created_at <= ?", chat.ID, RoleReport, chat.NewsAt).
			Order("created_at DESC").Limit(1).Find(&last).Error; err != nil {
			return nil, waiting, err
		}
		out = append(out, Unseen{AppChat: chat, Last: last})
	}
	return out, waiting, nil
}

// Seen notes that the member saw the chat's reports up to until.
func (s Store) Seen(ctx context.Context, owner Owner, chatID string, until time.Time) error {
	return owner.scope(s.DB.WithContext(ctx).Model(&models.AppChat{})).Where("id = ? AND news_at <= ?", chatID, until.UTC()).
		UpdateColumn("news_at", nil).Error
}

// ForgetWork removes the reports of a work that was deleted, from every chat.
func (s Store) ForgetWork(ctx context.Context, tenantID, rootID string) error {
	return db.TransactionRetryingDeadlock(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		var reports []models.AppChatMessage
		if err := tx.Select("id", "chat_id", "created_at").Where("tenant_id = ? AND task_root_id = ?", tenantID, rootID).Find(&reports).Error; err != nil {
			return err
		}
		for _, report := range reports {
			if err := tx.Model(&models.AppChat{}).Where("tenant_id = ? AND id = ? AND news_at = ?", tenantID, report.ChatID, report.CreatedAt).
				UpdateColumn("news_at", nil).Error; err != nil {
				return err
			}
			if err := tx.Where("id = ?", report.ID).Delete(&models.AppChatMessage{}).Error; err != nil {
				return err
			}
		}
		return tx.Where("tenant_id = ? AND root_id = ?", tenantID, rootID).Delete(&models.AppChatTask{}).Error
	})
}

// PruneFollowed forgets the works that were never given or are gone.
func (s Store) PruneFollowed(ctx context.Context, now time.Time) error {
	var roots []string // read first: a DELETE by this condition locks the tasks it looks at
	err := s.DB.WithContext(ctx).Table("app_chat_tasks AS c").
		Where("c.created_at < ? AND NOT EXISTS (?)", now.UTC().Add(-linkOrphan), s.DB.Table("agent_tasks AS t").Select("1").Where("t.id = c.root_id")).
		Limit(500).Pluck("c.root_id", &roots).Error
	if err != nil || len(roots) == 0 {
		return err
	}
	return s.DB.WithContext(ctx).Where("root_id IN ?", roots).Delete(&models.AppChatTask{}).Error
}

// reportOutcome is how the model reads the kind of a report.
var reportOutcome = map[string]string{
	ReportDone: "đã xong", ReportFailed: "không làm được", ReportCancelled: "đã dừng",
	ReportQuestion: "đang hỏi người dùng", ReportApproval: "chờ người dùng duyệt trên trang của việc", ReportBudget: "xin thêm ngân sách",
}

// Reports tell the model of the last reports among messages. They stay out of
// Turns, where they would read as the model's own words: an agent wrote them,
// from data that others wrote.
func Reports(messages []models.AppChatMessage, zone *time.Location) string {
	var reports []string
	for i := len(messages) - 1; i >= 0 && len(reports) < promptReports; i-- {
		message := messages[i]
		report, ok := ReportOf(message)
		if !ok || report.Hidden {
			continue
		}
		line := fmt.Sprintf("- Lúc %s, %s báo về việc \"%s\" (task_id %s): %s.", message.CreatedAt.In(zone).Format("15:04 02/01"),
			engine.UntrustedText(report.Agent), engine.UntrustedText(report.Title), message.TaskID, reportOutcome[report.Kind])
		if text := engine.UntrustedText(clip(message.Text, messageRunes)); text != "" {
			line += " Nội dung: " + text
		}
		if len(report.Options) > 0 {
			line += " (chọn: " + engine.UntrustedText(strings.Join(report.Options, " / ")) + ")"
		}
		reports = append([]string{line}, reports...)
	}
	if len(reports) == 0 {
		return ""
	}
	return "<bao_cao_trong_chat>\n" + strings.Join(reports, "\n") + "\n</bao_cao_trong_chat>"
}
