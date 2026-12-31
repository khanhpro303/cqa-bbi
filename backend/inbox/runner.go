package inbox

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	poll = 5 * time.Second
	// sendTimeout is longer than the gateway holds a message back, so that
	// its answer is known: after it the message can no longer go out.
	sendTimeout = 130 * time.Second
	// lost is when a message still being sent has lost its server.
	lost = sendTimeout + 30*time.Second
	// waitFor bounds how late a message may go out: an answer that comes
	// long after it was written can be wrong by then.
	waitFor    = 10 * time.Minute
	retryAfter = 15 * time.Second
	// giveUp is after how many messages in a row a channel that cannot be
	// reached is left alone until the next poll.
	giveUp  = 3
	keepFor = 30 * 24 * time.Hour
	// tellTimeout bounds telling of one message; it is told at the next poll.
	tellTimeout = 5 * time.Second
)

// Kick makes Run look at the queue now.
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Run sends what is queued until ctx ends: one message at a time on a channel,
// a conversation's in the order they were written, and channels beside each
// other. A scheduled message is queued when its time comes.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	var mu sync.Mutex
	busy := map[string]bool{}
	var pruned time.Time
	for {
		if err := errors.Join(s.release(ctx, time.Now().UTC()), s.settle(ctx, time.Now().UTC())); err != nil && ctx.Err() == nil {
			log.Printf("[inbox] settle the queue: %v", err)
		}
		s.tell(ctx)
		if time.Since(pruned) > time.Hour {
			pruned = time.Now()
			s.prune(ctx, pruned)
		}
		var waiting []string
		if err := s.DB.WithContext(ctx).Model(&models.InboxOutgoing{}).Distinct("channel_id").
			Where("status = ? AND next_at <= ?", Queued, time.Now().UTC()).Pluck("channel_id", &waiting).Error; err != nil && ctx.Err() == nil {
			log.Printf("[inbox] read the queue: %v", err)
		}
		for _, channelID := range waiting {
			mu.Lock()
			if !busy[channelID] {
				busy[channelID] = true
				go func() {
					defer func() {
						if fault := recover(); fault != nil {
							log.Printf("[inbox] channel %s panicked: %v\n%s", channelID, fault, debug.Stack())
						}
						mu.Lock()
						delete(busy, channelID)
						mu.Unlock()
					}()
					s.drain(ctx, channelID)
				}()
			}
			mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.kick:
		}
	}
}

// inTurn keeps back what comes after a message of the same conversation that is
// being sent, by this server or another, or that is still queued. The other
// conversations of the channel go on.
const inTurn = `NOT EXISTS (SELECT 1 FROM inbox_outgoings e WHERE e.conversation_id = inbox_outgoings.conversation_id AND e.id <> inbox_outgoings.id
	AND (e.status = 'sending' OR (e.status = 'queued'
		AND (e.queued_at, e.created_at, e.seq, e.id) < (inbox_outgoings.queued_at, inbox_outgoings.created_at, inbox_outgoings.seq, inbox_outgoings.id))))`

// drain sends the channel's messages until none is due. One that is tried again
// goes behind those that became due before it.
func (s *Service) drain(ctx context.Context, channelID string) {
	for unreachable := 0; unreachable < giveUp && ctx.Err() == nil; {
		var row models.InboxOutgoing
		err := s.DB.WithContext(ctx).Where("channel_id = ? AND status = ? AND next_at <= ?", channelID, Queued, time.Now().UTC()).Where(inTurn).
			Order("next_at, queued_at, created_at, seq, id").Limit(1).Find(&row).Error
		if err == nil && row.ID == "" {
			return
		}
		if err == nil {
			err = s.deliver(ctx, row)
		}
		if errors.Is(err, ErrUnavailable) {
			unreachable++
			continue
		}
		unreachable = 0
		if err != nil {
			log.Printf("[inbox] channel %s: %v", channelID, err)
			return // the next poll goes on
		}
	}
}

// deliver sends one message and writes down what came of it. It returns
// ErrUnavailable when the channel cannot be reached and the message waits.
func (s *Service) deliver(ctx context.Context, row models.InboxOutgoing) error {
	taken := s.DB.WithContext(ctx).Model(&models.InboxOutgoing{}).Where("id = ? AND status = ? AND attempt = ?", row.ID, Queued, row.Attempt).
		Updates(map[string]any{"status": Sending, "updated_at": time.Now().UTC()})
	if taken.Error != nil || taken.RowsAffected == 0 {
		return taken.Error
	}
	changed(row.TenantID)
	defer changed(row.TenantID)
	// What was begun is finished and written down, also while the server stops.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	began := time.Now().UTC()
	sent, err := s.send(work, row)
	at := time.Now().UTC().Truncate(time.Millisecond)
	save, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancelSave()
	if err == nil {
		if err = s.record(save, sent.raw, row, sent.messageID, began, at); err != nil {
			// It arrived. The row stays, and must not be taken for unsent.
			return errors.Join(fmt.Errorf("record %s: %w", row.ID, err), s.end(save, row, Unknown, CodeInterrupted))
		}
		return nil
	}
	var refused Refused
	var closed CannotSend
	switch {
	case errors.As(err, &refused):
		return s.end(save, row, Failed, refused.Code)
	case errors.As(err, &closed):
		return s.end(save, row, notSent(row), closed.code())
	case errors.Is(err, ErrUnavailable):
		if err := s.DB.WithContext(save).Model(&models.InboxOutgoing{}).Where("id = ? AND status = ?", row.ID, Sending).
			Updates(map[string]any{"status": Queued, "error": CodeGatewayOffline, "next_at": time.Now().UTC().Add(retryAfter), "updated_at": time.Now().UTC()}).Error; err != nil {
			return err
		}
		return ErrUnavailable
	default:
		log.Printf("[inbox] message %s: %v", row.ID, err)
		if sent.once && !errors.Is(err, ErrUnknown) {
			// Handing the same delivery over again tells how it went.
			return s.DB.WithContext(save).Model(&models.InboxOutgoing{}).Where("id = ? AND status = ?", row.ID, Sending).
				Updates(map[string]any{"status": Queued, "tried": true, "next_at": time.Now().UTC().Add(retryAfter), "updated_at": time.Now().UTC()}).Error
		}
		return s.end(save, row, Unknown, CodeInterrupted)
	}
}

// code is what the page says of a message whose turn came too late.
func (c CannotSend) code() string {
	switch c.Reason {
	case ReasonNoPermission, ReasonCompanyAccount, ReasonStaffAccount:
		return CodeNoPermission
	}
	return CodeChannelOff
}

type delivery struct {
	messageID string
	raw       map[string]any
	once      bool
}

func (s *Service) send(ctx context.Context, row models.InboxOutgoing) (delivery, error) {
	var channel models.Channel
	var conversation models.Conversation
	err := errors.Join(s.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", row.ChannelID, row.TenantID).Take(&channel).Error,
		s.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", row.ConversationID, row.TenantID).Take(&conversation).Error)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return delivery{}, CannotSend{ReasonChannelOff}
	}
	if err != nil {
		return delivery{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	able, err := s.ability(ctx, s.DB, row.UserID, channel, conversation)
	if err != nil {
		return delivery{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if !able.Allowed {
		return delivery{}, CannotSend{able.Reason}
	}
	out := Outgoing{DeliveryID: fmt.Sprintf("%s-%d", row.ID, row.Attempt), Kind: row.Kind, Text: row.Text, FileName: row.FileName}
	if row.Kind != Text {
		if out.Data, err = os.ReadFile(filepath.Join(s.FilesRoot, filepath.FromSlash(row.FilePath))); err != nil {
			log.Printf("[inbox] message %s: %v", row.ID, err)
			return delivery{}, Refused{CodeFile}
		}
	}
	route := s.Routes[channel.ChannelType]
	id, err := route.Send(ctx, channel, conversation, out)
	return delivery{id, route.Raw(channel, conversation), route.Once()}, err
}

// notSent is how a message that will not be sent any more ends.
func notSent(row models.InboxOutgoing) string {
	if row.Tried {
		return Unknown
	}
	return Failed
}

func (s *Service) end(ctx context.Context, row models.InboxOutgoing, status, code string) error {
	return s.DB.WithContext(ctx).Model(&models.InboxOutgoing{}).Where("id = ? AND status = ?", row.ID, Sending).
		Updates(map[string]any{"status": status, "error": code, "updated_at": time.Now().UTC()}).Error
}

// release queues the scheduled messages whose time has come, once whoever else
// looks. One that no server came to for waitFor is not sent any more.
func (s *Service) release(ctx context.Context, now time.Time) error {
	conn := s.DB.WithContext(ctx)
	var due []models.InboxOutgoing
	if err := conn.Where("status = ? AND send_at <= ?", Scheduled, now).Order("send_at, created_at, id").Limit(200).Find(&due).Error; err != nil {
		return err
	}
	for _, row := range due {
		to := map[string]any{"status": Queued, "updated_at": now}
		if row.SendAt.Before(now.Add(-waitFor)) {
			to = map[string]any{"status": Failed, "error": CodeExpired, "updated_at": now}
		}
		if err := conn.Model(&models.InboxOutgoing{}).Where("id = ? AND status = ? AND attempt = ?", row.ID, Scheduled, row.Attempt).Updates(to).Error; err != nil {
			return err
		}
		changed(row.TenantID)
	}
	return nil
}

// tell has the members know of the scheduled messages that did not go out, or
// may not have: nobody watches those.
func (s *Service) tell(ctx context.Context) {
	if s.Tell == nil {
		return
	}
	conn := s.DB.WithContext(ctx)
	var missed []models.InboxOutgoing
	err := conn.Where("status IN ? AND send_at IS NOT NULL AND told = ?", []string{Failed, Unknown}, false).Order("updated_at, id").Limit(50).Find(&missed).Error
	for _, row := range missed {
		// One that waits for somebody's lock does not hold up what is to be sent.
		soon, cancel := context.WithTimeout(ctx, tellTimeout)
		var now models.InboxOutgoing // the one told before may have moved it to another chat
		if conn.Select("thread_id").Where("id = ?", row.ID).Limit(1).Find(&now).RowsAffected == 1 {
			row.ThreadID = now.ThreadID
		}
		err = errors.Join(err, s.Tell(soon, row, func(tx *gorm.DB) (bool, error) {
			// Not one that its member sends again in this moment.
			same := tx.Where("id = ? AND status = ? AND attempt = ? AND told = ?", row.ID, row.Status, row.Attempt, false)
			if row.Error == CodeConversationGone {
				same = same.Delete(&models.InboxOutgoing{})
			} else {
				same = same.Model(&models.InboxOutgoing{}).UpdateColumn("told", true)
			}
			return same.RowsAffected == 1, same.Error
		}))
		cancel()
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("[inbox] tell of scheduled messages: %v", err)
	}
}

// settle ends what waited too long, and takes up what a stopped server left.
func (s *Service) settle(ctx context.Context, now time.Time) error {
	conn := s.DB.WithContext(ctx)
	var left []models.InboxOutgoing
	if err := conn.Where("status = ? AND updated_at < ?", Sending, now.Add(-lost)).
		Or("status = ? AND queued_at < ?", Queued, now.Add(-waitFor)).Limit(200).Find(&left).Error; err != nil {
		return err
	}
	for _, row := range left {
		to := map[string]any{"status": notSent(row), "updated_at": now, "error": CodeExpired}
		if row.Error == CodeGatewayOffline {
			to["error"] = CodeGatewayOffline
		}
		if row.Status == Sending {
			to = map[string]any{"status": Unknown, "error": CodeInterrupted, "updated_at": now}
			var channel models.Channel
			if err := conn.Select("channel_type").Where("id = ?", row.ChannelID).Take(&channel).Error; err == nil {
				if route := s.Routes[channel.ChannelType]; route != nil && route.Once() {
					to = map[string]any{"status": Queued, "tried": true, "next_at": now, "updated_at": now}
				}
			}
		}
		if err := conn.Model(&models.InboxOutgoing{}).Where("id = ? AND status = ? AND attempt = ?", row.ID, row.Status, row.Attempt).Updates(to).Error; err != nil {
			return err
		}
		changed(row.TenantID)
	}
	return nil
}

func (s *Service) prune(ctx context.Context, now time.Time) {
	conn := s.DB.WithContext(ctx)
	var old []models.InboxOutgoing
	err := conn.Where("status IN ? AND updated_at < ?", []string{Sent, Failed, Unknown}, now.UTC().Add(-keepFor)).Limit(1000).Find(&old).Error
	for _, row := range old {
		if gone := conn.Where("id = ? AND status = ?", row.ID, row.Status).Delete(&models.InboxOutgoing{}); gone.Error == nil && gone.RowsAffected == 1 {
			s.remove(row.FilePath)
		}
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("[inbox] prune: %v", err)
	}
}
