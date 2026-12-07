package orderactions

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
)

func TestZaloOrderWriteLockSerializesOneTenantOrder(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previous
		_ = client.Close()
	})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}

	acquire := func(ctx context.Context, tenant, code string) func() {
		t.Helper()
		release, locked := TryLockZaloOrderWrite(ctx, tenant, code)
		if !locked {
			t.Fatalf("could not acquire lock for tenant %q and order %q", tenant, code)
		}
		t.Cleanup(release)
		return release
	}
	assertHeld := func(tenant, code string) {
		t.Helper()
		if release, locked := TryLockZaloOrderWrite(t.Context(), tenant, code); locked {
			release()
			t.Fatalf("acquired already held lock for tenant %q and order %q", tenant, code)
		}
	}

	tenant := uuid.NewString()
	code := "DH12345"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := acquire(ctx, tenant, code)
	assertHeld(tenant, code)
	acquire(t.Context(), tenant, "DH12346")
	acquire(t.Context(), uuid.NewString(), code)

	cancel()
	release()
	acquire(t.Context(), tenant, code)
	release()
	assertHeld(tenant, code)
}
