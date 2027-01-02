package worksuggest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const (
	// A reading takes messages until one of these is full; the next goes on
	// from there.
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

	noteDays     = 14
	notesMax     = 30
	noteRunes    = 700
	pastDays     = 30
	pastShown    = 40
	teachingsMax = 20
	maxFound     = 20
	maxEvidence  = 20
	maxTitle     = 200
	maxText      = 1500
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

// note is what the AI wrote down for its next readings of the group.
type note struct {
	Day  string `json:"day"`
	Note string `json:"note"`
}

// past is an earlier suggestion of the group.
type past struct {
	ID    string         `json:"id"`
	Title string         `json:"title"`
	Todo  string         `json:"todo"`
	At    string         `json:"at,omitempty"`
	Since string         `json:"since"`
	State string         `json:"state"`
	Said  map[string]int `json:"said,omitempty"`
}

// input is everything one reading gives the AI. All of it is of one group, but
// for what the company taught every AI and what the app can do.
type input struct {
	Now       string   `json:"now"`
	Group     string   `json:"group"`
	Messages  []line   `json:"messages"`
	Notes     []note   `json:"notes"`
	Suggested []past   `json:"suggested"`
	Tools     []Tool   `json:"tools"`
	Teachings []string `json:"teachings"`
}

// found is what the AI answers.
type found struct {
	Note        string `json:"note"`
	Suggestions []struct {
		SameAs   string   `json:"same_as"`
		Title    string   `json:"title"`
		Why      string   `json:"why"`
		Todo     string   `json:"todo"`
		Tool     string   `json:"tool"`
		At       string   `json:"at"`
		Sure     *bool    `json:"sure"`
		Messages []string `json:"messages"`
	} `json:"suggestions"`
	Settled []string `json:"settled"`
}

// suggestion is one of them once it is checked.
type suggestion struct {
	same     string // the ID of the earlier one it goes on with
	title    string
	why      string
	todo     string
	tool     string
	at       *time.Time
	unsure   bool
	evidence []string // message IDs
}

type answer struct {
	note    string
	found   []suggestion
	settled []string // suggestion IDs
	dropped []string // why others were left out
}

// Words is what people read of a message. A Zalo card is an object of which
// its title and what stands below are for them: a reminder has what it is
// about in the first and its time in the second.
func Words(m models.Message) string {
	text := strings.TrimSpace(m.Content)
	if !strings.HasPrefix(text, "{") || m.ContentType == "text" {
		return text
	}
	if slices.Contains([]string{"image", "file", "video"}, m.ContentType) {
		if text = zaloimage.Caption(text); strings.HasPrefix(text, "{") {
			return ""
		}
		return text
	}
	var card struct{ Title, Description string }
	_ = json.Unmarshal([]byte(text), &card) // one odd field leaves the other
	words := []string{}
	for _, part := range []string{card.Title, card.Description} {
		if part = strings.TrimSpace(part); part != "" && !strings.HasPrefix(part, "{") && !slices.Contains(words, part) {
			words = append(words, part)
		}
	}
	return strings.Join(words, "\n")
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
func unread(ctx context.Context, conn *gorm.DB, conversationID string, state models.WorkSuggestionGroup, now time.Time) ([]models.Message, error) {
	query := conn.WithContext(ctx).Where("conversation_id = ? AND sent_at > ? AND created_at <= ?", conversationID, now.AddDate(0, 0, -firstDays), now.Add(-settle))
	if state.ReadTo != nil {
		query = query.Where("created_at > ? OR (created_at = ? AND id > ?)", *state.ReadTo, *state.ReadTo, state.ReadToID)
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

// pastOf lists the group's earlier suggestions with what became of them.
func pastOf(ctx context.Context, conn *gorm.DB, tenantID, groupID string, now time.Time, zone *time.Location) ([]past, []models.WorkSuggestion, error) {
	var rows []models.WorkSuggestion
	if err := conn.WithContext(ctx).Where("tenant_id = ? AND group_id = ? AND seen_at > ?", tenantID, groupID, now.AddDate(0, 0, -pastDays)).
		Order("seen_at DESC, id").Limit(pastShown).Find(&rows).Error; err != nil || len(rows) == 0 {
		return []past{}, nil, err
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	var marks []models.WorkSuggestionMark
	if err := conn.WithContext(ctx).Where("suggestion_id IN ?", ids).Find(&marks).Error; err != nil {
		return nil, nil, err
	}
	out := make([]past, len(rows))
	for i, row := range rows {
		p := past{ID: fmt.Sprintf("S%d", i+1), Title: row.Title, Todo: clip(row.Todo, 300), Since: row.CreatedAt.In(zone).Format(time.DateOnly), State: "open"}
		if row.At != nil {
			p.At = row.At.In(zone).Format(whenLayout)
		}
		switch {
		case row.DoneAt != nil:
			p.State = "done"
		case takenNow(row, now):
			p.State = "taken"
		}
		for _, mark := range marks {
			if mark.SuggestionID == row.ID {
				if p.Said == nil {
					p.Said = map[string]int{}
				}
				p.Said[mark.Mark]++
			}
		}
		out[i] = p
	}
	return out, rows, nil
}

// teachings are what the company taught every AI. What is about a customer, or
// one person's own, has no place among colleagues' messages.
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

// check reads an answer against what the AI was given. Every suggestion has to
// rest on a message it was shown.
func check(raw string, lines map[string]string, earlier map[string]string, tools []Tool, zone *time.Location) (answer, error) {
	var out answer
	var in found
	object := engine.ExtractJSONObject(raw)
	if object == "" {
		return out, fmt.Errorf("không có JSON")
	}
	if err := json.Unmarshal([]byte(object), &in); err != nil {
		return out, fmt.Errorf("JSON sai: %w", err)
	}
	if in.Suggestions == nil {
		return out, fmt.Errorf(`thiếu "suggestions"`)
	}
	out.note = clip(in.Note, noteRunes)
	for i, s := range in.Suggestions {
		one := suggestion{same: earlier[strings.TrimSpace(s.SameAs)], title: clip(strings.Join(strings.Fields(s.Title), " "), maxTitle), why: clip(s.Why, maxText), todo: clip(s.Todo, maxText),
			unsure: s.Sure != nil && !*s.Sure}
		for _, code := range without(s.Messages) {
			if id := lines[code]; id != "" {
				one.evidence = append(one.evidence, id)
			}
		}
		name := fmt.Sprintf("đề xuất thứ %d (%s)", i+1, clip(one.title, 80))
		switch {
		case one.title == "" || one.todo == "":
			out.dropped = append(out.dropped, name+` thiếu "title" hoặc "todo"`)
			continue
		case len(one.evidence) == 0:
			out.dropped = append(out.dropped, name+` không dẫn mã tin nào có trong "messages"`)
			continue
		}
		if tool := strings.TrimSpace(s.Tool); slices.ContainsFunc(tools, func(t Tool) bool { return t.Name == tool }) {
			one.tool = tool
		}
		if at, err := time.ParseInLocation(whenLayout, strings.TrimSpace(s.At), zone); err == nil {
			one.at = &at
		}
		if len(out.found) < maxFound {
			out.found = append(out.found, one)
		} else {
			out.dropped = append(out.dropped, name+fmt.Sprintf(" vượt quá %d đề xuất mỗi lượt", maxFound))
		}
	}
	for _, code := range without(in.Settled) {
		if id := earlier[code]; id != "" {
			out.settled = append(out.settled, id)
		}
	}
	return out, nil
}
