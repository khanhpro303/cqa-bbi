package agenttask

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// ChatWebCalls is how many times one answer of the in-app chat may search or
// open a page: each time costs the company credits.
const ChatWebCalls = 6

// What ends a search of the in-app chat, for the assistant to tell the member.
var (
	ErrChatWebOff   = errors.New("công ty chưa bật tìm web cho chat trong app: nhờ Owner bật ở AI Engines › Đọc web · Firecrawl")
	errChatWebCalls = errors.New("câu trả lời này đã dùng hết số lần tìm và đọc web: trả lời với những gì đã có, nói rõ phần còn thiếu để người dùng hỏi tiếp")
	errChatWebLink  = errors.New("page phải là page_id trong kết quả search_web của cuộc chat này, hoặc link do chính người dùng gửi. Link lấy từ chỗ khác thì gọi search_web với query là link đó, rồi mở theo page_id")
)

// ChatWeb is search_web for one answer of the in-app chat. It opens the same
// pages a task may: what a search of this chat found, and what the member
// wrote. Whether the chat may use the web at all is its caller's to say.
type ChatWeb struct {
	Web                                Web
	TenantID, UserID, ChatID, AnswerID string
}

func chatWebKey(tenantID, chatID string) string { return "app_chat:web:" + tenantID + ":" + chatID }

// ForgetChatWeb drops the links the searches of a deleted chat found.
func ForgetChatWeb(ctx context.Context, tenantID, chatID string) {
	if db.RedisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := db.RedisClient.Del(ctx, chatWebKey(tenantID, chatID)).Err(); err != nil {
		log.Printf("[app-chat] %s: forget its web pages: %v", chatID, err)
	}
}

// Do answers search_web: pages for query, or the text of page.
func (w ChatWeb) Do(ctx context.Context, query, page string) Result {
	if w.Web == nil || db.RedisClient == nil {
		return refuse("unavailable", errWebLater)
	}
	if query = clip(query, maxWebQuery); query == "" && page == "" {
		return refuse("invalid_arguments", errWebArgs)
	}
	ctx, cancel := context.WithTimeout(ctx, webTimeout)
	defer cancel()
	link := ""
	if page != "" {
		var err error
		if link, err = w.link(ctx, page); err != nil {
			return w.failed(err)
		}
		if link == "" {
			return refuse("page_not_allowed", errChatWebLink)
		}
	}
	counter := "app_chat:web_calls:" + w.TenantID + ":" + w.AnswerID
	calls := db.RedisClient.TxPipeline()
	made := calls.Incr(ctx, counter)
	calls.Expire(ctx, counter, time.Hour) // longer than any answer takes
	if _, err := calls.Exec(ctx); err != nil {
		return w.failed(err)
	}
	if made.Val() > ChatWebCalls {
		return refuse("too_many_calls", errChatWebCalls)
	}
	if link != "" {
		read, err := w.Web.Read(ctx, w.TenantID, link)
		if err != nil {
			return w.failed(err)
		}
		return webText(link, read)
	}
	found, err := w.Web.Search(ctx, w.TenantID, query, webPages)
	if err != nil {
		return w.failed(err)
	}
	answer, known := webHits(found)
	if len(known) > 0 {
		key := chatWebKey(w.TenantID, w.ChatID)
		_, err := db.RedisClient.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HSet(ctx, key, known)
			pipe.Expire(ctx, key, webKept)
			return nil
		})
		if err != nil {
			return w.failed(err)
		}
	}
	return ok(answer)
}

// link is the link of page, which a search of the chat found or the member
// wrote; "" when it is neither.
func (w ChatWeb) link(ctx context.Context, page string) (string, error) {
	link := ""
	if asked, bad := knowledge.PageLink(page); bad == nil {
		link, page = asked, webPageID(asked)
	}
	switch found, err := db.RedisClient.HGet(ctx, chatWebKey(w.TenantID, w.ChatID), page).Result(); {
	case err == nil:
		return found, nil
	case !errors.Is(err, redis.Nil):
		return "", err
	case link == "":
		return "", nil
	}
	own, err := agents.IsOwnLink(ctx, w.TenantID, w.UserID, link)
	if err != nil || !own {
		return "", err
	}
	return link, nil
}

// failed keeps what went wrong to the server's log, unless the company or the
// assistant can do something about it.
func (w ChatWeb) failed(err error) Result {
	for code, known := range map[string]error{"web_off": ErrChatWebOff, "web_account": ErrWebAccount, "page_unreadable": ErrWebPage} {
		if errors.Is(err, known) {
			return refuse(code, known)
		}
	}
	log.Printf("[app-chat] %s: search web: %v", w.AnswerID, err)
	return refuse("unavailable", errWebLater)
}
