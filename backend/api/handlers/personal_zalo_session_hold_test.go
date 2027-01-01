package handlers

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

func holdTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	return client
}

func sessionLivesFor(t *testing.T, when, key string, want time.Duration) {
	t.Helper()
	if left := db.RedisClient.PTTL(context.Background(), key).Val(); left > want || left < want-2*time.Second {
		t.Errorf("%s the session has %v left, want %v", when, left, want)
	}
}

// What calls the bot in a group goes on with the sender's session; what people
// say to each other leaves it as it is, however much they write.
func TestPersonalZaloSessionHoldInGroups(t *testing.T) {
	client := holdTestRedis(t)
	const nearlyOver = 10 * time.Second
	for _, tc := range []struct {
		name              string
		text              string
		minutes           int
		staff, followup   bool
		collecting        bool
		during, afterward time.Duration
	}{
		{"talk among people", "chiều giao nhé", 30, false, false, false, nearlyOver, nearlyOver},
		{"talk that is collected", "chiều giao nhé", 30, false, false, true, nearlyOver, nearlyOver},
		{"a call for the bot", "Bull ơi còn hàng không", 30, false, false, false, 30 * time.Minute, 30 * time.Minute},
		{"a call that is collected", "Bull ơi còn hàng không", 30, false, false, true, 30 * time.Minute, 30 * time.Minute},
		{"a short timeout", "Bull ơi còn hàng không", 5, false, false, false, engine.ChatSessionHold, 5 * time.Minute},
		{"a short timeout while collecting", "Bull ơi còn hàng không", 5, false, false, true, engine.ChatSessionHold, engine.ChatSessionHold},
		{"staff who go on after a call", "size L thì sao", 30, true, true, false, 30 * time.Minute, 30 * time.Minute},
		{"staff who talk to the customer", "size L thì sao", 30, true, false, false, nearlyOver, nearlyOver},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := personalZaloSessionConfig{SessionTimeoutMinutes: tc.minutes, GroupAssistantMode: true, GroupStaffCallOnly: true, GroupBotNames: "Bull"}
			req := personalZaloChatbotRequest{TenantID: uuid.NewString(), ChannelID: uuid.NewString(), AccountExternalID: "123",
				ThreadType: personalZaloThreadGroup, ThreadID: "999", SenderID: "456", MessageID: "1", Text: tc.text, SentAt: time.Now()}
			key := personalZaloSessionKey(req)
			t.Cleanup(func() {
				_ = engine.ClearSessionState(context.Background(), key)
				_ = client.Del(context.Background(), key+personalZaloStaffSuffix).Err()
			})
			client.Set(t.Context(), key, "s1", nearlyOver)
			if tc.followup {
				client.Set(t.Context(), key+personalZaloStaffSuffix, personalZaloStaffFollowupValue("s1", time.Now().Add(time.Minute)), time.Minute)
			}
			hold := personalZaloAI{}.holdPersonalZaloSession(t.Context(), session, req, personalZaloTurnHolder, tc.staff)
			hold.collecting = tc.collecting
			sessionLivesFor(t, "before the answer", key, tc.during)
			hold.release(t.Context())
			sessionLivesFor(t, "after it", key, tc.afterward)
		})
	}
}

// A text too long for a turn is answered on its own: it neither ends the wait
// for a turn that is being collected, nor keeps the session longer than usual.
func TestPersonalZaloSessionHoldForLongText(t *testing.T) {
	client := holdTestRedis(t)
	session := personalZaloSessionConfig{SessionTimeoutMinutes: 5, Managed: true}
	req := personalZaloChatbotRequest{TenantID: uuid.NewString(), ChannelID: uuid.NewString(), AccountExternalID: "123",
		ThreadType: personalZaloThreadUser, ThreadID: "456", SenderID: "456", MessageID: "1", Text: "còn hàng không", SentAt: time.Now()}
	key := personalZaloSessionKey(req)
	t.Cleanup(func() { _ = engine.ClearSessionState(context.Background(), key) })
	client.Set(t.Context(), key, "s1", 10*time.Second)
	message := func(holder string, collecting bool) {
		hold := personalZaloAI{}.holdPersonalZaloSession(t.Context(), session, req, holder, true)
		hold.collecting = collecting
		hold.release(t.Context())
	}
	message(personalZaloLongTextHolder, false)
	sessionLivesFor(t, "after the long text", key, 5*time.Minute)
	message(personalZaloTurnHolder, true)
	message(personalZaloLongTextHolder, false)
	sessionLivesFor(t, "with a turn collected", key, engine.ChatSessionHold)
	message(personalZaloTurnHolder, false)
	sessionLivesFor(t, "after that turn", key, 5*time.Minute)
}

// Only what was written before the session closed brings it back.
func TestPersonalZaloSessionHoldReopens(t *testing.T) {
	client := holdTestRedis(t)
	closedAt := time.Now().Add(-time.Minute)
	for name, tc := range map[string]struct {
		sentAt   time.Time
		pending  func(workers.PersonalZaloSessionTimeoutPayload) string
		open, id string
	}{
		"written before the close":     {sentAt: closedAt.Add(-time.Second), id: "s1"},
		"written after it":             {sentAt: closedAt.Add(time.Second)},
		"without a time":               {},
		"a newer session is open":      {sentAt: closedAt.Add(-time.Second), open: "s2", id: "s2"},
		"no goodbye is pending":        {sentAt: closedAt.Add(-time.Second), pending: func(workers.PersonalZaloSessionTimeoutPayload) string { return "" }},
		"closed by the version before": {sentAt: closedAt.Add(-time.Second), pending: func(p workers.PersonalZaloSessionTimeoutPayload) string { return p.SessionID + "\x001" }},
	} {
		t.Run(name, func(t *testing.T) {
			payload := workers.PersonalZaloSessionTimeoutPayload{SessionKey: "personal_zalo_session_test:" + uuid.NewString(), SessionID: "s1", TimeoutMinutes: 5}
			marker := personalZaloGoodbyePendingKey(payload)
			t.Cleanup(func() { _ = client.Del(context.Background(), payload.SessionKey, marker).Err() })
			value := personalZaloGoodbyePendingValue(payload, closedAt)
			if tc.pending != nil {
				value = tc.pending(payload)
			}
			if value != "" {
				client.Set(t.Context(), marker, value, time.Minute)
			}
			if tc.open != "" {
				client.Set(t.Context(), payload.SessionKey, tc.open, time.Minute)
			}
			if err := reopenPersonalZaloSession(t.Context(), payload.SessionKey, personalZaloChatbotRequest{SentAt: tc.sentAt}); err != nil {
				t.Fatal(err)
			}
			if got := client.Get(t.Context(), payload.SessionKey).Val(); got != tc.id {
				t.Errorf("session %q is open, want %q", got, tc.id)
			}
			// Its goodbye never goes out once it is open again.
			if left := client.Exists(t.Context(), marker).Val() == 1; tc.id == "s1" && left {
				t.Error("the goodbye is still pending")
			}
		})
	}
}

// The Internbot answers in the session in which it was written to, and the
// silence starts when it has answered. Talk it has nothing to say to leaves
// the session as it is.
func TestPersonalZaloSessionHoldInternbot(t *testing.T) {
	client := holdTestRedis(t)
	ai, mode := personalZaloAI{cfg: &config.Config{}}, personalZaloInternbotConfig{Version: uuid.NewString()}
	channel := models.Channel{Metadata: `{"session_timeout_minutes":1}`}
	req := personalZaloChatbotRequest{TenantID: uuid.NewString(), ChannelID: uuid.NewString(), AccountExternalID: "123",
		ThreadType: personalZaloThreadUser, ThreadID: "456", SenderID: "456", MessageID: "1", SentAt: time.Now()}
	key := internbotSessionKey(req, mode)
	t.Cleanup(func() { _ = engine.ClearSessionState(context.Background(), key) })
	first := ""
	answer := func(when string) {
		t.Helper()
		scope, settle, err := ai.internbotScope(t.Context(), channel, req, mode)
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = scope
		}
		if scope != first {
			t.Errorf("%s: answered in another conversation", when)
		}
		sessionLivesFor(t, when+", while answering,", key, engine.ChatSessionHold)
		settle()
		leaveInternbotSession(t.Context(), req, mode)
		sessionLivesFor(t, when+", when answered,", key, time.Minute)
	}
	answer("the first message")
	client.PExpire(t.Context(), key, 10*time.Second)
	holdInternbotCollection(t.Context(), req, mode)
	sessionLivesFor(t, "while collecting", key, engine.ChatSessionHold)
	answer("the collected turn")

	client.PExpire(t.Context(), key, 10*time.Second)
	holdInternbotCollection(t.Context(), req, mode)
	leaveInternbotSession(t.Context(), req, mode)
	sessionLivesFor(t, "after talk that needs no answer", key, 10*time.Second)
}
