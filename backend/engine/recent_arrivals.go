package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
)

const recentArrivalTTL = 5 * time.Minute

type recentArrivalLookup struct {
	ID         string   `json:"id"`
	Authorized bool     `json:"authorized"`
	Complete   bool     `json:"complete"`
	SKUs       []string `json:"skus,omitempty"`
}

// Personal Zalo signs a new TurnID per execution, while OA reuses the message ID on retries.
func arrivalKey(p *GroupPermissionContext) string {
	if !IncomingStockToolAllowed(p) || p.DryRun || p.TenantID == "" || p.ChannelID == "" || p.ZaloUserID == "" || p.TurnID == "" || (!p.PersonalZalo && p.ArrivalAttemptID == "") {
		return ""
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{p.TenantID, p.ChannelID, p.ZaloUserID, p.ZaloGroupID, p.AgentType, p.TurnID, p.ArrivalAttemptID}, "\x00")))
	return "zalo_arrivals:" + hex.EncodeToString(digest[:])
}

// BeginRecentArrivalLookup invalidates any prior photo candidates before MCP
// arguments are validated. The returned ID makes later writes conditional, so
// an older slow request cannot restore candidates after a newer request.
func BeginRecentArrivalLookup(ctx context.Context, p *GroupPermissionContext) string {
	key := arrivalKey(p)
	if key == "" || db.RedisClient == nil {
		return ""
	}
	lookup := recentArrivalLookup{ID: uuid.NewString()}
	data, _ := json.Marshal(lookup)
	if err := db.RedisClient.Set(ctx, key, data, recentArrivalTTL).Err(); err != nil {
		log.Printf("[arrivals] cannot begin receipt lookup: %v", err)
		return ""
	}
	return lookup.ID
}

var updateRecentArrivalLookup = redis.NewScript(`
local raw = redis.call("get", KEYS[1])
if not raw then return 0 end
local current = cjson.decode(raw)
if current.id ~= ARGV[1] then return 0 end
redis.call("psetex", KEYS[1], ARGV[3], ARGV[2])
return 1
`)

func updateArrivalLookup(ctx context.Context, p *GroupPermissionContext, lookup recentArrivalLookup) bool {
	key := arrivalKey(p)
	if key == "" || db.RedisClient == nil || lookup.ID == "" {
		return false
	}
	data, _ := json.Marshal(lookup)
	ok, err := updateRecentArrivalLookup.Run(ctx, db.RedisClient, []string{key}, lookup.ID, data, recentArrivalTTL.Milliseconds()).Int()
	if err != nil {
		log.Printf("[arrivals] cannot update receipt lookup: %v", err)
	}
	return err == nil && ok == 1
}

// AuthorizeRecentArrivalLookup marks a syntactically valid, signed recent/all
// lookup. It remains evidence for a handover when the upstream ERP is
// unavailable, while malformed or forbidden calls never become evidence.
func AuthorizeRecentArrivalLookup(ctx context.Context, p *GroupPermissionContext, lookupID string) bool {
	return updateArrivalLookup(ctx, p, recentArrivalLookup{ID: lookupID, Authorized: true})
}

// CompleteRecentArrivalLookup stores only the exact visible SKUs returned by
// the current authorized lookup.
func CompleteRecentArrivalLookup(ctx context.Context, p *GroupPermissionContext, lookupID string, skus []string) bool {
	return updateArrivalLookup(ctx, p, recentArrivalLookup{ID: lookupID, Authorized: true, Complete: true, SKUs: skus})
}

// RecordRecentArrivalSKUs is retained for callers that already hold a
// completed authorized result.
func RecordRecentArrivalSKUs(ctx context.Context, p *GroupPermissionContext, skus []string) bool {
	id := BeginRecentArrivalLookup(ctx, p)
	return id != "" && AuthorizeRecentArrivalLookup(ctx, p, id) && CompleteRecentArrivalLookup(ctx, p, id, skus)
}

func recentArrivalLookupForTurn(ctx context.Context, p *GroupPermissionContext) recentArrivalLookup {
	key := arrivalKey(p)
	if key == "" || db.RedisClient == nil {
		return recentArrivalLookup{}
	}
	data, err := db.RedisClient.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return recentArrivalLookup{}
	}
	var lookup recentArrivalLookup
	if err != nil || json.Unmarshal(data, &lookup) != nil {
		log.Printf("[arrivals] cannot load receipt lookup: %v", err)
		return recentArrivalLookup{}
	}
	return lookup
}

// HasRecentArrivalLookup reports whether the current signed turn performed a
// valid recent/all MCP lookup, including an empty result or upstream failure.
func HasRecentArrivalLookup(ctx context.Context, p *GroupPermissionContext) bool {
	return recentArrivalLookupForTurn(ctx, p).Authorized
}

// RecentArrivalMatched reports whether the latest authorized lookup completed
// with at least one visible receipt SKU. Call it before consuming photos.
func RecentArrivalMatched(ctx context.Context, p *GroupPermissionContext) bool {
	lookup := recentArrivalLookupForTurn(ctx, p)
	return lookup.Authorized && lookup.Complete && len(lookup.SKUs) > 0
}

var takeRecentArrivalSKUs = redis.NewScript(`
local raw = redis.call("get", KEYS[1])
if not raw then return nil end
local current = cjson.decode(raw)
if not current.authorized or not current.complete then return nil end
local result = current.skus and cjson.encode(current.skus) or "[]"
current.complete = false
current.skus = nil
redis.call("psetex", KEYS[1], ARGV[1], cjson.encode(current))
return result
`)

func TakeRecentArrivalSKUs(ctx context.Context, p *GroupPermissionContext) []string {
	key := arrivalKey(p)
	if key == "" || db.RedisClient == nil {
		return nil
	}
	raw, err := takeRecentArrivalSKUs.Run(ctx, db.RedisClient, []string{key}, recentArrivalTTL.Milliseconds()).Text()
	if err == redis.Nil {
		return nil
	}
	var skus []string
	if err != nil || json.Unmarshal([]byte(raw), &skus) != nil {
		log.Printf("[arrivals] cannot consume photo candidates: %v", err)
		return nil
	}
	return skus
}
