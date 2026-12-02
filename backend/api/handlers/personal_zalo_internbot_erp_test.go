package handlers

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestInternbotERPReadReceiptsAreScopedToAttemptAndLookup(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	ctx := t.Context()
	permissions := engine.GroupPermissionContext{PersonalZalo: true, TurnID: internbotERPReadPrefix + uuid.NewString()}
	t.Cleanup(func() {
		_ = client.Close()
		db.RedisClient = previous
	})
	const tool = "inventory_by_line"
	one := map[string]json.RawMessage{"line_name": json.RawMessage(`"Mẫu A"`)}
	two := map[string]json.RawMessage{"line_name": json.RawMessage(`"Mẫu B"`)}
	recordInternbotERPRead(ctx, &permissions, tool, one, true)
	recordInternbotERPRead(ctx, &permissions, tool, two, false)
	if !internbotERPReadBlocked(ctx, permissions.TurnID) {
		t.Fatal("a different successful lookup hid a confirmed refusal")
	}
	if internbotERPReadBlocked(ctx, internbotERPReadPrefix+uuid.NewString()) {
		t.Fatal("the refusal leaked into a different attempt")
	}
	recordInternbotERPRead(ctx, &permissions, tool, one, false)
	if internbotERPReadBlocked(ctx, permissions.TurnID) {
		t.Fatal("an authorized result did not resolve the previously blocked lookup")
	}
}
