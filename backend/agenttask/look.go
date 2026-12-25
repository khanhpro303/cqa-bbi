package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/fileread"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	// maxReadingJSON bounds the text of a page in an answer: the runtime cuts
	// a tool's answer at 40,000 characters, in silence.
	maxReadingJSON   = 11000
	maxQuestionRunes = 500
)

// Look has a model that sees read a picture for the run c of task t. It answers
// question or, when that is empty, copies the picture out. What it costs counts
// toward the budget of t's tree. Its error is for the assistant to read.
type Look func(ctx context.Context, t models.AgentTask, c Caller, p fileread.Picture, question string) (Seen, error)

// Seen is what a model read on a picture; Cut says that it is only the
// beginning.
type Seen struct {
	Text string
	Cut  bool
}

var errNoLook = errors.New("máy chủ chưa bật phần đọc ảnh")

const (
	lookNote    = readFileNote + " Bản chép do AI đọc từ ảnh, có thể nhầm số và mã."
	overlapNote = " Ảnh dài nên được cắt thành nhiều trang: vài dòng cuối của một trang lặp lại ở đầu trang sau, đừng đếm hai lần."
)

// lookAt answers read_file with the pages of f from page on, as a model sees
// them.
func (b Toolbox) lookAt(ctx context.Context, t models.AgentTask, c Caller, f models.AgentTaskFile, page int, question string) Result {
	if b.Look == nil {
		return refuse("unavailable", errNoLook)
	}
	question = clip(question, maxQuestionRunes)
	sight, err := fileread.See(ctx, f.Name, f.Data, page, fileread.MaxPictures)
	var refused *fileread.Refusal
	switch {
	case errors.As(err, &refused):
		return refuse("file_unreadable", refused)
	case err != nil:
		return refuse("unavailable", errFileLater)
	}
	var kept map[int]Seen
	if question == "" {
		if kept, err = b.Store.readings(ctx, f); err != nil {
			log.Printf("[agent-tasks] file %s: read its pages: %v", f.ID, err)
			return refuse("unavailable", errFileLater)
		}
	}
	type seenPage struct {
		Page  int    `json:"page"`
		Text  string `json:"text,omitempty"`
		Cut   bool   `json:"cut,omitempty"`
		Error string `json:"error,omitempty"`
	}
	pages := make([]seenPage, len(sight.Pictures))
	failures := make([]error, len(sight.Pictures))
	var looks sync.WaitGroup
	for i, p := range sight.Pictures {
		if p.Refused != nil {
			pages[i] = seenPage{Page: p.Page, Error: p.Refused.Message}
			continue
		}
		looks.Go(func() {
			seen, known := kept[p.Page]
			if !known {
				if seen, failures[i] = b.Look(ctx, t, c, p, question); failures[i] != nil {
					pages[i] = seenPage{Page: p.Page, Error: failures[i].Error()}
					return
				}
				if question == "" {
					b.Store.keepReading(ctx, f, p.Page, seen)
				}
			}
			text, cut := fitJSON(seen.Text, maxReadingJSON)
			pages[i] = seenPage{Page: p.Page, Text: text, Cut: seen.Cut || cut}
		})
	}
	looks.Wait()
	if !slices.Contains(failures, nil) {
		return refuse("not_seen", failures[0])
	}
	next := sight.Pictures[len(sight.Pictures)-1].Page + 1
	if next > sight.Total {
		next = 0
	}
	note := lookNote
	if sight.Overlap {
		note += overlapNote
	}
	return ok(struct {
		Note  string     `json:"note"`
		File  string     `json:"file"`
		Pages []seenPage `json:"pages"`
		Total int        `json:"total_pages"`
		Next  int        `json:"next_page,omitempty"`
	}{note, f.Name, pages, sight.Total, next})
}

// fitJSON is the beginning of text that takes at most limit characters in a
// JSON answer.
func fitJSON(text string, limit int) (fitted string, cut bool) {
	for {
		raw, _ := json.Marshal(text) // a string always encodes
		size := utf8.RuneCount(raw)
		if size <= limit {
			return text, cut
		}
		runes := []rune(text)
		text, cut = string(runes[:min(len(runes)-1, len(runes)*limit/size)]), true
	}
}

// readings are the pages of f that were copied out before.
func (s Store) readings(ctx context.Context, f models.AgentTaskFile) (map[int]Seen, error) {
	var rows []models.AgentTaskFileReading
	if err := s.DB.WithContext(ctx).Where("tenant_id = ? AND file_id = ?", f.TenantID, f.ID).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int]Seen, len(rows))
	for _, r := range rows {
		out[r.Page] = Seen{Text: r.Text, Cut: r.Cut}
	}
	return out, nil
}

// keepReading keeps a page that was paid for, also when its run has ended
// meanwhile; not when the file was deleted (deleteTrees). The database's logger
// would write the text of the page to the server's log.
func (s Store) keepReading(ctx context.Context, f models.AgentTaskFile, page int, seen Seen) {
	err := s.DB.Session(&gorm.Session{Context: context.WithoutCancel(ctx), Logger: logger.Discard}).Exec("INSERT IGNORE INTO agent_task_file_readings (file_id, page, tenant_id, task_id, text, cut, created_at) "+
		"SELECT id, ?, tenant_id, task_id, ?, ?, ? FROM agent_task_files WHERE tenant_id = ? AND id = ?", page, seen.Text, seen.Cut, time.Now(), f.TenantID, f.ID).Error
	if err != nil {
		log.Printf("[agent-tasks] file %s: keep page %d: %v", f.ID, page, err)
	}
}
