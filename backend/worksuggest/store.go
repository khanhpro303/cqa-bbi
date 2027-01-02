package worksuggest

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// What a person says of a suggestion.
const (
	MarkDone      = "done" // it is taken care of: closed for everyone
	MarkNotNeeded = "not_needed"
	MarkWrong     = "wrong"
	MarkOpen      = "open" // takes the word back
)

// Marks are the ones a suggestion can be given.
var Marks = []string{MarkDone, MarkNotNeeded, MarkWrong, MarkOpen}

// What a list can be narrowed to.
const (
	StateOpen   = "open"
	StateClosed = "closed"
)

const (
	listed        = 200
	shownEvidence = 6
	evidenceRunes = 600
	// takenFor is how long others read that somebody has the app do it: a card
	// that was never confirmed keeps nobody from it.
	takenFor = 24 * time.Hour

	// workStands holds for a suggestion whose internal work (WorkID) is there
	// and was not called off.
	workStands = "EXISTS (SELECT 1 FROM customer_cases w WHERE w.tenant_id = work_suggestions.tenant_id AND w.id = work_suggestions.work_id AND w.status <> 'cancelled')"
)

func takenNow(row models.WorkSuggestion, now time.Time) bool {
	return row.TakenAt != nil && row.TakenAt.After(now.Add(-takenFor))
}

// ErrNotFound: no such suggestion, or not one the person may see.
var ErrNotFound = errors.New("work suggestion not found")

// ErrMark is a word that none of Marks is.
var ErrMark = errors.New("unknown mark")

// Viewer is a person of a company. What they may do on the page is asked
// before; what they may see of it is asked here.
type Viewer struct{ TenantID, UserID string }

// Group is where a suggestion is from.
type Group struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Channel     string `json:"channel"`
	ChannelType string `json:"channel_type"`
}

// Evidence is a message a suggestion rests on, in its own words.
type Evidence struct {
	MessageID string    `json:"message_id"`
	From      string    `json:"from"`
	At        time.Time `json:"at"`
	Text      string    `json:"text"`
	Files     []string  `json:"files,omitempty"`
}

// SameWork is internal work that looks like the suggestion. Who may not see it
// is only told that there is some.
type SameWork struct {
	ID     string `json:"id,omitempty"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
}

// View is a suggestion as one person sees it.
type View struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Reason         string     `json:"reason"`
	Todo           string     `json:"todo"`
	Tool           string     `json:"tool"`
	At             *time.Time `json:"at"`
	Past           bool       `json:"past"`
	Unsure         bool       `json:"unsure"`
	Group          Group      `json:"group"`
	ConversationID string     `json:"conversation_id"`
	Evidence       []Evidence `json:"evidence"`
	SameWork       *SameWork  `json:"same_work"`
	// TakenBy had the app prepare it lately. They may not have confirmed it.
	TakenBy   string `json:"taken_by,omitempty"`
	TakenByMe bool   `json:"taken_by_me,omitempty"`
	// Mark is the person's own word, DoneBy who closed it for everyone; Done
	// without a name is what the AI read in the group.
	Mark      string    `json:"mark,omitempty"`
	Done      bool      `json:"done"`
	DoneBy    string    `json:"done_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	SeenAt    time.Time `json:"seen_at"`
}

// List are the suggestions v may see in state, the next to do first. id narrows
// it to one.
func List(ctx context.Context, v Viewer, state, id string) ([]View, error) {
	chats, err := casework.InternalGroupChatsOf(ctx, v.TenantID, v.UserID)
	if errors.Is(err, casework.ErrManagedForbidden) { // no longer of the company
		return []View{}, nil
	}
	if err != nil || len(chats) == 0 {
		return []View{}, err
	}
	conn, now := db.DB.WithContext(ctx), time.Now()
	groups := make([]string, 0, len(chats))
	for group := range chats {
		groups = append(groups, group)
	}
	mine := conn.Model(&models.WorkSuggestionMark{}).Select("suggestion_id").Where("tenant_id = ? AND user_id = ?", v.TenantID, v.UserID)
	query := conn.Where("tenant_id = ? AND group_id IN ? AND seen_at > ?", v.TenantID, groups, now.AddDate(0, 0, -pastDays))
	order := workStands + ", unsure, at IS NULL, at, seen_at DESC, rank_no, id"
	switch {
	case id != "":
		query = query.Where("id = ?", id)
	case state == StateClosed:
		query, order = query.Where("done_at IS NOT NULL OR id IN (?)", mine), "seen_at DESC, rank_no, id"
	default:
		query = query.Where("done_at IS NULL AND id NOT IN (?)", mine)
	}
	var rows []models.WorkSuggestion
	if err := query.Order(order).Limit(listed).Find(&rows).Error; err != nil || len(rows) == 0 {
		return []View{}, err
	}
	return views(ctx, v, chats, rows, now)
}

// One is a suggestion v may see, whatever became of it.
func One(ctx context.Context, v Viewer, id string) (View, error) {
	if id == "" {
		return View{}, ErrNotFound
	}
	list, err := List(ctx, v, "", id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return View{}, err
	}
	return list[0], nil
}

func views(ctx context.Context, v Viewer, chats map[string]casework.InternalGroupChat, rows []models.WorkSuggestion, now time.Time) ([]View, error) {
	conn := db.DB.WithContext(ctx)
	ids, works, people := []string{}, []string{}, []string{}
	shown, messages := make([][]string, len(rows)), []string{}
	for i, row := range rows {
		ids, works, people = append(ids, row.ID), append(works, row.WorkID), append(people, row.TakenBy, row.DoneBy)
		var all []string
		_ = json.Unmarshal(row.Evidence, &all)
		shown[i] = all[max(0, len(all)-shownEvidence):]
		messages = append(messages, shown[i]...)
	}
	seen, err := casework.SeenWorks(ctx, v.TenantID, v.UserID, without(works))
	if err != nil {
		return nil, err
	}
	var standing []string
	if err := conn.Model(&models.WorkSuggestion{}).Where("id IN ? AND "+workStands, ids).Pluck("id", &standing).Error; err != nil {
		return nil, err
	}
	var marks []models.WorkSuggestionMark
	if err := conn.Where("user_id = ? AND suggestion_id IN ?", v.UserID, ids).Find(&marks).Error; err != nil {
		return nil, err
	}
	said := map[string]string{}
	for _, mark := range marks {
		said[mark.SuggestionID] = mark.Mark
	}
	var users []models.User
	if err := conn.Select("id", "name").Where("id IN ?", without(people)).Find(&users).Error; err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, user := range users {
		names[user.ID] = user.Name
	}
	var found []models.Message
	if err := conn.Select("id", "conversation_id", "sender_name", "content", "content_type", "attachments", "sent_at").
		Where("tenant_id = ? AND id IN ?", v.TenantID, without(messages)).Find(&found).Error; err != nil {
		return nil, err
	}
	held := make(map[string]models.Message, len(found))
	for _, m := range found {
		held[m.ID] = m
	}
	out := make([]View, 0, len(rows))
	for i, row := range rows {
		chat := chats[row.GroupID]
		view := View{ID: row.ID, Title: row.Title, Reason: row.Reason, Todo: row.Todo, Tool: row.Tool, At: row.At, Past: row.At != nil && row.At.Before(now), Unsure: row.Unsure,
			Group:          Group{ID: row.GroupID, Name: chat.Group.Name, Channel: chat.Channel.Name, ChannelType: chat.Channel.ChannelType},
			ConversationID: row.ConversationID, Evidence: []Evidence{}, Mark: said[row.ID], Done: row.DoneAt != nil, DoneBy: names[row.DoneBy],
			CreatedAt: row.CreatedAt, SeenAt: row.SeenAt}
		for _, id := range shown[i] {
			if m, ok := held[id]; ok && m.ConversationID == row.ConversationID {
				view.Evidence = append(view.Evidence, Evidence{MessageID: m.ID, From: m.SenderName, At: m.SentAt,
					Text: clip(engine.RedactPersonalZaloSecrets(Words(m)), evidenceRunes), Files: fileNames(m)})
			}
		}
		if len(view.Evidence) == 0 { // its messages are gone, and with them what it rests on
			continue
		}
		if takenNow(row, now) {
			view.TakenBy, view.TakenByMe = names[row.TakenBy], row.TakenBy == v.UserID
		}
		if slices.Contains(standing, row.ID) {
			work := seen[row.WorkID]
			view.SameWork = &SameWork{ID: work.ID, Title: work.Title, Status: work.Status}
		}
		out = append(out, view)
	}
	return out, nil
}

// Mark records v's word on a suggestion they may see.
func Mark(ctx context.Context, v Viewer, id, mark string) (View, error) {
	if !slices.Contains(Marks, mark) {
		return View{}, ErrMark
	}
	if _, err := One(ctx, v, id); err != nil {
		return View{}, err
	}
	now := time.Now()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if mark == MarkOpen {
			// Who had only put it aside takes that back, and no more: others may
			// have closed it meanwhile.
			aside := tx.Where("suggestion_id = ? AND user_id = ? AND mark <> ?", id, v.UserID, MarkDone).Delete(&models.WorkSuggestionMark{})
			if aside.Error != nil || aside.RowsAffected > 0 {
				return aside.Error
			}
			if err := tx.Where("suggestion_id = ? AND mark = ?", id, MarkDone).Delete(&models.WorkSuggestionMark{}).Error; err != nil {
				return err
			}
			return tx.Model(&models.WorkSuggestion{}).Where("id = ?", id).Updates(map[string]any{"done_at": nil, "done_by": ""}).Error
		}
		if mark == MarkDone {
			if err := tx.Model(&models.WorkSuggestion{}).Where("id = ?", id).Updates(map[string]any{"done_at": now, "done_by": v.UserID}).Error; err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{"mark": mark, "created_at": now})}).
			Create(&models.WorkSuggestionMark{SuggestionID: id, UserID: v.UserID, TenantID: v.TenantID, Mark: mark, CreatedAt: now}).Error
	})
	if err != nil {
		return View{}, err
	}
	return One(ctx, v, id)
}

// Take notes that v has the app do the suggestion, in tx that saves their
// question. Others see who is at it, and can still take it themselves.
func Take(tx *gorm.DB, v Viewer, id string) error {
	return tx.Model(&models.WorkSuggestion{}).Where("tenant_id = ? AND id = ?", v.TenantID, id).
		Updates(map[string]any{"taken_by": v.UserID, "taken_at": time.Now()}).Error
}

// Did closes the suggestion a chat is about once the tool it asked for ran.
func Did(ctx context.Context, v Viewer, id, tool string) error {
	return db.DB.WithContext(ctx).Model(&models.WorkSuggestion{}).Where("tenant_id = ? AND id = ? AND tool = ? AND done_at IS NULL", v.TenantID, id, tool).
		Updates(map[string]any{"done_at": time.Now(), "done_by": v.UserID}).Error
}

// DoneByOther reports whether someone else closed the suggestion that tool was
// to do: a card that was prepared before would do it twice.
func DoneByOther(ctx context.Context, v Viewer, id, tool string) (bool, error) {
	var done int64
	err := db.DB.WithContext(ctx).Model(&models.WorkSuggestion{}).
		Where("tenant_id = ? AND id = ? AND tool = ? AND done_at IS NOT NULL AND done_by NOT IN ?", v.TenantID, id, tool, []string{"", v.UserID}).Count(&done).Error
	return done > 0, err
}

// Written is what the AI wrote of a suggestion, for a check of what is quoted
// from it. It does not ask who may see them.
func Written(ctx context.Context, tenantID, id string) ([]string, error) {
	var row models.WorkSuggestion
	err := db.DB.WithContext(ctx).Select("title", "todo", "reason").Where("tenant_id = ? AND id = ?", tenantID, id).Take(&row).Error
	return []string{row.Title, row.Todo, row.Reason}, err
}

// Chosen are the groups the company lets the AI read.
func Chosen(ctx context.Context, tenantID string) ([]models.WorkSuggestionGroup, error) {
	var rows []models.WorkSuggestionGroup
	err := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("group_id").Find(&rows).Error
	return rows, err
}

// Choose makes groupIDs the ones it may read. One that was chosen before keeps
// its place; one that is left out loses its suggestions and notes.
func Choose(tx *gorm.DB, tenantID string, groupIDs []string) error {
	groupIDs = without(groupIDs)
	gone := func(tx *gorm.DB) *gorm.DB {
		if tx = tx.Where("tenant_id = ?", tenantID); len(groupIDs) > 0 {
			tx = tx.Where("group_id NOT IN ?", groupIDs)
		}
		return tx
	}
	// The groups first: a reading that is being saved holds its group, so what
	// it wrote is there to delete by then.
	if err := gone(tx).Delete(&models.WorkSuggestionGroup{}).Error; err != nil {
		return err
	}
	if err := tx.Where("tenant_id = ? AND suggestion_id IN (?)", tenantID, gone(tx.Session(&gorm.Session{NewDB: true}).Model(&models.WorkSuggestion{}).Select("id"))).
		Delete(&models.WorkSuggestionMark{}).Error; err != nil {
		return err
	}
	if err := gone(tx).Delete(&models.WorkSuggestion{}).Error; err != nil {
		return err
	}
	if len(groupIDs) == 0 {
		return nil
	}
	rows, now := make([]models.WorkSuggestionGroup, len(groupIDs)), time.Now()
	for i, id := range groupIDs {
		rows[i] = models.WorkSuggestionGroup{TenantID: tenantID, GroupID: id, Notes: []byte("[]"), CreatedAt: now}
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// Models are the tables of this package, for a company that is deleted.
func Models() []any {
	return []any{&models.WorkSuggestionMark{}, &models.WorkSuggestion{}, &models.WorkSuggestionGroup{}, &models.WorkSuggestionReader{}}
}
