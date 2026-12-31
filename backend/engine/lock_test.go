package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
)

// TestAcquireSessionLockNilRedis verifies the nil-Redis contract: with no Redis
// configured the worker skips locking entirely, so AcquireSessionLock must
// report failure (not panic) and ReleaseSessionLock must be a no-op.
func TestAcquireSessionLockNilRedis(t *testing.T) {
	if db.RedisClient != nil {
		t.Skip("Redis configured; this test only covers the nil-Redis contract")
	}
	if token, ok := AcquireSessionLock(context.Background(), "zalo_session:c1:u1:lock"); ok || token != "" {
		t.Errorf("AcquireSessionLock with nil Redis = (%q, %v); want (\"\", false)", token, ok)
	}
	// Must not panic on a no-op release.
	ReleaseSessionLock(context.Background(), "zalo_session:c1:u1:lock", "any-token")
}

// TestSessionLockOwnerToken exercises the compare-and-del release against a live
// Redis: a second acquirer must not get the lock while held, and a release with
// the wrong token must NOT delete a lock owned by someone else.
func TestSessionLockOwnerToken(t *testing.T) {
	if db.RedisClient == nil {
		t.Skip("needs a live Redis client to exercise SetNX + compare-and-del")
	}
	ctx := context.Background()
	key := "zalo_session:test-lock:owner:lock"
	db.RedisClient.Del(ctx, key)
	defer db.RedisClient.Del(ctx, key)

	tokenA, okA := AcquireSessionLock(ctx, key)
	if !okA || tokenA == "" {
		t.Fatalf("first AcquireSessionLock = (%q, %v); want a token and true", tokenA, okA)
	}

	// While A holds it, B cannot acquire.
	if tokenB, okB := AcquireSessionLock(ctx, key); okB || tokenB != "" {
		t.Errorf("second AcquireSessionLock while held = (%q, %v); want (\"\", false)", tokenB, okB)
	}

	// A release with a foreign token must NOT delete A's lock.
	ReleaseSessionLock(ctx, key, "not-the-owner")
	if tokenB, okB := AcquireSessionLock(ctx, key); okB || tokenB != "" {
		t.Errorf("after foreign-token release, lock was wrongly freed = (%q, %v)", tokenB, okB)
	}

	// A's own release frees it; B can now acquire.
	ReleaseSessionLock(ctx, key, tokenA)
	if tokenB, okB := AcquireSessionLock(ctx, key); !okB || tokenB == "" {
		t.Errorf("after owner release, AcquireSessionLock = (%q, %v); want a token and true", tokenB, okB)
	}
}

// A step that outlasts the lease keeps the lock until it stops, leaves a full
// lease behind, and never takes or renews a lock that is another turn's.
func TestKeepSessionLock(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	ctx, key := t.Context(), "zalo_session:test-lock:"+uuid.NewString()+":lock"
	t.Cleanup(func() { client.Del(context.Background(), key) })
	lease := func() time.Duration { return client.PTTL(ctx, key).Val() }
	// shorten stands for the time a step has worked since the last renewal.
	shorten := func() {
		t.Helper()
		if ok, err := client.PExpire(ctx, key, 5*time.Second).Result(); err != nil || !ok {
			t.Fatalf("the lock is gone: %v", err)
		}
	}
	renewed := func() bool {
		for range 200 {
			if lease() > SessionLockTTL-5*time.Second {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}

	token, ok := AcquireSessionLock(ctx, key)
	if !ok {
		t.Fatal("could not take the lock")
	}
	shorten()
	stop, err := keepSessionLock(ctx, key, token, 20*time.Millisecond)
	if err != nil || lease() < SessionLockTTL-5*time.Second {
		t.Fatalf("lease at the start = %v, %v", lease(), err)
	}
	for range 2 {
		shorten()
		if !renewed() {
			t.Fatalf("lease while working = %v", lease())
		}
	}
	// A lease that lapsed with nobody waiting is taken back.
	client.Del(ctx, key)
	if !renewed() || client.Get(ctx, key).Val() != token {
		t.Fatal("the lapsed lock was not taken back")
	}
	stop()
	shorten()
	stop() // the second stop does nothing
	time.Sleep(80 * time.Millisecond)
	if left := lease(); left > 5*time.Second {
		t.Errorf("renewed after stop: %v", left)
	}

	// A canceled turn still leaves a lease for what follows its step.
	turn, cancel := context.WithCancel(ctx)
	if stop, err = keepSessionLock(turn, key, token, time.Hour); err != nil {
		t.Fatal(err)
	}
	cancel()
	shorten()
	if stop(); lease() < SessionLockTTL-5*time.Second {
		t.Errorf("lease after a canceled turn = %v", lease())
	}

	// The lock went to another turn: it is not renewed for this one.
	if stop, err = keepSessionLock(ctx, key, token, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := client.Set(ctx, key, "another turn", 5*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	stop()
	if left := lease(); left > 5*time.Second || client.Get(ctx, key).Val() != "another turn" {
		t.Errorf("another turn's lock has %v left", left)
	}
	if stop, err = KeepSessionLock(ctx, key, token); err == nil {
		t.Error("kept a lock that another turn holds")
	}
	stop()
}
