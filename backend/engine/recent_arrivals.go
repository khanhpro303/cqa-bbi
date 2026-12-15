package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
)

// Personal Zalo signs a new TurnID per execution, while OA reuses the message ID on retries.
func arrivalKey(p *GroupPermissionContext) string {
	if !IncomingStockToolAllowed(p) || p.DryRun || p.TenantID == "" || p.ChannelID == "" || p.ZaloUserID == "" || p.TurnID == "" || (!p.PersonalZalo && p.ArrivalAttemptID == "") {
		return ""
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{p.TenantID, p.ChannelID, p.ZaloUserID, p.ZaloGroupID, p.AgentType, p.TurnID, p.ArrivalAttemptID}, "\x00")))
	return "zalo_arrivals:" + hex.EncodeToString(digest[:])
}

// RecordRecentArrivalSKUs stores only the latest authorized result, never the model's proposed SKUs.
func RecordRecentArrivalSKUs(ctx context.Context, p *GroupPermissionContext, skus []string) bool {
	key := arrivalKey(p)
	if key == "" || db.RedisClient == nil {
		return false
	}
	data, _ := json.Marshal(skus)
	if err := db.RedisClient.Set(ctx, key, data, 5*time.Minute).Err(); err != nil {
		log.Printf("[arrivals] cannot store photo candidates: %v", err)
		return false
	}
	return true
}

func TakeRecentArrivalSKUs(ctx context.Context, p *GroupPermissionContext) []string {
	key := arrivalKey(p)
	if key == "" || db.RedisClient == nil {
		return nil
	}
	data, err := db.RedisClient.GetDel(ctx, key).Bytes()
	if err == redis.Nil {
		return nil
	}
	var skus []string
	if err != nil || json.Unmarshal(data, &skus) != nil {
		log.Printf("[arrivals] cannot load photo candidates: %v", err)
		return nil
	}
	return skus
}
