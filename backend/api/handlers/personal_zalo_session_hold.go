package handlers

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

// personalZaloSessionReleaseTimeout bounds the Redis calls that end a request,
// which still run when the request itself was cut off.
const personalZaloSessionReleaseTimeout = 5 * time.Second

// Who holds a personal Zalo session (engine.HoldChatSession). The gateway
// handles one turn of a person at a time, except for a text that is too long
// to be part of a turn.
const (
	personalZaloTurnHolder     = "turn"
	personalZaloLongTextHolder = "long-text"
)

// personalZaloSessionHold keeps the open session of a chat alive for one
// message to the bot, from when CQA gets it until it is answered
// (engine/chat_session_idle.go). While the gateway collects the rest of the
// turn it does not ask CQA again, so the hold lasts until the whole turn is
// back.
type personalZaloSessionHold struct {
	queue   *asynq.Client
	session personalZaloSessionConfig
	req     personalZaloChatbotRequest
	holder  string
	staff   bool
	at      time.Time
	turn    personalZaloTurn
	// collecting: the gateway waits for more from the sender.
	collecting bool
}

// personalZaloWritesToBot reports whether the message is known to be for the
// bot: everything 1:1, and in a group what calls the bot or follows such a call
// by staff. Other talk in a group holds no session. Nothing is lost by that:
// in a group a call opens a session by itself.
func personalZaloWritesToBot(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest, staff bool) bool {
	return req.ThreadType != personalZaloThreadGroup || personalZaloGroupMessageAddressed(req, session) ||
		(staff && session.GroupAssistantMode && session.GroupStaffCallOnly && personalZaloStaffFollowupOpen(ctx, req))
}

// holdPersonalZaloSession holds the session of req's sender, if one is open
// and the message is for the bot. The caller releases it.
func (ai personalZaloAI) holdPersonalZaloSession(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest, holder string, staff bool) *personalZaloSessionHold {
	h := &personalZaloSessionHold{queue: ai.queue, session: session, req: req, holder: holder, staff: staff, at: time.Now()}
	if db.RedisClient == nil || (req.ThreadType == personalZaloThreadUser && !session.Managed) || !personalZaloWritesToBot(ctx, session, req, staff) {
		return h
	}
	key := personalZaloSessionKey(req)
	err := reopenPersonalZaloSession(ctx, key, req)
	if err == nil {
		var life engine.ChatSessionLife
		life, err = engine.HoldChatSession(ctx, key, "", holder, session.sessionTTL())
		h.turn = personalZaloTurn{SessionKey: key, SessionID: life.ID}
	}
	if err != nil {
		// planPersonalZaloTurnFor reads the session again and fails the turn.
		log.Printf("[personal-zalo] channel %s: cannot hold the session: %v", req.ChannelID, err)
	}
	return h
}

// use holds the session that turn opened or went on with.
func (h *personalZaloSessionHold) use(ctx context.Context, turn personalZaloTurn) {
	if turn.SessionID == "" {
		return
	}
	h.turn = turn
	if _, err := engine.HoldChatSession(ctx, turn.SessionKey, turn.SessionID, h.holder, h.session.sessionTTL()); err != nil {
		log.Printf("[personal-zalo] channel %s: cannot hold the session: %v", h.req.ChannelID, err)
	}
}

// release is called when the request ends. The session's idle time starts now,
// unless the turn is still being collected: then the session stays held for it.
func (h *personalZaloSessionHold) release(ctx context.Context) {
	if h.turn.SessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), personalZaloSessionReleaseTimeout)
	defer cancel()
	letGo := engine.SettleChatSession
	if h.collecting {
		letGo = engine.HoldChatSession
	}
	life, err := letGo(ctx, h.turn.SessionKey, h.turn.SessionID, h.holder, h.session.sessionTTL())
	if err != nil {
		log.Printf("[personal-zalo] channel %s: cannot settle the session: %v", h.req.ChannelID, err)
		return
	}
	// An end keyword or a handover closed it otherwise.
	if life.ID == h.turn.SessionID && personalZaloTimeoutNoticeWanted(h.session, h.req, h.turn, h.staff) {
		schedulePersonalZaloSessionTimeout(ctx, h.queue, h.session, h.req, h.turn, h.at, life.IdleCheckIn())
	}
}

// reopenPersonalZaloSessionScript puts the session named by the pending goodbye
// (KEYS[2]) back at KEYS[1] for ARGV[1] milliseconds, unless one is open or it
// closed before ARGV[2].
var reopenPersonalZaloSessionScript = redis.NewScript(`
local pending = redis.call('GET', KEYS[2])
if not pending or redis.call('EXISTS', KEYS[1]) == 1 then
	return 0
end
local id, closed = string.match(pending, '^(%Z+)%z%d+%z(%d+)$')
if not id or tonumber(closed) < tonumber(ARGV[2]) then
	return 0
end
redis.call('SET', KEYS[1], id, 'PX', ARGV[1])
redis.call('DEL', KEYS[2])
return 1
`)

// reopenPersonalZaloSession gives a chat its session back when req was written
// before the session closed and only got here now, having waited in the
// gateway, and the goodbye has not gone out yet: now it never will. Whoever
// writes after the close starts anew.
func reopenPersonalZaloSession(ctx context.Context, sessionKey string, req personalZaloChatbotRequest) error {
	written := personalZaloTurnStart(req)
	if written == 0 {
		return nil
	}
	pending := personalZaloGoodbyePendingKey(workers.PersonalZaloSessionTimeoutPayload{SessionKey: sessionKey})
	if err := reopenPersonalZaloSessionScript.Run(ctx, db.RedisClient, []string{sessionKey, pending},
		engine.ChatSessionHold.Milliseconds(), written).Err(); err != nil {
		return fmt.Errorf("reopen a personal Zalo session: %w", err)
	}
	return nil
}

// holdInternbotCollection keeps the sender's session with the Internbot, if one
// is open, until the turn that the gateway collects now is back. Only then is
// it known whether the Internbot has anything to say to it.
func holdInternbotCollection(ctx context.Context, req personalZaloChatbotRequest, mode personalZaloInternbotConfig) {
	if db.RedisClient == nil {
		return
	}
	if _, err := engine.HoldChatSession(ctx, internbotSessionKey(req, mode), "", personalZaloTurnHolder, 0); err != nil {
		log.Printf("[internbot] channel %s: cannot hold the session: %v", req.ChannelID, err)
	}
}

// leaveInternbotSession ends such a hold when the turn has been dealt with. The
// session goes on as before unless the turn used it (internbotScope).
func leaveInternbotSession(ctx context.Context, req personalZaloChatbotRequest, mode personalZaloInternbotConfig) {
	if db.RedisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), personalZaloSessionReleaseTimeout)
	defer cancel()
	if err := engine.LeaveChatSession(ctx, internbotSessionKey(req, mode), personalZaloTurnHolder); err != nil {
		log.Printf("[internbot] channel %s: cannot let go of the session: %v", req.ChannelID, err)
	}
}
