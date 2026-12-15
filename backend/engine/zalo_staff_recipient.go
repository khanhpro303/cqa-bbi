package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

const (
	MetaStaffRequestZaloRecipient = "staff_request_zalo_recipient"
	MetaAIFailureZaloRecipient    = "ai_failure_zalo_recipient"
	MetaSessionIssueZaloRecipient = "chat_memory_issue_zalo_recipient"
)

// ZaloStaffRecipient is a channel's explicit recipient for one event.
type ZaloStaffRecipient struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
}

// ParseZaloStaffRecipient treats a missing or null value as an instruction to
// use the channel default. "none" explicitly disables Zalo delivery.
func ParseZaloStaffRecipient(raw json.RawMessage) (ZaloStaffRecipient, bool, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return ZaloStaffRecipient{}, false, nil
	}
	var recipient ZaloStaffRecipient
	if err := json.Unmarshal(raw, &recipient); err != nil {
		return ZaloStaffRecipient{}, true, errors.New("invalid Zalo recipient")
	}
	recipient.ID = strings.TrimSpace(recipient.ID)
	switch recipient.Kind {
	case "none":
		if recipient.ID == "" {
			return recipient, true, nil
		}
	case "group", "staff":
		if recipient.ID != "" && len(recipient.ID) <= 36 {
			return recipient, true, nil
		}
	}
	return ZaloStaffRecipient{}, true, errors.New("choose an internal group, a staff member, or no Zalo delivery")
}

// ReadZaloStaffRecipient does not fall back to the channel default when an
// explicit recipient is invalid. This avoids sending to an unintended person.
func ReadZaloStaffRecipient(metadata, key string) (ZaloStaffRecipient, bool) {
	var settings map[string]json.RawMessage
	if json.Unmarshal([]byte(metadata), &settings) != nil {
		return ZaloStaffRecipient{}, false
	}
	recipient, configured, err := ParseZaloStaffRecipient(settings[key])
	if err != nil {
		return ZaloStaffRecipient{Kind: "none"}, true
	}
	return recipient, configured
}

// ResolveZaloStaffRecipient checks tenant, customer membership, and OA
// linkage again at send time. A recipient may have changed since settings were saved.
func ResolveZaloStaffRecipient(ctx context.Context, tenantID string, recipient ZaloStaffRecipient) (oa models.Channel, zaloID string, isGroup bool, err error) {
	if db.DB == nil || tenantID == "" || recipient.ID == "" {
		return oa, "", false, errors.New("no Zalo recipient configured")
	}
	channelID := ""
	switch recipient.Kind {
	case "group":
		var group models.CRMGroup
		err = db.DB.WithContext(ctx).
			Where("id = ? AND tenant_id = ? AND COALESCE(TRIM(channel_id), '') <> ''", recipient.ID, tenantID).
			Where("COALESCE(TRIM(zalo_group_id), '') <> '' AND COALESCE(TRIM(customer_code), '') = ''").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = crm_groups.id AND tenant_id = crm_groups.tenant_id)").
			Take(&group).Error
		if err != nil {
			return oa, "", false, fmt.Errorf("recipient must be an internal group linked to a Zalo OA: %w", err)
		}
		channelID, zaloID, isGroup = group.ChannelID, strings.TrimSpace(group.ZaloGroupID), true
	case "staff":
		var staff models.ZaloWhitelist
		err = db.DB.WithContext(ctx).
			Where("id = ? AND tenant_id = ? AND status = ?", recipient.ID, tenantID, "active").
			Where("COALESCE(TRIM(zalo_user_id), '') <> ''").
			Take(&staff).Error
		if err != nil {
			return oa, "", false, fmt.Errorf("recipient must be an active Zalo whitelist employee: %w", err)
		}
		channelID, zaloID = staff.ChannelID, strings.TrimSpace(staff.ZaloUserID)
	default:
		return oa, "", false, errors.New("no Zalo recipient configured")
	}
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true)
	if channelID = strings.TrimSpace(channelID); channelID != "" {
		query = query.Where("id = ?", channelID)
	}
	var oas []models.Channel
	if err := query.Limit(2).Find(&oas).Error; err != nil || len(oas) != 1 {
		return oa, "", false, errors.New("recipient must resolve to one active Zalo OA")
	}
	return oas[0], zaloID, isGroup, nil
}

func sendConfiguredZaloAlert(ctx context.Context, channel models.Channel, selection ZaloStaffRecipient, sourceGroupID, sourceUserID, body string) (string, error) {
	oa, recipient, isGroup, err := ResolveZaloStaffRecipient(ctx, channel.TenantID, selection)
	if err != nil {
		return "", err
	}
	if (isGroup && recipient == sourceGroupID) || (!isGroup && recipient == sourceUserID) {
		return "", errors.New("alert recipient is the source chat")
	}
	return recipient, sendAIFailureZalo(ctx, oa, recipient, isGroup, body)
}

var zaloStaffRequestSenderFor = func(oa models.Channel) (unansweredHandoverSender, error) {
	return newZaloStaffSender(oa)
}

// NotifyZaloStaffRequest uses the same delivery receipts as ordinary personal
// Zalo and unanswered OA handovers.
func NotifyZaloStaffRequest(ctx context.Context, alert HandoverAlert, recipient ZaloStaffRecipient, originatingGroupID, turnID string) bool {
	if recipient.Kind == "none" {
		return false
	}
	oa, id, group, err := ResolveZaloStaffRecipient(ctx, alert.Channel.TenantID, recipient)
	if err != nil {
		log.Printf("[staff-request] channel %s cannot resolve recipient: %v", alert.Channel.ID, err)
		return false
	}
	if (group && id == strings.TrimSpace(originatingGroupID)) ||
		(!group && id == strings.TrimSpace(alert.ZaloUserID)) {
		return false
	}
	sender, err := zaloStaffRequestSenderFor(oa)
	if err != nil {
		log.Printf("[staff-request] channel %s cannot build Zalo sender: %v", alert.Channel.ID, err)
		return false
	}
	return NotifyPersonalZaloHandover(ctx, sender, alert, id, group, turnID)
}

// NotifyConfiguredZaloStaffHandover sends an explicit staff-request alert via
// the channel selected for the configured recipient. Personal Zalo recipients
// use that account directly, while OA recipients keep the existing OA route.
// configured distinguishes a disabled or missing selection from a delivery
// failure so callers can use their legacy fallback only when appropriate.
func NotifyConfiguredZaloStaffHandover(ctx context.Context, cfg *config.Config, alert HandoverAlert,
	selection ZaloStaffRecipient, sourceGroupID, deliveryID string,
	observers ...HandoverDeliveryObserver,
) (confirmed, configured bool) {
	if selection.Kind == "" || selection.Kind == "none" {
		return false, false
	}
	groupID, zaloGroupID, kind := "", "", "fallback_staff"
	if selection.Kind == "group" {
		groupID, kind = selection.ID, "fallback"
	}
	observe := func(status, code string) {
		for _, observer := range observers {
			if observer != nil {
				observer(groupID, zaloGroupID, kind, status, code)
			}
		}
	}
	target, recipient, isGroup, err := ResolveZaloStaffRecipientChannel(ctx, alert.Channel.TenantID, selection)
	if err != nil {
		log.Printf("[staff-request] channel %s cannot resolve configured recipient: %v", alert.Channel.ID, err)
		observe("failed", "destination_unavailable")
		return false, true
	}
	if isGroup {
		zaloGroupID = recipient
	}
	if (isGroup && recipient == strings.TrimSpace(sourceGroupID)) ||
		(!isGroup && (recipient == strings.TrimSpace(alert.ZaloUserID) || recipient == target.ExternalID)) {
		observe("failed", "alert_group_is_source_chat")
		return false, true
	}
	onAttempt := func(err error) {
		if err == nil {
			observe("sent", "")
		} else {
			observe("failed", "delivery_unconfirmed")
		}
	}
	if target.ChannelType == "personal_zalo_import" {
		// Build the same body on every surface and keep the origin's receipts
		// even when a different personal account sends the configured notice.
		sender := personalZaloHandoverSender{cfg: cfg, channel: target, deliveryKey: zaloWorkDigest(alert.TenantID, alert.Channel.ID, deliveryID)}
		if isGroup {
			return NotifyPersonalZaloHandover(ctx, sender, alert, recipient, true, deliveryID, onAttempt), true
		}
		location, err := time.LoadLocation(tenantTimezone(alert.TenantID))
		if err != nil {
			location = time.Local
		}
		body := BuildHandoverAlertMessage(alert, time.Now().In(location))
		if reason := strings.TrimSpace(alert.Reason); reason != "" {
			body += "\nLý do: " + reason
		}
		key := "configured_zalo_handover:" + zaloWorkDigest(alert.TenantID, alert.Channel.ID, target.ID, deliveryID, recipient)
		confirmed := deliverUnansweredHandover(ctx, db.RedisClient, key, func() error {
			err := sendTaggedZaloStaff(ctx, cfg, target, recipient, sender.deliveryKey, body)
			status, code := "sent", ""
			if err != nil {
				status, code = "unconfirmed", "delivery_unconfirmed"
				if errors.Is(err, channels.ErrInternalWorkUnavailable) {
					status, code = "failed", "delivery_failed"
				}
			}
			recordHandoverAlertLog(alert, recipient, body, status, code)
			observe(status, code)
			return err
		})
		return confirmed, true
	}
	var sender unansweredHandoverSender
	if cfg != nil {
		sender, err = newZaloStaffAdapter(target, cfg.EncryptionKey)
	} else {
		sender, err = zaloStaffRequestSenderFor(target)
	}
	if err != nil {
		observe("failed", "sender_unavailable")
		return false, true
	}
	return NotifyPersonalZaloHandover(ctx, sender, alert, recipient, isGroup, deliveryID, onAttempt), true
}

// ResolveZaloStaffRecipientChannel validates the exact configured active Zalo
// account and staff destination for customer handover.
func ResolveZaloStaffRecipientChannel(ctx context.Context, tenantID string, recipient ZaloStaffRecipient) (models.Channel, string, bool, error) {
	if db.DB == nil || tenantID == "" || recipient.ID == "" {
		return models.Channel{}, "", false, errors.New("no Zalo recipient configured")
	}
	channelID, zaloID := "", ""
	isGroup := recipient.Kind == "group"
	if isGroup {
		var group models.CRMGroup
		if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND COALESCE(TRIM(channel_id), '') <> ''", recipient.ID, tenantID).
			Where("COALESCE(TRIM(zalo_group_id), '') <> '' AND COALESCE(TRIM(customer_code), '') = ''").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = crm_groups.id AND tenant_id = crm_groups.tenant_id)").
			Take(&group).Error; err != nil {
			return models.Channel{}, "", false, err
		}
		channelID, zaloID = group.ChannelID, strings.TrimSpace(group.ZaloGroupID)
	} else if recipient.Kind == "staff" {
		var staff models.ZaloWhitelist
		if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND status = ?", recipient.ID, tenantID, "active").
			Where("COALESCE(TRIM(zalo_user_id), '') <> ''").Take(&staff).Error; err != nil {
			return models.Channel{}, "", false, err
		}
		channelID, zaloID = staff.ChannelID, strings.TrimSpace(staff.ZaloUserID)
	} else {
		return models.Channel{}, "", false, errors.New("no Zalo recipient configured")
	}
	if strings.TrimSpace(channelID) == "" {
		return ResolveZaloStaffRecipient(ctx, tenantID, recipient)
	}
	var channel models.Channel
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND is_active = ? AND channel_type IN ?",
		tenantID, channelID, true, []string{"zalo_oa", "personal_zalo_import"})
	if err := query.Take(&channel).Error; err != nil {
		return models.Channel{}, "", false, err
	}
	if channel.ChannelType == "personal_zalo_import" {
		if isGroup {
			if _, err := personalzaloalerts.ValidateGroup(ctx, channel, zaloID, nil); err != nil {
				return models.Channel{}, "", false, err
			}
		} else if zaloID == channel.ExternalID {
			return models.Channel{}, "", false, errors.New("recipient is the personal Zalo sender")
		}
	}
	return channel, zaloID, isGroup, nil
}
