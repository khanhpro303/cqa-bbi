package worksuggest

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/customercode"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	maxFound    = 20
	maxEvidence = 20
	maxTitle    = 200
	maxText     = 1500
	maxSaw      = 400
	noteRunes   = 700
	moreRunes   = 500
)

// Source is something the AI was shown of the app.
type Source struct {
	// Title is the page as people know it, Page where it is after the company in
	// the address, "" when the app has none.
	Title, Page string
	Text        string
	// Customers: what customers wrote is in it, or told from it.
	Customers bool
}

// Trail is what the AI was shown in a round, by the code it cites it by.
type Trail struct {
	mu      sync.Mutex
	sources []Source
}

// Add keeps a source and returns its code.
func (t *Trail) Add(s Source) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sources = append(t.sources, s)
	return fmt.Sprintf("L%d", len(t.sources))
}

func (t *Trail) of(code string) (Source, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var n int
	if _, err := fmt.Sscanf(code, "L%d", &n); err != nil || n < 1 || n > len(t.sources) || code != fmt.Sprintf("L%d", n) {
		return Source{}, false
	}
	return t.sources[n-1], true
}

// fork is the trail as it is now, for another try.
func (t *Trail) fork() *Trail {
	t.mu.Lock()
	defer t.mu.Unlock()
	return &Trail{sources: slices.Clone(t.sources)}
}

// titles are the pages that were shown, each once. A look-up that is no page of
// the app is not among them.
func (t *Trail) titles() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var titles []string
	for _, s := range t.sources {
		if s.Page != "" {
			titles = append(titles, s.Title)
		}
	}
	return without(titles)
}

// Because is one thing a suggestion rests on: a message, or what the AI saw on
// a page, in its words.
type Because struct {
	MessageID      string `json:"message_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	// GroupID is the chosen internal group the message is from.
	GroupID string     `json:"group_id,omitempty"`
	Title   string     `json:"title,omitempty"`
	Page    string     `json:"page,omitempty"`
	Saw     string     `json:"saw,omitempty"`
	At      *time.Time `json:"at,omitempty"`
	// Customer: it comes from what customers wrote.
	Customer bool `json:"customer,omitempty"`

	id string // of a thing on the page, as the AI cites it, until it is looked up
}

// UnmarshalJSON also reads the message IDs of suggestions from before there
// were pages.
func (b *Because) UnmarshalJSON(data []byte) error {
	*b = Because{}
	if json.Unmarshal(data, &b.MessageID) == nil {
		return nil
	}
	type plain Because
	return json.Unmarshal(data, (*plain)(b))
}

// same reports whether both say one thing of one place.
func (b Because) same(o Because) bool {
	if b.MessageID != "" || o.MessageID != "" {
		return b.MessageID == o.MessageID
	}
	return b.Title == o.Title && b.Page == o.Page && b.Saw == o.Saw
}

// cited is how the AI names one: {"source": "L2", "id": "...", "saw": "..."},
// or the code alone.
type cited struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Saw    string `json:"saw"`
}

func (c *cited) UnmarshalJSON(data []byte) error {
	*c = cited{}
	if json.Unmarshal(data, &c.Source) == nil {
		return nil
	}
	type plain cited
	return json.Unmarshal(data, (*plain)(c))
}

// found is what the AI suggests.
type found struct {
	Note        string   `json:"note"`
	More        *string  `json:"more"`
	Suggestions []asked  `json:"suggestions"`
	Settled     []string `json:"settled"`
}

type asked struct {
	SameAs  string  `json:"same_as"`
	Title   string  `json:"title"`
	Why     string  `json:"why"`
	Todo    string  `json:"todo"`
	Tool    string  `json:"tool"`
	At      string  `json:"at"`
	Sure    *bool   `json:"sure"`
	Because []cited `json:"because"`
}

// suggestion is one of them once it is checked.
type suggestion struct {
	same    string // the ID of the earlier one it goes on with
	title   string
	why     string
	todo    string
	tool    string
	at      *time.Time
	unsure  bool
	because []Because
}

func (s suggestion) groups() []string {
	var ids []string
	for _, b := range s.because {
		ids = append(ids, b.GroupID)
	}
	return without(ids)
}

type answer struct {
	note    string
	more    string // what it would look at next
	found   []suggestion
	settled []string // suggestion IDs
	dropped []string // why others were left out the last time it suggested
	changed []string // what was left empty then in one that was kept
}

// said reports whether there is anything in it to save.
func (a answer) said() bool { return len(a.found)+len(a.settled) > 0 || a.note != "" }

// pad takes what the AI suggests in a round, against what it was shown.
type pad struct {
	lines   map[string]Because // messages it was given, by code
	trail   *Trail
	earlier map[string]string // suggestions it was given, code to ID
	tools   []Tool
	zone    *time.Location

	mu     sync.Mutex
	answer answer
	used   bool // it suggested, or said that there is nothing
}

// Suggest is Round.Suggest.
func (p *pad) Suggest(raw json.RawMessage) (text string, failed, done bool) {
	err := p.take(string(raw))
	p.mu.Lock()
	defer p.mu.Unlock()
	out := struct {
		Kept    int      `json:"kept"`
		Problem string   `json:"problem,omitempty"`
		LeftOut []string `json:"left_out,omitempty"`
		Changed []string `json:"changed,omitempty"`
		Next    string   `json:"next,omitempty"`
	}{Kept: len(p.answer.found)}
	switch {
	case err != nil:
		out.Problem, out.Next = err.Error(), "Gọi lại với đủ tham số."
	case len(p.answer.dropped)+len(p.answer.changed) > 0:
		out.LeftOut, out.Changed = p.answer.dropped, p.answer.changed
		out.Next = "Sửa các đề xuất này rồi gọi lại, chỉ cần gửi lại những đề xuất đó. Không sửa được thì trả lời: xong."
	}
	said, _ := json.Marshal(out)
	return string(said), err != nil, err == nil && out.Next == ""
}

// codeOf is a code as it was given out, however the AI writes it: "[L2]", "l2".
func codeOf(said string) string { return strings.ToUpper(strings.Trim(said, "[]() \t\n")) }

// toolOf is the tool of the list that the AI means: a button of a page may be
// named without what it is pressed by.
func (p *pad) toolOf(said string) string {
	said = strings.TrimSpace(said)
	at := slices.IndexFunc(p.tools, func(t Tool) bool {
		_, button, _ := strings.Cut(t.Name, ":")
		return said != "" && (strings.EqualFold(t.Name, said) || strings.EqualFold(button, said))
	})
	if at < 0 {
		return ""
	}
	return p.tools[at].Name
}

// timeOf reads when something is due, in the ways a date is written. A day
// without an hour is none: nobody said when.
func timeOf(said string, zone *time.Location) *time.Time {
	said = strings.TrimSpace(said)
	for _, layout := range []string{whenLayout, "2006-01-02T15:04", time.DateTime, "2006-01-02T15:04:05", time.RFC3339} {
		if at, err := time.ParseInLocation(layout, said, zone); err == nil {
			return &at
		}
	}
	return nil
}

// take reads an answer against what the AI was given and adds it to what it
// suggested so far. Every suggestion has to rest on something it was shown.
func (p *pad) take(raw string) error {
	var in found
	object := engine.ExtractJSONObject(raw)
	if object == "" {
		return fmt.Errorf("không có JSON")
	}
	if err := json.Unmarshal([]byte(object), &in); err != nil {
		return fmt.Errorf("JSON sai: %w", err)
	}
	if in.Suggestions == nil {
		return fmt.Errorf(`thiếu "suggestions"`)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := &p.answer
	p.used, out.dropped, out.changed = true, nil, nil
	before := len(out.found)
	if note := clip(in.Note, noteRunes); note != "" {
		out.note = note
	}
	if in.More != nil { // who only puts one right does not say it again
		out.more = clip(*in.More, moreRunes)
	}
	for i, s := range in.Suggestions {
		one := suggestion{same: p.earlier[codeOf(s.SameAs)], title: clip(strings.Join(strings.Fields(s.Title), " "), maxTitle), why: clip(s.Why, maxText), todo: clip(s.Todo, maxText),
			unsure: s.Sure != nil && !*s.Sure}
		for _, c := range s.Because {
			if b, ok := p.cite(c, one.why); ok && !slices.ContainsFunc(one.because, b.same) && len(one.because) < maxEvidence {
				one.because = append(one.because, b)
			}
		}
		name := fmt.Sprintf("đề xuất thứ %d (%s)", i+1, clip(one.title, 80))
		if one.title == "" || one.todo == "" {
			out.dropped = append(out.dropped, name+` thiếu "title" hoặc "todo"`)
			continue
		}
		if len(one.because) == 0 {
			out.dropped = append(out.dropped, name+` không dẫn mã nào đã được xem trong "because"`)
			continue
		}
		if one.tool = p.toolOf(s.Tool); one.tool == "" && strings.TrimSpace(s.Tool) != "" {
			out.changed = append(out.changed, name+` nêu "tool" không có trong tools nên đang để trống`)
		}
		if one.at = timeOf(s.At, p.zone); one.at == nil && strings.TrimSpace(s.At) != "" {
			out.changed = append(out.changed, name+` có "at" không đúng dạng YYYY-MM-DD HH:MM nên đang để trống`)
		}
		again := slices.IndexFunc(out.found, func(o suggestion) bool { return customercode.Fold(o.title) == customercode.Fold(one.title) })
		if goes := slices.IndexFunc(out.found, func(o suggestion) bool { return one.same != "" && o.same == one.same }); again < 0 && goes >= 0 {
			if goes < before { // it says that one better now
				again = goes
			} else { // two go on with the same one: the second is a matter of its own
				one.same = ""
			}
		}
		switch {
		case again >= 0: // put right, and still the earlier one that it was said to be
			one.same = cmp.Or(one.same, out.found[again].same)
			out.found[again] = one
		case len(out.found) < maxFound:
			out.found = append(out.found, one)
		default:
			out.dropped = append(out.dropped, name+fmt.Sprintf(" vượt quá %d đề xuất mỗi lượt", maxFound))
		}
	}
	for _, code := range without(in.Settled) {
		if id := p.earlier[codeOf(code)]; id != "" && !slices.Contains(out.settled, id) {
			out.settled = append(out.settled, id)
		}
	}
	return nil
}

// cite is what a code stands for. What the AI saw on a page it says there, or in
// why.
func (p *pad) cite(c cited, why string) (Because, bool) {
	code := codeOf(c.Source)
	if b, ok := p.lines[code]; ok {
		return b, true
	}
	source, ok := p.trail.of(code)
	if !ok {
		return Because{}, false
	}
	saw := cmp.Or(strings.Join(strings.Fields(c.Saw), " "), strings.Join(strings.Fields(why), " "))
	b := Because{Title: source.Title, Page: source.Page, Saw: clip(engine.RedactPersonalZaloSecrets(saw), maxSaw), Customer: source.Customers}
	if id := strings.TrimSpace(c.ID); len(id) > 3 && strings.Contains(source.Text, id) {
		b.id = id
	}
	return b, b.Saw != "" || b.id != ""
}

// lookUp turns the IDs the AI cites into the messages and conversations they
// are, so that people read the message itself and get to the chat.
func lookUp(ctx context.Context, conn *gorm.DB, tenantID string, found []suggestion) error {
	ids := []string{""}
	for _, s := range found {
		for _, b := range s.because {
			if b.id != "" && len(b.id) <= 36 {
				ids = append(ids, b.id)
			}
		}
	}
	if len(ids) == 1 {
		return nil
	}
	var messages []models.Message
	if err := conn.WithContext(ctx).Select("id", "conversation_id").Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&messages).Error; err != nil {
		return err
	}
	var chats []string
	if err := conn.WithContext(ctx).Model(&models.Conversation{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).Pluck("id", &chats).Error; err != nil {
		return err
	}
	for _, s := range found {
		for i := range s.because {
			b := &s.because[i]
			if at := slices.IndexFunc(messages, func(m models.Message) bool { return m.ID == b.id }); at >= 0 {
				b.MessageID, b.ConversationID = b.id, messages[at].ConversationID
			} else if slices.Contains(chats, b.id) {
				b.ConversationID = b.id
			}
		}
	}
	return nil
}
