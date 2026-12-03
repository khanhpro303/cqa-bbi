package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

const internbotERPReadPrefix = catalogimage.InternbotTurnPrefix

// Keep only outcomes for a signed draft attempt, without retaining lookup data.
// A successful retry of the same lookup can resolve its earlier refusal.
func recordInternbotERPRead(ctx context.Context, permissions *engine.GroupPermissionContext, tool string, args map[string]json.RawMessage, blocked bool) {
	if permissions == nil || !permissions.PersonalZalo || !strings.HasPrefix(permissions.TurnID, internbotERPReadPrefix) || db.RedisClient == nil {
		return
	}
	input, err := json.Marshal(args)
	if err != nil {
		return
	}
	lookup := personalZaloIdentityDigest(tool + "\x00" + string(input))
	field := "read:" + lookup
	if blocked {
		field = "blocked:" + lookup
	}
	_, _ = db.RedisClient.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HSet(ctx, permissions.TurnID, field, "1")
		pipe.Expire(ctx, permissions.TurnID, 5*time.Minute)
		return nil
	})
}

func internbotERPReadBlocked(ctx context.Context, turnID string) bool {
	if !strings.HasPrefix(turnID, internbotERPReadPrefix) || db.RedisClient == nil {
		return false
	}
	outcomes := db.RedisClient.HGetAll(ctx, turnID).Val()
	for outcome := range outcomes {
		if lookup, blocked := strings.CutPrefix(outcome, "blocked:"); blocked && outcomes["read:"+lookup] == "" {
			return true
		}
	}
	return false
}
