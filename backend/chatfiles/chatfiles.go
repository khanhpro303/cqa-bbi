// Package chatfiles lets the bot that answers a chat know what is in the files
// the person writing sent there: with the message it answers, or shortly
// before it. It is one core for every channel: a channel only says which files
// those are (File) and puts what Context answers with into the agent's prompt.
//
// The files come from anyone: they are fetched from Zalo's own hosts only, and
// parsed in the sandbox (package fileread), as for the personal assistants.
package chatfiles

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const (
	// Window is how long after a file was sent the bot still knows it: as long
	// as the recent chat goes back.
	Window = 6 * time.Hour

	// maxFiles is how many files a turn reads, the last sent first, and
	// maxRunes what all of them together add to its prompt.
	maxFiles = 3
	maxRunes = 8000
	// maxFileBytes is what an assistant takes too.
	maxFileBytes = 5 << 20
	// maxSheets of a workbook are read, and maxLooks pages that hold no text
	// looked at by the image model in a turn.
	maxSheets = 3
	maxLooks  = 2

	// A turn waits readTime for its files, and never more than a third of the
	// time it has left: the answer matters more.
	readTime = 20 * time.Second
	// A read is kept a little longer than the file can be asked about, and one
	// that failed for now a while, so not every message tries again.
	keepRead   = Window + time.Hour
	keepFailed = 10 * time.Minute
)

// File is a file the person whose message is answered sent in this chat.
type File struct {
	Name string
	// URL is Zalo's link to it.
	URL    string
	SentAt time.Time
	// Current: it came with the message being answered.
	Current bool
}

// Chat is where the files were sent.
type Chat struct {
	Cfg                 *config.Config
	TenantID, ChannelID string
	// Staff: the files' sender is staff, not a customer.
	Staff bool
}

// reading is what was read of a file: its beginning, and what to know about it.
type reading struct {
	Text string `json:"text,omitempty"`
	Note string `json:"note,omitempty"`
	// keep is for how long later turns use this read.
	keep time.Duration
}

// Replaced in tests.
var (
	download = channels.NewPersonalZaloAttachmentArchive("").ReadSource
	look     = zaloimage.Describe
	// parseTime is what one parse may take in a chat, where others wait for the
	// same parser: a little more than fileread needs to answer with the
	// beginning of a big file.
	parseTime = 10 * time.Second
)

// parsing keeps the chats to one parser at a time: fileread has two for the
// whole server, and the assistants read with them too.
var parsing = make(chan struct{}, 1)

// Context is what the agent answering a message is told about files, in the
// words of the AI Engine page; "" when there is none. A file that cannot be
// read is named with the reason, so the bot asks for it instead of guessing.
func Context(ctx context.Context, chat Chat, files []File, now time.Time) string {
	files = pick(files, now)
	if len(files) == 0 {
		return ""
	}
	wait := readTime
	if end, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(end)/3)
	}
	readCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	// Downloads go side by side. The files are read one after the other, the
	// last sent first: it gets the time and the looks, and a chat never has
	// more than one file waiting for the parser.
	found := make([]chan source, len(files))
	for i, f := range files {
		found[i] = make(chan source, 1)
		go func() { found[i] <- chat.fetch(readCtx, f) }()
	}
	looks := maxLooks
	reads := make([]reading, len(files))
	for i, f := range files {
		got := <-found[i]
		if reads[i] = got.reading; got.data != nil {
			reads[i] = chat.read(readCtx, f, got.data, &looks)
		}
	}

	limits := share(reads)
	var b strings.Builder
	for i, f := range files {
		text, cut := clip(reads[i].Text, limits[i])
		sent := "gửi lúc " + f.SentAt.In(vietnam).Format("15:04 02/01")
		if f.Current {
			sent = "gửi kèm tin đang trả lời"
		}
		fmt.Fprintf(&b, "- File %q, %s:\n", clean(f.Name), sent)
		if text != "" {
			b.WriteString(text + "\n")
		}
		note := reads[i].Note
		if cut && !strings.Contains(note, noteMore) {
			note = strings.TrimPrefix(note+"; "+noteMore, "; ")
		}
		if note != "" {
			b.WriteString("(" + note + ")\n")
		}
	}
	return engine.BuildTaskPrompt(chat.TenantID, engine.PromptChatFiles, map[string]string{
		"files": strings.TrimSpace(b.String()),
	})
}

var videoExtensions = []string{".mp4", ".mov", ".webm"}

var vietnam = time.FixedZone("ICT", 7*60*60)

const (
	noteMore  = "file còn dài, trên đây chỉ là phần đầu"
	noteLater = "chưa đọc được nội dung file lúc này"
	noteFetch = "chưa tải được file: file quá 5 MB, hoặc link của Zalo đã hết hạn"
)

// pick is the files a turn reads: the last sent first, each once.
func pick(files []File, now time.Time) []File {
	files = slices.DeleteFunc(slices.Clone(files), func(f File) bool {
		// A clip sent as a file is watched with the turn's videos.
		return f.URL == "" || slices.Contains(videoExtensions, fileread.Extension(f.Name)) ||
			!f.Current && f.SentAt.Before(now.Add(-Window))
	})
	slices.SortStableFunc(files, func(a, b File) int {
		if a.Current != b.Current {
			if a.Current {
				return -1
			}
			return 1
		}
		return b.SentAt.Compare(a.SentAt)
	})
	seen := map[string]bool{}
	files = slices.DeleteFunc(files, func(f File) bool {
		again := seen[f.URL]
		seen[f.URL] = true
		return again
	})
	return files[:min(len(files), maxFiles)]
}

// source is a file's content, or what is known of it without.
type source struct {
	data    []byte
	reading reading
}

// fetch downloads a file, unless an earlier turn read it or it cannot be read.
func (c Chat) fetch(ctx context.Context, f File) source {
	if !slices.Contains(fileread.Extensions, fileread.Extension(f.Name)) && !fileread.IsPicture(f.Name) {
		return source{reading: reading{Note: fileread.ErrType.Message}}
	}
	if !channels.AllowedPersonalZaloAttachmentURL(f.URL) {
		return source{reading: reading{Note: noteFetch}}
	}
	key := c.readKey(f)
	if kept, ok := keptRead(ctx, key); ok {
		return source{reading: kept}
	}
	data, err := download(ctx, f.URL, maxFileBytes)
	switch {
	case err != nil:
		r := reading{Note: noteFetch, keep: keepFailed}
		if ctx.Err() != nil {
			r.Note = noteLater
		}
		keepReading(ctx, key, r)
		return source{reading: r}
	case len(data) == 0:
		return source{reading: reading{Note: fileread.ErrNoText.Message}}
	}
	return source{data: data}
}

// read answers with what the file says, and keeps it for later turns. looks is
// how many pictures this turn may still have a model look at.
func (c Chat) read(ctx context.Context, f File, data []byte, looks *int) reading {
	if ctx.Err() != nil {
		return reading{Note: noteLater} // never tried
	}
	r, err := c.parse(ctx, f.Name, data, looks)
	var refused *fileread.Refusal
	switch {
	case err == nil:
	case errors.Is(err, errNoLooks):
		// The turn's other files took them: this one's turn is the next message.
		return reading{Note: noteLater}
	case errors.Is(err, errSlow):
		r = reading{Note: fileread.ErrHeavy.Message, keep: keepFailed}
		if fileread.IsPicture(f.Name) {
			r.Note = fileread.ErrPicture.Message
		}
	case errors.As(err, &refused) && !passing(ctx, err):
		r = reading{Note: refused.Message, keep: keepRead}
	default:
		log.Printf("[chat-files] channel %s: read a %s file: %v", c.ChannelID, fileread.Extension(f.Name), err)
		r = reading{Note: noteLater, keep: keepFailed}
	}
	keepReading(ctx, c.readKey(f), r)
	return r
}

var (
	errNoLooks = errors.New("no look left in this turn")
	errSlow    = errors.New("the parse took longer than a chat can wait")
)

// passing tells whether an error is of the moment, not of the file.
func passing(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, errSlow) || errors.Is(err, fileread.ErrBusy) || errors.Is(err, fileread.ErrNoPDF)
}

// parse reads the beginning of a file: its text, or its pages as they look
// when it is a picture or a scan.
func (c Chat) parse(ctx context.Context, name string, data []byte, looks *int) (reading, error) {
	if fileread.IsPicture(name) {
		return c.see(ctx, name, data, looks)
	}
	page, err := inTurn(ctx, func(ctx context.Context) (fileread.Page, error) {
		return fileread.Read(ctx, name, data, fileread.Query{})
	})
	if errors.Is(err, fileread.ErrNoText) && fileread.Extension(name) == ".pdf" {
		return c.see(ctx, name, data, looks)
	}
	if err != nil {
		return reading{}, err
	}
	var b strings.Builder
	uncalculated, more, keep := page.Uncalculated, page.Next > 0 || page.Partial, keepRead
	writePage(&b, page)
	for i, sheet := range page.Sheets {
		if sheet == page.Sheet {
			continue
		}
		if i >= maxSheets || utf8.RuneCountInString(b.String()) >= maxRunes {
			more = true
			break
		}
		next, err := inTurn(ctx, func(ctx context.Context) (fileread.Page, error) {
			return fileread.Read(ctx, name, data, fileread.Query{Sheet: sheet})
		})
		if errors.Is(err, fileread.ErrNoText) {
			continue
		}
		if err != nil {
			// What was read so far is still worth telling.
			more = true
			if passing(ctx, err) {
				keep = keepFailed
			}
			continue
		}
		uncalculated = uncalculated || next.Uncalculated
		more = more || next.Next > 0 || next.Partial
		writePage(&b, next)
	}
	text, cut := clip(strings.TrimSpace(b.String()), maxRunes)
	if text == "" && !more {
		return reading{}, fileread.ErrNoText
	}
	var notes []string
	if text == "" {
		notes = append(notes, "chưa thấy chữ nào ở phần đầu file")
	}
	if cut || more {
		notes = append(notes, noteMore)
	}
	if uncalculated {
		notes = append(notes, "file có công thức chưa lưu kết quả, ô đó hiện trống hoặc 0")
	}
	return reading{Text: text, Note: strings.Join(notes, "; "), keep: keep}, nil
}

// writePage writes a page's rows, without their numbers.
func writePage(b *strings.Builder, page fileread.Page) {
	title := ""
	if len(page.Sheets) > 1 {
		title = "Sheet " + clean(page.Sheet) + ":\n"
	}
	for _, row := range page.Rows {
		if len(row) < 2 {
			continue
		}
		cells := make([]string, len(row)-1)
		for i, cell := range row[1:] {
			cells[i] = clean(cell)
		}
		if line := strings.TrimRight(strings.Join(cells, " | "), " |"); line != "" {
			b.WriteString(title + line + "\n")
			title = ""
		}
	}
}

// see has the company's image model (AI Engine "Đọc ảnh khách gửi") read the
// first pages.
func (c Chat) see(ctx context.Context, name string, data []byte, looks *int) (reading, error) {
	if *looks == 0 {
		return reading{}, errNoLooks
	}
	sight, err := inTurn(ctx, func(ctx context.Context) (fileread.Sight, error) {
		return fileread.See(ctx, name, data, 1, *looks)
	})
	if err != nil {
		return reading{}, err
	}
	keep := keepRead
	if *looks < maxLooks && len(sight.Pictures) < sight.Total {
		keep = keepFailed // another turn has a look for the next page too
	}
	texts, errs := make([]string, len(sight.Pictures)), make([]error, len(sight.Pictures))
	var wg sync.WaitGroup
	for i, p := range sight.Pictures {
		if p.Refused != nil {
			errs[i] = p.Refused
			continue
		}
		*looks--
		wg.Go(func() {
			text, err := look(ctx, c.Cfg, c.TenantID, c.ChannelID, ai.ImageInput{MediaType: "image/jpeg", Data: p.JPEG}, "", c.Staff)
			texts[i], errs[i] = clean(text), err
		})
	}
	wg.Wait()
	var pages []string
	var failed error
	for i, text := range texts {
		if text != "" {
			pages = append(pages, fmt.Sprintf("Trang %d: %s", sight.Pictures[i].Page, text))
		}
		var refused *fileread.Refusal
		if errs[i] != nil && !errors.As(errs[i], &refused) {
			keep, failed = keepFailed, errs[i]
		}
	}
	if len(pages) == 0 {
		if failed == nil {
			failed = cmp.Or(errors.Join(errs...), error(fileread.ErrNoText))
		}
		return reading{}, failed
	}
	note := "do AI nhìn ảnh rồi tóm tắt, có thể nhầm số và mã"
	if len(pages) < sight.Total {
		note += fmt.Sprintf("; mới xem %d trên %d trang", len(pages), sight.Total)
	}
	return reading{Text: strings.Join(pages, "\n"), Note: note, keep: keep}, nil
}

// inTurn runs parse once no other chat's file is being parsed, and no longer
// than parseTime.
func inTurn[T any](ctx context.Context, parse func(context.Context) (T, error)) (T, error) {
	var none T
	select {
	case parsing <- struct{}{}:
	case <-ctx.Done():
		return none, ctx.Err()
	}
	defer func() { <-parsing }()
	limited, cancel := context.WithTimeout(ctx, parseTime)
	defer cancel()
	result, err := parse(limited)
	if err != nil && !errors.Is(err, fileread.ErrBusy) && limited.Err() != nil && ctx.Err() == nil {
		return none, errSlow
	}
	return result, err
}

// share splits maxRunes: a file that needs less leaves the rest to the others.
func share(reads []reading) []int {
	limits := make([]int, len(reads))
	order := make([]int, len(reads))
	for i := range reads {
		order[i] = i
		limits[i] = utf8.RuneCountInString(reads[i].Text)
	}
	slices.SortStableFunc(order, func(a, b int) int { return limits[a] - limits[b] })
	left := maxRunes
	for n, i := range order {
		limits[i] = min(limits[i], left/(len(order)-n))
		left -= limits[i]
	}
	return limits
}

// clip is the beginning of text, whole lines when they are not too long.
func clip(text string, limit int) (clipped string, cut bool) {
	runes := []rune(text)
	if len(runes) <= limit {
		return text, false
	}
	clipped = string(runes[:limit])
	if end := strings.LastIndexByte(clipped, '\n'); end > len(clipped)/2 {
		clipped = clipped[:end]
	}
	return clipped, true
}

// clean is text of a file on one line, which cannot pass for the prompt's own.
func clean(text string) string {
	return engine.UntrustedText(engine.RedactPersonalZaloSecrets(text))
}

func (c Chat) readKey(f File) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.TenantID, c.ChannelID, f.URL, fileread.Extension(f.Name)}, "\x00")))
	return "chat_file_read:" + hex.EncodeToString(sum[:])
}

func keptRead(ctx context.Context, key string) (reading, bool) {
	if db.RedisClient == nil {
		return reading{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, err := db.RedisClient.Get(ctx, key).Bytes()
	if err != nil {
		return reading{}, false
	}
	var r reading
	if json.Unmarshal(raw, &r) != nil {
		return reading{}, false
	}
	return r, true
}

func keepReading(ctx context.Context, key string, r reading) {
	if db.RedisClient == nil {
		return
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	db.RedisClient.Set(ctx, key, raw, r.keep)
}
