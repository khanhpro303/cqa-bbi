package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// recentConversations bounds one look at what just happened on a channel.
const recentConversations = 100

const recentPace = 500 * time.Millisecond

// errSyncRunning: a sync of the channel is running, which brings the same.
var errSyncRunning = errors.New("a sync of the channel is running")

var channelSyncLocks sync.Map // channel ID → *sync.RWMutex

// channelSyncLock keeps SyncRecent off a channel while SyncChannel reads it:
// both would create a new customer's conversation at once.
func channelSyncLock(channelID string) *sync.RWMutex {
	lock, _ := channelSyncLocks.LoadOrStore(channelID, new(sync.RWMutex))
	return lock.(*sync.RWMutex)
}

// syncsFiles reports whether the channel keeps its attachments in CQA.
func syncsFiles(channel models.Channel) bool {
	var meta struct {
		SyncFiles any `json:"sync_files"`
	}
	_ = json.Unmarshal([]byte(channel.Metadata), &meta)
	on, _ := meta.SyncFiles.(bool)
	return on
}

// SyncRecent brings what happened on a Facebook Page since a moment ago, so
// that people see it at once. SyncChannel stays the one that keeps the channel
// complete: this neither moves its window nor records a result, and starts no
// after-sync job. It fails only when Facebook does not say what happened; what
// it does not get to, the channel sync brings.
func (s *SyncEngine) SyncRecent(ctx context.Context, channel models.Channel, since time.Time) error {
	lock := channelSyncLock(channel.ID)
	if !lock.TryLock() {
		return errSyncRunning
	}
	defer lock.Unlock()
	credentials, err := pkg.Decrypt(channel.CredentialsEncrypted, s.cfg.EncryptionKey)
	if err != nil {
		return fmt.Errorf("decrypt failed: %w", err)
	}
	adapter, err := channels.NewAdapter(channel.ChannelType, credentials)
	if err != nil {
		return err
	}
	return s.syncRecent(ctx, channel, adapter, since)
}

func (s *SyncEngine) syncRecent(ctx context.Context, channel models.Channel, adapter channels.ChannelAdapter, since time.Time) error {
	conversations, err := adapter.FetchRecentConversations(ctx, since, recentConversations)
	if err != nil {
		return fmt.Errorf("fetch conversations: %w", err)
	}
	for i, conversation := range conversations {
		// Facebook allows two calls a second for the conversations of a Page.
		if i > 0 && !pause(ctx, recentPace) {
			return nil
		}
		// Its files are the channel sync's to keep: this reads a message several
		// times.
		if _, _, err := s.syncConversation(ctx, channel, adapter, conversation, since, false); err != nil {
			// The channel sync tries it again; the others are not held up.
			log.Printf("[sync] channel %s: recent messages of conversation %s: %v", channel.Name, conversation.ExternalID, err)
		}
	}
	return nil
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
