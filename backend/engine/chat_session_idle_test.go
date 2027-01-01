package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
)

func TestChatSessionHoldAndSettle(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })

	const timeout, long = 6 * time.Minute, 31 * time.Minute
	const session = "s1"
	ctx := context.Background()
	near := func(got, want time.Duration) bool { return got <= want && got > want-2*time.Second }
	for _, tc := range []struct {
		name string
		open time.Duration // what is left of the session at first; 0: none is open
		do   func(key string) (ChatSessionLife, error)
		id   string
		left time.Duration
		held bool
	}{
		{"a hold outlasts the collection of a turn", 10 * time.Second, func(key string) (ChatSessionLife, error) {
			return HoldChatSession(ctx, key, "", "a", timeout)
		}, session, ChatSessionHold, true},
		{"a hold gives the channel's own time when that is more", 10 * time.Second, func(key string) (ChatSessionLife, error) {
			return HoldChatSession(ctx, key, session, "a", long)
		}, session, long, true},
		{"a hold opens no session", 0, func(key string) (ChatSessionLife, error) {
			return HoldChatSession(ctx, key, "", "a", timeout)
		}, "", 0, false},
		{"a hold for a session that was replaced leaves the new one alone", timeout, func(key string) (ChatSessionLife, error) {
			return HoldChatSession(ctx, key, "s0", "a", long)
		}, session, timeout, false},
		{"silence starts when the message is dealt with", 10 * time.Second, func(key string) (ChatSessionLife, error) {
			_, _ = HoldChatSession(ctx, key, "", "a", timeout)
			return SettleChatSession(ctx, key, session, "a", timeout)
		}, session, timeout, false},
		{"a session that was closed stays closed", 0, func(key string) (ChatSessionLife, error) {
			return SettleChatSession(ctx, key, session, "a", timeout)
		}, "", 0, false},
		{"a session that was replaced is not this turn's", long, func(key string) (ChatSessionLife, error) {
			return SettleChatSession(ctx, key, "s0", "a", timeout)
		}, "", long, false},
		{"someone else is still to be answered", 10 * time.Second, func(key string) (ChatSessionLife, error) {
			_, _ = HoldChatSession(ctx, key, "", "a", timeout)
			_, _ = HoldChatSession(ctx, key, "", "b", timeout)
			return SettleChatSession(ctx, key, session, "a", timeout)
		}, session, ChatSessionHold, true},
		{"the last one answered starts the silence", 10 * time.Second, func(key string) (ChatSessionLife, error) {
			_, _ = HoldChatSession(ctx, key, "", "a", timeout)
			_, _ = HoldChatSession(ctx, key, "", "b", timeout)
			_, _ = SettleChatSession(ctx, key, session, "a", timeout)
			return SettleChatSession(ctx, key, session, "b", timeout)
		}, session, timeout, false},
		{"holds of the session before do not hold this one", timeout, func(key string) (ChatSessionLife, error) {
			_, _ = HoldChatSession(ctx, key, "", "b", timeout)
			client.Set(ctx, key, "s2", timeout)
			return SettleChatSession(ctx, key, "s2", "a", timeout)
		}, "s2", timeout, false},
		{"a message that was not for the bot changes nothing", timeout, func(key string) (ChatSessionLife, error) {
			_, _ = HoldChatSession(ctx, key, "", "a", 0)
			return ChatSessionLife{ID: session, Left: timeout}, LeaveChatSession(ctx, key, "a")
		}, session, timeout, false},
		{"a session whose silence ended meanwhile closes then", 30 * time.Millisecond, func(key string) (ChatSessionLife, error) {
			_, _ = HoldChatSession(ctx, key, "", "a", 0)
			time.Sleep(50 * time.Millisecond)
			return ChatSessionLife{}, LeaveChatSession(ctx, key, "a")
		}, "", 0, false},
		{"leaving a session nobody held changes nothing", timeout, func(key string) (ChatSessionLife, error) {
			return ChatSessionLife{ID: session, Left: timeout}, LeaveChatSession(ctx, key, "a")
		}, session, timeout, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := "chat_session_test:" + uuid.NewString()
			t.Cleanup(func() { _ = ClearSessionState(ctx, key) })
			if tc.open > 0 {
				if err := client.Set(ctx, key, session, tc.open).Err(); err != nil {
					t.Fatal(err)
				}
			}
			life, err := tc.do(key)
			if err != nil || life.ID != tc.id {
				t.Fatalf("life = %+v, %v; want session %q", life, err, tc.id)
			}
			if tc.id != "" && !near(life.Left, tc.left) {
				t.Errorf("told %v is left, want %v", life.Left, tc.left)
			}
			if left := max(client.PTTL(ctx, key).Val(), 0); !near(left, tc.left) && left != tc.left {
				t.Errorf("%v is left, want %v", left, tc.left)
			}
			// What is kept of the holders goes with them.
			if held := client.Exists(ctx, key+chatSessionHoldsSuffix).Val() == 1; held != tc.held {
				t.Errorf("holders kept: %t", held)
			}
		})
	}
	if ChatSessionHold < conversationturn.MaxWait+chatSessionGrace {
		t.Errorf("a held session (%v) closes before a turn is collected (%v)", ChatSessionHold, conversationturn.MaxWait)
	}
	if due := (ChatSessionLife{Left: timeout}).IdleCheckIn(); due != 5*time.Minute {
		t.Errorf("the idle check is due in %v", due)
	}
	db.RedisClient = nil
	if _, err := HoldChatSession(ctx, "k", "", "a", timeout); err == nil {
		t.Error("a hold without Redis reports nothing")
	}
}
