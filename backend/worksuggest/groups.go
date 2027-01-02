package worksuggest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const (
	// A round takes messages of the groups until one of these is full; the next
	// goes on from there.
	readMessages = 150
	readRunes    = 24_000
	// messageRunes keeps the whole object of a Zalo card, where the time and
	// the repeating of a reminder stand last.
	messageRunes = 3000
	// firstDays is how far back the first reading goes, and the oldest message
	// any reading takes: a channel that is connected again brings years.
	firstDays = 7
	// settle leaves messages alone that are still being written to the database.
	settle = time.Minute
)

// line is a message as the AI reads it.
type line struct {
	ID      string   `json:"id"`
	At      string   `json:"at"`
	From    string   `json:"from"`
	Text    string   `json:"text,omitempty"`
	Files   []string `json:"files,omitempty"`
	HasWork bool     `json:"has_work,omitempty"`
}

// place is how far a group was read: its last message read, by when that
// reached the app.
type place struct {
	To *time.Time `json:"to"`
	ID string     `json:"id"`
}

// reading is what a round is given of one group.
type reading struct {
	group          models.CRMGroup
	conversationID string
	lines          []line
	// last is the last message it takes in, of which some say nothing.
	last models.Message
}

// Words is what people read of a message. A Zalo card is an object of which
// its title and what stands below are for them: a reminder has what it is
// about in the first and its time in the second.
func Words(m models.Message) string {
	text := strings.TrimSpace(m.Content)
	if !strings.HasPrefix(text, "{") || m.ContentType == "text" {
		return text
	}
	if !slices.Contains([]string{"image", "file", "video"}, m.ContentType) {
		if words := zaloimage.Words(text); len(words) > 0 {
			return strings.Join(words, "\n")
		}
	}
	if text = zaloimage.Caption(text); strings.HasPrefix(text, "{") {
		return ""
	}
	return text
}

// fileNames are the files of a message.
func fileNames(m models.Message) []string {
	var stored []struct{ Type, Name string }
	_ = json.Unmarshal([]byte(m.Attachments), &stored)
	names := []string{}
	for _, file := range stored {
		if name := clip(file.Name, 160); name != "" {
			names = append(names, name)
		} else if file.Type != "" {
			names = append(names, file.Type)
		}
	}
	return names
}

// read is a message for the AI: a card stays the object Zalo sent, for what it
// says beyond the words people see. ok is false when there is nothing in it.
func read(m models.Message, id string, zone *time.Location) (l line, ok bool) {
	text := strings.TrimSpace(m.Content)
	if slices.Contains([]string{"image", "file", "video"}, m.ContentType) {
		text = Words(m)
	}
	l = line{ID: id, At: m.SentAt.In(zone).Format(whenLayout), From: clip(m.SenderName, 80),
		Text: clip(engine.RedactPersonalZaloSecrets(text), messageRunes), Files: fileNames(m)}
	if l.Text == "" && len(l.Files) == 0 && m.ContentType != "text" && m.ContentType != "" {
		l.Files = []string{m.ContentType}
	}
	return l, l.Text != "" || len(l.Files) > 0
}

// unread lists the next messages of the group's chat in the order they reached
// the app. Their own time does not say: a phone that was off sends late.
func unread(ctx context.Context, conn *gorm.DB, conversationID string, from place, now time.Time) ([]models.Message, error) {
	query := conn.WithContext(ctx).Where("conversation_id = ? AND sent_at > ? AND created_at <= ?", conversationID, now.AddDate(0, 0, -firstDays), now.Add(-settle))
	if from.To != nil {
		query = query.Where("created_at > ? OR (created_at = ? AND id > ?)", *from.To, *from.To, from.ID)
	}
	var messages []models.Message
	err := query.Order("created_at, id").Limit(readMessages).Find(&messages).Error
	return messages, err
}

// hasStranger reports whether someone who is not of the company wrote one of
// them. What the channel's own account wrote is the company's.
func hasStranger(zalos db.CompanyZalos, channelID string, messages []models.Message) bool {
	return slices.ContainsFunc(messages, func(m models.Message) bool {
		return m.SenderType != "agent" && m.SenderType != "system" && !zalos.Has(channelID, db.MessageSender(m))
	})
}

// linked tells which of the messages are on record as internal work already.
func linked(ctx context.Context, conn *gorm.DB, tenantID string, chat casework.InternalGroupChat, messages []models.Message) (map[string]bool, error) {
	ids := make([]string, len(messages))
	for i, m := range messages {
		ids[i] = m.ExternalMessageID
	}
	var links []string
	err := conn.WithContext(ctx).Model(&models.InternalWorkMessageLink{}).
		Where("tenant_id = ? AND channel_id = ? AND thread_type = 'group' AND thread_id = ? AND message_id IN ?", tenantID, chat.Channel.ID, chat.ThreadID(), ids).
		Pluck("message_id", &links).Error
	out := make(map[string]bool, len(links))
	for _, id := range links {
		out[id] = true
	}
	return out, err
}

// groupReader brings the new messages of the groups that a look may read.
type groupReader struct {
	tenantID string
	now      time.Time
	zone     *time.Location
	zalos    db.CompanyZalos
	// codes counts the messages of a round over all its groups.
	codes int
	lines map[string]Because
	runes int
}

// open finds the chat of a group; problem says why it cannot be read.
func (g *groupReader) open(ctx context.Context, groupID string) (chat casework.InternalGroupChat, conversationID, problem string, err error) {
	chat, problem, err = casework.CheckInternalGroup(ctx, g.tenantID, groupID)
	if err != nil || problem != "" {
		return chat, "", problem, err
	}
	var found []string
	err = db.DB.WithContext(ctx).Model(&models.Conversation{}).Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?", g.tenantID, chat.Channel.ID, chat.ExternalConversationID()).
		Limit(1).Pluck("id", &found).Error
	if err != nil {
		return chat, "", "", err
	}
	if len(found) == 0 {
		return chat, "", ProblemNoChat, nil
	}
	return chat, found[0], "", nil
}

// next takes the next messages of a group into the round. left reports that
// there are more.
func (g *groupReader) next(ctx context.Context, groupID string, from place) (r *reading, left bool, problem string, err error) {
	chat, conversationID, problem, err := g.open(ctx, groupID)
	if err != nil || problem != "" {
		return nil, false, problem, err
	}
	conn := db.DB.WithContext(ctx)
	messages, err := unread(ctx, conn, conversationID, from, g.now)
	if err != nil || len(messages) == 0 {
		return nil, false, "", err
	}
	if hasStranger(g.zalos, chat.Channel.ID, messages) {
		return nil, false, ProblemStranger, nil
	}
	if g.full() {
		return nil, true, "", nil
	}
	hasWork, err := linked(ctx, conn, g.tenantID, chat, messages)
	if err != nil {
		return nil, false, "", err
	}
	r = &reading{group: chat.Group, conversationID: conversationID}
	type dated struct {
		line
		at time.Time
	}
	var lines []dated
	for _, m := range messages {
		l, ok := read(m, fmt.Sprintf("M%d", g.codes+1), g.zone)
		size := utf8.RuneCountInString(l.Text)
		if g.runes > 0 && g.runes+size > readRunes || g.codes >= readMessages {
			left = true
			break
		}
		if r.last = m; !ok {
			continue
		}
		g.codes, g.runes = g.codes+1, g.runes+size
		l.HasWork = hasWork[m.ExternalMessageID]
		g.lines[l.ID] = Because{MessageID: m.ID, ConversationID: conversationID, GroupID: groupID}
		lines = append(lines, dated{l, m.SentAt})
	}
	slices.SortStableFunc(lines, func(a, b dated) int { return a.at.Compare(b.at) })
	for _, l := range lines {
		r.lines = append(r.lines, l.line)
	}
	if r.last.ID == "" { // no room for one of it
		return nil, true, "", nil
	}
	return r, left || len(messages) == readMessages, "", nil
}

func (g *groupReader) full() bool { return g.codes >= readMessages || g.runes >= readRunes }

const teachingsMax = 20

// teachings are what the company taught every AI, and nothing that is one
// person's own.
func teachings(ctx context.Context, tenantID string) ([]string, error) {
	all, err := agentmemory.All(ctx, tenantID)
	out := []string{}
	for _, m := range all {
		if m.Scope == models.AgentMemoryCompany && len(m.CustomerCodes) == 0 && len(out) < teachingsMax {
			out = append(out, agentmemory.Line(m))
		}
	}
	return out, err
}
