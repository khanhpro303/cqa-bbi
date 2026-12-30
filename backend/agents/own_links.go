package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// The links a person wrote themselves are remembered for ownLinksFor (longer
// than a monthly schedule waits): besides what a web search finds, they are the
// only pages the agents and assistants working for them open. A link that a model wrote may carry what
// the model read to whoever runs the website.
const (
	ownLinksFor  = 60 * 24 * time.Hour
	ownLinksKept = 200
	ownLinksWait = 1500 * time.Millisecond
)

func ownLinksKey(tenantID, userID string) string {
	return "my_assistants:own_links:" + tenantID + ":" + userID
}

// ownLink is the same for http and https: people seldom write either.
func ownLink(link string) string {
	sum := sha256.Sum256([]byte(strings.TrimPrefix(strings.TrimPrefix(link, "http://"), "https://")))
	return hex.EncodeToString(sum[:16])
}

// NoteOwnLinks remembers the links in text, which the user wrote. shown is what
// the app put before them, which a model may have written: a link that is also
// there stays theirs, but does not become theirs. One that is not remembered
// can still be found by a search.
func NoteOwnLinks(ctx context.Context, tenantID, userID, text string, shown ...string) {
	links := knowledge.LinksIn(text)
	if len(links) == 0 || userID == "" || db.RedisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ownLinksWait)
	defer cancel()
	key, now := ownLinksKey(tenantID, userID), float64(time.Now().UnixMilli())
	copied := map[string]bool{}
	for _, link := range knowledge.LinksIn(strings.Join(shown, "\n")) {
		copied[ownLink(link)] = true
	}
	_, err := db.RedisClient.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, link := range links {
			member := ownLink(link)
			pipe.ZAddArgs(ctx, key, redis.ZAddArgs{XX: copied[member], Members: []redis.Z{{Score: now, Member: member}}})
		}
		pipe.ZRemRangeByRank(ctx, key, 0, -ownLinksKept-1)
		pipe.Expire(ctx, key, ownLinksFor)
		return nil
	})
	if err != nil {
		log.Printf("[my-assistants] tenant %s: remember a person's links: %v", tenantID, err)
	}
}

// ForgetOwnLinks drops the links of a person who left the workspace.
func ForgetOwnLinks(ctx context.Context, tenantID, userID string) {
	if db.RedisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ownLinksWait)
	defer cancel()
	if err := db.RedisClient.Del(ctx, ownLinksKey(tenantID, userID)).Err(); err != nil {
		log.Printf("[my-assistants] tenant %s: forget a person's links: %v", tenantID, err)
	}
}

// IsOwnLink reports whether the user wrote link (a knowledge.PageLink)
// themselves lately.
func IsOwnLink(ctx context.Context, tenantID, userID, link string) (bool, error) {
	if db.RedisClient == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, ownLinksWait)
	defer cancel()
	at, err := db.RedisClient.ZScore(ctx, ownLinksKey(tenantID, userID), ownLink(link)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return err == nil && time.Since(time.UnixMilli(int64(at))) < ownLinksFor, err
}
