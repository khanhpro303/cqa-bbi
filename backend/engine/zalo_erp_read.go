package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
)

// ZaloERPPermissionHandoverAction is shown to staff when ERP denies a lookup.
const ZaloERPPermissionHandoverAction = "Kiểm tra quyền tra cứu ERP, sau đó xác minh yêu cầu của khách và phản hồi trong cuộc trò chuyện."

func zaloERPReadKey(p *GroupPermissionContext) string {
	if p == nil || p.AgentType != "public" || p.DryRun || p.GroupGuest || p.TenantID == "" ||
		p.ChannelID == "" || p.ZaloUserID == "" || p.TurnID == "" || p.ERPReadAttemptID == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{p.TenantID, p.ChannelID, p.ZaloUserID, p.TurnID, p.ERPReadAttemptID}, "\x00")))
	return "zalo_erp_read:" + hex.EncodeToString(digest[:])
}

// RecordZaloERPReadOutcome stores a confirmed outcome from a signed ERP call.
// A successful repeat of the same lookup resolves its refusal. Only digests
// of the query are stored, so this receipt carries no customer lookup data.
func RecordZaloERPReadOutcome(ctx context.Context, permissions *GroupPermissionContext, tool string, args any, blocked bool) {
	key := zaloERPReadKey(permissions)
	if key == "" || db.RedisClient == nil {
		return
	}
	input, err := json.Marshal(args)
	if err != nil {
		return
	}
	digest := sha256.Sum256([]byte(tool + "\x00" + string(input)))
	prefix := "read:"
	if blocked {
		prefix = "blocked:"
	}
	field := prefix + hex.EncodeToString(digest[:])
	_, _ = db.RedisClient.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HSet(ctx, key, field, "1")
		pipe.Expire(ctx, key, 5*time.Minute)
		return nil
	})
}

// ZaloERPReadBlocked reports an unresolved refusal on this signed attempt.
func ZaloERPReadBlocked(ctx context.Context, permissions *GroupPermissionContext) bool {
	key := zaloERPReadKey(permissions)
	if key == "" || db.RedisClient == nil {
		return false
	}
	outcomes := db.RedisClient.HGetAll(ctx, key).Val()
	for outcome := range outcomes {
		if lookup, blocked := strings.CutPrefix(outcome, "blocked:"); blocked && outcomes["read:"+lookup] == "" {
			return true
		}
	}
	return false
}
