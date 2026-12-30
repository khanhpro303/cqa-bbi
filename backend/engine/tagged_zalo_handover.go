package engine

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"gorm.io/gorm"
)

type taggedHandoverStatus string

const (
	taggedHandoverSent          taggedHandoverStatus = "sent"
	taggedHandoverUnconfirmed   taggedHandoverStatus = "unconfirmed"
	taggedHandoverNoDestination taggedHandoverStatus = "no_destination"
	// Match the gateway's receipt retention so a retry cannot reroute a DM.
	taggedHandoverReceiptTTL = 14 * 24 * time.Hour
	taggedHandoverSendBudget = 6 * time.Second
)

func taggedZaloHandoverKey(tenantID, channelID, turnID string) string {
	return "tagged_zalo_handover:" + zaloWorkDigest(tenantID, channelID, turnID)
}

// TaggedZaloHandoverAttempted checks the same receipt before replaying a turn
// through classifiers or complaint handling that might choose a different route.
func TaggedZaloHandoverAttempted(ctx context.Context, channel models.Channel, turnID string) (bool, error) {
	if db.RedisClient == nil || channel.TenantID == "" || channel.ID == "" || turnID == "" {
		return false, nil
	}
	count, err := db.RedisClient.Exists(ctx, taggedZaloHandoverKey(channel.TenantID, channel.ID, turnID)).Result()
	return count != 0, err
}

// DeliverTaggedZaloHandover sends to the first verified staff tag using the
// originating account. A receipt protects both sends, including a configured
// fallback when a retry arrives without tags or with a different classification.
func DeliverTaggedZaloHandover(ctx context.Context, cfg *config.Config, alert HandoverAlert, deliveryID string,
	mentions []InternalWorkMention, fallback func(context.Context) (confirmed, configured bool),
	observers ...HandoverDeliveryObserver,
) (confirmed, hasDestination bool) {
	client := db.RedisClient
	if client == nil || strings.TrimSpace(deliveryID) == "" {
		log.Printf("[tagged-zalo-handover] channel %s: delivery claim unavailable", alert.Channel.ID)
		return false, true
	}
	key := taggedZaloHandoverKey(alert.TenantID, alert.Channel.ID, deliveryID)
	owner := "pending:" + uuid.NewString()
	acquired, err := client.SetNX(ctx, key, owner, taggedHandoverReceiptTTL).Result()
	if err != nil {
		log.Printf("[tagged-zalo-handover] channel %s: cannot reserve delivery: %v", alert.Channel.ID, err)
		return false, true
	}
	if !acquired {
		state := taggedHandoverStatus(client.Get(ctx, key).Val())
		return state == taggedHandoverSent, state != taggedHandoverNoDestination
	}

	recipient, err := firstTaggedZaloStaff(ctx, alert, mentions)
	if err != nil {
		log.Printf("[tagged-zalo-handover] channel %s: cannot verify tagged staff: %v", alert.Channel.ID, err)
	}
	state := routeTaggedZaloHandover(ctx, recipient, func(ctx context.Context, id string) error {
		alert := alert.identified(ctx)
		body := taggedZaloHandoverBody(alert)
		sendCtx, cancel := context.WithTimeout(ctx, taggedHandoverSendBudget)
		err := sendTaggedZaloStaff(sendCtx, cfg, alert.Channel, id, zaloWorkDigest(key), body)
		cancel()
		status, code := taggedZaloHandoverAttemptStatus(err)
		recordHandoverAlertLog(alert, id, body, status, code)
		for _, observe := range observers {
			if observe != nil {
				observe("", "", "tagged_staff", status, code)
			}
		}
		return err
	}, fallback)

	receiptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := completeUnansweredHandover.Run(receiptCtx, client, []string{key}, owner, string(state), taggedHandoverReceiptTTL.Milliseconds()).Err(); err != nil {
		log.Printf("[tagged-zalo-handover] channel %s: cannot store delivery result: %v", alert.Channel.ID, err)
	}
	return state == taggedHandoverSent, state != taggedHandoverNoDestination
}

func taggedZaloHandoverBody(alert HandoverAlert) string {
	location, err := time.LoadLocation(tenantTimezone(alert.TenantID))
	if err != nil {
		location = time.Local
	}
	body := BuildHandoverAlertMessage(alert, time.Now().In(location))
	if reason := strings.TrimSpace(alert.Reason); reason != "" {
		body += "\nLý do: " + reason
	}
	return body
}

func taggedZaloHandoverAttemptStatus(err error) (string, string) {
	switch {
	case err == nil:
		return "sent", ""
	case errors.Is(err, channels.ErrInternalWorkUnavailable):
		return "failed", "delivery_failed"
	default:
		return string(taggedHandoverUnconfirmed), "delivery_unconfirmed"
	}
}

func routeTaggedZaloHandover(ctx context.Context, recipient string,
	send func(context.Context, string) error, fallback func(context.Context) (bool, bool),
) taggedHandoverStatus {
	if recipient != "" {
		err := send(ctx, recipient)
		switch {
		case err == nil:
			return taggedHandoverSent
		case !errors.Is(err, channels.ErrInternalWorkUnavailable):
			// The provider can accept a message before returning a timeout.
			return taggedHandoverUnconfirmed
		}
	}
	confirmed, configured := fallback(ctx)
	switch {
	case confirmed:
		return taggedHandoverSent
	case configured:
		return taggedHandoverUnconfirmed
	default:
		return taggedHandoverNoDestination
	}
}

func firstTaggedZaloStaff(ctx context.Context, alert HandoverAlert, mentions []InternalWorkMention) (string, error) {
	if db.DB == nil || alert.TenantID == "" || alert.Channel.ID == "" || alert.Channel.TenantID != alert.TenantID {
		return "", nil
	}
	ids := taggedHandoverMentionIDs(alert, mentions)
	if len(ids) == 0 {
		return "", nil
	}
	database := db.DB.WithContext(ctx)
	var channel models.Channel
	err := database.Where("id = ? AND tenant_id = ? AND is_active = ?", alert.Channel.ID, alert.TenantID, true).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil || channel.ChannelType != alert.Channel.ChannelType || channel.ExternalID != alert.Channel.ExternalID {
		return "", err
	}
	switch channel.ChannelType {
	case "zalo_oa":
		// OA-scoped user IDs may only be used by the OA that verified them.
		var verified []string
		err := database.Model(&models.ZaloWhitelist{}).Where(
			"tenant_id = ? AND channel_id = ? AND status = ? AND zalo_user_id IN ?", channel.TenantID, channel.ID, "active", ids,
		).Pluck("zalo_user_id", &verified).Error
		if err != nil {
			return "", err
		}
		return firstEligibleHandoverTag(ids, verified), nil
	case "personal_zalo_import":
		var id string
		err := database.Transaction(func(tx *gorm.DB) error {
			for _, candidate := range ids {
				staff, err := casework.VerifiedMentionAssignee(tx, channel.TenantID, channel.ID, candidate, "")
				if err != nil {
					return err
				}
				if staff.AssigneeWhitelistID != "" && staff.AssigneeZaloID == candidate && personalzaloalerts.ApprovedPeer(ctx, channel, candidate) {
					id = candidate
					break
				}
			}
			return nil
		})
		return id, err
	default:
		return "", nil
	}
}

func taggedHandoverMentionIDs(alert HandoverAlert, mentions []InternalWorkMention) []string {
	ids := make([]string, 0, min(len(mentions), internalWorkMentionLookups))
	seen := make(map[string]bool)
	for _, mention := range mentions {
		id := mention.UserID
		if !ValidInternalWorkZaloID(id) || id == alert.ZaloUserID || id == alert.Channel.ExternalID || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) == internalWorkMentionLookups {
			break
		}
	}
	return ids
}

func firstEligibleHandoverTag(ids, verified []string) string {
	eligible := make(map[string]bool, len(verified))
	for _, id := range verified {
		eligible[id] = true
	}
	for _, id := range ids {
		if eligible[id] {
			return id
		}
	}
	return ""
}

func sendTaggedZaloStaff(ctx context.Context, cfg *config.Config, channel models.Channel, recipient, deliveryID, body string) error {
	if err := ctx.Err(); err != nil {
		return channels.ErrInternalWorkUnavailable // No provider was invoked.
	}
	switch channel.ChannelType {
	case "zalo_oa":
		if cfg == nil {
			return channels.ErrInternalWorkUnavailable
		}
		sender, err := newZaloStaffAdapter(channel, cfg.EncryptionKey)
		if err != nil {
			return channels.ErrInternalWorkUnavailable
		}
		return sender.SendInternalWorkInboxReply(ctx, recipient, body)
	case "personal_zalo_import":
		if !personalzaloalerts.ApprovedPeer(ctx, channel, recipient) {
			return channels.ErrInternalWorkUnavailable
		}
		_, err := channels.SendPersonalZaloInternalWork(ctx, cfg, channel, channels.PersonalZaloInternalWorkMessage{
			RecipientID: recipient,
			DeliveryID:  "handover-" + deliveryID,
			Text:        body,
		})
		return err
	default:
		return channels.ErrInternalWorkUnavailable
	}
}
