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
// to it, so that work they then give an assistant can take the file along, and
// who trains the vault can have all of it read.
const (
	sentFilesFor  = 24 * time.Hour
	sentFilesKept = 10
	// sentFilesWait is about how long a reply waits for the list at most.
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
	sum := sha256.Sum256([]byte(strings.Join([]string{c.TenantID, c.ChannelID, c.SenderID, c.UserID}, "\x00")))
	return "my_assistants:sent_files:" + hex.EncodeToString(sum[:])
}

// SentMessage is a message in a PersonalChat, sent when Zalo says it was.
type SentMessage struct {
	ID     string
	SentAt time.Time
	Files  []models.WorkAttachmentSource
}

// NoteSentFiles remembers the files of the messages of the turn turnID, in the
// order they were sent, when its person may use them (keepsSentFiles). The caller has
// proven that they are from chat; a file sent before the company said that the
// account is this person's (linkedSince) is not kept. Noting a turn again
// changes nothing. A turn whose files could not be remembered must not be
// answered: "this file" would then be an older one.
func NoteSentFiles(ctx context.Context, chat PersonalChat, turnID string, messages []SentMessage) error {
	if db.RedisClient == nil {
		return nil // nothing that uses them works either
	}
	if keep, err := chat.keepsSentFiles(ctx, turnID); err != nil || !keep {
		return err
	}
	since, err := chat.linkedSince(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	var members []redis.Z
	for _, m := range messages {
		if m.SentAt.Before(since) {
			continue
		}
		if m.SentAt.After(now) {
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
	if len(members) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, sentFilesNoteWait)
	defer cancel()
	key := chat.sentFilesKey()
	pipe := db.RedisClient.TxPipeline()
	pipe.ZAddNX(ctx, key, members...)
	pipe.ZRemRangeByRank(ctx, key, 0, -sentFilesKept-1)
	pipe.Expire(ctx, key, sentFilesFor)
	_, err = pipe.Exec(ctx)
	return err
}

// keepsSentFiles reports whether the person of c may do something with a file
// they send there: give it to an assistant of theirs, have it written into the
// company's vault (second_brain_read), or have an agent of the company that has
// the tool send it to a customer (ToolEmailCustomer).
func (c PersonalChat) keepsSentFiles(ctx context.Context, turnID string) (bool, error) {
	grant, err := OwnAssistants(ctx, c, turnID)
	if err != nil || grant != nil {
		return grant != nil, err
	}
	if c.UserID == "" || turnID == "" {
		return false, nil
	}
	if trains, err := c.trainsVault(ctx); err != nil || trains {
		return trains, err
	}
	if on, err := Enabled(ctx, c.TenantID); err != nil || !on {
		return false, err
	}
	company, err := ListAgents(ctx, c.TenantID)
	if err != nil || !slices.ContainsFunc(company, func(a Agent) bool { return a.IsActive && a.HasTool(ToolEmailCustomer) }) {
		return false, err
	}
	may, err := MemberRights(ctx, c.TenantID, c.UserID)
	return err == nil && len(ToolsFor([]string{ToolEmailCustomer}, may)) == 1, err
}

// UpTo leaves out of files those sent after last, the time of the last message
// of a turn; all stay when it is not known.
func UpTo(files []SentFile, last time.Time) []SentFile {
	if last.IsZero() {
		return files
	}
	// Files of one turn are listed milliseconds apart.
	end := last.Add(50 * time.Millisecond)
	return slices.DeleteFunc(files, func(f SentFile) bool { return f.SentAt.After(end) })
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
