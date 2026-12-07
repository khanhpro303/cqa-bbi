package orderactions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
)

// TryLockZaloOrderWrite serializes confirmations for the same ERP order across
// both Zalo channels. Acquire it before checking the live order revision.
func TryLockZaloOrderWrite(ctx context.Context, tenantID, orderCode string) (release func(), ok bool) {
	client := db.RedisClient
	if client == nil || tenantID == "" || orderCode == "" {
		return nil, false
	}
	digest := sha256.Sum256([]byte(tenantID + "\x00" + orderCode))
	// Preserve the key used by existing Personal Zalo workers during rollout.
	key := "personal-zalo-order-write:" + hex.EncodeToString(digest[:])
	token := uuid.NewString()
	// Cloudify may renew authentication and retry once after a refusal.
	locked, err := client.SetNX(ctx, key, token, 5*time.Minute).Result()
	if err != nil || !locked {
		return nil, false
	}
	return func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		client.Eval(cleanupCtx,
			`if redis.call("GET",KEYS[1]) == ARGV[1] then return redis.call("DEL",KEYS[1]) end return 0`,
			[]string{key}, token)
	}, true
}
