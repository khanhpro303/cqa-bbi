package engine

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
)

// SessionLockTTL bounds how long a single Zalo message may hold its per-session
// processing lock. It MUST comfortably exceed the worst-case end-to-end
// processing time — the Langflow client timeout is 60s (see
// engine.NewLangflowClient) plus ERP round-trips — so the lock never
// auto-expires while its holder is still working. The previous 45s TTL was
// SHORTER than the 60s Langflow ceiling, so a long AI turn let the lock lapse
// mid-flight and a second message could acquire the "free" lock and run
// concurrently against the same session state. 90s gives headroom over 60s.
// A native agent may work longer than that: its run is held by
// KeepSessionLock instead of a longer TTL, which would leave a chat waiting
// for as long after a crash.
const SessionLockTTL = 90 * time.Second

// releaseLockScript deletes the lock key only if it still holds the caller's
// token. This makes release a compare-and-del: a worker can never delete a lock
// that a *later* worker acquired after this one's TTL lapsed (the classic
// unconditional-DEL bug). Atomic via Lua so the get+del cannot interleave.
var releaseLockScript = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0
`)

// AcquireSessionLock attempts to take the processing lock at lockKey with a
// unique owner token. Returns (token, true) on success; the caller passes the
// token back to ReleaseSessionLock. Returns ("", false) when the lock is held
// by another worker or Redis errors. Callers gate on db.RedisClient != nil
// before locking, but this is defensive when Redis is unavailable.
func AcquireSessionLock(ctx context.Context, lockKey string) (string, bool) {
	if db.RedisClient == nil {
		return "", false
	}
	token := uuid.NewString()
	ok, err := db.RedisClient.SetNX(ctx, lockKey, token, SessionLockTTL).Result()
	if err != nil || !ok {
		return "", false
	}
	return token, true
}

// ReleaseSessionLock releases a lock previously taken by AcquireSessionLock, but
// only if it still belongs to this token (compare-and-del). No-op when Redis is
// unavailable or token is empty, so it is always safe to defer.
func ReleaseSessionLock(ctx context.Context, lockKey, token string) {
	if db.RedisClient == nil || token == "" {
		return
	}
	_ = releaseLockScript.Run(ctx, db.RedisClient, []string{lockKey}, token).Err()
}

// extendLockScript resets the lock's TTL only if it still holds the caller's
// token (compare-and-pexpire).
var extendLockScript = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("pexpire", KEYS[1], ARGV[2])
end
return 0
`)

// ExtendSessionLock gives the holder of lockKey a fresh SessionLockTTL, for a
// turn that spent time on a step before its Langflow call (reading images).
// It reports whether the lease was renewed; a Redis error is retried once.
func ExtendSessionLock(ctx context.Context, lockKey, token string) (bool, error) {
	if db.RedisClient == nil || token == "" {
		return true, nil
	}
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		var n int
		n, err = extendLockScript.Run(ctx, db.RedisClient, []string{lockKey}, token, SessionLockTTL.Milliseconds()).Int()
		if err == nil {
			if n != 1 {
				return false, errors.New("lock held by another turn")
			}
			return true, nil
		}
		log.Printf("[lock] extend %s: %v", lockKey, err)
	}
	return false, err
}

// KeepSessionLock renews the lease of lockKey at once and then regularly while
// its holder works on a step that may outlast SessionLockTTL (a native agent's
// run), until stop. stop leaves a fresh lease for what follows and may be
// called more than once; defer it too, so that a panic ends the renewal before
// the lock is released. A lock that lapsed and that nobody took is taken back.
// An error means that the lease could not be renewed at the start: another
// turn may hold the lock. A lease lost later is logged and the step goes on.
// If the process dies, the lock lapses as usual.
func KeepSessionLock(ctx context.Context, lockKey, token string) (stop func(), err error) {
	return keepSessionLock(ctx, lockKey, token, SessionLockTTL/3)
}

func keepSessionLock(ctx context.Context, lockKey, token string, every time.Duration) (func(), error) {
	if db.RedisClient == nil || token == "" {
		return func() {}, nil
	}
	n, err := renewSessionLock(ctx, lockKey, token)
	if err != nil {
		n, err = renewSessionLock(ctx, lockKey, token)
	}
	if err == nil && n != 1 {
		err = errors.New("lock held by another turn")
	}
	if err != nil {
		return func() {}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// A Redis error may pass before the lease ends: try again.
				if n, err := renewSessionLock(ctx, lockKey, token); err == nil && n != 1 {
					log.Printf("[lock] %s was lost while its turn was working", lockKey)
					return
				}
			}
		}
	}()
	parent := context.WithoutCancel(ctx)
	return sync.OnceFunc(func() {
		cancel()
		<-done
		renewCtx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		_, _ = renewSessionLock(renewCtx, lockKey, token)
	}), nil
}

// keepLockScript is extendLockScript that also takes back a lock nobody holds.
var keepLockScript = redis.NewScript(`
local holder = redis.call("get", KEYS[1])
if holder == false or holder == ARGV[1] then
	redis.call("set", KEYS[1], ARGV[1], "PX", ARGV[2])
	return 1
end
return 0
`)

func renewSessionLock(ctx context.Context, lockKey, token string) (int, error) {
	return keepLockScript.Run(ctx, db.RedisClient, []string{lockKey}, token, SessionLockTTL.Milliseconds()).Int()
}
