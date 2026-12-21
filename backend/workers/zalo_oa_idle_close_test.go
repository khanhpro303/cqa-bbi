package workers

import (
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
)

// The idle close and the goodbye check run against the live session key: a
// session that was extended or replaced meanwhile is never closed, and a
// goodbye is not sent once the customer has opened a new session.
func TestZaloOAIdleCloseKeepsALiveSession(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	previous := db.RedisClient
	db.RedisClient = redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = db.RedisClient.Close(); db.RedisClient = previous })
	ctx := t.Context()
	key := "zalo_session:test-idle-close:" + time.Now().Format("150405.000000000")
	t.Cleanup(func() { db.RedisClient.Del(ctx, key) })

	// Extended by a newer message: more time left than the close window.
	if err := db.RedisClient.Set(ctx, key, "s1", 10*time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if closed, err := closeIdleZaloOASession(ctx, key, "s1", false); err != nil || closed {
		t.Fatalf("extended session closed=%v err=%v", closed, err)
	}
	// Replaced by a new session.
	db.RedisClient.Set(ctx, key, "s2", 30*time.Second)
	if closed, err := closeIdleZaloOASession(ctx, key, "s1", false); err != nil || closed {
		t.Fatalf("replaced session closed=%v err=%v", closed, err)
	}
	// Still this session and idle: closed.
	if closed, err := closeIdleZaloOASession(ctx, key, "s2", false); err != nil || !closed {
		t.Fatalf("idle session closed=%v err=%v", closed, err)
	}
	payload := SessionTimeoutPayload{SessionKey: key, SessionID: "s2", ZaloUserID: "u"}
	if wanted, err := zaloOAGoodbyeStillWanted(ctx, payload); err != nil || !wanted {
		t.Fatalf("goodbye after the close wanted=%v err=%v", wanted, err)
	}
	// The customer wrote again before the goodbye went out.
	db.RedisClient.Set(ctx, key, "s3", 10*time.Minute)
	if wanted, err := zaloOAGoodbyeStillWanted(ctx, payload); err != nil || wanted {
		t.Fatalf("goodbye into a new session wanted=%v err=%v", wanted, err)
	}

	// A per-sender group: members' flow state and the group's shared state go
	// with the session, in the same step; the lock of a turn in flight and another chat's state stay.
	group := key + ":group"
	member, shared, lock, other := group+":user:a", group+":grp_recent", group+":user:b:lock", key+":other:user:c"
	t.Cleanup(func() { db.RedisClient.Del(ctx, group, member, member+":pending_options", shared, lock, other) })
	db.RedisClient.Set(ctx, group, "g1", 10*time.Minute)
	for _, k := range []string{member, member + ":pending_options", shared, lock, other} {
		db.RedisClient.Set(ctx, k, "x", 10*time.Minute)
	}
	if closed, err := closeIdleZaloOASession(ctx, group, "g1", true); err != nil || closed {
		t.Fatalf("extended group session closed=%v err=%v", closed, err)
	}
	if n := db.RedisClient.Exists(ctx, member).Val(); n != 1 {
		t.Fatal("a live group session lost a member's flow state")
	}
	db.RedisClient.Expire(ctx, group, 30*time.Second)
	if closed, err := closeIdleZaloOASession(ctx, group, "g1", true); err != nil || !closed {
		t.Fatalf("idle group session closed=%v err=%v", closed, err)
	}
	if n := db.RedisClient.Exists(ctx, group, member, member+":pending_options", shared).Val(); n != 0 {
		t.Fatalf("%d keys of the closed group session remain", n)
	}
	if n := db.RedisClient.Exists(ctx, lock, other).Val(); n != 2 {
		t.Fatal("the close removed a turn's lock or another chat's state")
	}
}
