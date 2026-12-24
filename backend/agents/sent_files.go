package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A person often sends the bot a file first and says what it is for in the
// next message. What they sent is remembered for sentFilesFor, as Zalo's link
// to it, so that work they then give an assistant can take the file along.
const (
	sentFilesFor  = 24 * time.Hour
	sentFilesKept = 10
)

// SentFile is a file or a photo a person sent the bot in their PersonalChat.
type SentFile struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Photo bool   `json:"photo,omitempty"` // has no name of its own
	URL   string `json:"url"`
	// SentAt is when the bot got it.
	SentAt time.Time `json:"-"`
}

func (c PersonalChat) sentFilesKey() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.TenantID, c.ChannelID, c.SenderID, c.UserID}, "\x00")))
	return "my_assistants:sent_files:" + hex.EncodeToString(sum[:])
}

// NoteSentFiles remembers the files of a message in chat, which its caller has
// proven to be from there, when its person may run assistants. files are in
// the order they were sent. Noting a message again changes nothing.
func NoteSentFiles(ctx context.Context, chat PersonalChat, messageID string, files []models.WorkAttachmentSource) error {
	members := make([]redis.Z, 0, len(files))
	now := time.Now()
	for i, f := range files {
		if f.Type != "file" && f.Type != "image" {
			continue // an assistant cannot watch a video
		}
		sum := sha256.Sum256([]byte(f.MessageID + "\x00" + f.URL))
		sent := SentFile{ID: "z" + hex.EncodeToString(sum[:5]), Name: f.Name, Photo: f.Type == "image", URL: f.URL}
		if sent.Photo {
			sent.Name = ""
		}
		raw, err := json.Marshal(sent)
		if err != nil {
			return err
		}
		members = append(members, redis.Z{Score: float64(now.UnixMilli() + int64(i)), Member: raw})
	}
	if len(members) == 0 || db.RedisClient == nil {
		return nil // without Redis no assistant runs either
	}
	if grant, err := OwnAssistants(ctx, chat, messageID); err != nil || grant == nil {
		return err
	}
	key := chat.sentFilesKey()
	pipe := db.RedisClient.TxPipeline()
	pipe.ZAddNX(ctx, key, members...)
	pipe.ZRemRangeByRank(ctx, key, 0, -sentFilesKept-1)
	pipe.Expire(ctx, key, sentFilesFor)
	_, err := pipe.Exec(ctx)
	return err
}

// SentFiles lists what the person of c sent there lately, the last first.
func (c PersonalChat) SentFiles(ctx context.Context) ([]SentFile, error) {
	if db.RedisClient == nil {
		return nil, nil
	}
	rows, err := db.RedisClient.ZRangeByScoreWithScores(ctx, c.sentFilesKey(), &redis.ZRangeBy{
		Min: strconv.FormatInt(time.Now().Add(-sentFilesFor).UnixMilli(), 10), Max: "+inf"}).Result()
	if err != nil {
		return nil, err
	}
	files := make([]SentFile, 0, len(rows))
	for _, row := range slices.Backward(rows) {
		var f SentFile
		if raw, ok := row.Member.(string); ok && json.Unmarshal([]byte(raw), &f) == nil {
			f.SentAt = time.UnixMilli(int64(row.Score))
			files = append(files, f)
		}
	}
	return files, nil
}
