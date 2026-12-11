package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
)

// CartTurn identifies one inbound message (or collected turn) across retries.
// The signed token only carries its identity and a digest. The MCP handler
// reads the gateway-observed text from Redis, never from an agent argument.
type CartTurn struct {
	ID     string `json:"id"`
	Digest string `json:"digest,omitempty"`
}

func NewCartTurn(ctx context.Context, id, text string) *CartTurn {
	turn := &CartTurn{ID: id}
	text = strings.TrimSpace(text)
	if db.RedisClient != nil && id != "" && text != "" && len(text) <= 8192 {
		turn.Digest = cartTurnDigest(text)
		if err := db.RedisClient.Set(ctx, turn.key(), text, 5*time.Minute).Err(); err != nil {
			turn.Digest = ""
		}
	}
	return turn
}

func (turn *CartTurn) CustomerMessage(ctx context.Context) string {
	if turn == nil || turn.ID == "" || turn.Digest == "" || db.RedisClient == nil {
		return ""
	}
	text, err := db.RedisClient.Get(ctx, turn.key()).Result()
	if err != nil || cartTurnDigest(text) != turn.Digest {
		return ""
	}
	return text
}

func (turn *CartTurn) key() string {
	return "zalo-cart-turn:" + cartTurnDigest(turn.ID+"\x00"+turn.Digest)
}

func cartTurnDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
