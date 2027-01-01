package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/telegrambot"
)

const (
	telegramPoll = 3 * time.Second
	// telegramSettle is how long the bot waits for the rest of what is being
	// sent: Telegram delivers an album, a long text or a comment with what is
	// forwarded under it as messages of their own.
	telegramSettle = 1200 * time.Millisecond
	// telegramPace keeps the questions of a member as far apart as the rate
	// limit of the page does.
	telegramPace = 5 * time.Second
	// telegramIdle: a question after this long starts a new chat.
	telegramIdle = 12 * time.Hour
	// telegramAnswers bounds the answers written at once for Telegram, below
	// what the hub takes, so members in the app always get theirs.
	telegramAnswers = 4
	telegramAsides  = 8
	telegramTries   = 8
	telegramQuote   = 4096 // runes of a message replied to: Telegram's longest
)

// appChatTelegram works on what waits on the members' bots, one member at a
// time per bot and one server at a time (appchat.Store.HoldTelegram).
type appChatTelegram struct {
	api    *AppChatAPI
	holder string
	answer chan struct{} // a place for each answer being written
	asides chan struct{} // and for each command and press
	settle time.Duration
	pace   time.Duration

	mu sync.Mutex
	// working has the members being worked on; true: look again, more came.
	working map[appchat.Owner]bool
	asked   map[appchat.Owner]time.Time
}

func newAppChatTelegram(a *AppChatAPI) *appChatTelegram {
	return &appChatTelegram{api: a, holder: uuid.NewString(), answer: make(chan struct{}, telegramAnswers), asides: make(chan struct{}, telegramAsides),
		settle: telegramSettle, pace: telegramPace, working: map[appchat.Owner]bool{}, asked: map[appchat.Owner]time.Time{}}
}

// servedAppChat is the chat RunAppChatTelegram works for: the one with the
// routes, as it holds the running answers.
var servedAppChat atomic.Pointer[AppChatAPI]

// SetAppChat names the chat this process serves.
func SetAppChat(a *AppChatAPI) { servedAppChat.Store(a) }

// RunAppChatTelegram works on what is due on the members' bots, after a restart
// too. It returns when ctx ends.
func RunAppChatTelegram(ctx context.Context) {
	a := servedAppChat.Load()
	if a == nil {
		return
	}
	ticker := time.NewTicker(telegramPoll)
	defer ticker.Stop()
	var pruned time.Time
	for {
		now := time.Now()
		due, err := a.store().TelegramDue(ctx, now)
		for _, owner := range due {
			a.telegram.nudge(owner)
		}
		if now.Sub(pruned) > time.Hour {
			pruned = now
			err = errors.Join(err, a.store().PruneTelegram(ctx, now))
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("[app-chat] telegram unavailable: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// aside runs do beside the work on the bots; false when too much runs already.
func (t *appChatTelegram) aside(do func(ctx context.Context)) bool {
	select {
	case t.asides <- struct{}{}:
	default:
		return false
	}
	go func() {
		defer func() { <-t.asides }()
		defer telegramRecover("a command")
		do(context.Background())
	}()
	return true
}

func telegramRecover(what string) {
	if fault := recover(); fault != nil {
		log.Printf("[app-chat] telegram: %s panicked: %v\n%s", what, fault, debug.Stack())
	}
}

// nudge works on what waits for a member, unless that is being done.
func (t *appChatTelegram) nudge(owner appchat.Owner) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, busy := t.working[owner]; busy {
		t.working[owner] = true
		return
	}
	t.working[owner] = false
	go func() {
		for {
			t.work(context.Background(), owner)
			t.mu.Lock()
			if !t.working[owner] {
				delete(t.working, owner)
				for member, at := range t.asked {
					if time.Since(at) > t.pace {
						delete(t.asked, member)
					}
				}
				t.mu.Unlock()
				return
			}
			t.working[owner] = false
			t.mu.Unlock()
		}
	}()
}

// work goes through what waits for a member until nothing is left or it has to
// wait longer.
func (t *appChatTelegram) work(ctx context.Context, owner appchat.Owner) {
	defer telegramRecover("work")
	store := t.api.store()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if held, err := store.HoldTelegram(ctx, owner, t.holder); err != nil || !held {
		if err != nil {
			log.Printf("[app-chat] telegram: %v", err)
		}
		return
	}
	defer func() {
		if err := store.ReleaseTelegram(context.WithoutCancel(ctx), owner, t.holder); err != nil {
			log.Printf("[app-chat] telegram: %v", err)
		}
	}()
	go func() {
		ticker := time.NewTicker(appchat.TelegramHold / 3)
		defer ticker.Stop()
		lost := time.Now().Add(appchat.TelegramHold)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			held, err := store.HoldTelegram(ctx, owner, t.holder)
			if err == nil && held {
				lost = time.Now().Add(appchat.TelegramHold)
			} else if err == nil || time.Now().After(lost) { // disconnected, or another server's by now
				cancel()
				return
			}
		}
	}()
	for ctx.Err() == nil {
		link, err := store.Telegram(ctx, owner)
		if err != nil {
			if !errors.Is(err, appchat.ErrNotFound) && ctx.Err() == nil {
				log.Printf("[app-chat] telegram: %v", err)
			}
			return
		}
		items, err := store.TelegramItems(ctx, owner)
		if err == nil && len(items) > 0 {
			var more bool
			if more, err = t.step(ctx, link, items); more && err == nil {
				continue
			}
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("[app-chat] telegram: %v", err)
		}
		return
	}
}

// step does the first thing that waits; more: the next can follow now. What is
// to be sent goes before what is to be asked, which waits for the answer
// before it anyway.
func (t *appChatTelegram) step(ctx context.Context, link models.AppChatTelegram, items []models.AppChatTelegramItem) (more bool, err error) {
	at := max(slices.IndexFunc(items, func(i models.AppChatTelegramItem) bool { return i.MessageID != "" }), 0)
	if items[at].DueAt.After(time.Now()) {
		return false, nil
	}
	bot, err := t.api.telegramBot(link)
	if err != nil { // the server's key changed: nothing can be sent with it
		return false, errors.Join(err, t.api.store().SetTelegram(ctx, link.Hook, map[string]any{"problem": telegramTokenGone}), t.api.store().TelegramDone(ctx, telegramIDs(items)...))
	}
	person, err := appChatPerson(ctx, appchat.Owner{TenantID: link.TenantID, UserID: link.UserID})
	if err != nil {
		return false, err
	}
	line := telegramLine{api: t.api, bot: bot, link: link, person: person}
	if items[at].MessageID != "" {
		if !person.mayTelegram() {
			return true, t.api.store().TelegramDone(ctx, items[at].ID)
		}
		return t.deliver(ctx, line, items[at])
	}
	return t.ask(ctx, line, items)
}

func telegramIDs(items []models.AppChatTelegramItem) []uint64 {
	ids := make([]uint64, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}

// ask puts the messages that wait to the assistant, those sent together as one
// question.
func (t *appChatTelegram) ask(ctx context.Context, line telegramLine, items []models.AppChatTelegramItem) (more bool, err error) {
	store := t.api.store()
	if !line.person.mayTelegram() {
		return t.close(ctx, line, items, telegramNotAllowed)
	}
	if settled := items[len(items)-1].CreatedAt.Add(t.settle); time.Now().Before(settled) {
		return telegramSleep(ctx, time.Until(settled)), nil
	}
	if did, more, err := t.hear(ctx, line, items); did {
		return more, err
	}
	question := telegramGather(items)
	if question.command == "new" {
		if err := store.GoOnTelegram(ctx, appChatOwner(line.person), ""); err != nil {
			return false, err
		}
		return t.close(ctx, line, question.items, telegramNewChat)
	}
	if question.text == "" && len(question.files) == 0 {
		return t.close(ctx, line, question.items, telegramUnreadable)
	}
	t.mu.Lock()
	wait := time.Until(t.asked[appChatOwner(line.person)].Add(t.pace))
	t.mu.Unlock()
	if !telegramSleep(ctx, wait) {
		return false, nil
	}
	// Before its files are fetched: an answer in the app may take minutes yet.
	if busy, err := store.Answering(ctx, appChatOwner(line.person)); err != nil || busy {
		return t.refused(ctx, line, question.items, cmp.Or(err, appchat.ErrBusy))
	}
	in := appChatAsk{Text: question.text, heard: question.heard, onTelegram: appchat.AskedOnTelegram(appChatOwner(line.person), telegramIDs(question.items))}
	if in.files, err = line.files(ctx, question.files); err != nil {
		return t.refused(ctx, line, question.items, err)
	}
	if in.Mentions, err = telegramMentions(ctx, line.person, question.text); err != nil {
		return t.refused(ctx, line, question.items, err)
	}
	if in.ChatID, err = line.chat(ctx); err != nil {
		return t.refused(ctx, line, question.items, err)
	}
	select {
	case t.answer <- struct{}{}:
	case <-ctx.Done():
		return false, nil
	}
	// It may have waited long: with the rights of now, if the bot is still theirs.
	line, ok, err := line.now(ctx)
	if err != nil || !ok {
		<-t.answer
		return err == nil, err
	}
	turn, err := t.api.start(ctx, line.person, in)
	if err != nil {
		<-t.answer
		return t.refused(ctx, line, question.items, err)
	}
	t.mu.Lock()
	t.asked[appChatOwner(line.person)] = time.Now()
	t.mu.Unlock()
	go func() {
		defer func() { <-t.answer }()
		t.waitFor(context.Background(), appChatOwner(line.person), turn.answer.ID, 2*appchat.TurnTimeout)
	}()
	return true, nil
}

// waitFor waits until this server no longer works on the answer, at most for
// limit.
func (t *appChatTelegram) waitFor(ctx context.Context, owner appchat.Owner, answerID string, limit time.Duration) {
	live, ok := t.api.hub.Find(owner, answerID)
	if !ok {
		return
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for seen := 0; ; {
		events, changed, ended := live.After(seen)
		seen += len(events)
		if ended {
			return
		}
		select {
		case <-changed:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// telegramSleep waits for d; false when ctx ended first.
func telegramSleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// refused handles a question that was not taken: what may pass is tried again,
// the rest is told to the member in the words of the page.
func (t *appChatTelegram) refused(ctx context.Context, line telegramLine, items []models.AppChatTelegramItem, err error) (more bool, _ error) {
	if ctx.Err() != nil {
		return false, nil
	}
	first := items[0]
	var file *agenttask.GivenFileError
	status, code := appChatErrorCode(err)
	switch {
	case errors.Is(err, appchat.ErrTelegramGone):
		return true, nil
	case errors.As(err, &file):
		code = "at_file_err_" + file.Reason.Code
		if _, ok := appChatWords[code]; !ok {
			code = "at_file_err_other"
		}
		return t.close(ctx, line, items, telegrambot.Escape(appChatWord(code, "name", file.Name)))
	case errors.Is(err, appchat.ErrBusy), errors.Is(err, appchat.ErrFull):
		return false, t.api.store().TelegramLater(ctx, first.ID, first.Tries, time.Now().Add(telegramPoll))
	case errors.Is(err, appchat.ErrNotFound): // the chat was deleted in the app: the next one is new
		if first.Tries == 0 {
			return true, errors.Join(t.api.store().GoOnTelegram(ctx, appChatOwner(line.person), ""), t.api.store().TelegramLater(ctx, first.ID, 1, time.Now()))
		}
	case status != http.StatusInternalServerError, errors.Is(err, agentswitch.ErrOff):
		return t.close(ctx, line, items, telegrambot.Escape(appChatWord("apc_err_"+code)))
	}
	log.Printf("[app-chat] telegram: ask: %v", err)
	if first.Tries+1 >= telegramTries {
		return t.close(ctx, line, items, telegrambot.Escape(appChatWord("apc_err_app_chat_failed")))
	}
	return false, t.api.store().TelegramLater(ctx, first.ID, first.Tries+1, time.Now().Add(telegramBackoff(first.Tries)))
}

func telegramBackoff(tries int) time.Duration { return min(5*time.Second<<tries, 10*time.Minute) }

// close ends items with a word to the member.
func (t *appChatTelegram) close(ctx context.Context, line telegramLine, items []models.AppChatTelegramItem, text string) (more bool, err error) {
	if err := line.send(ctx, telegramPart{html: text}); err != nil && !telegramRefusedText(err) {
		return t.unsent(ctx, line, items, err)
	}
	return true, t.api.store().TelegramDone(ctx, telegramIDs(items)...)
}

// unsent decides what comes of items whose message Telegram did not take.
func (t *appChatTelegram) unsent(ctx context.Context, line telegramLine, items []models.AppChatTelegramItem, err error) (more bool, _ error) {
	if ctx.Err() != nil {
		return false, nil
	}
	store, first := t.api.store(), items[0]
	var refused *telegrambot.Error
	if errors.As(err, &refused) {
		problem := ""
		switch refused.Code {
		case http.StatusTooManyRequests:
			return false, store.TelegramLater(ctx, first.ID, first.Tries, time.Now().Add(max(refused.RetryAfter, time.Second)+time.Second))
		case http.StatusForbidden:
			problem = telegramBlocked
		case http.StatusUnauthorized, http.StatusNotFound:
			problem = telegramTokenGone
		}
		if problem != "" { // the page says so; the answer is in the app
			return true, errors.Join(store.SetTelegram(ctx, line.link.Hook, map[string]any{"problem": problem}), store.TelegramDone(ctx, telegramIDs(items)...))
		}
	}
	log.Printf("[app-chat] telegram: send: %v", err)
	if first.Tries+1 >= telegramTries {
		return true, store.TelegramDone(ctx, telegramIDs(items)...)
	}
	return false, store.TelegramLater(ctx, first.ID, first.Tries+1, time.Now().Add(telegramBackoff(first.Tries)))
}

// deliver sends an answer, once it is written, or a report.
func (t *appChatTelegram) deliver(ctx context.Context, line telegramLine, item models.AppChatTelegramItem) (more bool, err error) {
	store, owner := t.api.store(), appChatOwner(line.person)
	message, err := store.Message(ctx, owner, item.MessageID)
	for typed := (time.Time{}); err == nil && message.Status == appchat.Running; message, err = store.Message(ctx, owner, item.MessageID) {
		if time.Since(typed) > 4*time.Second { // Telegram shows it for five
			typed = time.Now()
			if err := line.bot.Call(ctx, "sendChatAction", gin.H{"chat_id": line.link.AccountID, "action": "typing"}, nil); err != nil && ctx.Err() == nil {
				log.Printf("[app-chat] telegram: typing: %v", err)
			}
		}
		if _, here := t.api.hub.Find(owner, item.MessageID); here {
			t.waitFor(ctx, owner, item.MessageID, 4*time.Second)
		} else {
			telegramSleep(ctx, appchat.Wait)
		}
		if ctx.Err() != nil {
			return false, nil
		}
	}
	if errors.Is(err, appchat.ErrNotFound) { // deleted, or asked again in the app
		return true, store.TelegramDone(ctx, item.ID)
	}
	if err != nil {
		return false, err
	}
	all, err := line.parts(ctx, message)
	if err != nil {
		return false, err
	}
	parts := telegramPlainFrom(all, item.PlainFrom)
	for i := item.Sent; i < len(parts); i++ {
		// The answer took a while, and so does a long one: what was taken from
		// the member meanwhile (the right, the bot, the company) counts.
		now, ok, err := line.now(ctx)
		if err != nil {
			return false, err
		}
		if !ok {
			return true, store.TelegramDone(ctx, item.ID)
		}
		err = now.send(ctx, parts[i])
		if parts[i].rich != "" && telegramRefusedText(err) {
			if err := store.TelegramPlain(ctx, item.ID, i+1); err != nil {
				return false, err
			}
			parts = telegramPlainFrom(all, i+1)
			i--
			continue
		}
		if telegramRefusedText(err) { // it will not be taken later either
			log.Printf("[app-chat] telegram: a part of %s was refused: %v", message.ID, err)
			err = nil
		}
		if err != nil {
			return t.unsent(ctx, line, []models.AppChatTelegramItem{item}, err)
		}
		if err := store.TelegramSent(ctx, item.ID, i+1); err != nil {
			return false, err
		}
		item.Tries = 0
	}
	return true, store.TelegramDone(ctx, item.ID)
}

// command answers one that waits for nothing.
func (t *appChatTelegram) command(ctx context.Context, link models.AppChatTelegram, command string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	line, err := t.line(ctx, link)
	if err == nil {
		var part telegramPart
		switch {
		case !line.person.mayTelegram():
			part.html = telegramNotAllowed
		case command == "stop":
			part.html, err = t.stop(ctx, line)
		case command == "history":
			part, err = line.history(ctx)
		default:
			part.html = t.api.telegramHelpNow()
		}
		if err == nil {
			err = line.send(ctx, part)
		}
	}
	if err != nil {
		log.Printf("[app-chat] telegram: /%s: %v", command, err)
	}
}

func (t *appChatTelegram) line(ctx context.Context, link models.AppChatTelegram) (telegramLine, error) {
	bot, err := t.api.telegramBot(link)
	if err != nil {
		return telegramLine{}, err
	}
	person, err := appChatPerson(ctx, appchat.Owner{TenantID: link.TenantID, UserID: link.UserID})
	return telegramLine{api: t.api, bot: bot, link: link, person: person}, err
}

// stop ends the answer being written for Telegram and drops what waits to be
// asked.
func (t *appChatTelegram) stop(ctx context.Context, line telegramLine) (string, error) {
	store, owner := t.api.store(), appChatOwner(line.person)
	items, err := store.TelegramItems(ctx, owner)
	if err != nil {
		return "", err
	}
	stopped := false
	for _, item := range items {
		if item.MessageID == "" {
			stopped, err = true, store.TelegramDone(ctx, item.ID)
		} else if message, gone := store.Message(ctx, owner, item.MessageID); gone == nil && message.Status == appchat.Running {
			stopped, err = true, t.api.stopAnswer(ctx, owner, message.ID)
		}
		if err != nil {
			return "", err
		}
	}
	t.api.speech.stopHearing(owner)
	if stopped {
		return telegramStopped, nil
	}
	return telegramNothing, nil
}

// press does what a button says: "ok:" and "no:" are for the card with that
// ID, "chat:" goes on in a chat.
func (t *appChatTelegram) press(ctx context.Context, link models.AppChatTelegram, press telegrambot.Callback) {
	kind, id, _ := strings.Cut(press.Data, ":")
	line, err := t.line(ctx, link)
	switch {
	case err != nil:
	case !line.person.mayTelegram():
		err = line.send(ctx, telegramPart{html: telegramNotAllowed})
	case kind == "chat":
		owner := appChatOwner(line.person)
		text := telegramNoChat
		if chat, gone := t.api.store().TelegramChat(ctx, owner, id); gone == nil {
			if err = t.api.store().GoOnTelegram(ctx, owner, id); err == nil {
				text = fmt.Sprintf(telegramGoesOn, telegrambot.Escape(chat.Title))
			}
		}
		if err == nil {
			err = line.send(ctx, telegramPart{html: text})
		}
	case kind == "ok" || kind == "no":
		err = t.pressCard(ctx, line, press.Message.ID, id, kind == "ok")
	}
	if err != nil {
		log.Printf("[app-chat] telegram: a press on %q: %v", kind, err)
	}
}

func (t *appChatTelegram) pressCard(ctx context.Context, line telegramLine, messageID int64, id string, confirmed bool) error {
	owner := appChatOwner(line.person)
	action, err := t.api.store().Action(ctx, owner, id)
	if errors.Is(err, appchat.ErrNotFound) {
		return line.send(ctx, telegramPart{html: telegramNoCard})
	}
	if err != nil {
		return err
	}
	if appchat.ActionStatus(action, time.Now()) != appchat.Pending {
		return line.edit(ctx, messageID, line.card(action, ""))
	}
	note := ""
	if confirmed {
		// The buttons go first, so nobody presses twice.
		doing := action
		doing.Status, doing.UpdatedAt = appchat.Executing, time.Now()
		if err := line.edit(ctx, messageID, line.card(doing, "")); err != nil {
			log.Printf("[app-chat] telegram: %v", err)
		}
		var end appChatEnd
		if action, end, err = t.api.confirmAction(ctx, line.person, id); err == nil && end.code != "" && end.code != "action_closed" {
			if note = end.text; note == "" {
				note = appChatWord("apc_err_" + end.code)
			}
		}
	} else if action, err = t.api.dismissAction(ctx, owner, id); errors.Is(err, appchat.ErrActionClosed) {
		err = nil
	}
	if err != nil {
		_, code := appChatErrorCode(err)
		note = appChatWord("apc_err_" + code)
		if again, gone := t.api.store().Action(context.WithoutCancel(ctx), owner, id); gone == nil {
			action = again
		}
		log.Printf("[app-chat] telegram: card %s: %v", id, err)
	}
	return line.edit(ctx, messageID, line.card(action, note))
}

// telegramQuestion is what waits, read together.
type telegramQuestion struct {
	items   []models.AppChatTelegramItem
	command string // alone in its question
	text    string
	heard   bool // a part of text was spoken
	files   []telegrambot.File
}

// telegramGather reads the first messages that wait, up to a command or what
// one question holds.
func telegramGather(items []models.AppChatTelegramItem) telegramQuestion {
	var q telegramQuestion
	size := int64(0)
	for _, item := range items {
		var message telegrambot.Message
		if json.Unmarshal(item.Message, &message) != nil {
			q.items = append(q.items, item) // nothing can be made of it
			continue
		}
		if command, _ := telegramCommand(message.Text); command != "" && message.Origin == nil {
			if len(q.items) == 0 {
				q.items, q.command = append(q.items, item), command
			}
			return q
		}
		text := telegramWords(message)
		if q.text != "" && text != "" {
			text = q.text + "\n\n" + text
		} else if text == "" {
			text = q.text
		}
		files := q.files
		var added int64
		if message.Document != nil {
			files, added = append(slices.Clone(files), *message.Document), message.Document.Size
		} else if n := len(message.Photo); n > 0 {
			photo := message.Photo[n-1]
			photo.Name = fmt.Sprintf("anh_%d.jpg", message.ID)
			files, added = append(slices.Clone(files), photo), photo.Size
		}
		if len(q.items) > 0 && (utf8.RuneCountInString(text) > appchat.MaxText || len(files) > agenttask.MaxGivenFiles || size+added > agenttask.MaxGivenBytes) {
			return q
		}
		q.items, q.text, q.files, size = append(q.items, item), text, files, size+added
		q.heard = q.heard || message.Heard != ""
	}
	return q
}

// telegramWords is a message as a question. What the member did not write (a
// forwarded message, the one they reply to) has ">" before every line.
func telegramWords(message telegrambot.Message) string {
	text := strings.TrimSpace(telegramText(message))
	if message.Contact != nil {
		text = strings.TrimSpace(message.Contact.First+" "+message.Contact.Last) + ", " + message.Contact.Phone
	}
	if message.Origin != nil {
		if text == "" {
			return ""
		}
		from := telegramForwards
		if name := message.Origin.Name(); name != "" {
			from += " từ " + name
		}
		if telegramHasFile(message) {
			from += telegramWithFile
		}
		return telegramQuoted(from + ":\n" + text)
	}
	if message.Contact != nil {
		return telegramQuoted(telegramContact + ":\n" + text)
	}
	if to := message.ReplyTo; to != nil && text != "" {
		quoted := strings.TrimSpace(telegramText(*to))
		picked := message.Quote != nil && message.Quote.Text != "" && (message.Quote.Manual || quoted == "")
		if picked {
			quoted = message.Quote.Text
		}
		if quoted == "" {
			return telegramQuoted(telegramRepliesTo+telegramWordless+":\n"+telegramKind(*to)) + "\n\n" + text
		}
		head := telegramRepliesTo
		if telegramHasFile(*to) && !picked {
			head += telegramWithFile
		}
		text = telegramReplying(head, quoted, text)
	}
	return text
}

// The first line of what telegramQuoted marks says whose words they are.
const (
	telegramRepliesTo = "Trả lời tin"
	telegramForwards  = "Tin chuyển tiếp"
	telegramContact   = "Danh bạ"
	telegramCut       = " (chỉ còn đoạn đầu)"
	telegramWordless  = " không có chữ"
	telegramWithFile  = " (kèm ảnh hay file)"
)

func telegramHasFile(message telegrambot.Message) bool {
	return len(message.Photo) > 0 || message.Document != nil || message.Video != nil || message.Audio != nil
}

// telegramReplying puts the message replied to over the reply, whole unless
// one question cannot hold both.
func telegramReplying(head, quoted, reply string) string {
	whole := telegramQuoted(head+":\n"+quoted) + "\n\n" + reply
	runes, over := []rune(quoted), utf8.RuneCountInString(whole)-appchat.MaxText
	if over <= 0 && len(runes) <= telegramQuote {
		return whole
	}
	keep := min(telegramQuote, len(runes)-max(over, 0)-len([]rune(telegramCut))-1)
	return telegramQuoted(head+telegramCut+":\n"+string(runes[:max(keep, 0)])+"…") + "\n\n" + reply
}

// telegramKind says what a message without text is.
func telegramKind(message telegrambot.Message) string {
	switch {
	case message.Voice != nil:
		return "(tin thoại)"
	case len(message.Photo) > 0:
		return "(ảnh)"
	case message.Document != nil:
		return "(file " + message.Document.Name + ")"
	case message.Contact != nil:
		return "(danh bạ)"
	}
	return "(loại tin không đọc lại được)"
}

// telegramBlock is what telegramQuoted marked in a question.
type telegramBlock struct{ from, text string }

// source is its text to be sent on, or why it cannot be.
func (b telegramBlock) source() (text, why string) {
	switch {
	case strings.HasSuffix(b.from, telegramCut):
		return "", messageSourceCut
	case strings.HasSuffix(b.from, telegramWordless), strings.HasSuffix(b.from, telegramWithFile):
		return "", messageSourceNoun
	case telegramIsCard(b.text):
		return "", messageSourceFrame
	}
	return sourceWords(b.text)
}

// telegramIsCard reports whether text is a card of an action (telegramLine.card).
func telegramIsCard(text string) bool {
	head, _, _ := strings.Cut(text, "\n")
	_, status, ok := strings.Cut(head, " · ")
	return ok && slices.ContainsFunc([]string{appchat.Pending, "expired", appchat.Executing, appchat.Succeeded, appchat.Refused, appchat.Unknown, appchat.Dismissed},
		func(s string) bool { return status == appChatWord("apc_act_"+s) })
}

// telegramQuotes reads the blocks telegramQuoted made back out of a question.
func telegramQuotes(text string) (blocks []telegramBlock) {
	var lines []string
	end := func() {
		if len(lines) == 0 {
			return
		}
		block := telegramBlock{from: "tin được trích", text: strings.Join(lines, "\n")}
		if from, ok := strings.CutSuffix(lines[0], ":"); ok && slices.ContainsFunc([]string{telegramRepliesTo, telegramForwards, telegramContact},
			func(head string) bool { return strings.HasPrefix(from, head) }) {
			block = telegramBlock{from: from, text: strings.Join(lines[1:], "\n")}
		}
		block.text = strings.TrimSpace(block.text)
		blocks, lines = append(blocks, block), nil
	}
	for line := range strings.SplitSeq(text, "\n") {
		if words, ok := strings.CutPrefix(line, ">"); ok {
			lines = append(lines, strings.TrimPrefix(words, " "))
			continue
		}
		end()
	}
	end()
	return blocks
}

func telegramText(message telegrambot.Message) string {
	if message.Heard != "" {
		return telegramWithHeard(message)
	}
	if message.Text != "" {
		return message.Text
	}
	return message.Caption
}

var telegramLines = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

func telegramQuoted(text string) string {
	return "> " + strings.ReplaceAll(telegramLines.Replace(text), "\n", "\n> ")
}

// telegramOwnText is a question without the lines telegramQuoted made.
func telegramOwnText(text string) string {
	var own []string
	for line := range strings.SplitSeq(text, "\n") {
		if !strings.HasPrefix(line, ">") {
			own = append(own, line)
		}
	}
	return strings.Join(own, "\n")
}

// telegramMentions are the agents the member names with "@", which the page
// lets them pick from a list.
func telegramMentions(ctx context.Context, person workspacePerson, text string) ([]string, error) {
	text = telegramOwnText(text)
	if !strings.Contains(text, "@") {
		return nil, nil
	}
	agents, err := appChatAgents(ctx, person)
	return telegramTagged(text, agents), err
}

// telegramTagged lists the agents tagged in text. An "@" within a word is an
// address, and of names that begin alike the longest is meant, as on the page
// (tagging.ts).
func telegramTagged(text string, agents []appChatAgent) (ids []string) {
	agents = slices.Clone(agents)
	slices.SortStableFunc(agents, func(a, b appChatAgent) int { return len(b.Name) - len(a.Name) })
	text = strings.ToLower(text)
	inWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for at, r := range text {
		if before, _ := utf8.DecodeLastRuneInString(text[:at]); r != '@' || at > 0 && !unicode.IsSpace(before) {
			continue
		}
		for _, agent := range agents {
			rest, ok := strings.CutPrefix(text[at+1:], strings.ToLower(agent.Name))
			if next, _ := utf8.DecodeRuneInString(rest); !ok || agent.Name == "" || rest != "" && inWord(next) {
				continue
			}
			if !slices.Contains(ids, agent.ID) {
				ids = append(ids, agent.ID)
			}
			break
		}
	}
	return ids
}
