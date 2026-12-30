package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Who trains the vault on Zalo has the bot read a file they sent there
// (SentFiles). An AI model copies out the pages that are pictures. That takes
// time and money, so a page is kept as long as the talk about the file goes on
// (toldFor), and one turn looks at a few of them only.

// FilePage is a page of a sent file as a model copied it out; Cut says that it
// is only the beginning.
type FilePage struct {
	Text string `json:"text"`
	Cut  bool   `json:"cut,omitempty"`
}

// The pages of a person are under one key, for the same reason as in toldKey.
func filePagesKey(tenantID, userID string) string {
	return "second_brain:pages:" + tenantID + ":" + userID
}

// KeepFilePage keeps a page that was paid for, also when its turn has ended
// meanwhile.
func KeepFilePage(ctx context.Context, tenantID, userID, fileID string, page int, read FilePage) {
	raw, err := json.Marshal(read)
	if err != nil || db.RedisClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), toldWait)
	defer cancel()
	key := filePagesKey(tenantID, userID)
	pipe := db.RedisClient.TxPipeline()
	pipe.HSet(ctx, key, fmt.Sprintf("%s:%d", fileID, page), raw)
	pipe.Expire(ctx, key, toldFor)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("[second-brain] tenant %s: keep page %d of a file: %v", tenantID, page, err)
	}
}

// KeptFilePages are the pages of a file that were copied out before.
func KeptFilePages(ctx context.Context, tenantID, userID, fileID string) (map[int]FilePage, error) {
	if db.RedisClient == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, toldWait)
	defer cancel()
	kept, err := db.RedisClient.HGetAll(ctx, filePagesKey(tenantID, userID)).Result()
	if err != nil {
		return nil, err
	}
	pages := map[int]FilePage{}
	for name, raw := range kept {
		id, number, _ := strings.Cut(name, ":")
		page, err := strconv.Atoi(number)
		var read FilePage
		if id == fileID && err == nil && json.Unmarshal([]byte(raw), &read) == nil {
			pages[page] = read
		}
	}
	return pages, nil
}

// CountLook counts a page that a model is about to look at in the turn of
// grant, and says how many that makes.
func CountLook(ctx context.Context, grant *engine.SecondBrainGrant) (int64, error) {
	if db.RedisClient == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, toldWait)
	defer cancel()
	key := "second_brain:looks:" + grant.Turn
	pipe := db.RedisClient.TxPipeline()
	looks := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, time.Hour) // longer than any turn
	_, err := pipe.Exec(ctx)
	return looks.Val(), err
}
