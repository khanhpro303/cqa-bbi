package engine

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
)

func TestZaloERPReadReceiptsAreScopedToAttemptAndLookup(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	ctx := t.Context()
	permissions := GroupPermissionContext{TenantID: "tenant", ChannelID: "channel", ZaloUserID: "customer",
		AgentType: "public", TurnID: "message", ERPReadAttemptID: uuid.NewString()}
	t.Cleanup(func() {
		_ = client.Close()
		db.RedisClient = previous
	})
	const tool = "inventory_by_line"
	one := map[string]json.RawMessage{"line_name": json.RawMessage(`"Mẫu A"`)}
	two := map[string]json.RawMessage{"line_name": json.RawMessage(`"Mẫu B"`)}
	RecordZaloERPReadOutcome(ctx, &permissions, tool, one, true)
	RecordZaloERPReadOutcome(ctx, &permissions, tool, two, false)
	if !ZaloERPReadBlocked(ctx, &permissions) {
		t.Fatal("a different successful lookup hid a confirmed refusal")
	}
	retry := permissions
	retry.ERPReadAttemptID = uuid.NewString()
	if ZaloERPReadBlocked(ctx, &retry) {
		t.Fatal("the refusal leaked into a different attempt")
	}
	for _, change := range []func(*GroupPermissionContext){
		func(p *GroupPermissionContext) { p.TenantID = "other-tenant" },
		func(p *GroupPermissionContext) { p.ChannelID = "other-channel" },
		func(p *GroupPermissionContext) { p.DryRun = true },
		func(p *GroupPermissionContext) { p.GroupGuest = true },
		func(p *GroupPermissionContext) { p.AgentType = "private" },
	} {
		other := permissions
		change(&other)
		if ZaloERPReadBlocked(ctx, &other) {
			t.Fatal("the refusal leaked outside its signed customer attempt")
		}
	}
	RecordZaloERPReadOutcome(ctx, &permissions, tool, one, false)
	if ZaloERPReadBlocked(ctx, &permissions) {
		t.Fatal("an authorized result did not resolve the previously blocked lookup")
	}
}
