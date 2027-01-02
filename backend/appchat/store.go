// Package appchat keeps the conversations of the in-app assistant and runs
// their turns apart from the browser that asked: an answer goes on when the
// page is closed and is there when it opens again. What a turn may do is not
// decided here (api/handlers/app_chat*.go).
package appchat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Message roles and states.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	// RoleReport is what an agent asks or did in a work given from the chat
	// (AddReport). It is neither a question nor an answer: no turn wrote it.
	RoleReport = "report"

	Running = "running"
	Done    = "done"
	Failed  = "failed"
	Stopped = "stopped"
)

// Action states. Unknown is an action whose outcome nobody recorded (the
// server stopped while it ran): it is never run again.
const (
	Pending   = "pending"
	Executing = "executing"
	Succeeded = "done"
	Refused   = "failed"
	Unknown   = "unknown"
	Dismissed = "dismissed"
)

const (
	// TurnTimeout bounds one answer.
	TurnTimeout = 3 * time.Minute
	// turnGrace is how long after it a running row without a live turn still
	// counts as running (saving the answer, a slow clock).
	turnGrace = 20 * time.Second
	// ActionTTL is how long a prepared action can be confirmed.
	ActionTTL = 30 * time.Minute
	// actionStale is when an action still executing has lost its server.
	actionStale = 5 * time.Minute

	MaxText  = 8000
	maxTitle = 80
	// keepFor: a chat nobody touched this long is deleted.
	keepFor = 180 * 24 * time.Hour
	// DailyMessages bounds what one member asks in 24 hours.
	DailyMessages = 300

	// MaxBeside is how many answers a member has running at once in the
	// chats beside customer conversations, one in each chat.
	MaxBeside = 3

	// MaxFiles is how many files one question holds, MaxFileBytes how much
	// the files of all the member's chats take.
	MaxFiles     = 5
	MaxFileBytes = 100 << 20

	listLimit    = 40
	messageLimit = 200
)

var (
	ErrNotFound = errors.New("app chat: not found")
	// ErrBusy: this member's previous question is still being answered.
	ErrBusy = errors.New("app chat: a turn is running")
	// ErrDailyLimit: too many questions in 24 hours.
	ErrDailyLimit = errors.New("app chat: daily limit reached")
	// ErrInvalid: an empty or overlong text.
	ErrInvalid = errors.New("app chat: invalid message")
	// ErrTooManyFiles: one question holds at most MaxFiles.
	ErrTooManyFiles = errors.New("app chat: too many files")
	// ErrFilesFull: the member's chats hold MaxFileBytes of files.
	ErrFilesFull = errors.New("app chat: no room for more files")
	// ErrActionClosed: the action was confirmed, dismissed or has expired.
	ErrActionClosed = errors.New("app chat: action closed")
)

// Step is one tool the answer used, as the member sees it.
type Step struct {
	Tool   string `json:"tool"`
	Status string `json:"status"` // running | done | error | waiting
	MS     int64  `json:"ms,omitempty"`
}

// Owner is the member a row belongs to. Every read and write names one.
type Owner struct{ TenantID, UserID string }

func (o Owner) scope(tx *gorm.DB) *gorm.DB {
	return tx.Where("tenant_id = ? AND user_id = ?", o.TenantID, o.UserID)
}

// Store reads and writes the tables of the chat (Tables).
type Store struct{ DB *gorm.DB }

// Chats lists the member's chats, newest first, whose title or messages hold
// query.
func (s Store) Chats(ctx context.Context, owner Owner, query string, before time.Time) ([]models.AppChat, bool, error) {
	tx := owner.scope(s.DB.WithContext(ctx))
	if !before.IsZero() {
		tx = tx.Where("updated_at < ?", before.UTC())
	}
	if query = strings.TrimSpace(query); query != "" {
		like := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(query) + "%"
		tx = tx.Where("title LIKE ? ESCAPE '!' OR id IN (?)", like,
			owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatMessage{})).Select("chat_id").Where("text LIKE ? ESCAPE '!'", like))
	}
	var chats []models.AppChat
	if err := tx.Order("updated_at DESC, id DESC").Limit(listLimit + 1).Find(&chats).Error; err != nil {
		return nil, false, err
	}
	if len(chats) > listLimit {
		return chats[:listLimit], true, nil
	}
	return chats, false, nil
}

// Chat reads one chat with its newest messages (oldest first) and its actions.
func (s Store) Chat(ctx context.Context, owner Owner, chatID string) (models.AppChat, []models.AppChatMessage, []models.AppChatAction, error) {
	var chat models.AppChat
	if err := found(owner.scope(s.DB.WithContext(ctx)).Where("id = ?", chatID).Take(&chat).Error); err != nil {
		return chat, nil, nil, err
	}
	var messages []models.AppChatMessage
	if err := owner.scope(s.DB.WithContext(ctx)).Where("chat_id = ?", chatID).
		Order("created_at DESC, role DESC").Limit(messageLimit).Find(&messages).Error; err != nil {
		return chat, nil, nil, err
	}
	slices.Reverse(messages)
	now := time.Now()
	for i := range messages {
		messages[i] = Settled(messages[i], now)
	}
	actions, err := s.actions(ctx, owner, chatID)
	return chat, messages, actions, err
}

// Cards are the actions prepared in one answer.
func (s Store) Cards(ctx context.Context, owner Owner, answer models.AppChatMessage) ([]models.AppChatAction, error) {
	all, err := s.actions(ctx, owner, answer.ChatID)
	return slices.DeleteFunc(all, func(action models.AppChatAction) bool { return action.MessageID != answer.ID }), err
}

func (s Store) actions(ctx context.Context, owner Owner, chatID string) ([]models.AppChatAction, error) {
	var actions []models.AppChatAction
	err := owner.scope(s.DB.WithContext(ctx)).Where("chat_id = ?", chatID).Order("created_at, id").Find(&actions).Error
	return actions, err
}

// Settled is message as it stands at now: a running answer past its deadline
// lost its server and will not come.
func Settled(message models.AppChatMessage, now time.Time) models.AppChatMessage {
	if message.Status == Running && now.Sub(message.CreatedAt) > TurnTimeout+turnGrace {
		message.Status, message.Error = Failed, "interrupted"
	}
	return message
}

// Question is what a member sends.
type Question struct {
	ChatID string // "" starts a chat
	// Replaces is a message of theirs to ask again (edited or as it was): it
	// and everything after it are removed first.
	Replaces string
	Text     string
	Page     string
	Mentions []Mention
	// ConversationID starts the chat beside a customer conversation, on its
	// message AnchorMessageID. The caller has checked both.
	ConversationID, AnchorMessageID string
	// SuggestionID starts the chat to do a work suggestion, which the caller
	// has checked too.
	SuggestionID string
	// Files come with the question; Keep names the files of the replaced one
	// that stay with it, nil for all of them.
	Files []models.AppChatFile
	Keep  *[]string
	// Then runs in the transaction that saves the question, when it is set.
	Then func(tx *gorm.DB, chat models.AppChat, answer models.AppChatMessage) error
}

// Mention is an agent the member tagged in a question.
type Mention struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Personal: one of their own assistants, not an agent of the company.
	Personal bool `json:"personal"`
}

// Ask saves the question and the answer to come. One member has one running
// answer at a time, over every chat and every server; beside customer
// conversations, one in each chat and MaxBeside in all.
func (s Store) Ask(ctx context.Context, owner Owner, q Question) (models.AppChat, models.AppChatMessage, models.AppChatMessage, error) {
	var chat models.AppChat
	var question, answer models.AppChatMessage
	text := strings.TrimSpace(q.Text)
	// A question may be its files alone; those it keeps are counted below.
	if text == "" && len(q.Files) == 0 && q.Replaces == "" || utf8.RuneCountInString(text) > MaxText {
		return chat, question, answer, ErrInvalid
	}
	var mentions []byte // NULL, as in most questions
	if len(q.Mentions) > 0 {
		var err error
		if mentions, err = json.Marshal(q.Mentions); err != nil {
			return chat, question, answer, err
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	err := db.TransactionRetryingDeadlock(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		// The membership row orders the member's questions against each other.
		var member models.UserTenant
		if err := found(owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Take(&member).Error); err != nil {
			return err
		}
		if q.ChatID != "" {
			if err := found(owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Where("id = ?", q.ChatID).Take(&chat).Error); err != nil {
				return err
			}
		}
		if err := busy(tx, owner, chat, cmp.Or(chat.ConversationID, q.ConversationID) != "", now); err != nil {
			return err
		}
		var today int64
		if err := owner.scope(tx.Model(&models.AppChatMessage{})).
			Where("role = ? AND created_at > ?", RoleAssistant, now.Add(-24*time.Hour)).Count(&today).Error; err != nil {
			return err
		}
		if today >= DailyMessages {
			return ErrDailyLimit
		}
		if q.ChatID == "" {
			title := TitleOf(text)
			if title == "" {
				title = TitleOf(q.Files[0].Name)
			}
			// Beside a conversation the model reads what a customer wrote, and
			// with a suggestion what colleagues did.
			chat = models.AppChat{ID: uuid.NewString(), TenantID: owner.TenantID, UserID: owner.UserID, Title: title, CreatedAt: now, UpdatedAt: now,
				ConversationID: q.ConversationID, AnchorMessageID: q.AnchorMessageID, SuggestionID: q.SuggestionID, Private: q.ConversationID != "" || q.SuggestionID != ""}
			if err := tx.Create(&chat).Error; err != nil {
				return err
			}
		}
		questionID, answerID, kept := uuid.NewString(), uuid.NewString(), 0
		if q.Replaces != "" {
			var err error
			if kept, err = keepFiles(tx, owner, chat.ID, q.Replaces, questionID, q.Keep); err != nil {
				return err
			}
			if err = cutFrom(tx, owner, chat.ID, q.Replaces, answerID); err != nil {
				return err
			}
		}
		if text == "" && kept+len(q.Files) == 0 {
			return ErrInvalid
		}
		if err := addFiles(tx, owner, chat.ID, questionID, q.Files, kept, now); err != nil {
			return err
		}
		at, err := after(tx, owner, chat.ID, now)
		if err != nil {
			return err
		}
		question = models.AppChatMessage{ID: questionID, TenantID: owner.TenantID, UserID: owner.UserID, ChatID: chat.ID,
			Role: RoleUser, Status: Done, Text: text, Page: clip(q.Page, 200), Mentions: mentions, CreatedAt: at, UpdatedAt: at}
		answer = models.AppChatMessage{ID: answerID, TenantID: owner.TenantID, UserID: owner.UserID, ChatID: chat.ID,
			Role: RoleAssistant, Status: Running, CreatedAt: at.Add(time.Millisecond), UpdatedAt: at}
		if err := tx.Create([]*models.AppChatMessage{&question, &answer}).Error; err != nil {
			return err
		}
		chat.UpdatedAt = now
		if err := tx.Model(&chat).UpdateColumn("updated_at", now).Error; err != nil || q.Then == nil {
			return err
		}
		return q.Then(tx, chat, answer)
	})
	return chat, question, answer, err
}

// busy is ErrBusy when the member has to wait before asking in chat, a new one
// without an ID.
func busy(tx *gorm.DB, owner Owner, chat models.AppChat, beside bool, now time.Time) error {
	var running []struct{ ID, ConversationID string }
	if err := tx.Table("app_chat_messages AS m").Select("c.id, c.conversation_id").
		Joins("LEFT JOIN app_chats c ON c.id = m.chat_id").
		Where("m.tenant_id = ? AND m.user_id = ? AND m.role = ? AND m.status = ? AND m.created_at > ?",
			owner.TenantID, owner.UserID, RoleAssistant, Running, now.Add(-TurnTimeout-turnGrace)).Scan(&running).Error; err != nil {
		return err
	}
	others := 0
	for _, turn := range running {
		if turn.ID == chat.ID {
			return ErrBusy
		}
		if (turn.ConversationID != "") == beside {
			others++
		}
	}
	if beside && others >= MaxBeside || !beside && others > 0 {
		return ErrBusy
	}
	return nil
}

// cutFrom removes a question of the member and what followed it. An action
// already confirmed happened all the same: it moves to the answer that takes
// their place, so the member and the model still see it. So did the works
// reported since: their reports stay. The others go with their messages.
func cutFrom(tx *gorm.DB, owner Owner, chatID, messageID, answerID string) error {
	var from models.AppChatMessage
	if err := found(owner.scope(tx).Where("id = ? AND chat_id = ? AND role = ?", messageID, chatID, RoleUser).Take(&from).Error); err != nil {
		return err
	}
	var ids []string
	if err := owner.scope(tx.Model(&models.AppChatMessage{})).Where("chat_id = ? AND created_at >= ? AND role <> ?", chatID, from.CreatedAt, RoleReport).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if err := owner.scope(tx).Where("message_id IN ? AND status IN ?", ids, []string{Pending, Dismissed}).Delete(&models.AppChatAction{}).Error; err != nil {
		return err
	}
	if err := owner.scope(tx.Model(&models.AppChatAction{})).Where("message_id IN ?", ids).UpdateColumn("message_id", answerID).Error; err != nil {
		return err
	}
	if err := deleteFiles(tx, owner, "message_id IN ?", ids); err != nil {
		return err
	}
	return deleteMessages(tx, "id IN ?", ids)
}

// Message reads one message of the member.
func (s Store) Message(ctx context.Context, owner Owner, id string) (models.AppChatMessage, error) {
	var message models.AppChatMessage
	err := found(owner.scope(s.DB.WithContext(ctx)).Where("id = ?", id).Take(&message).Error)
	return Settled(message, time.Now()), err
}

// Finish records the end of a running answer; false when it already ended
// (the member stopped it).
func (s Store) Finish(ctx context.Context, owner Owner, id, status, text, code string, steps []Step, charts []Chart) (bool, error) {
	encoded, err := json.Marshal(steps)
	if err != nil {
		return false, err
	}
	var drawn any // NULL, as in most answers
	if len(charts) > 0 {
		if drawn, err = json.Marshal(charts); err != nil {
			return false, err
		}
	}
	done := owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatMessage{})).Where("id = ? AND status = ?", id, Running).
		Updates(map[string]any{"status": status, "text": text, "error": code, "steps": encoded, "charts": drawn, "updated_at": time.Now().UTC()})
	return done.RowsAffected == 1, done.Error
}

// History is what the model reads before the question: the chat's last
// messages with the outcome of the actions prepared in them, and its last
// reports, which take no place of theirs.
func (s Store) History(ctx context.Context, owner Owner, chatID string, before time.Time) ([]models.AppChatMessage, []models.AppChatAction, error) {
	last := func(limit int, role string) (messages []models.AppChatMessage, err error) {
		err = owner.scope(s.DB.WithContext(ctx)).Where("chat_id = ? AND created_at < ?", chatID, before).Where(role, RoleReport).
			Order("created_at DESC").Limit(limit).Find(&messages).Error
		return messages, err
	}
	messages, err := last(chatmemory.HistoryMessages, "role <> ?")
	if err != nil {
		return nil, nil, err
	}
	reports, err := last(promptReports, "role = ?")
	if err != nil {
		return nil, nil, err
	}
	messages = append(messages, reports...)
	slices.SortFunc(messages, func(a, b models.AppChatMessage) int { return a.CreatedAt.Compare(b.CreatedAt) })
	actions, err := s.actions(ctx, owner, chatID)
	return messages, actions, err
}

// Rename sets the chat's title.
func (s Store) Rename(ctx context.Context, owner Owner, chatID, title string) error {
	title = clip(strings.Join(strings.Fields(title), " "), maxTitle)
	if title == "" {
		return ErrInvalid
	}
	var chat models.AppChat
	if err := found(owner.scope(s.DB.WithContext(ctx)).Where("id = ?", chatID).Take(&chat).Error); err != nil {
		return err
	}
	// Renaming does not move the chat up the list.
	return s.DB.WithContext(ctx).Model(&chat).UpdateColumn("title", title).Error
}

// Name gives the chat of question a title made from it, in place of was, the
// one it started with. It reports whether it did: a title the member set
// meanwhile stays, also one that differs only by accents or case, which the
// column's collation ignores. Nor does a question they took back name the chat.
func (s Store) Name(ctx context.Context, owner Owner, question models.AppChatMessage, was, title string) (bool, error) {
	conn := s.DB.WithContext(ctx)
	named := owner.scope(conn.Model(&models.AppChat{})).Where("id = ? AND CAST(title AS BINARY) = CAST(? AS BINARY)", question.ChatID, was).
		Where("EXISTS (?)", owner.scope(conn.Model(&models.AppChatMessage{})).Select("1").Where("id = ?", question.ID)).
		UpdateColumn("title", TitleOf(title))
	return named.RowsAffected == 1, named.Error
}

// Delete removes a chat and everything in it. A chat being answered, or with
// an action being carried out, is ErrBusy: what they end with must have a
// place to be written.
func (s Store) Delete(ctx context.Context, owner Owner, chatID string) error {
	now := time.Now().UTC()
	return db.TransactionRetryingDeadlock(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		// In line with Ask and Propose of the same chat.
		var chat models.AppChat
		if err := found(owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Where("id = ?", chatID).Take(&chat).Error); err != nil {
			return err
		}
		var answering, acting int64
		if err := owner.scope(tx.Model(&models.AppChatMessage{})).
			Where("chat_id = ? AND status = ? AND created_at > ?", chatID, Running, now.Add(-TurnTimeout-turnGrace)).Count(&answering).Error; err != nil {
			return err
		}
		if err := owner.scope(tx.Model(&models.AppChatAction{})).
			Where("chat_id = ? AND status = ? AND updated_at > ?", chatID, Executing, now.Add(-actionStale)).Count(&acting).Error; err != nil {
			return err
		}
		if answering+acting > 0 {
			return ErrBusy
		}
		gone := owner.scope(tx).Where("id = ?", chatID).Delete(&models.AppChat{})
		if gone.Error != nil {
			return gone.Error
		}
		if gone.RowsAffected == 0 {
			return ErrNotFound
		}
		return deleteContents(tx, []string{chatID})
	})
}

// deleteMessages deletes the messages a condition names. An answer of the last
// 24 hours leaves an empty row in no chat, so that deleting does not give the
// member more questions a day (DailyMessages); Prune removes it.
func deleteMessages(tx *gorm.DB, where string, args ...any) error {
	if err := tx.Model(&models.AppChatMessage{}).Where(where, args...).Where("role = ? AND created_at > ?", RoleAssistant, time.Now().UTC().Add(-24*time.Hour)).
		UpdateColumns(map[string]any{"chat_id": "", "text": "", "steps": nil, "charts": nil, "error": ""}).Error; err != nil {
		return err
	}
	return tx.Where(where, args...).Where("chat_id <> ''").Delete(&models.AppChatMessage{}).Error
}

func deleteContents(tx *gorm.DB, chatIDs []string) error {
	if err := deleteMessages(tx, "chat_id IN ?", chatIDs); err != nil {
		return err
	}
	for _, model := range []any{&models.AppChatFile{}, &models.AppChatFileReading{}, &models.AppChatTask{}, &models.AppChatAction{}} {
		if err := tx.Where("chat_id IN ?", chatIDs).Delete(model).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteOf removes every chat of a member who leaves the company, in tx.
func DeleteOf(tx *gorm.DB, tenantID, userID string) error {
	owner := Owner{TenantID: tenantID, UserID: userID}
	for _, model := range Tables() {
		if err := owner.scope(tx).Delete(model).Error; err != nil {
			return err
		}
	}
	return nil
}

// Tables are the chat's tables; every row carries its tenant. The files go
// before their readings, as KeepReading writes one only for a file it finds.
func Tables() []any {
	return []any{&models.AppChatFile{}, &models.AppChatFileReading{}, &models.AppChatTask{},
		&models.AppChatAction{}, &models.AppChatMessage{}, &models.AppChat{},
		// In the order Queue and Sent take their rows.
		&models.AppChatTelegram{}, &models.AppChatTelegramItem{}}
}

// Prune deletes a few chats nobody touched for keepFor. It runs with the
// requests of the tenant: there is no worker for it.
func (s Store) Prune(ctx context.Context, tenantID string) error {
	if err := s.DB.WithContext(ctx).Where("chat_id = '' AND tenant_id = ? AND created_at < ?", tenantID, time.Now().UTC().Add(-24*time.Hour)).
		Limit(500).Delete(&models.AppChatMessage{}).Error; err != nil {
		return err
	}
	var ids []string
	if err := s.DB.WithContext(ctx).Model(&models.AppChat{}).Where("tenant_id = ? AND updated_at < ?", tenantID, time.Now().UTC().Add(-keepFor)).
		Limit(50).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return err
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id IN ?", ids).Delete(&models.AppChat{}).Error; err != nil {
			return err
		}
		return deleteContents(tx, ids)
	})
}

// Propose saves an action for the member to confirm, while the answer it
// belongs to is being written.
func (s Store) Propose(ctx context.Context, action *models.AppChatAction) error {
	now := time.Now().UTC().Truncate(time.Millisecond)
	if action.ID == "" {
		action.ID = uuid.NewString()
	}
	if action.ExpiresAt.IsZero() {
		action.ExpiresAt = now.Add(ActionTTL)
	}
	action.Status, action.CreatedAt, action.UpdatedAt = Pending, now, now
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var answer models.AppChatMessage
		if err := found(Owner{TenantID: action.TenantID, UserID: action.UserID}.scope(tx.Clauses(clause.Locking{Strength: "SHARE"})).
			Select("id").Where("id = ? AND chat_id = ? AND status = ?", action.MessageID, action.ChatID, Running).Take(&answer).Error); err != nil {
			return err
		}
		return tx.Create(action).Error
	})
}

// Action reads one action of the member.
func (s Store) Action(ctx context.Context, owner Owner, id string) (models.AppChatAction, error) {
	var action models.AppChatAction
	err := found(owner.scope(s.DB.WithContext(ctx)).Where("id = ?", id).Take(&action).Error)
	return action, err
}

// CarryVersion lets the member's other pending cards about the same work (its
// ref) follow a change the member has just confirmed from version from to to.
func (s Store) CarryVersion(ctx context.Context, owner Owner, ref string, from, to uint64) error {
	return owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatAction{})).
		Where("status = ? AND JSON_UNQUOTE(JSON_EXTRACT(arguments, '$.ref')) = ? AND JSON_EXTRACT(arguments, '$.version') = ?", Pending, ref, from).
		UpdateColumn("arguments", gorm.Expr("JSON_SET(arguments, '$.version', ?)", to)).Error
}

// Claim starts a pending action: exactly one caller gets it, once.
func (s Store) Claim(ctx context.Context, owner Owner, id string) (models.AppChatAction, error) {
	return s.move(ctx, owner, id, Pending, Executing, "", true)
}

// Close records what came of an executing action.
func (s Store) Close(ctx context.Context, owner Owner, id, status, result string) (models.AppChatAction, error) {
	return s.move(ctx, owner, id, Executing, status, result, false)
}

// HandBack returns a claimed action nothing was done for.
func (s Store) HandBack(ctx context.Context, owner Owner, id string) (models.AppChatAction, error) {
	return s.move(ctx, owner, id, Executing, Pending, "", false)
}

// Dismiss closes a pending action without running it.
func (s Store) Dismiss(ctx context.Context, owner Owner, id string) (models.AppChatAction, error) {
	return s.move(ctx, owner, id, Pending, Dismissed, "", false)
}

func (s Store) move(ctx context.Context, owner Owner, id, from, to, result string, unexpired bool) (models.AppChatAction, error) {
	now := time.Now().UTC()
	var moved int64
	// A question asked again moves the actions of the old answer (cutFrom);
	// an outcome must not be lost to a deadlock with it.
	if err := db.TransactionRetryingDeadlock(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		row := owner.scope(tx.Model(&models.AppChatAction{})).Where("id = ? AND status = ?", id, from)
		if unexpired {
			row = row.Where("expires_at > ?", now)
		}
		row = row.Updates(map[string]any{"status": to, "result": clip(result, 4000), "updated_at": now})
		moved = row.RowsAffected
		return row.Error
	}); err != nil {
		return models.AppChatAction{}, err
	}
	action, err := s.Action(ctx, owner, id)
	if err == nil && moved != 1 {
		err = ErrActionClosed
	}
	return action, err
}

// ActionStatus is the action's state at now as the member sees it: a pending
// one past its time is "expired", one whose server stopped is Unknown.
func ActionStatus(action models.AppChatAction, now time.Time) string {
	switch {
	case action.Status == Pending && !action.ExpiresAt.After(now):
		return "expired"
	case action.Status == Executing && now.Sub(action.UpdatedAt) > actionStale:
		return Unknown
	}
	return action.Status
}

// TitleOf names a chat after its first question, until a model names it.
func TitleOf(text string) string {
	return clip(strings.Join(strings.Fields(text), " "), maxTitle)
}

func clip(text string, runes int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= runes {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:runes-1])) + "…"
}

func found(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
