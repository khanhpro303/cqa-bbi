package workers

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// zaloSessionReleaseTimeout bounds the Redis calls that end a turn, which
// still run when the turn itself was cut off.
const zaloSessionReleaseTimeout = 5 * time.Second

// zaloSessionHold keeps the chat's OA session open for one message, from when
// it is read until it is answered (engine/chat_session_idle.go). The sender
// holds it: the members of a group share one session.
type zaloSessionHold struct {
	client *asynq.Client
	// timeout is the session's idle check; its SessionID is the session held.
	timeout SessionTimeoutPayload
	// ttl is the session life set on the channel.
	ttl time.Duration
	// collection names the key under which more of the sender's turn is awaited.
	collection func(sessionID string) string
}

// hold keeps the open session, or only sessionID when that is given. It
// returns the session that is open, "" when none is.
func (h *zaloSessionHold) hold(ctx context.Context, sessionID string) (string, error) {
	if db.RedisClient == nil {
		return "", nil
	}
	life, err := engine.HoldChatSession(ctx, h.timeout.SessionKey, sessionID, h.timeout.ZaloUserID, h.ttl)
	if err != nil {
		return "", fmt.Errorf("hold the Zalo OA session: %w", err)
	}
	if sessionID == "" || life.ID == sessionID {
		h.timeout.SessionID = life.ID
	}
	return life.ID, nil
}

// release is called when the run that handles the message ends; again says that
// it will be tried once more. The session's idle time starts now, unless the
// sender's turn is still being collected or tried: then the session stays held
// for it.
func (h *zaloSessionHold) release(ctx context.Context, again bool) {
	if h.timeout.SessionID == "" || db.RedisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), zaloSessionReleaseTimeout)
	defer cancel()
	key, id := h.timeout.SessionKey, h.timeout.SessionID
	waiting := again
	if !waiting {
		collecting, err := db.RedisClient.Exists(ctx, h.collection(id)).Result()
		waiting = err != nil || collecting > 0
	}
	letGo := engine.SettleChatSession
	if waiting {
		letGo = engine.HoldChatSession
	}
	life, err := letGo(ctx, key, id, h.timeout.ZaloUserID, h.ttl)
	if err != nil {
		log.Printf("[worker] cannot settle session %s: %v", id, err)
		return
	}
	if life.ID != id || h.client == nil {
		return // the turn ended its session, or a newer one took its place
	}
	task, err := NewSessionTimeoutTask(h.timeout)
	if err == nil {
		_, err = h.client.EnqueueContext(ctx, task, asynq.ProcessIn(life.IdleCheckIn()))
	}
	if err != nil {
		log.Printf("[worker] cannot schedule the idle check of session %s: %v", id, err)
	}
}
