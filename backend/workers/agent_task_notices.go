package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

const (
	agentTaskNoticeBatch = 50
	// agentTaskNoticeHold is how often a notice looks again whether the chat
	// still waits for something else.
	agentTaskNoticeHold  = time.Minute
	agentTaskNoticePrune = time.Hour
)

// RunAgentTaskNotices writes to people in the chat they gave their personal
// assistants work in, when an assistant asks them something or the work ends
// (agenttask.Store.DueNotices). It returns when ctx ends.
func RunAgentTaskNotices(ctx context.Context, cfg *config.Config, store agenttask.Store) {
	ticker := time.NewTicker(agentTaskPoll)
	defer ticker.Stop()
	var pruned time.Time
	for {
		now := time.Now()
		err := sendAgentTaskNotices(ctx, cfg, store, now)
		if now.Sub(pruned) > agentTaskNoticePrune {
			pruned = now
			err = errors.Join(err, store.PruneNotices(ctx, now))
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("[agent-tasks] notices unavailable: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sendAgentTaskNotices(ctx context.Context, cfg *config.Config, store agenttask.Store, now time.Time) error {
	due, err := store.DueNotices(ctx, now, agentTaskNoticeBatch)
	if err != nil {
		return err
	}
	for _, n := range due {
		if n.Status == agenttask.Cancelled { // the person stopped it
			if err := store.EndReport(ctx, n.RootID); err != nil {
				return err
			}
			continue
		}
		n, ok, err := store.TakeNotice(ctx, n, time.Now())
		if err != nil {
			return err
		}
		if !ok {
			continue // another process has it
		}
		if err := sendAgentTaskNotice(ctx, cfg, store, n); err != nil {
			log.Printf("[agent-tasks] notice of task %s: %v", n.TaskID, err)
		}
	}
	return nil
}

// sendAgentTaskNotice makes one try at n. On an error that may pass, the try
// is left open: TakeNotice gives it out again.
func sendAgentTaskNotice(ctx context.Context, cfg *config.Config, store agenttask.Store, n agenttask.Notice) error {
	to, err := store.Target(ctx, n)
	var over agenttask.NoticeOver
	if errors.As(err, &over) {
		return store.CloseNotice(ctx, n, false, string(over))
	}
	if err != nil {
		return err
	}
	// An "ok" to the notice would confirm the order draft of this chat, or
	// answer the sales question the person has: those come first.
	waits := func(ctx context.Context) (bool, error) {
		draft, err := orderactions.PendingWith(ctx, to.Chat.TenantID, to.Chat.ChannelID, to.Chat.SenderID)
		if err != nil || draft {
			return draft, err
		}
		return salesmissions.ExpectsReply(ctx, to.Chat.TenantID, to.Chat.UserID)
	}
	if wait, err := waits(ctx); err != nil {
		return err
	} else if wait {
		return store.HoldNotice(ctx, n, time.Now().Add(agentTaskNoticeHold))
	}
	text, err := store.NoticeText(ctx, to.Task)
	if err != nil {
		return err
	}
	// Asked again right before the message leaves, and before it leaves a
	// second time (channels.WithSendRecheck). What changed meanwhile, the next
	// try finds, and closes the notice for or holds it.
	still := func(ctx context.Context) (bool, error) {
		if _, err := store.Target(ctx, n); errors.As(err, &over) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		wait, err := waits(ctx)
		return err == nil && !wait, err
	}
	if ok, err := still(ctx); err != nil || !ok {
		return errors.Join(channels.ErrSendNoLongerAllowed, err)
	}
	// One ID per message: a run asks or ends once, and a question nobody
	// answered ends without a run.
	sendErr := sendStaffChatText(channels.WithSendRecheck(ctx, still), cfg, to.Channel, to.Chat.SenderID, fmt.Sprintf("%s-%d-%s", n.TaskID, n.Runs, n.Status), text)
	if errors.Is(sendErr, channels.ErrSendNoLongerAllowed) {
		return sendErr
	}
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if sendErr == nil {
		return store.CloseNotice(closeCtx, n, true, "Đã nhắn Zalo cho người giao.")
	}
	// A refused message is tried again. So is one that may have arrived where
	// the gateway knows a repeat by its ID; the OA would deliver it twice.
	refused := engine.StaffMessageRejected(sendErr)
	if (refused || to.Channel.ChannelType != "zalo_oa") && !agenttask.LastNoticeTry(n) {
		if refused {
			return sendErr
		}
		return errors.Join(sendErr, store.MayHaveArrived(closeCtx, n))
	}
	note := "Không nhắn được Zalo cho người giao."
	if !refused { // they may have it: the chat stays open to their answer
		note = "Đã gửi tin Zalo cho người giao nhưng Zalo chưa xác nhận."
	}
	return errors.Join(sendErr, store.CloseNotice(closeCtx, n, !refused, note))
}

// sendStaffChatText sends text to a staff member's own chat with the
// channel's bot, as part of that chat; replaced in tests.
var sendStaffChatText = func(ctx context.Context, cfg *config.Config, channel models.Channel, recipient, deliveryID, text string) error {
	if channel.ChannelType != "zalo_oa" {
		_, err := channels.SendPersonalZaloInternalWork(ctx, cfg, channel, channels.PersonalZaloInternalWorkMessage{
			RecipientID: recipient, DeliveryID: deliveryID, Text: text,
		})
		return err
	}
	plain, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return errors.Join(channels.ErrInternalWorkUnavailable, err)
	}
	var creds channels.ZaloOACredentials
	if json.Unmarshal(plain, &creds) != nil {
		return channels.ErrInternalWorkUnavailable
	}
	return zalotoken.NewAdapter(channel.ID, creds, cfg.EncryptionKey).SendTextMessage(ctx, recipient, text)
}
