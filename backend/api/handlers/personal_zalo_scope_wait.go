package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

const personalZaloScopeWaitStaffTTL = 2 * 24 * time.Hour

var recordPersonalZaloScopeWaitStaff = redis.NewScript(`
local previous = redis.call('GET', KEYS[1])
if not previous or tonumber(ARGV[1]) > tonumber(previous) then
	redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
end
return 1
`)

// schedulePersonalZaloScopeWait defers the customer acknowledgement for a
// request outside the live bot's scope. The gateway performs the final manual
// reply and busy-chat checks immediately before delivery.
func schedulePersonalZaloScopeWait(client *asynq.Client, req personalZaloChatbotRequest, channel models.Channel) error {
	if client == nil {
		return errors.New("personal Zalo scope wait queue is unavailable")
	}
	if req.MessageID == "" || req.SenderID == "" || req.SentAt.IsZero() ||
		(req.ThreadType == personalZaloThreadGroup && req.groupAccess == nil) {
		return errors.New("personal Zalo scope wait request is incomplete")
	}
	task, err := workers.NewPersonalZaloScopeWaitTask(workers.PersonalZaloScopeWaitPayload{
		TenantID: req.TenantID, ChannelID: channel.ID, AccountExternalID: req.AccountExternalID,
		ThreadType: req.ThreadType, ThreadID: req.ThreadID, SenderID: req.SenderID,
		MessageID: req.MessageID, SentAt: req.SentAt, GroupAccess: req.groupAccess,
	})
	if err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(req.TenantID + "\x00" + channel.ID + "\x00" + req.AccountExternalID + "\x00" + req.MessageID))
	due := req.SentAt.Add(engine.ZaloScopeWaitDelay + time.Second - time.Nanosecond).Truncate(time.Second)
	_, err = client.Enqueue(task, asynq.ProcessAt(due), asynq.TaskID(fmt.Sprintf("personal-zalo-scope-wait:%x", digest)),
		asynq.Retention(2*time.Hour))
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

func takePersonalZaloScopeWaitReply(reply string, eligible, complaint, handover bool) (string, bool) {
	if !engine.IsZaloScopeWaitReply(reply) {
		return reply, false
	}
	return "", eligible && !complaint && !handover
}

// HandlePersonalZaloScopeWaitTask sends the short acknowledgement only when
// no staff message was persisted after the original customer turn.
func HandlePersonalZaloScopeWaitTask(cfg *config.Config) asynq.HandlerFunc {
	return func(ctx context.Context, task *asynq.Task) error {
		var payload workers.PersonalZaloScopeWaitPayload
		if err := json.Unmarshal(task.Payload(), &payload); err != nil {
			return fmt.Errorf("decode personal Zalo scope wait: %v: %w", err, asynq.SkipRetry)
		}
		if payload.TenantID == "" || payload.ChannelID == "" || payload.AccountExternalID == "" ||
			payload.MessageID == "" || payload.SenderID == "" || payload.SentAt.IsZero() ||
			(payload.ThreadType != personalZaloThreadUser && payload.ThreadType != personalZaloThreadGroup) || payload.ThreadID == "" {
			return asynq.SkipRetry
		}
		if payload.ThreadType == personalZaloThreadGroup && payload.GroupAccess == nil {
			// Queued before waits kept their arrival access: it cannot
			// prove the group still matches the turn, so it stays quiet.
			return nil
		}
		if time.Since(payload.SentAt) < engine.ZaloScopeWaitDelay {
			return errors.New("personal Zalo scope wait has not elapsed")
		}
		wanted, err := personalZaloScopeWaitStillWanted(ctx, payload)
		if err != nil || !wanted {
			return err
		}
		message, err := engine.ResolveZaloScopeWaitMessage(ctx, payload.TenantID)
		if err != nil {
			return fmt.Errorf("load personal Zalo scope wait message: %w", err)
		}
		status, err := sendPersonalZaloSessionNoticeAt(ctx, cfg, workers.PersonalZaloSessionTimeoutPayload{
			TenantID: payload.TenantID, ChannelID: payload.ChannelID, AccountExternalID: payload.AccountExternalID,
			ThreadType: payload.ThreadType, ThreadID: payload.ThreadID, SenderID: payload.SenderID,
		}, message, payload.SentAt, personalZaloScopeWaitNotice(payload))
		if err == nil {
			log.Printf("[personal-zalo] channel %s: scope wait message %s", payload.ChannelID, status)
		}
		if err == nil && status == "skipped_busy" {
			return errors.New("personal Zalo scope wait chat is busy")
		}
		return err
	}
}

// personalZaloScopeWaitStillWanted is the whole rule for the scope-wait
// acknowledgement: the Chatbot still serves the waiting turn
// (personalZaloScopeWaitChat) and no staff member has answered the chat since
// the turn. It runs when the wait is due, before the gateway call, and again
// when the gateway calls back right before its send.
func personalZaloScopeWaitStillWanted(ctx context.Context, payload workers.PersonalZaloScopeWaitPayload) (bool, error) {
	req := personalZaloChatbotRequest{
		TenantID: payload.TenantID, ChannelID: payload.ChannelID, AccountExternalID: payload.AccountExternalID,
		ThreadType: payload.ThreadType, ThreadID: payload.ThreadID, SenderID: payload.SenderID,
		MessageID: payload.MessageID, SentAt: payload.SentAt, groupAccess: payload.GroupAccess,
	}
	if req.ThreadType == personalZaloThreadGroup && req.groupAccess == nil {
		return false, nil
	}
	channel, allowed, err := personalZaloScopeWaitChat(ctx, req)
	if err != nil || !allowed {
		return false, err
	}
	staffReplied, err := personalZaloScopeWaitStaffReplied(ctx, req)
	if err != nil || staffReplied {
		return false, err
	}
	staffReplied, err = personalZaloGroupStaffRepliedSince(ctx, channel, req)
	return err == nil && !staffReplied, err
}

// personalZaloScopeWaitChat returns the chat's channel while the Chatbot still
// serves the waiting turn: the channel still runs the Chatbot in this chat,
// the tenant's Chatbot is on, the chat is approved, and in a group the shared
// rule (engine.ZaloScopeWaitGroupAllowed) still holds. It runs before the
// wait's own checks and again right before the gateway sends.
func personalZaloScopeWaitChat(ctx context.Context, req personalZaloChatbotRequest) (models.Channel, bool, error) {
	channel, enabled, err := personalZaloChatbotChannel(ctx, req)
	if err != nil || !enabled || channel.ExternalID != req.AccountExternalID {
		return channel, false, err
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, agentswitch.SettingKey)
	if err != nil || !personalZaloChatbotMasterEnabled(settings) {
		return channel, false, err
	}
	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil || !approved {
		return channel, false, err
	}
	if req.ThreadType != personalZaloThreadGroup {
		return channel, true, nil
	}
	current, err := engine.ResolveZaloGroupAccess(ctx, channel, req.ThreadID, req.SenderID)
	if err != nil {
		return channel, false, err
	}
	return channel, engine.ZaloScopeWaitGroupAllowed(req.groupAccess, current), nil
}

func personalZaloScopeWaitStaffKey(req personalZaloChatbotRequest) string {
	digest := sha256.Sum256([]byte(req.TenantID + "\x00" + req.ChannelID + "\x00" + req.AccountExternalID + "\x00" + req.ThreadType + "\x00" + req.ThreadID))
	return fmt.Sprintf("personal_zalo_scope_wait_staff:%x", digest)
}

func notePersonalZaloScopeWaitStaff(ctx context.Context, req personalZaloChatbotRequest) error {
	if db.RedisClient == nil {
		return errors.New("Redis is required to record personal Zalo staff activity")
	}
	return recordPersonalZaloScopeWaitStaff.Run(ctx, db.RedisClient, []string{personalZaloScopeWaitStaffKey(req)},
		req.SentAt.UnixMilli(), personalZaloScopeWaitStaffTTL.Milliseconds()).Err()
}

func personalZaloScopeWaitStaffReplied(ctx context.Context, req personalZaloChatbotRequest) (bool, error) {
	if req.ThreadType != personalZaloThreadGroup {
		return false, nil
	}
	if db.RedisClient == nil {
		return false, errors.New("Redis is required to check personal Zalo staff activity")
	}
	raw, err := db.RedisClient.Get(ctx, personalZaloScopeWaitStaffKey(req)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	repliedAt, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return false, err
	}
	return repliedAt >= req.SentAt.UnixMilli(), nil
}

// personalZaloGroupStaffRepliedSince supplements the gateway's authenticated
// own-account guard. Other group members are suppressed only when their
// imported sender UID passes the existing owner/member or verified-whitelist
// authorization check.
func personalZaloGroupStaffRepliedSince(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) (bool, error) {
	if req.ThreadType != personalZaloThreadGroup {
		return false, nil
	}
	var rows []struct {
		SenderID string
	}
	err := db.DB.WithContext(ctx).Table("messages").
		Select(personalZaloGroupSenderUID+" AS sender_id").
		Joins("JOIN conversations ON conversations.id = messages.conversation_id AND conversations.tenant_id = messages.tenant_id").
		Where("conversations.tenant_id = ? AND conversations.channel_id = ?", channel.TenantID, channel.ID).
		Where("conversations.external_conversation_id = ?", composeImportConversationID(req.ThreadType, req.ThreadID)).
		Where("messages.sender_type = ? AND messages.sent_at > ? AND messages.external_message_id <> ?", "customer", req.SentAt, req.MessageID).
		Where(personalZaloGroupSenderUID+" REGEXP ? AND "+personalZaloGroupSenderUID+" <> ?",
			personalZaloUIDPattern.String(), channel.ExternalID).
		Group("sender_id").Limit(100).Scan(&rows).Error
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		staff, err := isPersonalZaloGroupStaff(ctx, channel, row.SenderID)
		if err != nil {
			return false, err
		}
		if staff {
			return true, nil
		}
	}
	return false, nil
}
