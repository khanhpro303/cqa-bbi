package handlers

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/telegrambot"
)

// The in-app chat on Telegram. A member makes a bot of their own at @BotFather
// and gives the chat its token; the bot then answers the one Telegram account
// they opened it with. It is the same chat: the same engine, tools, limits and
// rights, the same history in the app, and a write still waits for a press on
// its card. This file connects bots and takes what Telegram delivers;
// app_chat_telegram_work.go asks and answers, app_chat_telegram_say.go words it.

const (
	telegramHookPath = "/api/v1/webhooks/telegram/"
	// telegramPairFor is how long the link that opens the bot works.
	telegramPairFor = 15 * time.Minute
	telegramUpdate  = 1 << 20 // bytes
)

// mayTelegram reports whether the owner lets the member use the chat there.
func (p workspacePerson) mayTelegram() bool { return p.may(models.PermAppChatTelegram, "w") }

// appChatPerson is a member acting through their bot, with the rights they
// have now; none when they left the company.
func appChatPerson(ctx context.Context, owner appchat.Owner) (workspacePerson, error) {
	person := workspacePerson{tenantID: owner.TenantID, userID: owner.UserID, from: "telegram"}
	var err error
	if person.agentTaskGrant, err = agentTaskPerson(ctx, owner.TenantID, owner.UserID); err != nil || person.role == "" {
		return person, err
	}
	return person, db.DB.WithContext(ctx).Model(&models.User{}).Select("email").Where("id = ?", owner.UserID).Take(&person.email).Error
}

func (a *AppChatAPI) telegramBot(link models.AppChatTelegram) (telegrambot.Bot, error) {
	token, err := pkg.DecryptFromBase64(link.Token, a.cfg.EncryptionKey)
	return telegrambot.Bot{Token: string(token)}, err
}

// telegramSecret is what Telegram shows with every delivery for a hook.
func (a *AppChatAPI) telegramSecret(hook string) string {
	mac := hmac.New(sha256.New, []byte(a.cfg.EncryptionKey))
	mac.Write([]byte("app-chat-telegram:" + hook))
	return hex.EncodeToString(mac.Sum(nil))
}

func telegramRandom() string {
	var b [16]byte
	rand.Read(b[:]) // never fails
	return hex.EncodeToString(b[:])
}

// telegramAddress is where Telegram reaches this app, "" when it cannot: it
// calls public https addresses only.
func telegramAddress(c *gin.Context, tenantID string) string {
	for _, base := range []string{notifications.ConfiguredAppBaseURL(tenantID), getBaseURL(c)} {
		if at, err := url.Parse(strings.TrimSpace(base)); err == nil && at.Scheme == "https" && at.Host != "" {
			return "https://" + at.Host + strings.TrimRight(at.Path, "/")
		}
	}
	return ""
}

// appChatTelegramJSON is the member's bot for the page.
type appChatTelegramJSON struct {
	// Allowed: the owner lets them use the chat on Telegram.
	Allowed bool             `json:"allowed"`
	Bot     *telegramBotJSON `json:"bot"`
}

type telegramBotJSON struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	// Account is who the bot answers, once they opened it.
	Paired  bool   `json:"paired"`
	Account string `json:"account"`
	// Link opens the bot and tells it who they are, until Until.
	Link    string     `json:"link"`
	Until   *time.Time `json:"until,omitempty"`
	Problem string     `json:"problem,omitempty"`
}

func (a *AppChatAPI) telegramShow(c *gin.Context) {
	person := requestPerson(c)
	view := appChatTelegramJSON{Allowed: person.mayTelegram()}
	link, err := a.store().Telegram(c.Request.Context(), appChatOwner(person))
	if err != nil && !errors.Is(err, appchat.ErrNotFound) {
		appChatFail(c, err)
		return
	}
	if err == nil {
		view.Bot = &telegramBotJSON{Username: link.Username, Name: link.Name, Paired: link.AccountID != 0, Account: link.AccountName,
			Link: "https://t.me/" + link.Username, Problem: link.Problem}
		if !view.Bot.Paired && link.PairUntil != nil && link.PairUntil.After(time.Now()) {
			view.Bot.Link += "?start=" + link.PairCode
			view.Bot.Until = link.PairUntil
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, view)
}

func (a *AppChatAPI) telegramStatus(c *gin.Context) { a.telegramShow(c) }

// telegramRefuse answers with a code the page has words for (apc_err_…).
func telegramRefuse(c *gin.Context, status int, code string) { c.JSON(status, gin.H{"error": code}) }

// telegramFail words what Telegram said to a call made for the page.
func telegramFail(c *gin.Context, err error) {
	var refused *telegrambot.Error
	if errors.As(err, &refused) && (refused.Code == http.StatusUnauthorized || refused.Code == http.StatusNotFound) {
		telegramRefuse(c, http.StatusBadRequest, "telegram_token")
		return
	}
	log.Printf("[app-chat] telegram: %v", err)
	telegramRefuse(c, http.StatusBadGateway, "telegram_unreachable")
}

// telegramConnect takes the token of the member's bot and has Telegram bring
// what is written to it here.
func (a *AppChatAPI) telegramConnect(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	if !person.mayTelegram() {
		telegramRefuse(c, http.StatusForbidden, "telegram_not_allowed")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if c.ShouldBindJSON(&in) != nil {
		appChatFail(c, appchat.ErrInvalid)
		return
	}
	bot := telegrambot.Bot{Token: telegrambot.TokenIn(in.Token)}
	if bot.Token == "" {
		telegramRefuse(c, http.StatusBadRequest, "telegram_token")
		return
	}
	base := telegramAddress(c, person.tenantID)
	if base == "" {
		telegramRefuse(c, http.StatusConflict, "telegram_address")
		return
	}
	var me telegrambot.User
	if err := bot.Call(ctx, "getMe", gin.H{}, &me); err != nil {
		telegramFail(c, err)
		return
	}
	// A bot that brings its messages elsewhere works for something else. One
	// with an address of this app is free, whatever the address was then: a new
	// password forgets a bot here and not at Telegram.
	var hooked struct {
		URL string `json:"url"`
	}
	if err := bot.Call(ctx, "getWebhookInfo", gin.H{}, &hooked); err != nil {
		telegramFail(c, err)
		return
	}
	if hooked.URL != "" && !strings.Contains(hooked.URL, telegramHookPath) {
		telegramRefuse(c, http.StatusConflict, "telegram_bot_used")
		return
	}
	sealed, err := pkg.EncryptToBase64([]byte(bot.Token), a.cfg.EncryptionKey)
	if err != nil {
		appChatFail(c, err)
		return
	}
	owner := appChatOwner(person)
	before, err := a.store().Telegram(ctx, owner)
	if err != nil && !errors.Is(err, appchat.ErrNotFound) {
		appChatFail(c, err)
		return
	}
	until := time.Now().UTC().Add(telegramPairFor).Truncate(time.Second)
	link := models.AppChatTelegram{TenantID: owner.TenantID, UserID: owner.UserID, BotID: me.ID, Username: me.Username, Name: cmp.Or(me.FullName(), me.Username),
		Token: sealed, Hook: telegramRandom(), PairCode: telegramRandom(), PairUntil: &until}
	// Saved first: a delivery for a hook nobody knows ends it.
	if err := a.store().ConnectTelegram(ctx, link); errors.Is(err, appchat.ErrTelegramTaken) {
		telegramRefuse(c, http.StatusConflict, "telegram_bot_taken")
		return
	} else if err != nil {
		appChatFail(c, err)
		return
	}
	if err := bot.Call(ctx, "setWebhook", gin.H{"url": base + telegramHookPath + link.Hook, "secret_token": a.telegramSecret(link.Hook),
		"allowed_updates": []string{"message", "callback_query"}, "max_connections": 1, "drop_pending_updates": true}, nil); err != nil {
		if err := a.store().ForgetTelegram(context.WithoutCancel(ctx), owner, link.Hook); err != nil {
			log.Printf("[app-chat] telegram: forget the bot: %v", err)
		}
		telegramFail(c, err)
		return
	}
	if err := bot.Call(ctx, "setMyCommands", gin.H{"commands": telegramCommands}, nil); err != nil {
		log.Printf("[app-chat] telegram: name the commands: %v", err) // they work all the same
	}
	if before.BotID != 0 && before.BotID != link.BotID {
		a.telegramUnhook(ctx, before)
	}
	a.telegramShow(c)
}

// telegramPair makes a new link for a bot nobody opened in time.
func (a *AppChatAPI) telegramPair(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	if !person.mayTelegram() {
		telegramRefuse(c, http.StatusForbidden, "telegram_not_allowed")
		return
	}
	link, err := a.store().Telegram(ctx, appChatOwner(person))
	if err == nil && link.AccountID == 0 {
		err = a.store().SetTelegram(ctx, link.Hook, map[string]any{"pair_code": telegramRandom(), "pair_until": time.Now().UTC().Add(telegramPairFor).Truncate(time.Second)})
	}
	if err != nil {
		appChatFail(c, err)
		return
	}
	a.telegramShow(c)
}

func (a *AppChatAPI) telegramDisconnect(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	link, err := a.store().Telegram(ctx, appChatOwner(person))
	if err == nil {
		err = a.store().ForgetTelegram(ctx, appChatOwner(person), link.Hook)
	}
	if err != nil && !errors.Is(err, appchat.ErrNotFound) {
		appChatFail(c, err)
		return
	}
	if err == nil {
		person.log("app_chat.telegram_disconnected", "app_chat_telegram", strconv.FormatInt(link.BotID, 10), "@"+link.Username)
		a.telegramUnhook(ctx, link)
	}
	a.telegramShow(c)
}

// telegramUnhook stops Telegram's deliveries for a bot that is not used any
// more. When this fails, its next delivery is answered with the same.
func (a *AppChatAPI) telegramUnhook(ctx context.Context, link models.AppChatTelegram) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	bot, err := a.telegramBot(link)
	if err == nil {
		err = bot.Call(ctx, "deleteWebhook", gin.H{"drop_pending_updates": true}, nil)
	}
	if err != nil {
		log.Printf("[app-chat] telegram: end the deliveries of bot %d: %v", link.BotID, err)
	}
}

// TelegramWebhook takes one update of one bot. Telegram delivers the next when
// this one is answered, and repeats one that was not: a message is written
// down here and worked on elsewhere. The answer can itself be a call.
func (a *AppChatAPI) TelegramWebhook(c *gin.Context) {
	ctx, hook := c.Request.Context(), c.Param("hook")
	if !hmac.Equal([]byte(c.GetHeader("X-Telegram-Bot-Api-Secret-Token")), []byte(a.telegramSecret(hook))) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, telegramUpdate))
	var update telegrambot.Update
	if err != nil || json.Unmarshal(body, &update) != nil {
		c.JSON(http.StatusOK, gin.H{}) // again would be no better
		return
	}
	link, err := a.store().TelegramHook(ctx, hook)
	if errors.Is(err, appchat.ErrNotFound) {
		c.JSON(http.StatusOK, gin.H{"method": "deleteWebhook"})
		return
	}
	if err != nil {
		log.Printf("[app-chat] telegram: %v", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "try_again"})
		return
	}
	answer, err := a.telegramTake(ctx, link, update)
	if err != nil {
		log.Printf("[app-chat] telegram: %v", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "try_again"})
		return
	}
	c.JSON(http.StatusOK, answer)
}

// telegramTake handles an update and returns the call to answer it with.
func (a *AppChatAPI) telegramTake(ctx context.Context, link models.AppChatTelegram, update telegrambot.Update) (gin.H, error) {
	if press := update.Callback; press != nil {
		if link.AccountID == 0 || press.From.ID != link.AccountID || press.Message == nil {
			return gin.H{}, nil
		}
		answer := gin.H{"method": "answerCallbackQuery", "callback_query_id": press.ID}
		if !a.telegram.aside(func(ctx context.Context) { a.telegram.press(ctx, link, *press) }) {
			answer["text"] = telegramBusy
		}
		return answer, nil
	}
	message := update.Message
	if message == nil || message.Chat.Type != "private" || message.From.IsBot || message.From.ID == 0 {
		return gin.H{}, nil
	}
	say := func(text string) gin.H {
		return gin.H{"method": "sendMessage", "chat_id": message.Chat.ID, "text": text, "parse_mode": "HTML", "link_preview_options": gin.H{"is_disabled": true}}
	}
	command, argument := telegramCommand(message.Text)
	if link.AccountID == 0 {
		person, err := appChatPerson(ctx, appchat.Owner{TenantID: link.TenantID, UserID: link.UserID})
		if err != nil {
			return nil, err
		}
		if command != "start" || !person.mayTelegram() {
			return say(telegramNotPaired), nil
		}
		name := cmp.Or(message.From.FullName(), message.From.Username)
		if message.From.Username != "" {
			name += " (@" + message.From.Username + ")"
		}
		paired, err := a.store().PairTelegram(ctx, link.Hook, argument, message.From.ID, name)
		if err != nil {
			return nil, err
		}
		if !paired {
			return say(telegramNotPaired), nil
		}
		person.log("app_chat.telegram_connected", "app_chat_telegram", strconv.FormatInt(link.BotID, 10), "@"+link.Username+" · "+name)
		return say(fmt.Sprintf(telegramWelcome, telegrambot.Escape(a.personName(ctx, person)))), nil
	}
	if message.From.ID != link.AccountID {
		if command == "start" {
			return say(telegramStranger), nil
		}
		return gin.H{}, nil
	}
	switch command {
	case "start", "help", "history", "stop":
		// These do not wait behind an answer being written.
		if !a.telegram.aside(func(ctx context.Context) { a.telegram.command(ctx, link, command) }) {
			return say(telegramBusy), nil
		}
		return gin.H{}, nil
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	queued, err := a.store().QueueTelegram(ctx, link.Hook, message.From.ID, update.ID, encoded)
	if errors.Is(err, appchat.ErrTelegramFull) {
		return say(telegramFullText), nil
	}
	if err != nil {
		return nil, err
	}
	if queued {
		a.telegram.nudge(appchat.Owner{TenantID: link.TenantID, UserID: link.UserID})
	}
	return gin.H{}, nil
}

// telegramCommand reads "/command argument"; "" for any other text.
func telegramCommand(text string) (command, argument string) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	first, rest, _ := strings.Cut(text, " ")
	first, _, _ = strings.Cut(strings.ToLower(first[1:]), "@") // /moi@ten_bot
	switch first {
	case "start":
		command = "start"
	case "moi", "new":
		command = "new"
	case "lichsu", "history":
		command = "history"
	case "dung", "stop":
		command = "stop"
	case "trogiup", "help":
		command = "help"
	}
	return command, strings.TrimSpace(rest)
}
