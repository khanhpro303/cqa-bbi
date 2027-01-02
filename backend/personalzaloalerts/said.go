package personalzaloalerts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
)

// What CQA sends from a personal Zalo account looks there like what a person
// types on it. RememberSaid keeps what CQA sent to a chat, for as long as an
// agent can read it back (chatmemory.HistoryWindow) and a day more, so that
// SaidByCQA can tell the two apart.

const saidKeep = 48 * time.Hour

// Chat is a chat of a personal Zalo account. ThreadType is "user" or "group".
type Chat struct {
	TenantID, ChannelID, AccountExternalID, ThreadType, ThreadID string
}

func (c Chat) saidKey() string {
	return "personal_zalo_bot_said:" + saidDigest(strings.Join([]string{c.TenantID, c.ChannelID, c.AccountExternalID, c.ThreadType, c.ThreadID}, "\x00"))
}

func saidDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// saidMember is the start of a message, which is all that the gateway sends of
// it, without the spacing that Zalo may change.
func saidMember(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	return saidDigest(string(runes[:min(len(runes), 400)]))
}

// RememberSaid keeps that CQA sends text to the chat. Call it before sending.
func RememberSaid(ctx context.Context, chat Chat, text string) {
	if db.RedisClient == nil || strings.TrimSpace(text) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	key, now := chat.saidKey(), time.Now()
	pipe := db.RedisClient.TxPipeline()
	pipe.ZAdd(ctx, key, redis.Z{Score: float64(now.Unix()), Member: saidMember(text)})
	pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(now.Add(-saidKeep).Unix(), 10))
	pipe.Expire(ctx, key, saidKeep)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("[personal-zalo] channel %s: cannot keep what CQA said: %v", chat.ChannelID, err)
	}
}

// SaidByCQA tells whether CQA sent a text to the chat lately.
func SaidByCQA(ctx context.Context, chat Chat) func(text string) bool {
	said := map[string]bool{}
	if db.RedisClient != nil {
		members, err := db.RedisClient.ZRange(ctx, chat.saidKey(), 0, -1).Result()
		if err != nil {
			log.Printf("[personal-zalo] channel %s: cannot read what CQA said: %v", chat.ChannelID, err)
		}
		for _, member := range members {
			said[member] = true
		}
	}
	return func(text string) bool { return said[saidMember(text)] }
}
