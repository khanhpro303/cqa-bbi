package workers

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A message whose attempts are used up is never answered, so its last wait
// outlasts the longest turn that can be ahead of it.
func TestZaloTurnLockWait(t *testing.T) {
	if got := zaloTurnLockWait(false); got != zaloLockWait {
		t.Errorf("an attempt with others to come waits %v", got)
	}
	if got := zaloTurnLockWait(true); got <= native.DefaultTurnTimeout+engine.SessionLockTTL/2 {
		t.Errorf("the last attempt waits only %v", got)
	}

	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	ctx, key := t.Context(), "zalo_session:test-wait:"+uuid.NewString()+":lock"
	t.Cleanup(func() { client.Del(context.Background(), key) })
	ahead, ok := engine.AcquireSessionLock(ctx, key)
	if !ok {
		t.Fatal("could not take the lock")
	}
	if _, err := waitZaloLock(ctx, key, 300*time.Millisecond); err == nil {
		t.Fatal("took a lock that another turn holds")
	}
	time.AfterFunc(300*time.Millisecond, func() { engine.ReleaseSessionLock(context.Background(), key, ahead) })
	token, err := waitForZaloTurnLock(ctx, key)
	if err != nil || token == "" || token == ahead {
		t.Fatalf("lock after the turn ahead = %q, %v", token, err)
	}
	engine.ReleaseSessionLock(ctx, key, token)
}
