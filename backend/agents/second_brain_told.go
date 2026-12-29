package agents

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// On Zalo a later turn sees only the start of the messages before it. Who
// trains the vault often sends the whole text first and answers a question
// about it next ("ai được đọc?"), so the long messages of those with the right
// to are kept whole for a while, for second_brain_read alone.
const (
	toldFor  = 2 * time.Hour
	toldKept = 12
	// toldFrom is the shortest message kept: every channel hands on shorter
	// ones whole (internbotRecentChars is the least).
	toldFrom = 450
	// toldMost is the longest one, a little over what a collected turn holds.
	toldMost = 8000
	toldWait = 1500 * time.Millisecond
)

// The messages of a person are under one key, so that all of them go when the
// person does.
func toldKey(tenantID, userID string) string {
	return "second_brain:told:" + tenantID + ":" + userID
}

type toldText struct {
	Channel string `json:"channel"`
	Sender  string `json:"sender"`
	Text    string `json:"text"`
}

// NoteTold keeps text, which the person of grant typed in chat in the turn of
// grant, for their next turns there. The same text sent again counts from the
// last time. Without it the agent still has what the chat itself hands on.
func NoteTold(ctx context.Context, chat PersonalChat, grant *engine.SecondBrainGrant, text string) {
	text = strings.TrimSpace(text)
	if grant == nil || db.RedisClient == nil || utf8.RuneCountInString(text) < toldFrom {
		return
	}
	if letters := []rune(text); len(letters) > toldMost {
		text = string(letters[:toldMost])
	}
	member, err := json.Marshal(toldText{Channel: chat.ChannelID, Sender: chat.SenderID, Text: text})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, toldWait)
	defer cancel()
	key := toldKey(chat.TenantID, grant.UserID)
	_, err = db.RedisClient.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.ZAddArgs(ctx, key, redis.ZAddArgs{GT: true, Members: []redis.Z{{Score: float64(grant.At.UnixMilli()), Member: member}}})
		pipe.ZRemRangeByRank(ctx, key, 0, -toldKept-1)
		pipe.Expire(ctx, key, toldFor)
		return nil
	})
	if err != nil {
		log.Printf("[second-brain] tenant %s: keep what a person wrote: %v", chat.TenantID, err)
	}
}

// Told is what the person of grant wrote in chat in the turns before that of
// grant, the newest first, each under the time it was sent; "" when there is
// nothing the turn has not seen whole.
func Told(ctx context.Context, chat PersonalChat, grant *engine.SecondBrainGrant) string {
	if grant == nil || grant.At.IsZero() || db.RedisClient == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, toldWait)
	defer cancel()
	kept, err := db.RedisClient.ZRevRangeWithScores(ctx, toldKey(chat.TenantID, grant.UserID), 0, -1).Result()
	if err != nil {
		log.Printf("[second-brain] tenant %s: read what a person wrote: %v", chat.TenantID, err)
		return ""
	}
	var parts []string
	for _, member := range kept {
		at := time.UnixMilli(int64(member.Score))
		if at.UnixMilli() >= grant.At.UnixMilli() || grant.At.Sub(at) > toldFor {
			continue
		}
		var told toldText
		raw, _ := member.Member.(string)
		if json.Unmarshal([]byte(raw), &told) != nil || told.Channel != chat.ChannelID || told.Sender != chat.SenderID {
			continue
		}
		sent, _ := engine.DongNghiepNow(chat.TenantID, at)
		parts = append(parts, "["+sent+"]\n"+told.Text)
	}
	return strings.Join(parts, "\n\n")
}

// ForgetTold drops what a person wrote who left the workspace, and what was
// read of their files.
func ForgetTold(ctx context.Context, tenantID, userID string) {
	if db.RedisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, toldWait)
	defer cancel()
	if err := db.RedisClient.Del(ctx, toldKey(tenantID, userID), filePagesKey(tenantID, userID)).Err(); err != nil {
		log.Printf("[second-brain] tenant %s: forget what a person wrote: %v", tenantID, err)
	}
}
