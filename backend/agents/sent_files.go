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
	// sentFilesNoteWait lets Redis miss a beat: a turn that comes again later
	// may find the next message answered without its file.
	sentFilesNoteWait = 5 * time.Second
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

// senderKey names whose a message in the chat is.
func (c PersonalChat) senderKey(messageID string) string {
	return "my_assistants:sent_by:" + c.sum(messageID)
}

func (c PersonalChat) sum(of string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.TenantID, c.ChannelID, c.SenderID, of}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// ClaimMessages records that these messages in chat are its user's, and
// reports whether they all are: a message stays with whom it was first
// recorded for. The Zalo account may be linked to somebody else before a
// message is answered, or answered again.
func ClaimMessages(ctx context.Context, chat PersonalChat, ids ...string) (bool, error) {
	if chat.UserID == "" || len(ids) == 0 || db.RedisClient == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesWait)
	defer cancel()
	return chat.claim(ctx, ids)
}

func (c PersonalChat) claim(ctx context.Context, ids []string) (bool, error) {
	keys := make([]string, len(ids))
	pipe := db.RedisClient.Pipeline()
	for i, id := range ids {
		keys[i] = c.senderKey(id)
		pipe.SetNX(ctx, keys[i], c.UserID, sentFilesFor)
	}
	owners := pipe.MGet(ctx, keys...)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return !slices.ContainsFunc(owners.Val(), func(owner any) bool { return owner != any(c.UserID) }), nil
}

// SentMessage is a message in a PersonalChat, sent when Zalo says it was.
type SentMessage struct {
	ID     string
	SentAt time.Time
	Files  []models.WorkAttachmentSource
}

// NoteSentFiles remembers the files of the messages of the turn turnID, in the
// order they were sent, when its person may run assistants. The caller has
// proven that they are from chat; files of a turn that began as another
// user's (ClaimMessages) are not kept. Noting a turn again changes nothing. A
// turn whose files could not be remembered must not be answered: "this file"
// would then be an older one.
func NoteSentFiles(ctx context.Context, chat PersonalChat, turnID string, messages []SentMessage) error {
	now := time.Now()
	var ids []string
	var members []redis.Z
	for _, m := range messages {
		ids = append(ids, m.ID)
		if m.SentAt.IsZero() || m.SentAt.After(now) {
			m.SentAt = now
		}
		for _, f := range m.Files {
			if f.Type != "file" && f.Type != "image" {
				continue // an assistant cannot watch a video
			}
			sum := sha256.Sum256([]byte(m.ID + "\x00" + f.URL))
			sent := SentFile{ID: "z" + hex.EncodeToString(sum[:5]), Name: f.Name, Photo: f.Type == "image", URL: f.URL}
			if sent.Photo {
				sent.Name = ""
			}
			raw, err := json.Marshal(sent)
			if err != nil {
				return err
			}
			members = append(members, redis.Z{Score: float64(m.SentAt.UnixMilli() + int64(len(members))), Member: raw})
		}
	}
	if len(members) == 0 || db.RedisClient == nil {
		return nil // without Redis no assistant runs either
	}
	grant, err := OwnAssistants(ctx, chat, turnID)
	if err != nil {
		return err
	}
	if grant == nil {
		_, _ = ClaimMessages(ctx, chat, ids...) // for whoever has the account next
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesNoteWait)
	defer cancel()
	if own, err := chat.claim(ctx, ids); err != nil || !own {
		return err
	}
	key := chat.sentFilesKey()
	pipe := db.RedisClient.TxPipeline()
	pipe.ZAddNX(ctx, key, members...)
	pipe.ZRemRangeByRank(ctx, key, 0, -sentFilesKept-1)
	pipe.Expire(ctx, key, sentFilesFor)
	_, err = pipe.Exec(ctx)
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
