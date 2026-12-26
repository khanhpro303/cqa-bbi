package agenttask

import (
	"context"
	"errors"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/fileread"
	"golang.org/x/sync/errgroup"
)

const (
	// maxLookPages one read_file shows a model.
	maxLookPages = 3
	// maxSeenRunes of what a model says of a page: three pages stay below
	// what a run keeps of a tool's answer.
	maxSeenRunes = 9000
)

// Viewer has a vision model look at pictures for a task.
type Viewer interface {
	// View answers question ("" to copy out what is there) about the picture
	// that draw makes in at most the bytes it is given; cut says the answer
	// is only the beginning. It counts what the model costs on t's tree. An
	// error the agent may read is a *fileread.Refusal.
	View(ctx context.Context, t models.AgentTask, question string, draw func(maxBytes int) ([]byte, error)) (text string, cut bool, err error)
}

// lookAt is what read_file asks to see of a file, not to read.
type lookAt struct {
	question    string
	page, pages int
}

func (v lookAt) asked() bool { return v.question != "" || v.page > 0 || v.pages > 0 }

var errLook = &fileread.Refusal{Code: "look", Message: "chưa xem được trang này, thử lại sau"}

type seenPage struct {
	Page int    `json:"page"`
	Text string `json:"text,omitempty"`
	// Partial: the page holds more than Text.
	Partial bool   `json:"partial,omitempty"`
	Error   string `json:"error,omitempty"`
}

// look has the model see f: the pages v asks for, else the first ones.
func (b Toolbox) look(ctx context.Context, t models.AgentTask, f models.AgentTaskFile, v lookAt) Result {
	if b.Viewer == nil {
		return refuse("file_unreadable", errors.New("chưa có AI đọc ảnh: báo người giao biết file này là ảnh hoặc bản scan"))
	}
	first, count := max(v.page, 1), v.pages
	switch {
	case count <= 0 && v.page > 0:
		count = 1
	case count <= 0 || count > maxLookPages:
		count = maxLookPages
	}
	// The first page says how many there are.
	page, total, refused := b.see(ctx, t, f, first, v.question)
	if refused != nil {
		return refuse("file_unreadable", refused)
	}
	seen := make([]seenPage, max(min(count, total-first+1), 1))
	seen[0] = page
	var others errgroup.Group
	for i := 1; i < len(seen); i++ {
		others.Go(func() error {
			page, _, refused := b.see(ctx, t, f, first+i, v.question)
			if refused != nil {
				page.Error = refused.Message
			}
			seen[i] = page
			return nil
		})
	}
	_ = others.Wait()
	next := first + len(seen)
	if next > total {
		next = 0
	}
	return ok(struct {
		Note  string     `json:"note"`
		File  string     `json:"file"`
		Pages int        `json:"pages"`
		Seen  []seenPage `json:"seen"`
		Next  int        `json:"next_page,omitempty"`
	}{readFileNote, f.Name, total, seen, next})
}

// see has the model look at one page; total is how many the file has.
func (b Toolbox) see(ctx context.Context, t models.AgentTask, f models.AgentTaskFile, page int, question string) (out seenPage, total int, refused *fileread.Refusal) {
	out.Page = page
	text, cut, err := b.Viewer.View(ctx, t, question, func(maxBytes int) ([]byte, error) {
		picture, err := fileread.Look(ctx, f.Name, f.Data, page, maxBytes)
		total = picture.Pages
		return picture.JPEG, err
	})
	if err != nil {
		if !errors.As(err, &refused) {
			log.Printf("[agent-tasks] %s: look at page %d of file %s: %v", t.ID, page, f.ID, err)
			refused = errLook
		}
		return out, total, refused
	}
	out.Text = strings.TrimSpace(text)
	if utf8.RuneCountInString(out.Text) > maxSeenRunes {
		out.Text, cut = string([]rune(out.Text)[:maxSeenRunes]), true
	}
	out.Partial = cut
	return out, total, nil
}
