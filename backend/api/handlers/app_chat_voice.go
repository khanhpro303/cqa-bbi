package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/telegrambot"
	"github.com/vietbui/chat-quality-agent/voice"
)

// Speaking to the in-app chat. It is another way to write a question, not a
// tool of the assistant: what is heard becomes text before the assistant reads
// anything. On the page the text goes into the box, and the member sends it;
// a voice message on Telegram is shown as it was heard and asked at once,
// where, as ever, what changes something waits for a press on its card.
//
// The sound stays on this server and is not kept (package voice).

// appChatVoice is what the chat writes speech down with.
type appChatVoice struct {
	// ready and write are of package voice; tests answer in their place.
	ready func() bool
	write func(ctx context.Context, format voice.Format, recording []byte) (string, error)
	// telegram has room for one voice message: those who wait at the page get
	// the other place.
	telegram chan struct{}

	mu sync.Mutex
	// speaking are the members whose recording is being written down.
	speaking map[appchat.Owner]bool
	// hearing ends the work on a member's voice message.
	hearing map[appchat.Owner]context.CancelFunc
}

func newAppChatVoice() *appChatVoice {
	return &appChatVoice{ready: voice.Ready, write: voice.Write, telegram: make(chan struct{}, 1),
		speaking: map[appchat.Owner]bool{}, hearing: map[appchat.Owner]context.CancelFunc{}}
}

// longest is how many seconds a member can speak for, 0 when this server
// cannot write speech down.
func (v *appChatVoice) longest() int {
	if !v.ready() {
		return 0
	}
	return voice.MaxSeconds
}

// take has a member's recordings wait for each other.
func (v *appChatVoice) take(owner appchat.Owner) (done func(), ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.speaking[owner] {
		return nil, false
	}
	v.speaking[owner] = true
	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		delete(v.speaking, owner)
	}, true
}

// appChatVoiceCode is the page's code for why there are no words, and its
// status; "" for one the member cannot do anything about.
func appChatVoiceCode(err error) (status int, code string) {
	switch {
	case errors.Is(err, voice.ErrOff):
		return http.StatusServiceUnavailable, "voice_off"
	case errors.Is(err, voice.ErrBusy):
		return http.StatusServiceUnavailable, "voice_busy"
	case errors.Is(err, voice.ErrSilent):
		return http.StatusUnprocessableEntity, "voice_silent"
	case errors.Is(err, voice.ErrLong):
		return http.StatusRequestEntityTooLarge, "voice_long"
	case errors.Is(err, voice.ErrBroken):
		return http.StatusBadRequest, "voice_failed"
	}
	return http.StatusInternalServerError, "voice_failed"
}

// voice writes down what the member said. The words go back to the box they
// are written in: nothing is asked, or kept.
func (a *AppChatAPI) voice(c *gin.Context) {
	fail := func(err error) {
		status, code := appChatVoiceCode(err)
		if status == http.StatusInternalServerError && c.Request.Context().Err() == nil {
			log.Printf("[app-chat] voice: %v", err)
		}
		c.JSON(status, gin.H{"error": code})
	}
	if !a.speech.ready() {
		fail(voice.ErrOff)
		return
	}
	if kind, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type")); kind != "audio/wav" {
		fail(voice.ErrBroken)
		return
	}
	done, ok := a.speech.take(appChatOwner(requestPerson(c)))
	if !ok {
		fail(voice.ErrBusy)
		return
	}
	defer done()
	recording, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, voice.MaxWAV+1<<10))
	if errors.As(err, new(*http.MaxBytesError)) {
		err = voice.ErrLong
	}
	if err != nil {
		fail(err)
		return
	}
	text, err := a.speech.write(c.Request.Context(), voice.WAV, recording)
	if err != nil {
		fail(err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"text": text})
}

const (
	// telegramHelpVoice is the line of telegramHelp about voice messages.
	telegramHelpVoice   = "• Gửi tin thoại tiếng Việt, tối đa 2 phút. Mình chép lại thành chữ cho bạn xem rồi trả lời.\n"
	telegramHeard       = "Mình nghe được: “%s”"
	telegramVoiceLong   = "Tin thoại dài quá 2 phút nên mình chưa nghe được. Bạn nói ngắn hơn hoặc tách làm vài tin nhé."
	telegramVoiceSilent = "Mình không nghe thấy lời nói nào trong tin thoại. Bạn nói gần micro hơn rồi gửi lại nhé."
	telegramVoiceFailed = "Mình chưa nghe được tin thoại này. Bạn gửi lại hoặc nhắn chữ giúp mình nhé."
	// telegramHeardMax cuts what is shown of a voice message: it stands whole
	// in the chat of the app.
	telegramHeardMax = 1500
)

// appChatHeardNote goes with a question that was spoken.
const appChatHeardNote = `TIN THOẠI
- Tin này có phần do máy chép lại từ lời nói (lời của người hỏi, hoặc tin thoại họ chuyển tiếp) nên có thể sai tên người, tên hàng, mã và con số. Tên hoặc mã tìm không ra thì thử cách viết gần âm, như “lờ ét hai” là LS2.
- Có nhiều kết quả gần giống, hoặc chưa chắc họ nói tới ai, mã nào, thì hỏi lại trước khi trả lời hay soạn thẻ.`

// hear writes down the first voice message that waits, before any question is
// made of it. One at a time: whatever else the member does meanwhile (a stop, a
// right taken back) counts for the next. did: the items are not what they were,
// or have to wait; the caller reads them again.
func (t *appChatTelegram) hear(ctx context.Context, line telegramLine, items []models.AppChatTelegramItem) (did, more bool, err error) {
	speech := t.api.speech
	if !speech.ready() {
		return false, false, nil
	}
	item, message, ok := telegramUnheard(items)
	if !ok {
		return false, false, nil
	}
	store, owner := t.api.store(), appChatOwner(line.person)
	refuse := func(text string) (bool, bool, error) {
		more, err := t.close(ctx, line, []models.AppChatTelegramItem{item}, text)
		return true, more, err
	}
	if item.DueAt.After(time.Now()) { // Telegram did not take what was said about it
		return true, false, store.TelegramLater(ctx, items[0].ID, items[0].Tries, item.DueAt)
	}
	if message.Voice.Duration > voice.MaxSeconds || message.Voice.Size > voice.MaxOpus {
		return refuse(telegramVoiceLong)
	}
	// It waits as the first of them: that is the one whose time counts.
	later := func(tries int, wait time.Duration) (bool, bool, error) {
		return true, false, store.TelegramLater(ctx, items[0].ID, tries, time.Now().Add(wait))
	}
	working, cancel := context.WithCancel(ctx)
	defer cancel()
	speech.mu.Lock()
	speech.hearing[owner] = cancel
	speech.mu.Unlock()
	defer func() {
		speech.mu.Lock()
		defer speech.mu.Unlock()
		delete(speech.hearing, owner)
	}()
	// In turn: who has many of them goes behind the others after each.
	select {
	case speech.telegram <- struct{}{}:
		defer func() { <-speech.telegram }()
	case <-working.Done():
		return true, ctx.Err() == nil, nil
	}
	if err := line.bot.Call(working, "sendChatAction", gin.H{"chat_id": line.link.AccountID, "action": "typing"}, nil); err != nil && working.Err() == nil {
		log.Printf("[app-chat] telegram: typing: %v", err)
	}
	recording, err := line.bot.File(working, message.Voice.ID, voice.MaxOpus)
	if err == nil {
		message.Heard, err = speech.write(working, voice.Opus, recording)
	} else if working.Err() == nil && !errors.Is(err, telegrambot.ErrTooBig) && items[0].Tries+1 < telegramTries {
		log.Printf("[app-chat] telegram: fetch a voice message: %v", err)
		return later(items[0].Tries+1, telegramBackoff(items[0].Tries))
	}
	switch {
	case ctx.Err() != nil:
		return true, false, nil
	case working.Err() != nil: // /dung: what waited is gone
		return true, true, nil
	case errors.Is(err, voice.ErrBusy):
		return later(items[0].Tries, telegramPoll)
	case errors.Is(err, voice.ErrSilent):
		return refuse(telegramVoiceSilent)
	case errors.Is(err, voice.ErrLong), errors.Is(err, telegrambot.ErrTooBig):
		return refuse(telegramVoiceLong)
	case err != nil: // again would end the same
		log.Printf("[app-chat] telegram: a voice message: %v", err)
		return refuse(telegramVoiceFailed)
	}
	written, err := json.Marshal(message)
	if err != nil {
		return true, false, err
	}
	if err := store.TelegramHeard(ctx, item.ID, written); errors.Is(err, appchat.ErrTelegramGone) {
		return true, true, nil
	} else if err != nil {
		return true, false, err
	}
	now, ok, err := line.now(ctx)
	if err != nil || !ok {
		return true, err == nil, err
	}
	heard := message.Heard
	if runes := []rune(heard); len(runes) > telegramHeardMax {
		heard = string(runes[:telegramHeardMax]) + "…"
	}
	// The question goes on without this.
	if err := now.send(ctx, telegramPart{html: fmt.Sprintf(telegramHeard, telegrambot.Escape(heard))}); err != nil && ctx.Err() == nil {
		log.Printf("[app-chat] telegram: show what was heard: %v", err)
	}
	return true, true, nil
}

// stopHearing ends the work on a member's voice message.
func (v *appChatVoice) stopHearing(owner appchat.Owner) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if cancel := v.hearing[owner]; cancel != nil {
		cancel()
	}
}

// telegramUnheard is the first voice message nobody wrote down yet, of those
// before a command.
func telegramUnheard(items []models.AppChatTelegramItem) (models.AppChatTelegramItem, telegrambot.Message, bool) {
	for _, item := range items {
		var message telegrambot.Message
		if json.Unmarshal(item.Message, &message) != nil {
			continue
		}
		if command, _ := telegramCommand(message.Text); command != "" && message.Origin == nil {
			break
		}
		if message.Voice != nil && message.Heard == "" {
			return item, message, true
		}
	}
	return models.AppChatTelegramItem{}, telegrambot.Message{}, false
}

// telegramHelpNow is the help, with what this server can do.
func (a *AppChatAPI) telegramHelpNow() string {
	if !a.speech.ready() {
		return fmt.Sprintf(telegramHelp, "")
	}
	return fmt.Sprintf(telegramHelp, telegramHelpVoice)
}

// telegramWithHeard is a message's own text or caption, then what it says.
func telegramWithHeard(message telegrambot.Message) string {
	return strings.TrimSpace(cmp.Or(message.Text, message.Caption) + "\n" + message.Heard)
}
