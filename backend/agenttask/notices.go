package agenttask

import (
	"context"
	"errors"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"github.com/vietbui/chat-quality-agent/tenantpath"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Work given in a person's own chat with a bot is reported there: when a task
// asks them something, and when the work ends. The task engine has no part in
// it: a work has a chat (models.AgentTaskChat), what is news is read from its
// tasks as they are, and each message has a row of its own
// (models.AgentTaskNotice). Package workers sends them.

const (
	// noticeRetry is how long a try may take before the next one.
	noticeRetry = 5 * time.Minute
	noticeTries = 3
	// noticeOrphan is how long a chat waits for its work to be given.
	noticeOrphan = time.Hour
)

// Notice is the message about one piece of news of the work RootID.
type Notice struct {
	models.AgentTaskNotice
	RootID string
}

// ReportTo has the bot tell the chat of the work rootID, which is given right
// after: a work the chat does not get the news of would look forgotten.
func (s Store) ReportTo(ctx context.Context, tenantID, rootID, chatID string) error {
	return s.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).
		Create(&models.AgentTaskChat{RootID: rootID, TenantID: tenantID, ChatID: chatID, CreatedAt: time.Now()}).Error
}

// DueNotices lists the news to go out now, oldest first: every question of a
// work's tasks, and the end of the whole, which a part's end is not.
func (s Store) DueNotices(ctx context.Context, now time.Time, limit int) ([]Notice, error) {
	var due []Notice
	err := s.DB.WithContext(ctx).Table("agent_task_chats AS c").
		Select("t.tenant_id, t.id AS task_id, t.runs, t.status, c.root_id, c.chat_id, n.next_at, COALESCE(n.tries, 0) AS tries").
		Joins("JOIN agent_tasks t ON t.tenant_id = c.tenant_id AND t.root_id = c.root_id").
		Joins("LEFT JOIN agent_task_notices n ON n.task_id = t.id AND n.runs = t.runs AND n.status = t.status").
		Where("c.tenant_id IN (?)", agentswitch.Tenants(s.DB)).
		Where("t.status = ? OR (t.id = c.root_id AND t.status IN ?)", WaitingHuman, []string{Succeeded, Failed, Cancelled}).
		Where("n.task_id IS NULL OR n.next_at <= ?", now).
		Order("t.updated_at, t.id").Limit(limit).Scan(&due).Error
	return due, err
}

// WriteTo is the channel whose bot can write first to chat now, to exactly the
// account the person confirmed; false when it cannot: an Internbot channel, one
// whose bot is off, or an account that is no longer theirs.
func WriteTo(ctx context.Context, chat agents.PersonalChat) (models.Channel, bool, error) {
	target, err := casework.ResolveManagedWorkDeliveryTarget(ctx, chat.TenantID, chat.ChannelID, chat.UserID)
	var channel models.Channel
	if err == nil && target.RecipientID != chat.SenderID {
		err = casework.ErrManagedRecipient
	}
	if err == nil {
		channel, err = casework.CurrentManagedWorkDeliveryTarget(ctx, chat.TenantID, chat.UserID, target)
	}
	if errors.Is(err, casework.ErrManagedRecipient) || errors.Is(err, casework.ErrManagedForbidden) {
		return channel, false, nil
	}
	// A bot that answers nobody would ask, and drop what they answer.
	return channel, err == nil && (channel.AutoReplyEnabled || channel.PersonalZaloAutoReplyEnabled), err
}

// NoticeOver is why a notice does not go out (any more), as the task's page
// says it; empty when there is nothing to say.
type NoticeOver string

func (o NoticeOver) Error() string { return "notice not sent: " + string(o) }

// NoticeTarget is what a notice tells and where it goes, as things are now;
// a NoticeOver error when it goes nowhere.
type NoticeTarget struct {
	Task    models.AgentTask
	Chat    agents.PersonalChat
	Channel models.Channel
}

// Target reads all that lets n go out: the task still says what n is about,
// the company lets bots write, the person confirmed the account and it is
// still theirs, and they may use assistants and see what the work read.
func (s Store) Target(ctx context.Context, n Notice) (NoticeTarget, error) {
	var to NoticeTarget
	var err error
	if to.Task, err = s.Get(ctx, n.TenantID, n.TaskID); errors.Is(err, ErrNotFound) || err == nil && (to.Task.Runs != n.Runs || to.Task.Status != n.Status) {
		return to, NoticeOver("")
	} else if err != nil {
		return to, err
	}
	if to.Task.Status == WaitingHuman && to.Task.WaitUntil != nil && !time.Now().Before(*to.Task.WaitUntil) {
		return to, NoticeOver("") // too late to answer: the work ends, which is the next news
	}
	if asked, err := s.askedToRaise(ctx, n, to.Task); err != nil {
		return to, err
	} else if asked {
		return to, NoticeOver("")
	}
	limits, _, err := LoadLimits(ctx, s.DB, n.TenantID)
	if err != nil {
		return to, err
	}
	if limits.PersonalNoticesOff {
		return to, NoticeOver("")
	}
	var ok bool
	if to.Chat, ok, err = agents.ConfirmedChat(ctx, n.TenantID, n.ChatID); err != nil {
		return to, err
	} else if ok {
		to.Channel, ok, err = WriteTo(ctx, to.Chat)
	}
	if err != nil {
		return to, err
	}
	if !ok {
		return to, NoticeOver("Không nhắn Zalo: Zalo đã giao việc không còn nhắn riêng được cho người giao.")
	}
	grant, err := agents.OwnAssistants(ctx, to.Chat, n.TaskID)
	if err != nil {
		return to, err
	}
	if grant == nil || grant.ChatID != n.ChatID {
		return to, NoticeOver("Không nhắn Zalo: người giao không còn quyền dùng trợ lý riêng.")
	}
	may, err := agents.MemberRights(ctx, n.TenantID, to.Chat.UserID)
	if err != nil {
		return to, err
	}
	hidden, err := s.DataHidden(ctx, n.TenantID, []models.AgentTask{to.Task}, may)
	if err != nil {
		return to, err
	}
	if hidden[n.RootID] {
		return to, NoticeOver("Không nhắn Zalo: việc có dữ liệu mà người giao không còn quyền xem.")
	}
	return to, nil
}

// askedToRaise reports whether t asks to raise the budget and the person was
// told so for another task of the work: one raise lets all of them go on.
func (s Store) askedToRaise(ctx context.Context, n Notice, t models.AgentTask) (bool, error) {
	budget := func(question []byte) bool {
		q, ok := ReadQuestion(question)
		return ok && q.Kind == AskBudget
	}
	if !budget(t.Question) {
		return false, nil
	}
	var others []models.AgentTask
	err := told(ctx, s.DB, "JOIN").Select("t.question").Where("t.root_id = ? AND t.id <> ?", n.RootID, n.TaskID).Scan(&others).Error
	return slices.ContainsFunc(others, func(o models.AgentTask) bool { return budget(o.Question) }), err
}

// TakeNotice takes a due notice for one try; false when another process has
// it. A try nobody closes is made again after noticeRetry.
func (s Store) TakeNotice(ctx context.Context, n Notice, now time.Time) (Notice, bool, error) {
	next := now.Add(noticeRetry).Truncate(time.Millisecond) // as the column keeps it
	var res *gorm.DB
	if n.NextAt == nil {
		n.CreatedAt, n.NextAt, n.Tries = now, &next, 1
		res = s.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&n.AgentTaskNotice)
	} else {
		res = s.notice(ctx, n).Where("next_at = ?", n.NextAt).Updates(map[string]any{"next_at": next, "tries": gorm.Expr("tries + 1")})
		n.NextAt, n.Tries = &next, n.Tries+1
	}
	return n, res.Error == nil && res.RowsAffected == 1, res.Error
}

func (s Store) notice(ctx context.Context, n Notice) *gorm.DB {
	return s.DB.WithContext(ctx).Model(&models.AgentTaskNotice{}).Where("task_id = ? AND runs = ? AND status = ?", n.TaskID, n.Runs, n.Status)
}

// LastNoticeTry reports whether the try n was taken for is the last.
func LastNoticeTry(n Notice) bool { return n.Tries >= noticeTries }

// CloseNotice ends the tries at n: it went out (sent), or it will not. note is
// what the task's page says of it, when set (NoticeNotes). After the end there
// is no more news.
func (s Store) CloseNotice(ctx context.Context, n Notice, sent bool, note string) error {
	now := time.Now()
	set := map[string]any{"next_at": nil, "note": note, "closed_at": now}
	if sent {
		set["sent_at"] = now
	}
	if err := s.notice(ctx, n).Updates(set).Error; err != nil {
		return err
	}
	if note != "" {
		s.changed(n.TenantID)
	}
	if n.Status == WaitingHuman {
		return nil
	}
	return s.EndReport(ctx, n.RootID)
}

// NoticeNotes lists what became of the messages about the tasks ids, oldest
// first. The page shows it with the tasks' history; it is no part of that
// history, which the assistants read when they run.
func (s Store) NoticeNotes(ctx context.Context, tenantID string, ids []string) ([]models.AgentTaskNotice, error) {
	var notes []models.AgentTaskNotice
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND task_id IN ? AND note <> ''", tenantID, ids).Order("closed_at").Find(&notes).Error
	return notes, err
}

// EndReport stops the news of a work.
func (s Store) EndReport(ctx context.Context, rootID string) error {
	return s.DB.WithContext(ctx).Where("root_id = ?", rootID).Delete(&models.AgentTaskChat{}).Error
}

// MayHaveArrived leaves n to its next try, and opens the chat to the person's
// answer now: they may have the message already.
func (s Store) MayHaveArrived(ctx context.Context, n Notice) error {
	return s.notice(ctx, n).Update("sent_at", time.Now()).Error
}

// HoldNotice puts n off until at, without counting a try: the chat is in the
// middle of something the message must not cut into.
func (s Store) HoldNotice(ctx context.Context, n Notice, at time.Time) error {
	return s.notice(ctx, n).Where("next_at = ?", n.NextAt).Updates(map[string]any{"next_at": at, "tries": gorm.Expr("tries - 1")}).Error
}

// PruneNotices forgets the messages and chats of works that are gone.
func (s Store) PruneNotices(ctx context.Context, now time.Time) error {
	gone := func(model any, column string) *gorm.DB {
		return s.DB.WithContext(ctx).Model(model).Where("NOT EXISTS (?)", s.DB.Table("agent_tasks AS t").Select("1").Where("t.id = "+column)).Limit(pruneBatch)
	}
	// Read first: a DELETE by these conditions locks the tasks it looks at.
	var tasks, roots []string
	if err := gone(&models.AgentTaskNotice{}, "agent_task_notices.task_id").Distinct().Pluck("task_id", &tasks).Error; err != nil {
		return err
	}
	if len(tasks) > 0 {
		if err := s.DB.WithContext(ctx).Where("task_id IN ?", tasks).Delete(&models.AgentTaskNotice{}).Error; err != nil {
			return err
		}
	}
	if err := gone(&models.AgentTaskChat{}, "agent_task_chats.root_id").Where("created_at < ?", now.Add(-noticeOrphan)).Pluck("root_id", &roots).Error; err != nil || len(roots) == 0 {
		return err
	}
	return s.DB.WithContext(ctx).Where("root_id IN ?", roots).Delete(&models.AgentTaskChat{}).Error
}

// told are the messages that reached a person, with the task each is about
// while it is still as told: another run, or another state, is other news.
func told(ctx context.Context, d *gorm.DB, join string) *gorm.DB {
	return d.WithContext(ctx).Table("agent_task_notices AS n").
		Joins(join + " agent_tasks t ON t.id = n.task_id AND t.runs = n.runs AND t.status = n.status").Where("n.sent_at IS NOT NULL")
}

// EndChat forgets the messages the holder of grant got in this chat: they said
// goodbye here, and what they write next is not an answer.
func EndChat(ctx context.Context, grant *engine.AssistantsGrant) {
	if grant == nil || grant.ChatID == "" {
		return
	}
	if err := db.DB.WithContext(ctx).Model(&models.AgentTaskNotice{}).Where("chat_id = ? AND sent_at IS NOT NULL", grant.ChatID).Update("sent_at", nil).Error; err != nil {
		log.Printf("[my-assistants] chat %s: forget its notices: %v", grant.ChatID, err)
	}
}

// WroteHere reports whether what the holder of grant says in this chat may
// answer a message there: one whose question is still open, or one sent within
// the last while. The bot spoke first, so no opening keyword is due.
func WroteHere(ctx context.Context, grant *engine.AssistantsGrant, while time.Duration) bool {
	if grant == nil || grant.ChatID == "" {
		return false
	}
	var n int64
	err := told(ctx, db.DB, "LEFT JOIN").Where("n.chat_id = ?", grant.ChatID).
		Where("t.status = ? OR n.sent_at > ?", WaitingHuman, time.Now().Add(-while)).Count(&n).Error
	if err != nil {
		log.Printf("[my-assistants] chat %s: read its notices: %v", grant.ChatID, err)
	}
	return n > 0
}

// MayAnswerByChat reports whether what userID says to a bot may be for their
// assistants: one waits for their answer, wherever it asked, or a message
// about their work is on its way or reached them within the last while.
func MayAnswerByChat(ctx context.Context, tenantID, userID string, while time.Duration) (bool, error) {
	var n int64
	if err := db.DB.WithContext(ctx).Model(&models.AgentTask{}).
		Where("tenant_id = ? AND owner_user_id = ? AND status = ?", tenantID, userID, WaitingHuman).Count(&n).Error; err != nil || n > 0 {
		return n > 0, err
	}
	now := time.Now()
	// A next try in the past is of news that is over: the sender passed it by.
	err := db.DB.WithContext(ctx).Table("assistant_chats AS c").Joins("JOIN agent_task_notices n ON n.chat_id = c.id").
		Where("c.tenant_id = ? AND c.user_id = ?", tenantID, userID).
		Where("n.next_at > ? OR n.sent_at > ?", now, now.Add(-while)).Count(&n).Error
	return n > 0, err
}

// AsksByChat reports whether a bot wrote a question of an assistant to userID
// that still waits for their answer, so what they say may be that.
func AsksByChat(ctx context.Context, tenantID, userID string) (bool, error) {
	var n int64
	err := told(ctx, db.DB, "JOIN").Where("t.tenant_id = ? AND t.owner_user_id = ? AND t.status = ?", tenantID, userID, WaitingHuman).Count(&n).Error
	return n > 0, err
}

// reported lists the works whose end was told in the chat in the last while,
// newest first.
func (s Store) reported(ctx context.Context, chatID string, while time.Duration, limit int) ([]models.AgentTask, error) {
	var tasks []models.AgentTask
	err := told(ctx, s.DB, "JOIN").Select("t.id, t.agent_id, t.title, t.status").
		Where("n.chat_id = ? AND n.next_at IS NULL AND t.status IN ? AND n.sent_at > ?", chatID, []string{Succeeded, Failed}, time.Now().Add(-while)).
		Order("n.sent_at DESC, t.id").Limit(limit).Scan(&tasks).Error
	return tasks, err
}

// companyLink is the company's home page on the app; "" while the app's address
// is not set.
func companyLink(tenantID string) string {
	base := strings.TrimRight(strings.TrimSpace(notifications.ConfiguredAppBaseURL(tenantID)), "/")
	if base == "" {
		return ""
	}
	return base + "/" + tenantpath.For(tenantID)
}

// MyAssistantsLink opens the person's assistants on the app, at what query
// names when value is set; "" while the app's address is not set.
func MyAssistantsLink(tenantID, query, value string) string {
	link := companyLink(tenantID)
	if link == "" {
		return ""
	}
	link += "/my-assistants"
	if value != "" {
		link += "?" + query + "=" + url.QueryEscape(value)
	}
	return link
}

// ConfirmZaloLink asks the person on the app whether the Zalo account of the
// chat chatID is theirs. It opens the home page, which every member has, also
// one without assistants; "" while the app's address is not set.
func ConfirmZaloLink(tenantID, chatID string) string {
	link := companyLink(tenantID)
	if link == "" {
		return ""
	}
	return link + "?confirm_zalo=" + url.QueryEscape(chatID)
}

// NoteDraftLink shows the person a note that they had drafted on Zalo, to read
// it whole and save it. Like ConfirmZaloLink it opens the home page; "" while the
// app's address is not set.
func NoteDraftLink(tenantID, draftID string) string {
	link := companyLink(tenantID)
	if link == "" {
		return ""
	}
	return link + "?note_draft=" + url.QueryEscape(draftID)
}

// What a notice shows; the rest is on the page. The units are UTF-16, as Zalo
// counts; the OA adapter splits a message of more than 1,800.
const (
	noticeMaxUnits     = 1800
	noticeMaxBodyUnits = 1200
	noticeMaxListRunes = 300
	noticeMaxFiles     = 5
)

// NoticeText is the message about what t asks or how it ended, from the templates in
// AI Engine; "" when the task neither asks nor has ended.
func (s Store) NoticeText(ctx context.Context, t models.AgentTask) (string, error) {
	root := t
	if t.ParentID != "" {
		var err error
		if root, err = s.Get(ctx, t.TenantID, t.RootID); err != nil {
			return "", err
		}
	}
	name := "Trợ lý"
	if a, err := agents.GetAnyAgent(ctx, t.TenantID, t.AgentID); err == nil {
		name = a.Name
	} else {
		log.Printf("[my-assistants] notice of task %s: read its assistant: %v", t.ID, err)
	}
	link := MyAssistantsLink(t.TenantID, "task", t.RootID)
	vars := map[string]string{"tro_ly": name, "viec": root.Title, "lien_ket": link}
	var template string
	var show map[string]bool
	body, reworded := t.Result, false
	q, asks := ReadQuestion(t.Question)
	switch {
	case t.Status == WaitingHuman && asks:
		template, body = engine.PromptMyAssistantAsks, q.Text
		vars["lua_chon"] = clip(channels.ZaloPlainText(strings.Join(q.Options, " / ")), noticeMaxListRunes)
		if q.Until != nil {
			vars["han"] = tenantTime(t.TenantID, *q.Until)
		}
		show = map[string]bool{"neu_lua_chon": len(q.Options) > 0, "neu_tra_loi": q.Kind != AskApproval, "neu_duyet": q.Kind == AskApproval, "neu_han": q.Until != nil}
	case t.Status == Succeeded || t.Status == Failed:
		template = engine.PromptMyAssistantDone
		if t.Status == Failed {
			body = t.Error
			if !plainerr.Written(body) {
				// The page keeps the provider's own words.
				body, reworded = plainerr.Sentence(plainerr.Reason(body))+".", true
			}
		}
		files, err := s.Files(ctx, t.TenantID, t.RootID)
		if err != nil {
			return "", err
		}
		names := make([]string, 0, noticeMaxFiles)
		for _, f := range files[:min(len(files), noticeMaxFiles)] {
			names = append(names, f.Name)
		}
		vars["file"] = clip(strings.Join(names, ", "), noticeMaxListRunes)
		more := reworded || len(files) > 0 || zaloUnits(strings.TrimSpace(body)) > noticeMaxBodyUnits
		show = map[string]bool{"neu_xong": t.Status == Succeeded, "neu_loi": t.Status == Failed, "neu_file": len(files) > 0, "neu_xem_them": more && link != ""}
	default:
		return "", nil
	}
	body = strings.TrimSpace(channels.ZaloPlainText(body)) // the page draws the Markdown
	write := func(bodyUnits int) string {
		vars["noi_dung"] = clipUnits(body, bodyUnits)
		return strings.TrimSpace(engine.FillMessageTemplate(engine.TaskPromptText(t.TenantID, template), vars, show))
	}
	text := write(noticeMaxBodyUnits)
	if zaloUnits(text) > noticeMaxUnits {
		// The body gives way, so the link stays whole.
		show["neu_xem_them"] = link != ""
		over := zaloUnits(write(noticeMaxBodyUnits)) - noticeMaxUnits
		text = write(min(zaloUnits(body), noticeMaxBodyUnits) - over)
	}
	return clipUnits(text, noticeMaxUnits), nil
}

func zaloUnits(text string) int { return len(utf16.Encode([]rune(text))) }

// clipUnits cuts text to what limit UTF-16 units hold.
func clipUnits(text string, limit int) string {
	if zaloUnits(text) <= limit {
		return text
	}
	room := limit - 1
	for at, r := range text {
		if room -= utf16.RuneLen(r); room < 0 {
			return strings.TrimSpace(text[:at]) + "…"
		}
	}
	return text
}

func tenantTime(tenantID string, at time.Time) string {
	if loc, err := time.LoadLocation(engine.TenantTimezone(tenantID)); err == nil {
		at = at.In(loc)
	}
	return at.Format("15:04 02/01")
}
