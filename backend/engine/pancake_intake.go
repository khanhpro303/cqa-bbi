package engine

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pancake"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
)

const (
	intakeEvery = 15 * time.Second
	// intakeGap is the least time between two looks at a Page.
	intakeGap = 10 * time.Second
	// intakeSettle: Facebook may show a message a moment after Pancake does, so
	// what is this new is looked at again.
	intakeSettle  = 45 * time.Second
	intakeOverlap = time.Minute
	// intakeReach is how far back it brings messages; the channel sync has the
	// rest.
	intakeReach = time.Hour
	intakeTime  = time.Minute
)

// PancakeIntake brings a Page's new messages into CQA within seconds instead of
// at the next channel sync. Pancake, asked with the Page token staff also send
// with, only tells that something happened; the messages come from where every
// sync has them: Facebook, or Pancake for the other channels.
type PancakeIntake struct {
	DB  *gorm.DB
	Key string
	// Bring reads what happened on the channel since then.
	Bring func(ctx context.Context, channel models.Channel, since time.Time) error
	// BaseURL is Pancake's API, "" for the real one.
	BaseURL string

	kick chan string
}

func NewPancakeIntake(conn *gorm.DB, cfg *config.Config) *PancakeIntake {
	return &PancakeIntake{DB: conn, Key: cfg.EncryptionKey, Bring: NewSyncEngine(cfg).SyncRecent, kick: make(chan string, 64)}
}

// Kick looks at the channel's Page now. It never blocks: what is missed here is
// seen on the next round.
func (p *PancakeIntake) Kick(channelID string) {
	select {
	case p.kick <- channelID:
	default:
	}
}

// Run looks at every Page with a token until ctx ends.
func (p *PancakeIntake) Run(ctx context.Context) {
	ticker := time.NewTicker(intakeEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.look(ctx, "", intakeGap)
		case channelID := <-p.kick:
			p.look(ctx, channelID, intakeGap)
		}
	}
}

// look asks after one channel, or all, that nobody asked after since gap ago.
// It does not wait: a slow Page holds up no other.
func (p *PancakeIntake) look(ctx context.Context, channelID string, gap time.Duration) *sync.WaitGroup {
	all := new(sync.WaitGroup)
	due := p.DB.WithContext(ctx).Model(&models.PancakeLabelState{}).
		Joins("JOIN channels ON channels.id = pancake_label_states.channel_id AND channels.tenant_id = pancake_label_states.tenant_id").
		Where("channels.is_active = ?", true).
		Where("(channels.channel_type = 'facebook' AND LENGTH(pancake_label_states.page_token_encrypted) > 0 OR channels.channel_type IN ?)", channels.PancakeChannelTypes).
		Where("(pancake_label_states.inbox_checked_at IS NULL OR pancake_label_states.inbox_checked_at <= ?)", time.Now().UTC().Add(-gap))
	if channelID != "" {
		due = due.Where("pancake_label_states.channel_id = ?", channelID)
	}
	var states []models.PancakeLabelState
	if err := due.Find(&states).Error; err != nil {
		if ctx.Err() == nil {
			log.Printf("[pancake-intake] list Pages: %v", err)
		}
		return all
	}
	for _, state := range states {
		all.Go(func() {
			defer func() {
				if fault := recover(); fault != nil {
					log.Printf("[pancake-intake] channel %s panicked: %v\n%s", state.ChannelID, fault, debug.Stack())
				}
			}()
			// Nobody else looks while this does, on no server.
			now := time.Now().UTC()
			claim := now.Add(intakeTime).Truncate(time.Millisecond) // as the database keeps it
			taken := p.DB.WithContext(ctx).Model(&models.PancakeLabelState{}).Where("channel_id = ?", state.ChannelID).
				Where("(inbox_checked_at IS NULL OR inbox_checked_at <= ?)", now.Add(-gap)).UpdateColumn("inbox_checked_at", claim)
			if taken.Error != nil || taken.RowsAffected == 0 {
				return
			}
			work, cancel := context.WithTimeout(ctx, intakeTime)
			defer cancel()
			err := p.page(work, state, now)
			next := now
			if rest := intakeRest(err); rest > 0 && ctx.Err() == nil {
				log.Printf("[pancake-intake] channel %s, next look in %s: %v", state.ChannelID, rest, err)
				next = time.Now().UTC().Add(rest)
			}
			save, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancelSave()
			// Not over a new token, which clears it, nor over another look.
			if err := p.DB.WithContext(save).Model(&models.PancakeLabelState{}).Where("channel_id = ? AND inbox_checked_at = ?", state.ChannelID, claim).
				UpdateColumn("inbox_checked_at", next).Error; err != nil {
				log.Printf("[pancake-intake] channel %s: %v", state.ChannelID, err)
			}
		})
	}
	return all
}

// intakeRest is how long a Page is left alone after err. The channel sync goes
// on meanwhile.
func intakeRest(err error) time.Duration {
	var refused *pancake.APIError
	switch {
	case err == nil, errors.Is(err, errSyncRunning):
		return 0
	case errors.As(err, &refused) && (refused.Kind == "auth" || refused.Kind == "permission" || refused.Kind == "not_found"):
		return 10 * time.Minute
	}
	return 2 * time.Minute
}

func (p *PancakeIntake) page(ctx context.Context, state models.PancakeLabelState, now time.Time) error {
	var channel models.Channel
	if err := p.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", state.ChannelID, state.TenantID).Take(&channel).Error; err != nil {
		return err
	}
	client := pancake.NewClient(pancakelabels.PageAccess(channel, state, p.Key))
	if p.BaseURL != "" {
		client.BaseURL = p.BaseURL
	}
	latest, err := client.ListInboxConversations(ctx, "")
	if err != nil || latest.Newest.IsZero() {
		return err
	}
	// As exact as the database keeps it, else it always looks new.
	newest := latest.Newest.Truncate(time.Millisecond)
	since := now
	if state.InboxSeenAt != nil {
		since = *state.InboxSeenAt
	}
	if !newest.After(since) && now.Sub(newest) > intakeSettle {
		return p.seen(ctx, state, newest)
	}
	if newest.Before(since) {
		since = newest
	}
	if since = since.Add(-intakeOverlap); since.Before(now.Add(-intakeReach)) {
		since = now.Add(-intakeReach)
	}
	if err := p.Bring(ctx, channel, since); err != nil {
		return err
	}
	return p.seen(ctx, state, newest)
}

func (p *PancakeIntake) seen(ctx context.Context, state models.PancakeLabelState, at time.Time) error {
	if state.InboxSeenAt != nil && !at.After(*state.InboxSeenAt) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return p.DB.WithContext(ctx).Model(&models.PancakeLabelState{}).Where("channel_id = ?", state.ChannelID).UpdateColumn("inbox_seen_at", at).Error
}
