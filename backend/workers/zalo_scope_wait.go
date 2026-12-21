package workers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const (
	typeZaloScopeWait       = "zalo:scope_wait"
	zaloStaffReplyRetention = 3 * time.Hour
)

type zaloScopeWaitPayload struct {
	TenantID, ChannelID, AppID, OAID, GroupID, SenderID string
	MessageIDs                                          []string
	SentAtMS                                            int64
	GuestSessionID                                      string `json:",omitempty"`
	// GroupAccess is the group access the turn arrived under; a group wait
	// reaches the group only while it still matches
	// (engine.ZaloScopeWaitGroupAllowed).
	GroupAccess *engine.ZaloGroupAccess `json:",omitempty"`
}

// Keep the newest reply signal independently of the bounded OA batch history.
// An out-of-order delivery cannot replace a newer timestamp.
var storeZaloStaffReplyTime = redis.NewScript(`
local last = redis.call('GET', KEYS[1])
if not last or tonumber(last) < tonumber(ARGV[1]) then
  redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
end
return 1
`)

func zaloStaffReplyKey(appID, oaID, threadType, recipient string) string {
	return zaloOAOutboundKey(appID, oaID, threadType, recipient) + ":staff_reply"
}

func zaloStaffQuoteKey(key, id string) string {
	return fmt.Sprintf("%s:quote:%x", key, sha256.Sum256([]byte(id)))
}

func recordZaloStaffReply(ctx context.Context, appID, oaID, threadType, recipient, quotedID string, atMS int64) error {
	if db.RedisClient == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	key := zaloStaffReplyKey(appID, oaID, threadType, recipient)
	if threadType == "group" && engine.ValidZaloReplyID(quotedID) {
		key = zaloStaffQuoteKey(key, quotedID)
	}
	return storeZaloStaffReplyTime.Run(ctx, db.RedisClient, []string{key}, atMS, int(zaloStaffReplyRetention/time.Second)).Err()
}

// RecordZaloOAGroupStaffReply runs at ingress so a staff message accepted by
// the webhook cannot sit behind the scheduled notice in the worker queue.
func RecordZaloOAGroupStaffReply(ctx context.Context, event ZaloWebhookPayload, encryptionKey string) error {
	if !event.SignatureVerified || event.OAID == "" || event.AppID == "" || event.Recipient.ID == "" ||
		event.Sender.ID == "" || event.Sender.ID == event.OAID || db.DB == nil || db.RedisClient == nil ||
		(event.Message.Text == "" && len(event.Message.Attachments) == 0) {
		return nil
	}
	switch event.EventName {
	case "user_send_group_text", "user_send_group_image", "user_send_group_file", "user_send_group_video":
	default:
		return nil
	}
	at, ok := strictZaloWebhookTime(event.Timestamp)
	if !ok {
		return nil
	}
	if _, addressed := stripGroupBotAccountMention(event.Message.Text, event.OAID); addressed {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var candidates []models.Channel
	if err := db.DB.WithContext(ctx).Where("channel_type = ? AND is_active = ?", "zalo_oa", true).
		Where("EXISTS (SELECT 1 FROM zalo_whitelist WHERE tenant_id = channels.tenant_id AND (channel_id = channels.id OR channel_id = '' OR channel_id IS NULL) AND zalo_user_id = ? AND status = ?)", event.Sender.ID, "active").
		Find(&candidates).Error; err != nil {
		return err
	}
	for _, channel := range candidates {
		plain, err := pkg.Decrypt(channel.CredentialsEncrypted, encryptionKey)
		if err != nil {
			continue
		}
		var creds channels.ZaloOACredentials
		if json.Unmarshal(plain, &creds) == nil && validZaloOAReplyScope(creds, firstNonBlank(creds.OAId, channel.ExternalID), event.Recipient.ID, event) {
			return recordZaloStaffReply(ctx, event.AppID, event.OAID, "group", event.Recipient.ID, event.Message.QuoteMsgID, at.UnixMilli())
		}
	}
	return nil
}

func zaloScopeWaitForEvent(client *asynq.Client, channel models.Channel, creds channels.ZaloOACredentials,
	group models.CRMGroup, access engine.ZaloGroupAccess, event ZaloWebhookPayload) (zaloScopeWaitPayload, bool) {
	oaID := firstNonBlank(creds.OAId, channel.ExternalID)
	at, timeOK := strictZaloWebhookTime(event.Timestamp)
	if client == nil || !event.SignatureVerified || !timeOK || event.Sender.ID == "" ||
		!validZaloOAReplyScope(creds, oaID, group.ZaloGroupID, event) {
		return zaloScopeWaitPayload{}, false
	}
	ids := event.CollectedMsgIDs
	if len(ids) == 0 {
		ids = []string{firstNonBlank(event.Message.MsgID, event.Message.AlternateID)}
	}
	wait := zaloScopeWaitPayload{
		TenantID: channel.TenantID, ChannelID: channel.ID, AppID: creds.AppID, OAID: oaID,
		GroupID: group.ZaloGroupID, SenderID: event.Sender.ID, MessageIDs: ids, SentAtMS: at.UnixMilli(),
	}
	if group.ZaloGroupID != "" {
		wait.GroupAccess = &access
	}
	return wait, true
}

func enqueueZaloScopeWait(ctx context.Context, client *asynq.Client, wait zaloScopeWaitPayload, turnID string) error {
	payload, err := json.Marshal(wait)
	if err != nil {
		return err
	}
	// Queue timestamps have second precision. Round up to preserve the full wait.
	due := time.UnixMilli(wait.SentAtMS).Add(engine.ZaloScopeWaitDelay + time.Second - time.Nanosecond).Truncate(time.Second)
	_, err = client.EnqueueContext(ctx, asynq.NewTask(typeZaloScopeWait, payload),
		asynq.ProcessIn(time.Until(due)), asynq.TaskID("zalo-scope-wait:"+turnID),
		asynq.Retention(2*time.Hour), asynq.MaxRetry(2), asynq.Timeout(30*time.Second))
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

func handleZaloScopeWait(cfg *config.Config) asynq.HandlerFunc {
	return func(ctx context.Context, task *asynq.Task) error {
		var payload zaloScopeWaitPayload
		if err := json.Unmarshal(task.Payload(), &payload); err != nil || payload.SentAtMS <= 0 ||
			payload.TenantID == "" || payload.ChannelID == "" || payload.AppID == "" || payload.OAID == "" || payload.SenderID == "" {
			return asynq.SkipRetry
		}
		age := time.Since(time.UnixMilli(payload.SentAtMS))
		if age < engine.ZaloScopeWaitDelay {
			return errors.New("Zalo scope wait has not elapsed")
		}
		if age >= zaloStaffReplyRetention {
			return nil
		}
		if db.RedisClient == nil {
			return errors.New("Zalo scope wait requires the staff reply store")
		}
		if payload.GuestSessionID != "" && payload.GroupID != "" {
			return asynq.SkipRetry
		}
		if payload.GroupID != "" && payload.GroupAccess == nil {
			// Queued before waits kept their arrival access: it cannot
			// prove the group still matches the turn, so it stays quiet.
			return nil
		}
		threadType, recipient := "direct", payload.SenderID
		if payload.GroupID != "" {
			threadType, recipient = "group", payload.GroupID
		}
		message, err := engine.ResolveZaloScopeWaitMessage(ctx, payload.TenantID)
		if err != nil {
			return fmt.Errorf("load Zalo scope wait message: %w", err)
		}
		key := zaloStaffReplyKey(payload.AppID, payload.OAID, threadType, recipient)
		keys := []string{key}
		if threadType == "group" {
			for _, id := range payload.MessageIDs {
				if engine.ValidZaloReplyID(id) {
					keys = append(keys, zaloStaffQuoteKey(key, id))
				}
			}
		}
		guestKey := ""
		if payload.GuestSessionID != "" {
			guestKey = zaloOAGuestSessionKey(payload.ChannelID, payload.SenderID)
			lockKey := guestKey + ":lock"
			token, err := waitForZaloSessionLock(ctx, lockKey)
			if err != nil {
				return err
			}
			defer engine.ReleaseSessionLock(context.WithoutCancel(ctx), lockKey, token)
		}
		// The chat is read now, not when the wait started, as on every
		// surface. Then the guest's session and, last before the send, the
		// staff reply mark: a reply that lands meanwhile still stops it.
		still := func(ctx context.Context) (models.Channel, channels.ZaloOACredentials, bool, error) {
			channel, creds, ok, err := zaloScopeWaitChat(ctx, cfg, payload)
			if err != nil || !ok {
				return channel, creds, false, err
			}
			if guestKey != "" {
				sessionID, _, err := readZaloOAGuestSession(ctx, guestKey)
				if err != nil || sessionID != payload.GuestSessionID {
					return channel, creds, false, err
				}
			}
			replied, err := zaloStaffReplied(ctx, payload.SentAtMS, keys)
			return channel, creds, err == nil && !replied, err
		}
		channel, creds, ok, err := still(ctx)
		if err != nil || !ok {
			return err
		}
		adapter := zalotoken.NewAdapter(channel.ID, creds, cfg.EncryptionKey)
		// A send held up by a token refresh asks all of it again first.
		ctx = channels.WithSendRecheck(ctx, func(ctx context.Context) (bool, error) {
			_, _, ok, err := still(ctx)
			return ok, err
		})
		if payload.GroupID != "" {
			_, err = adapter.SendTrackedGroupTextMessage(ctx, payload.GroupID, message)
		} else {
			err = adapter.SendTextMessage(ctx, payload.SenderID, message)
		}
		if errors.Is(err, channels.ErrSendNoLongerAllowed) {
			return nil
		}
		if errors.Is(err, channels.ErrPartiallySent) {
			return fmt.Errorf("send the rest of a Zalo scope wait reply: %w: %w", err, asynq.SkipRetry)
		}
		if err != nil {
			return fmt.Errorf("send Zalo scope wait reply: %w", err)
		}
		return nil
	}
}

// zaloScopeWaitChat decides, right before the send, whether a delayed
// "staff will answer" notice may still go out, and through which channel:
// the OA channel still answers (active, auto-reply on), the tenant's chatbot
// switch is on, its credentials still name the OA the wait was queued for, a
// direct notice reaches only a linked customer or staff member (or the guest
// session it was queued for), and a group notice only while the group still
// gives the sender the access the turn arrived under
// (engine.ZaloScopeWaitGroupAllowed). A database error is returned as such.
func zaloScopeWaitChat(ctx context.Context, cfg *config.Config, payload zaloScopeWaitPayload) (models.Channel, channels.ZaloOACredentials, bool, error) {
	database := db.DB.WithContext(ctx)
	var channel models.Channel
	err := database.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ? AND auto_reply_enabled = ?",
		payload.ChannelID, payload.TenantID, "zalo_oa", true, true).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.Channel{}, channels.ZaloOACredentials{}, false, nil
	}
	if err != nil {
		return models.Channel{}, channels.ZaloOACredentials{}, false, err
	}
	var setting models.AppSetting
	err = database.Where("tenant_id = ? AND setting_key = ?", payload.TenantID, "chatbot_active").Take(&setting).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return models.Channel{}, channels.ZaloOACredentials{}, false, err
	}
	if err == nil && setting.ValuePlain != "true" {
		return models.Channel{}, channels.ZaloOACredentials{}, false, nil
	}
	// Older queued guest notices have no activation ID. Only a linked
	// customer or staff member can receive an unscoped direct notice.
	if payload.GroupID == "" && payload.GuestSessionID == "" {
		verified, err := zaloScopeWaitVerifiedDirect(database, payload)
		if err != nil || !verified {
			return models.Channel{}, channels.ZaloOACredentials{}, false, err
		}
	}
	plain, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return models.Channel{}, channels.ZaloOACredentials{}, false, err
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return models.Channel{}, channels.ZaloOACredentials{}, false, err
	}
	if payload.AppID != creds.AppID || payload.OAID != firstNonBlank(creds.OAId, channel.ExternalID) {
		return models.Channel{}, channels.ZaloOACredentials{}, false, nil
	}
	if payload.GroupID != "" {
		access, err := engine.ResolveZaloGroupAccess(ctx, channel, payload.GroupID, payload.SenderID)
		if err != nil {
			return models.Channel{}, channels.ZaloOACredentials{}, false, err
		}
		if !engine.ZaloScopeWaitGroupAllowed(payload.GroupAccess, access) {
			return models.Channel{}, channels.ZaloOACredentials{}, false, nil
		}
	}
	return channel, creds, true, nil
}

func zaloScopeWaitVerifiedDirect(database *gorm.DB, payload zaloScopeWaitPayload) (bool, error) {
	var customer models.ZaloCustomer
	err := database.Select("id").Where("tenant_id = ? AND zalo_user_id = ? AND status = ?",
		payload.TenantID, payload.SenderID, "approved").Take(&customer).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err == nil, err
	}
	var staff models.ZaloWhitelist
	err = database.Select("id").Where("tenant_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL) AND zalo_user_id = ? AND status = ?",
		payload.TenantID, payload.ChannelID, payload.SenderID, "active").Take(&staff).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func zaloStaffReplied(ctx context.Context, afterMS int64, keys []string) (bool, error) {
	values, err := db.RedisClient.MGet(ctx, keys...).Result()
	if err != nil {
		return false, err
	}
	for _, value := range values {
		if value == nil {
			continue
		}
		at, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
		if err != nil || at >= afterMS {
			return err == nil, err
		}
	}
	return false, nil
}
