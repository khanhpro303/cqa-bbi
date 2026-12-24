package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/casework"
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
	agentTaskNoticeHold = time.Minute
)

// RunAgentTaskNotices writes to people in the chat they gave their personal
// assistants work in, when an assistant asks them something or the work ends
// (agenttask.Store.DueNotices). It returns when ctx ends.
func RunAgentTaskNotices(ctx context.Context, cfg *config.Config, store agenttask.Store) {
	ticker := time.NewTicker(agentTaskPoll)
	defer ticker.Stop()
	for {
		if err := sendAgentTaskNotices(ctx, cfg, store, time.Now()); err != nil && ctx.Err() == nil {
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
	for _, d := range due {
		t, ok, err := store.TakeNotice(ctx, d, time.Now())
		if err != nil {
			return err
		}
		if !ok {
			continue // another process has it, or it is no longer owed
		}
		if err := sendAgentTaskNotice(ctx, cfg, store, t); err != nil {
			log.Printf("[agent-tasks] notice of task %s: %v", t.ID, err)
		}
	}
	return nil
}

// sendAgentTaskNotice makes one try at the message task t owes. On an error
// that may pass, the try is left open: TakeNotice gives it out again.
func sendAgentTaskNotice(ctx context.Context, cfg *config.Config, store agenttask.Store, t models.AgentTask) error {
	limits, _, err := agenttask.LoadLimits(ctx, store.DB, t.TenantID)
	if err != nil {
		return err
	}
	if limits.PersonalNoticesOff {
		return store.CloseNotice(ctx, t, false, "")
	}
	channel, recipient, err := agentTaskNoticeChat(ctx, t)
	if errors.Is(err, casework.ErrManagedRecipient) || errors.Is(err, casework.ErrManagedForbidden) {
		return store.CloseNotice(ctx, t, false, "Không nhắn Zalo: kênh đã giao việc không còn nhắn riêng được cho người giao.")
	}
	if err != nil {
		return err
	}
	grant, err := agents.OwnAssistants(ctx, agents.PersonalChat{TenantID: t.TenantID, ChannelID: channel.ID, SenderID: recipient, UserID: t.OwnerUserID}, t.ID)
	if err != nil {
		return err
	}
	if grant == nil {
		return store.CloseNotice(ctx, t, false, "Không nhắn Zalo: người giao không còn quyền dùng trợ lý riêng.")
	}
	// An "ok" to the notice would confirm the order draft of this chat, or
	// answer the sales question the person has: those come first.
	_, waits, err := orderactions.Pending(ctx, t.TenantID, engine.BuildSessionKey(channel.ID, recipient, ""))
	if err == nil && !waits {
		waits, err = salesmissions.ExpectsReply(ctx, t.TenantID, t.OwnerUserID)
	}
	if err != nil {
		return err
	}
	if waits {
		return store.HoldNotice(ctx, t, time.Now().Add(agentTaskNoticeHold))
	}
	text, err := store.NoticeText(ctx, t)
	if err != nil {
		return err
	}
	if text == "" {
		return store.CloseNotice(ctx, t, false, "")
	}
	// One ID per message owed: a run asks or ends once, and a question nobody
	// answered ends without a run.
	sendErr := sendStaffChatText(ctx, cfg, channel, recipient, fmt.Sprintf("%s-%d-%s", t.ID, t.Runs, t.Status), text)
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if sendErr == nil {
		return store.CloseNotice(closeCtx, t, true, "Đã nhắn Zalo cho người giao.")
	}
	// A refused message is tried again. So is one that may have arrived where
	// the gateway knows a repeat by its ID; the OA would deliver it twice.
	refused := engine.StaffMessageRejected(sendErr)
	if (refused || channel.ChannelType != "zalo_oa") && !agenttask.LastNoticeTry(t) {
		if refused {
			return sendErr
		}
		return errors.Join(sendErr, store.MayHaveArrived(closeCtx, t))
	}
	note := "Không nhắn được Zalo cho người giao."
	if !refused { // they may have it: the chat stays open to their answer
		note = "Đã gửi tin Zalo cho người giao nhưng Zalo chưa xác nhận."
	}
	return errors.Join(sendErr, store.CloseNotice(closeCtx, t, !refused, note))
}

// agentTaskNoticeChat is the person's own chat, as it is linked now, on the
// channel they gave the work from.
func agentTaskNoticeChat(ctx context.Context, t models.AgentTask) (models.Channel, string, error) {
	target, err := casework.ResolveManagedWorkDeliveryTarget(ctx, t.TenantID, t.NoticeChannelID, t.OwnerUserID)
	if err != nil {
		return models.Channel{}, "", err
	}
	channel, err := casework.CurrentManagedWorkDeliveryTarget(ctx, t.TenantID, t.OwnerUserID, target)
	return channel, target.RecipientID, err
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
