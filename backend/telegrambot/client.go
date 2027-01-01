// Package telegrambot talks to the Telegram Bot API as one bot, and turns an
// answer written in Markdown into what Telegram shows.
package telegrambot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// API is Telegram's address; tests put their own server there.
var API = "https://api.telegram.org"

var tokenPattern = regexp.MustCompile(`(?:^|[^0-9A-Za-z_-])([0-9]{5,20}:[A-Za-z0-9_-]{30,64})(?:$|[^A-Za-z0-9_-])`)

// TokenIn finds the token in what someone pasted: the token alone, or the
// whole message @BotFather sent it in. "" when there is none.
func TokenIn(text string) string {
	if found := tokenPattern.FindStringSubmatch(text); found != nil {
		return found[1]
	}
	return ""
}

// Error is Telegram's refusal of a call.
type Error struct {
	Code        int
	Description string
	// RetryAfter is how long Telegram asks to wait, when it does.
	RetryAfter time.Duration
}

func (e *Error) Error() string { return fmt.Sprintf("telegram: %d %s", e.Code, e.Description) }

// ErrUnreachable: no answer from Telegram. What the HTTP client says is left
// out, as it names the address, which holds the token.
var ErrUnreachable = errors.New("telegram: could not be reached")

// ErrTooBig: the file is larger than asked for.
var ErrTooBig = errors.New("telegram: the file is too big")

// client follows no redirect: the address holds the token.
var client = &http.Client{
	Timeout:       40 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Bot is a bot by its token.
type Bot struct{ Token string }

// Call runs a method of the Bot API; result, when not nil, gets what it
// returns.
func (b Bot) Call(ctx context.Context, method string, params, result any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	data, status, err := b.do(ctx, http.MethodPost, "/bot"+b.Token+"/"+method, bytes.NewReader(body), 1<<20)
	if err != nil {
		return err
	}
	var answer struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return &Error{Code: status, Description: "unreadable answer"}
	}
	if !answer.OK {
		return &Error{Code: answer.Code, Description: strings.ReplaceAll(answer.Description, b.Token, "[token]"),
			RetryAfter: time.Duration(answer.Parameters.RetryAfter) * time.Second}
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(answer.Result, result)
}

// File reads a file someone sent the bot, of at most limit bytes.
func (b Bot) File(ctx context.Context, id string, limit int64) ([]byte, error) {
	var file struct {
		Path string `json:"file_path"`
		Size int64  `json:"file_size"`
	}
	if err := b.Call(ctx, "getFile", map[string]any{"file_id": id}, &file); err != nil {
		return nil, err
	}
	if file.Size > limit {
		return nil, ErrTooBig
	}
	data, status, err := b.do(ctx, http.MethodGet, "/file/bot"+b.Token+"/"+strings.TrimLeft(file.Path, "/"), nil, limit+1)
	switch {
	case err != nil:
		return nil, err
	case status != http.StatusOK:
		return nil, &Error{Code: status, Description: "the file was not served"}
	case int64(len(data)) > limit:
		return nil, ErrTooBig
	}
	return data, nil
}

func (b Bot) do(ctx context.Context, method, path string, body io.Reader, limit int64) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, method, API+path, body)
	if err != nil {
		return nil, 0, ErrUnreachable
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, ErrUnreachable
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit))
	if err != nil {
		return nil, 0, ErrUnreachable
	}
	return data, response.StatusCode, nil
}

// What Telegram sends, as far as the app reads it.

// Update is one thing that happened.
type Update struct {
	ID       int64     `json:"update_id"`
	Message  *Message  `json:"message"`
	Callback *Callback `json:"callback_query"`
}

// Callback is a press on a button under a message of the bot.
type Callback struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// User is a Telegram account.
type User struct {
	ID       int64  `json:"id"`
	IsBot    bool   `json:"is_bot"`
	First    string `json:"first_name"`
	Last     string `json:"last_name"`
	Username string `json:"username"`
}

// FullName is what the account calls itself.
func (u User) FullName() string { return strings.TrimSpace(u.First + " " + u.Last) }

// Chat is where a message is.
type Chat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// Message is a message, by its text or caption and what it carries.
type Message struct {
	ID       int64      `json:"message_id"`
	From     User       `json:"from"`
	Chat     Chat       `json:"chat"`
	Text     string     `json:"text"`
	Caption  string     `json:"caption"`
	Photo    []File     `json:"photo"`
	Document *File      `json:"document"`
	Video    *File      `json:"video"`
	Audio    *File      `json:"audio"`
	Voice    *Voice     `json:"voice"`
	Contact  *Contact   `json:"contact"`
	Origin   *Origin    `json:"forward_origin"`
	ReplyTo  *Message   `json:"reply_to_message"`
	Quote    *TextQuote `json:"quote"`
	// Heard is what the app wrote down of Voice; Telegram does not send it.
	Heard string `json:"cqa_heard,omitempty"`
}

// File is a document, or one size of a photo; the last size is the largest.
type File struct {
	ID   string `json:"file_id"`
	Name string `json:"file_name"`
	Size int64  `json:"file_size"`
}

// Voice is a voice message: Opus in an Ogg file.
type Voice struct {
	ID       string `json:"file_id"`
	Duration int    `json:"duration"` // seconds
	Size     int64  `json:"file_size"`
}

// Contact is a shared contact.
type Contact struct {
	Phone string `json:"phone_number"`
	First string `json:"first_name"`
	Last  string `json:"last_name"`
}

// TextQuote is the part of the message replied to that was picked.
type TextQuote struct {
	Text string `json:"text"`
	// Manual: the sender picked it. Telegram may add one by itself.
	Manual bool `json:"is_manual"`
}

// Origin is where a forwarded message comes from.
type Origin struct {
	User   *User  `json:"sender_user"`
	Hidden string `json:"sender_user_name"`
	Sender *Chat  `json:"sender_chat"`
	Chat   *Chat  `json:"chat"`
}

// Name is who wrote the forwarded message, "" when Telegram does not say.
func (o Origin) Name() string {
	switch {
	case o.User != nil:
		return o.User.FullName()
	case o.Hidden != "":
		return o.Hidden
	case o.Sender != nil:
		return o.Sender.Title
	case o.Chat != nil:
		return o.Chat.Title
	}
	return ""
}
