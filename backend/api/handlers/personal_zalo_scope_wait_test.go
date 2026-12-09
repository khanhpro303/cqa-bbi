package handlers

import (
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestTakePersonalZaloScopeWaitReply(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		eligible, complaint, handover bool
		want                          bool
	}{
		{name: "live customer", eligible: true, want: true},
		{name: "staff", eligible: false},
		{name: "complaint", eligible: true, complaint: true},
		{name: "handover", eligible: true, handover: true},
	} {
		reply, wait := takePersonalZaloScopeWaitReply(engine.ZaloScopeWaitMarker, tc.eligible, tc.complaint, tc.handover)
		if wait != tc.want || reply != "" {
			t.Errorf("%s: reply=%q wait=%t", tc.name, reply, wait)
		}
	}
	if reply, wait := takePersonalZaloScopeWaitReply("Dạ em hỗ trợ ngay ạ", true, false, false); wait || reply == "" {
		t.Fatalf("ordinary reply changed: %q wait=%t", reply, wait)
	}
}

func TestPersonalZaloScopeWaitStaffActivityIsMonotonic(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })

	request := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "account",
		ThreadType: personalZaloThreadGroup, ThreadID: "group", SentAt: time.Now().UTC().Truncate(time.Millisecond)}
	key := personalZaloScopeWaitStaffKey(request)
	t.Cleanup(func() { _ = client.Del(t.Context(), key).Err() })
	newer := request
	newer.SentAt = request.SentAt.Add(time.Second)
	older := request
	older.SentAt = request.SentAt.Add(500 * time.Millisecond)
	if err := notePersonalZaloScopeWaitStaff(t.Context(), newer); err != nil {
		t.Fatal(err)
	}
	if err := notePersonalZaloScopeWaitStaff(t.Context(), older); err != nil {
		t.Fatal(err)
	}
	if replied, err := personalZaloScopeWaitStaffReplied(t.Context(), request); err != nil || !replied {
		t.Fatalf("staff replied=%t err=%v; want true", replied, err)
	}
	after := request
	after.SentAt = newer.SentAt.Add(time.Millisecond)
	if replied, err := personalZaloScopeWaitStaffReplied(t.Context(), after); err != nil || replied {
		t.Fatalf("staff replied after latest=%t err=%v; want false", replied, err)
	}
}
