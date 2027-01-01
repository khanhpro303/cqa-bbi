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

func TestPersonalZaloTimeoutNoticeConfig(t *testing.T) {
	cfg := &config.Config{ChatbotSessionTimeout: 30, ChatbotSessionTimeoutMessage: "mặc định"}
	off, err := parsePersonalZaloSessionConfig(models.Channel{Metadata: `{}`}, cfg)
	if err != nil || off.timeoutNoticeOn() || off.Managed || off.sessionTTL() != 30*time.Minute {
		t.Fatalf("unset notice = %+v (ttl %s), err=%v; want off, unmanaged, 30m", off, off.sessionTTL(), err)
	}
	if off.SessionTimeoutMessage != "mặc định" {
		t.Fatalf("default timeout message = %q", off.SessionTimeoutMessage)
	}
	on, err := parsePersonalZaloSessionConfig(models.Channel{Metadata: `{"session_timeout_notice":true,"session_timeout_message":"Em xin phép đóng phiên ạ"}`}, cfg)
	if err != nil || !on.timeoutNoticeOn() || !on.Managed || on.sessionTTL() != 31*time.Minute ||
		on.SessionTimeoutMessage != "Em xin phép đóng phiên ạ" {
		t.Fatalf("notice on = %+v (ttl %s), err=%v", on, on.sessionTTL(), err)
	}
}

func TestPersonalZaloTimeoutNoticeWanted(t *testing.T) {
	yes := true
	session := personalZaloSessionConfig{SessionTimeoutNotice: &yes, SessionTimeoutMinutes: 30}
	open := personalZaloTurn{SessionKey: "k", SessionID: "s"}
	direct := personalZaloChatbotRequest{ThreadType: personalZaloThreadUser}
	group := personalZaloChatbotRequest{ThreadType: personalZaloThreadGroup}
	assistant := session
	assistant.GroupAssistantMode = true
	tests := []struct {
		name    string
		session personalZaloSessionConfig
		req     personalZaloChatbotRequest
		turn    personalZaloTurn
		staff   bool
		want    bool
	}{
		{"direct", session, direct, open, false, true},
		{"direct staff", session, direct, open, true, true},
		{"switch off", personalZaloSessionConfig{}, direct, open, false, false},
		{"no session", session, direct, personalZaloTurn{}, false, false},
		{"group customer", session, group, open, false, true},
		{"group staff", session, group, open, true, false},
		{"group assistant mode", assistant, group, open, false, false},
		{"direct in assistant mode", assistant, direct, open, false, true},
	}
	for _, tt := range tests {
		if got := personalZaloTimeoutNoticeWanted(tt.session, tt.req, tt.turn, tt.staff); got != tt.want {
			t.Errorf("%s: wanted=%t, want %t", tt.name, got, tt.want)
		}
	}
}

func TestPersonalZaloDelayedCustomerAllowed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		access engine.ZaloGroupAccess
		want   bool
	}{
		{name: "group customer", access: engine.ZaloGroupAccess{Allowed: true}, want: true},
		{name: "unclassified", access: engine.ZaloGroupAccess{}},
		{name: "customer staff", access: engine.ZaloGroupAccess{Allowed: true, Staff: true}},
		{name: "internal staff", access: engine.ZaloGroupAccess{Allowed: true, Staff: true, Internal: true}},
	} {
		if got := personalZaloDelayedCustomerAllowed(tc.access); got != tc.want {
			t.Errorf("%s: allowed=%t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestPersonalZaloIdleSessionClose(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("connect to test Redis: %v", err)
	}
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = client.Close()
	})

	yes := true
	session := personalZaloSessionConfig{SessionTimeoutNotice: &yes, SessionTimeoutMinutes: 7, Managed: true}
	req := personalZaloChatbotRequest{
		TenantID: uuid.NewString(), ChannelID: uuid.NewString(), AccountExternalID: "123",
		ThreadID: "456", ThreadType: "user", SenderID: "456", Text: "tư vấn giúp tôi",
	}
	key := personalZaloSessionKey(req)
	t.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })

	turn, err := planPersonalZaloTurn(t.Context(), session, req, false)
	if err != nil || !turn.RunFlow || turn.SessionKey != key || turn.SessionID == "" {
		t.Fatalf("turn = %+v, err=%v", turn, err)
	}
	if ttl := client.TTL(t.Context(), key).Val(); ttl <= 7*time.Minute || ttl > 8*time.Minute {
		t.Fatalf("session TTL=%s, want timeout + 1 minute", ttl)
	}
	run := func(id string) int {
		got, err := closeIdlePersonalZaloSession.Run(t.Context(), client, []string{key}, id, engine.ChatSessionIdleWindow.Milliseconds()).Int()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := run(turn.SessionID); got != -1 {
		t.Fatalf("session used since: close=%d, want -1", got)
	}
	if got := run("another-session"); got != 0 {
		t.Fatalf("replaced session: close=%d, want 0", got)
	}
	client.Expire(t.Context(), key, time.Minute)
	if got := run(turn.SessionID); got != 1 {
		t.Fatalf("idle session: close=%d, want 1", got)
	}
	if client.Exists(t.Context(), key).Val() != 0 {
		t.Fatal("idle close must delete the session")
	}
	if got := run(turn.SessionID); got != 0 {
		t.Fatalf("second close=%d, want 0", got)
	}
}

// A closed session's goodbye stays pending across retries until it is sent;
// a newer session under the same key makes it obsolete, and a group's
// goodbye claim stays with the session that took it.
func TestPersonalZaloGoodbyePendingAcrossRetries(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("connect to test Redis: %v", err)
	}
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = client.Close()
	})
	payload := workers.PersonalZaloSessionTimeoutPayload{TenantID: uuid.NewString(), ChannelID: uuid.NewString(),
		AccountExternalID: "123", ThreadType: "group", ThreadID: "456", SenderID: "789",
		SessionKey: "personal_zalo_session_test:" + uuid.NewString(), SessionID: "s1", TimeoutMinutes: 5}
	pendingKey := personalZaloGoodbyePendingKey(payload)
	t.Cleanup(func() { _ = client.Del(context.Background(), payload.SessionKey, pendingKey).Err() })
	if err := client.Set(t.Context(), payload.SessionKey, "s1", 30*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	closedAt := time.Now()
	closeOnce := func() int {
		got, err := closeIdlePersonalZaloSession.Run(t.Context(), client, []string{payload.SessionKey, pendingKey},
			payload.SessionID, engine.ChatSessionIdleWindow.Milliseconds(), personalZaloGoodbyePendingTTL.Milliseconds(),
			personalZaloGoodbyePendingValue(payload, closedAt)).Int()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	pending := func() bool {
		got, err := personalZaloGoodbyeStillPending(t.Context(), payload)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if pending() {
		t.Fatal("goodbye pending before the session closed")
	}
	if closeOnce() != 1 || !pending() {
		t.Fatal("closing must leave the goodbye pending")
	}
	// A retry finds the session already closed and the goodbye still pending,
	// with the idle cutoff fixed when it closed.
	if closeOnce() != 0 || !pending() {
		t.Fatal("retry lost the pending goodbye")
	}
	if idleSince, _, err := personalZaloGoodbyePending(t.Context(), payload); err != nil ||
		idleSince.UnixMilli() != closedAt.Add(-5*time.Minute).UnixMilli() {
		t.Fatalf("idle cutoff moved: %v %v", idleSince, err)
	}
	// The group claim stays with this session across retries.
	for range 2 {
		if claimed, err := claimPersonalZaloGroupTimeoutNotice(t.Context(), payload); err != nil || !claimed {
			t.Fatalf("own claim: %t %v", claimed, err)
		}
	}
	other := payload
	other.SessionID, other.SenderID = "s9", "790"
	if claimed, err := claimPersonalZaloGroupTimeoutNotice(t.Context(), other); err != nil || claimed {
		t.Fatalf("second goodbye in the window: %t %v", claimed, err)
	}
	// A goodbye that was not said leaves the group to the next one, but only
	// its own claim goes back.
	if err := releasePersonalZaloGroupTimeoutNotice(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	if claimed, _ := claimPersonalZaloGroupTimeoutNotice(t.Context(), other); claimed {
		t.Fatal("a session gave back a claim it did not hold")
	}
	if err := releasePersonalZaloGroupTimeoutNotice(t.Context(), payload); err != nil {
		t.Fatal(err)
	}
	if claimed, err := claimPersonalZaloGroupTimeoutNotice(t.Context(), other); err != nil || !claimed {
		t.Fatalf("goodbye after one that was not said: %t %v", claimed, err)
	}
	// The customer writes again: a newer session makes the old goodbye obsolete.
	if err := client.Set(t.Context(), payload.SessionKey, "s2", 30*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Fatal("goodbye of the old session would reach the new one")
	}
	// The newer session closes too: only its own goodbye is pending.
	newer := payload
	newer.SessionID = "s2"
	if got, err := closeIdlePersonalZaloSession.Run(t.Context(), client, []string{payload.SessionKey, pendingKey},
		"s2", int64(60_000), personalZaloGoodbyePendingTTL.Milliseconds(), personalZaloGoodbyePendingValue(newer, time.Now())).Int(); err != nil || got != 1 {
		t.Fatalf("close the newer session: %d %v", got, err)
	}
	if pending() {
		t.Fatal("an obsolete goodbye became eligible again after the newer session closed")
	}
	if still, err := personalZaloGoodbyeStillPending(t.Context(), newer); err != nil || !still {
		t.Fatalf("the newer session's goodbye: %t %v", still, err)
	}
	_ = client.Del(t.Context(), personalZaloGroupTimeoutNoticeKey(payload)).Err()
}

// The gateway's yes is given once per notice: an attempt whose answer was
// lost asks again and is told to skip, so the chat never gets it twice.
func TestPersonalZaloNoticeIsReservedOnce(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = client.Close()
	})
	timeout := workers.PersonalZaloSessionTimeoutPayload{TenantID: uuid.NewString(), ChannelID: uuid.NewString(),
		AccountExternalID: "123", ThreadType: "user", ThreadID: "456", SessionKey: "k:" + uuid.NewString(), SessionID: "s1"}
	wait := workers.PersonalZaloScopeWaitPayload{TenantID: timeout.TenantID, ChannelID: timeout.ChannelID,
		AccountExternalID: "123", ThreadType: "user", ThreadID: "456", SenderID: "456", MessageID: uuid.NewString(), SentAt: time.Now()}
	for _, check := range []personalZaloNoticeCheck{personalZaloSessionTimeoutNotice(timeout, "bye"), personalZaloScopeWaitNotice(wait)} {
		t.Cleanup(func() { _ = client.Del(context.Background(), check.deliveryKey()).Err() })
		first, err := check.reserve(t.Context(), "attempt-1")
		if err != nil || !first {
			t.Fatalf("%s first: %t %v", check.Kind, first, err)
		}
		// An attempt that may have sent keeps it: the next one skips.
		again, err := check.reserve(t.Context(), "attempt-2")
		if err != nil || again {
			t.Fatalf("%s again: %t %v", check.Kind, again, err)
		}
		// Only the attempt's own reservation goes back.
		if err := check.release(t.Context(), "attempt-2"); err != nil {
			t.Fatal(err)
		}
		if again, _ := check.reserve(t.Context(), "attempt-3"); again {
			t.Fatalf("%s: another attempt released a reservation it did not hold", check.Kind)
		}
		// The gateway said attempt 1 did not send (a busy chat): the retry may.
		if err := check.release(t.Context(), "attempt-1"); err != nil {
			t.Fatal(err)
		}
		if retry, err := check.reserve(t.Context(), "attempt-4"); err != nil || !retry {
			t.Fatalf("%s retry after a not-sent answer: %t %v", check.Kind, retry, err)
		}
	}
	next := timeout
	next.SessionID = "s2"
	if personalZaloSessionTimeoutNotice(next, "bye").deliveryKey() == personalZaloSessionTimeoutNotice(timeout, "bye").deliveryKey() {
		t.Fatal("another session's goodbye is another notice")
	}
}
