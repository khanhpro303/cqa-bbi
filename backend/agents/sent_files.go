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
	// sentFilesWait is how long a reply waits for the list at most.
	sentFilesWait = 1500 * time.Millisecond
)

// SentFile is a file or a photo a person sent the bot in their PersonalChat.
type SentFile struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Photo bool   `json:"photo,omitempty"` // has no name of its own
	URL   string `json:"url"`
	// SentAt is when Zalo says it was sent.
	SentAt time.Time `json:"-"`
}

func (c PersonalChat) sentFilesKey() string {
	return "my_assistants:sent_files:" + c.sum(c.UserID)
}

// senderKey names who the sender of a message was when it arrived.
func (c PersonalChat) senderKey(messageID string) string {
	return "my_assistants:sent_by:" + c.sum(messageID)
}

func (c PersonalChat) sum(of string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.TenantID, c.ChannelID, c.SenderID, of}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// assistantReads: an assistant cannot watch a video.
func assistantReads(f models.WorkAttachmentSource) bool { return f.Type == "file" || f.Type == "image" }

// senderKeys has one key per message that carries a file for assistants.
func (c PersonalChat) senderKeys(files []models.WorkAttachmentSource) []string {
	var keys []string
	for _, f := range files {
		if key := c.senderKey(f.MessageID); assistantReads(f) && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// ClaimSentFiles records that the files of messages arriving in chat are its
// user's. The Zalo account may be linked to somebody else before a message is
// answered, or answered again: NoteSentFiles then keeps its files from them.
func ClaimSentFiles(ctx context.Context, chat PersonalChat, files []models.WorkAttachmentSource) error {
	keys := chat.senderKeys(files)
	if len(keys) == 0 || chat.UserID == "" || db.RedisClient == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesWait)
	defer cancel()
	_, err := db.RedisClient.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, key := range keys {
			pipe.SetNX(ctx, key, chat.UserID, sentFilesFor)
		}
		return nil
	})
	return err
}

// SentFilesClaimed reports whether these files, of a chat whose messages
// NoteSentFiles gets as they arrive, went through it.
func SentFilesClaimed(ctx context.Context, chat PersonalChat, files []models.WorkAttachmentSource) (bool, error) {
	owners, err := chat.senders(ctx, files)
	return !slices.Contains(owners, ""), err
}

// senders has who each of senderKeys belongs to; "" for nobody yet.
func (c PersonalChat) senders(ctx context.Context, files []models.WorkAttachmentSource) ([]string, error) {
	keys := c.senderKeys(files)
	if len(keys) == 0 || db.RedisClient == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesWait)
	defer cancel()
	rows, err := db.RedisClient.MGet(ctx, keys...).Result()
	owners := make([]string, len(rows))
	for i, row := range rows {
		owners[i], _ = row.(string)
	}
	return owners, err
}

// NoteSentFiles remembers the files of the messages of the turn turnID, which
// its caller has proven to be from chat, when its person may run assistants.
// files are in the order they were sent, each at sentAt of its message. Noting
// a message again changes nothing.
func NoteSentFiles(ctx context.Context, chat PersonalChat, turnID string, files []models.WorkAttachmentSource, sentAt func(messageID string) time.Time) error {
	files = slices.DeleteFunc(slices.Clone(files), func(f models.WorkAttachmentSource) bool { return !assistantReads(f) })
	if len(files) == 0 || db.RedisClient == nil {
		return nil // without Redis no assistant runs either
	}
	if grant, err := OwnAssistants(ctx, chat, turnID); err != nil {
		return err
	} else if grant == nil {
		return ClaimSentFiles(ctx, chat, files)
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesWait)
	defer cancel()
	keys := chat.senderKeys(files)
	owners, err := chat.senders(ctx, files)
	if err != nil {
		return err
	}
	now := time.Now()
	var members []redis.Z
	for i, f := range files {
		if owner := owners[slices.Index(keys, chat.senderKey(f.MessageID))]; owner != "" && owner != chat.UserID {
			continue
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
		at := sentAt(f.MessageID)
		if at.IsZero() || at.After(now) {
			at = now
		}
		members = append(members, redis.Z{Score: float64(at.UnixMilli() + int64(i)), Member: raw})
	}
	if len(members) == 0 {
		return nil
	}
	list := chat.sentFilesKey()
	_, err = db.RedisClient.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, key := range keys {
			pipe.SetNX(ctx, key, chat.UserID, sentFilesFor)
		}
		pipe.ZAddNX(ctx, list, members...)
		pipe.ZRemRangeByRank(ctx, list, 0, -sentFilesKept-1)
		pipe.Expire(ctx, list, sentFilesFor)
		return nil
	})
	return err
}

// SentFiles lists what the person of c sent there lately, the last first.
func (c PersonalChat) SentFiles(ctx context.Context) ([]SentFile, error) {
	if db.RedisClient == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesWait)
	defer cancel()
	rows, err := db.RedisClient.ZRangeByScoreWithScores(ctx, c.sentFilesKey(), &redis.ZRangeBy{
		Min: strconv.FormatInt(time.Now().Add(-sentFilesFor).UnixMilli(), 10), Max: "+inf"}).Result()
	if err != nil {
		return nil, err
	}
	files := make([]SentFile, 0, len(rows))
	for _, row := range slices.Backward(rows) {
		var f SentFile
		if raw, ok := row.Member.(string); ok && json.Unmarshal([]byte(raw), &f) == nil &&
			!slices.ContainsFunc(files, func(have SentFile) bool { return have.ID == f.ID }) {
			f.SentAt = time.UnixMilli(int64(row.Score))
			files = append(files, f)
		}
	}
	return files, nil
}
