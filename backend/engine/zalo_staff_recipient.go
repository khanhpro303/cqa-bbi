package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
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
