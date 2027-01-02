package worksuggest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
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

// Group is the internal group a suggestion is from.
type Group struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Channel     string `json:"channel"`
	ChannelType string `json:"channel_type"`
}

// Evidence is one thing a suggestion rests on: a message in its own words, or
// what the AI saw on a page, in the AI's.
type Evidence struct {
	// MessageID, From, At, Text and Files are of a message. Group is the internal
	// group it is from, Customer says that a customer wrote it, or what the page
	// tells.
	MessageID   string     `json:"message_id,omitempty"`
	From        string     `json:"from,omitempty"`
	At          *time.Time `json:"at,omitempty"`
	Text        string     `json:"text,omitempty"`
	Files       []string   `json:"files,omitempty"`
	Customer    bool       `json:"customer,omitempty"`
	Group       string     `json:"group,omitempty"`
	Channel     string     `json:"channel,omitempty"`
	ChannelType string     `json:"channel_type,omitempty"`
	// Title is the page, Saw what the AI saw there.
	Title string `json:"title,omitempty"`
	Saw   string `json:"saw,omitempty"`
	// Page is where to look at it, after the company in the address.
	Page string `json:"page,omitempty"`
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
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Reason string     `json:"reason"`
	Todo   string     `json:"todo"`
	Tool   string     `json:"tool"`
	At     *time.Time `json:"at"`
	Past   bool       `json:"past"`
	Unsure bool       `json:"unsure"`
	// Group and ConversationID are those of the first message it rests on, Group
	// only of an internal one.
	Group          Group      `json:"group"`
	ConversationID string     `json:"conversation_id"`
	Evidence       []Evidence `json:"evidence"`
	// Sources are the pages and groups it is from, each once.
	Sources []string `json:"sources"`
	// Shared: every manager has it, or everybody in its group.
	Shared   bool      `json:"shared"`
	SameWork *SameWork `json:"same_work"`
	// TakenBy had the app prepare it lately. They may not have confirmed it.
	TakenBy   string `json:"taken_by,omitempty"`
	TakenByMe bool   `json:"taken_by_me,omitempty"`
	// Mark is the person's own word, DoneBy who closed it for everyone; Done
	// without a name is what the AI saw.
	Mark      string    `json:"mark,omitempty"`
	Done      bool      `json:"done"`
	DoneBy    string    `json:"done_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	SeenAt    time.Time `json:"seen_at"`
}

// List are the suggestions v may see in state, the next to do first. id narrows
// it to one.
//
// What the AI wrote for the managers is for whoever is one now. What it wrote
// for a member is for them alone, while they may still read all it read by. One
// from when it read a single group at a time is for everybody in that group who
// may read messages.
func List(ctx context.Context, v Viewer, state, id string) ([]View, error) {
	conn, now := db.DB.WithContext(ctx), time.Now()
	var member models.UserTenant
	err := conn.Select("role", "permissions").Where("tenant_id = ? AND user_id = ?", v.TenantID, v.UserID).Take(&member).Error
	if errors.Is(err, gorm.ErrRecordNotFound) { // no longer of the company
		return []View{}, nil
	}
	if err != nil {
		return nil, err
	}
	chats, err := casework.InternalGroupChatsOf(ctx, v.TenantID, v.UserID)
	if errors.Is(err, casework.ErrManagedForbidden) {
		return []View{}, nil
	}
	if err != nil {
		return nil, err
	}
	person := Person{v.TenantID, v.UserID, member.Role, member.Permissions}
	groups := slices.Sorted(maps.Keys(chats))
	theirs := conn.Where("audience = ?", v.UserID)
	if isManager(member.Role) {
		theirs = theirs.Or("audience = ?", Managers)
	}
	if person.May(models.PermMessages, "r") && len(groups) > 0 {
		theirs = theirs.Or("audience = '' AND group_id IN ?", groups)
	}
	mine := conn.Model(&models.WorkSuggestionMark{}).Select("suggestion_id").Where("tenant_id = ? AND user_id = ?", v.TenantID, v.UserID)
	query := conn.Where("tenant_id = ? AND seen_at > ?", v.TenantID, now.AddDate(0, 0, -pastDays)).Where(theirs)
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
	if err := query.Order(order).Limit(listed).Find(&rows).Error; err != nil {
		return nil, err
	}
	rights := person.rights()
	rows = slices.DeleteFunc(rows, func(row models.WorkSuggestion) bool {
		return !covers(groups, list(row.GroupIDs)) || row.Audience == v.UserID && !covers(rights, list(row.Rights))
	})
	if len(rows) == 0 {
		return []View{}, nil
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
	because, messages, talks := make([][]Because, len(rows)), []string{}, []string{}
	for i, row := range rows {
		ids, works, people = append(ids, row.ID), append(works, row.WorkID), append(people, row.TakenBy, row.DoneBy)
		_ = json.Unmarshal(row.Evidence, &because[i])
		because[i] = because[i][max(0, len(because[i])-shownEvidence):]
		for j := range because[i] {
			if b := &because[i][j]; b.MessageID != "" {
				if row.Audience == "" {
					b.ConversationID, b.GroupID = row.ConversationID, row.GroupID
				}
				messages = append(messages, b.MessageID)
			} else if b.ConversationID != "" {
				talks = append(talks, b.ConversationID)
			}
		}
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
	held, open, err := messagesOf(conn, v.TenantID, without(messages), without(talks))
	if err != nil {
		return nil, err
	}
	others, err := takenElsewhere(conn, v.TenantID, now)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows))
	for i, row := range rows {
		view := View{ID: row.ID, Title: row.Title, Reason: row.Reason, Todo: row.Todo, Tool: row.Tool, At: row.At, Past: row.At != nil && row.At.Before(now), Unsure: row.Unsure,
			Evidence: []Evidence{}, Sources: []string{}, Shared: row.Audience != v.UserID, Mark: said[row.ID], Done: row.DoneAt != nil, DoneBy: names[row.DoneBy],
			CreatedAt: row.CreatedAt, SeenAt: row.SeenAt}
		for _, b := range because[i] {
			e, ok := b.shown(held, open, chats)
			if !ok {
				continue
			}
			view.Evidence, view.Sources = append(view.Evidence, e), append(view.Sources, cmp.Or(e.Group, e.Title, e.From))
			if view.ConversationID == "" && e.MessageID != "" {
				view.ConversationID = b.ConversationID
				if chat, ok := chats[b.GroupID]; ok {
					view.Group = Group{ID: b.GroupID, Name: chat.Group.Name, Channel: chat.Channel.Name, ChannelType: chat.Channel.ChannelType}
				}
			}
		}
		if len(view.Evidence) == 0 { // what it rests on is gone, or not for an AI to read any more
			continue
		}
		view.Sources = without(view.Sources)
		if takenNow(row, now) {
			view.TakenBy, view.TakenByMe = names[row.TakenBy], row.TakenBy == v.UserID
		} else if name := others.of(row, because[i]); name != "" {
			view.TakenBy = name
		}
		if slices.Contains(standing, row.ID) {
			work := seen[row.WorkID]
			view.SameWork = &SameWork{ID: work.ID, Title: work.Title, Status: work.Status}
		}
		out = append(out, view)
	}
	return out, nil
}

// takenRow is a suggestion somebody had the app prepare lately.
type takenRow struct {
	ID, Audience, Tool, Name string
	Evidence                 []byte
}

type takenRows []takenRow

// takenElsewhere are those, for everyone the AI looks for: two who were
// suggested the same thing have a row each.
func takenElsewhere(conn *gorm.DB, tenantID string, now time.Time) (takenRows, error) {
	var rows takenRows
	err := conn.Table("work_suggestions s").Select("s.id, s.audience, s.tool, s.evidence, u.name").Joins("JOIN users u ON u.id = s.taken_by").
		Where("s.tenant_id = ? AND s.taken_at > ?", tenantID, now.Add(-takenFor)).Order("s.taken_at DESC").Limit(listed).Scan(&rows).Error
	return rows, err
}

// of names who is at the same thing in the list of another: what does it is the
// same, and so is a message it rests on.
func (t takenRows) of(row models.WorkSuggestion, because []Because) string {
	for _, other := range t {
		if other.ID == row.ID || other.Audience == row.Audience || other.Tool != row.Tool {
			continue
		}
		var on []Because
		_ = json.Unmarshal(other.Evidence, &on)
		if slices.ContainsFunc(because, func(b Because) bool { return b.MessageID != "" && slices.ContainsFunc(on, b.same) }) {
			return other.Name
		}
	}
	return ""
}

// heldMessage is a message with its chat.
type heldMessage struct {
	models.Message
	chat models.Conversation
	// open: an AI that looks through the app may still read the chat.
	open bool
}

// messagesOf reads messages with their chats, and which of the chats with IDs
// talks an AI that looks through the app may still read.
func messagesOf(conn *gorm.DB, tenantID string, ids, talks []string) (held map[string]heldMessage, open map[string]bool, err error) {
	held, open = map[string]heldMessage{}, map[string]bool{}
	if len(ids)+len(talks) == 0 {
		return held, open, nil
	}
	var found []models.Message
	if err := conn.Select("id", "conversation_id", "sender_type", "sender_name", "content", "content_type", "attachments", "sent_at").
		Where("tenant_id = ? AND id IN ?", tenantID, append([]string{""}, ids...)).Find(&found).Error; err != nil {
		return held, open, err
	}
	in := slices.Clone(talks)
	for _, m := range found {
		in = append(in, m.ConversationID)
	}
	var chats []models.Conversation
	if err := conn.Preload("Channel").Where("tenant_id = ? AND id IN ?", tenantID, append([]string{""}, without(in)...)).Find(&chats).Error; err != nil {
		return held, open, err
	}
	reach, err := db.LoadReach(conn, tenantID)
	if err != nil {
		return held, open, err
	}
	for _, chat := range chats {
		open[chat.ID] = reach.Open(chat)
	}
	for _, m := range found {
		if at := slices.IndexFunc(chats, func(c models.Conversation) bool { return c.ID == m.ConversationID }); at >= 0 {
			held[m.ID] = heldMessage{m, chats[at], open[chats[at].ID]}
		}
	}
	return held, open, nil
}

// shown is what people see of it, false when there is nothing to see any more.
// A message of an internal group counts for who is in that group, one of any
// other chat while that is one with customers.
func (b Because) shown(held map[string]heldMessage, open map[string]bool, chats map[string]casework.InternalGroupChat) (Evidence, bool) {
	if b.MessageID == "" {
		page := b.Page
		if b.ConversationID != "" {
			if !open[b.ConversationID] {
				return Evidence{}, false
			}
			page = chatPage(b.ConversationID)
		}
		return Evidence{Title: b.Title, Saw: b.Saw, Page: page, Customer: b.Customer}, b.Title != ""
	}
	m, ok := held[b.MessageID]
	chat, in := chats[b.GroupID]
	if !ok || m.ConversationID != b.ConversationID || b.GroupID != "" && !in || b.GroupID == "" && !m.open {
		return Evidence{}, false
	}
	e := Evidence{MessageID: m.ID, From: m.SenderName, At: &m.SentAt, Text: clip(engine.RedactPersonalZaloSecrets(Words(m.Message)), evidenceRunes), Files: fileNames(m.Message),
		Group: chat.Group.Name, Channel: m.chat.Channel.Name, ChannelType: m.chat.Channel.ChannelType, Title: b.Title, Saw: b.Saw, Page: chatPage(m.ConversationID)}
	// What was seen there can be a customer's words also where staff wrote.
	e.Customer = b.Customer || b.GroupID == "" && m.SenderType == "customer"
	return e, true
}

func chatPage(conversationID string) string {
	return "messages?conv=" + url.QueryEscape(conversationID)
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

// Looks are how the looks stand, by audience.
func Looks(ctx context.Context, tenantID string) ([]models.WorkSuggestionLook, error) {
	var rows []models.WorkSuggestionLook
	err := db.DB.WithContext(ctx).Select("audience", "pages", "problem", "looked_at").Where("tenant_id = ?", tenantID).Order("audience").Find(&rows).Error
	return rows, err
}

// Spent is what the looks of today cost so far, in USD.
func Spent(ctx context.Context, tenantID string) (float64, error) {
	return spentToday(ctx, db.DB, tenantID, time.Now(), zoneOf(tenantID))
}

// Chosen are the groups the company lets the AI read.
func Chosen(ctx context.Context, tenantID string) ([]models.WorkSuggestionGroup, error) {
	var rows []models.WorkSuggestionGroup
	err := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("group_id").Find(&rows).Error
	return rows, err
}

// Choose makes groupIDs the ones it may read. One that was chosen before keeps
// its place; one that is left out loses what the AI suggested and wrote down
// from it.
func Choose(tx *gorm.DB, tenantID string, groupIDs []string) error {
	groupIDs = without(groupIDs)
	// The groups first: a round that is being saved holds them, so what it wrote
	// is there to delete by then.
	gone := tx.Where("tenant_id = ?", tenantID)
	if len(groupIDs) > 0 {
		gone = gone.Where("group_id NOT IN ?", groupIDs)
	}
	if err := gone.Delete(&models.WorkSuggestionGroup{}).Error; err != nil {
		return err
	}
	var rows []models.WorkSuggestion
	if err := tx.Select("id", "group_id", "group_ids").Where("tenant_id = ? AND (group_id <> '' OR group_ids IS NOT NULL)", tenantID).Find(&rows).Error; err != nil {
		return err
	}
	ids := []string{""}
	for _, row := range rows {
		if !covers(groupIDs, without(append(list(row.GroupIDs), row.GroupID))) {
			ids = append(ids, row.ID)
		}
	}
	if err := tx.Where("tenant_id = ? AND suggestion_id IN ?", tenantID, ids).Delete(&models.WorkSuggestionMark{}).Error; err != nil {
		return err
	}
	if err := tx.Where("tenant_id = ? AND id IN ?", tenantID, ids).Delete(&models.WorkSuggestion{}).Error; err != nil {
		return err
	}
	var looks []models.WorkSuggestionLook
	if err := tx.Where("tenant_id = ?", tenantID).Find(&looks).Error; err != nil {
		return err
	}
	for _, l := range looks {
		var notes []note
		_ = json.Unmarshal(l.Notes, &notes)
		kept := slices.DeleteFunc(slices.Clone(notes), func(n note) bool { return !covers(groupIDs, n.Groups) })
		if len(kept) == len(notes) {
			continue
		}
		if err := tx.Model(&models.WorkSuggestionLook{}).Where("tenant_id = ? AND audience = ?", tenantID, l.Audience).Update("notes", stored(kept, len(kept) == 0)).Error; err != nil {
			return err
		}
	}
	if len(groupIDs) == 0 {
		return nil
	}
	chosen, now := make([]models.WorkSuggestionGroup, len(groupIDs)), time.Now()
	for i, id := range groupIDs {
		chosen[i] = models.WorkSuggestionGroup{TenantID: tenantID, GroupID: id, Notes: []byte("[]"), CreatedAt: now}
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&chosen).Error
}

// Models are the tables of this package, for a company that is deleted.
func Models() []any {
	return []any{&models.WorkSuggestionMark{}, &models.WorkSuggestion{}, &models.WorkSuggestionGroup{}, &models.WorkSuggestionReader{}, &models.WorkSuggestionLook{}}
}
