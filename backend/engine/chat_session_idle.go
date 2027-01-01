package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
)

// A chat session (Zalo OA, personal Zalo) closes after the silence set on its
// channel. The silence starts when the bot is done with the last message, not
// when that message came: the bot may wait minutes for the rest of what the
// person is writing (conversationturn) and then work on the answer. A message
// therefore holds its session (HoldChatSession) as soon as it is read, and
// settles it (SettleChatSession) when it has been dealt with.
//
// A session can be held more than once: the members of a Zalo OA group share
// one. Each hold has a holder, and the session closes when its silence is over
// and nobody holds it any more.

const (
	// chatSessionGrace is how much longer a session lives than its idle check
	// is due, so that the check still finds it and can tell silence from an end
	// keyword or a handover.
	chatSessionGrace = time.Minute
	// ChatSessionIdleWindow: a session with more time left than this when its
	// idle check runs was used since the check was scheduled.
	ChatSessionIdleWindow = chatSessionGrace + 5*time.Second
	// ChatSessionHold covers the longest collection of a turn and the answer to
	// it, whatever the channel's own timeout.
	ChatSessionHold = conversationturn.MaxAge + chatSessionGrace
	// chatSessionHoldsSuffix: who holds the session, only while someone does.
	chatSessionHoldsSuffix = ":holds"
)

// ChatSessionLife is what is left of a session: ID is empty when none is open.
type ChatSessionLife struct {
	ID   string
	Left time.Duration
}

// IdleCheckIn is when to look whether the session has been silent since.
func (life ChatSessionLife) IdleCheckIn() time.Duration {
	return max(life.Left-chatSessionGrace, 0)
}

// chatSessionLifeScript sets how long the session at KEYS[1] lives, if it is
// still ARGV[1] (any session when empty): until its silence is over and nobody
// holds it. ARGV: the time now, the holder, for how long it holds the session
// from now (0 lets go of it), and the silence that starts now (0 leaves the
// silence that was running), all in milliseconds. KEYS[2] keeps the holders and
// the end of the silence while the session is held; without holders the
// session's own expiry is the end of its silence. It never opens a session.
var chatSessionLifeScript = redis.NewScript(`
local id = redis.call('GET', KEYS[1])
if not id then
	return {'', 0}
end
local left = redis.call('PTTL', KEYS[1])
if ARGV[1] ~= '' and id ~= ARGV[1] then
	return {id, left}
end
local now, holder = tonumber(ARGV[2]), 'by:' .. ARGV[3]
local hold, silence = tonumber(ARGV[4]), tonumber(ARGV[5])
if redis.call('HGET', KEYS[2], 'session') ~= id then
	redis.call('DEL', KEYS[2])
end
local quiet, held, before = now + left, 0, false
local saved = redis.call('HGETALL', KEYS[2])
for i = 1, #saved, 2 do
	local till = tonumber(saved[i + 1])
	if string.sub(saved[i], 1, 3) == 'by:' and till > now then
		before = true
		if saved[i] ~= holder then
			held = math.max(held, till)
		end
	end
end
if silence > 0 then
	quiet = now + silence
elseif before then
	quiet = tonumber(redis.call('HGET', KEYS[2], 'quiet'))
end
if hold > 0 then
	held = math.max(held, now + hold)
	redis.call('HSET', KEYS[2], 'session', id, holder, now + hold)
else
	redis.call('HDEL', KEYS[2], holder)
end
if held > 0 then
	redis.call('HSET', KEYS[2], 'quiet', quiet)
	redis.call('PEXPIRE', KEYS[2], held - now)
else
	redis.call('DEL', KEYS[2])
end
left = math.max(quiet, held) - now
redis.call('PEXPIRE', KEYS[1], left)
if left <= 0 then
	return {'', 0}
end
return {id, left}
`)

func setChatSessionLife(ctx context.Context, key, sessionID, holder string, hold, silence time.Duration) (ChatSessionLife, error) {
	if db.RedisClient == nil {
		return ChatSessionLife{}, errors.New("Redis is required for chat sessions")
	}
	row, err := chatSessionLifeScript.Run(ctx, db.RedisClient, []string{key, key + chatSessionHoldsSuffix}, sessionID,
		time.Now().UnixMilli(), holder, hold.Milliseconds(), silence.Milliseconds()).Slice()
	if err != nil {
		return ChatSessionLife{}, fmt.Errorf("extend chat session: %w", err)
	}
	var life ChatSessionLife
	if len(row) == 2 {
		life.ID, _ = row[0].(string)
		left, _ := row[1].(int64)
		life.Left = time.Duration(left) * time.Millisecond
	}
	return life, nil
}

// HoldChatSession keeps the session at key open while a message of holder is
// collected and answered. The person has just written, so the silence of ttl,
// the channel's own session life, starts anew; ttl is 0 while it is not known
// whether the message is for the bot. It returns the session that is open,
// whoever's it is; only sessionID is held when that is given.
func HoldChatSession(ctx context.Context, key, sessionID, holder string, ttl time.Duration) (ChatSessionLife, error) {
	return setChatSessionLife(ctx, key, sessionID, holder, ChatSessionHold, ttl)
}

// SettleChatSession lets go of sessionID after holder's message has been dealt
// with: the silence of ttl, after which the session closes, starts now. The
// life it returns is empty when sessionID is no longer open.
func SettleChatSession(ctx context.Context, key, sessionID, holder string, ttl time.Duration) (ChatSessionLife, error) {
	life, err := setChatSessionLife(ctx, key, sessionID, holder, 0, ttl)
	if err == nil && life.ID != sessionID {
		return ChatSessionLife{}, nil
	}
	return life, err
}

// LeaveChatSession lets go of the session at key after holder's message turned
// out not to be for the bot: it closes when it would have without that message.
func LeaveChatSession(ctx context.Context, key, holder string) error {
	_, err := setChatSessionLife(ctx, key, "", holder, 0, 0)
	return err
}
