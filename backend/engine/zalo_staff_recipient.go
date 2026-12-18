package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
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
	target, recipient, isGroup, err := ResolveZaloStaffRecipientChannel(ctx, channel.TenantID, selection)
	if err != nil {
		return "", err
	}
	if (isGroup && recipient == sourceGroupID) || (!isGroup && recipient == sourceUserID) {
		return "", errors.New("alert recipient is the source chat")
	}
	return recipient, sendInternalWorkAlert(ctx, target, recipient, isGroup, "staff-alert:"+pkg.NewUUID(), body)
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
	return notifyConfiguredZaloStaffTarget(ctx, cfg, alert, selection, sourceGroupID, deliveryID, "", observers...)
}

// NotifyInheritedOAHandoverGroup preserves the legacy OA default for CRM
// groups without an explicit channel binding. A bound group uses its own account.
func NotifyInheritedOAHandoverGroup(ctx context.Context, cfg *config.Config, alert HandoverAlert,
	groupID, sourceGroupID, deliveryID string, observers ...HandoverDeliveryObserver,
) (confirmed, configured bool) {
	sourceOA := ""
	if alert.Channel.ChannelType == "zalo_oa" {
		sourceOA = alert.Channel.ID
	}
	return notifyConfiguredZaloStaffTarget(ctx, cfg, alert, ZaloStaffRecipient{Kind: "group", ID: groupID},
		sourceGroupID, deliveryID, sourceOA, observers...)
}

func notifyConfiguredZaloStaffTarget(ctx context.Context, cfg *config.Config, alert HandoverAlert, selection ZaloStaffRecipient,
	sourceGroupID, deliveryID, inheritedOA string, observers ...HandoverDeliveryObserver,
) (confirmed, configured bool) {
	if selection.Kind == "" || selection.Kind == "none" || strings.TrimSpace(selection.ID) == "" {
		return false, false
	}
	groupID, kind := "", "fallback_staff"
	if selection.Kind == "group" {
		groupID, kind = selection.ID, "fallback"
	}
	target, recipient, isGroup, err := resolveZaloStaffRecipientChannel(ctx, alert.Channel.TenantID, selection, inheritedOA)
	if err != nil {
		log.Printf("[staff-request] channel %s cannot resolve configured recipient: %v", alert.Channel.ID, err)
		observeZaloHandover(observers, groupID, "", kind, "failed", "destination_unavailable")
		return false, true
	}
	return notifyConfiguredZaloHandoverDestination(ctx, cfg, alert, target, recipient, isGroup, groupID, kind,
		sourceGroupID, deliveryID, observers...), true
}

// NotifyConfiguredPersonalZaloHandoverGroup handles the personal channel's
// inherited, admin-confirmed group, which may not have a CRM group record.
func NotifyConfiguredPersonalZaloHandoverGroup(ctx context.Context, cfg *config.Config, alert HandoverAlert,
	groupID, sourceGroupID, deliveryID string, observers ...HandoverDeliveryObserver,
) (confirmed, configured bool) {
	if strings.TrimSpace(groupID) == "" {
		return false, false
	}
	if _, err := personalzaloalerts.ValidateGroup(ctx, alert.Channel, groupID, nil); err != nil {
		observeZaloHandover(observers, "", groupID, "fallback", "failed", "destination_unavailable")
		return false, true
	}
	return notifyConfiguredZaloHandoverDestination(ctx, cfg, alert, alert.Channel, groupID, true, "", "fallback",
		sourceGroupID, deliveryID, observers...), true
}

func observeZaloHandover(observers []HandoverDeliveryObserver, groupID, zaloGroupID, kind, status, code string) {
	for _, observer := range observers {
		if observer != nil {
			observer(groupID, zaloGroupID, kind, status, code)
		}
	}
}

func notifyConfiguredZaloHandoverDestination(ctx context.Context, cfg *config.Config, alert HandoverAlert,
	target models.Channel, recipient string, isGroup bool, groupID, kind, sourceGroupID, deliveryID string,
	observers ...HandoverDeliveryObserver,
) bool {
	zaloGroupID := ""
	if isGroup {
		zaloGroupID = recipient
	}
	if (isGroup && recipient == strings.TrimSpace(sourceGroupID)) ||
		(!isGroup && (recipient == target.ExternalID ||
			(target.ID == alert.Channel.ID && recipient == strings.TrimSpace(alert.ZaloUserID)))) {
		observeZaloHandover(observers, groupID, zaloGroupID, kind, "failed", "alert_group_is_source_chat")
		return false
	}
	key := "configured_zalo_handover:" + zaloWorkDigest(alert.TenantID, alert.Channel.ID, target.ID, deliveryID, recipient)
	return deliverUnansweredHandover(ctx, db.RedisClient, key, func() error {
		body := taggedZaloHandoverBody(alert)
		err := sendConfiguredZaloHandover(ctx, cfg, target, recipient, isGroup, zaloWorkDigest(key), body)
		status, code := taggedZaloHandoverAttemptStatus(err)
		recordHandoverAlertLog(alert, recipient, body, status, code)
		observeZaloHandover(observers, groupID, zaloGroupID, kind, status, code)
		return err
	})
}

func sendConfiguredZaloHandover(ctx context.Context, cfg *config.Config, channel models.Channel, recipient string,
	isGroup bool, deliveryID, body string,
) error {
	if !isGroup {
		return sendTaggedZaloStaff(ctx, cfg, channel, recipient, deliveryID, body)
	}
	if channel.ChannelType == "personal_zalo_import" {
		err := personalzaloalerts.SendGroupNotice(ctx, cfg, channel, recipient, "handover:"+deliveryID, body)
		if err == nil || errors.Is(err, personalzaloalerts.ErrUnconfirmed) {
			return err
		}
		return fmt.Errorf("%w: %v", channels.ErrInternalWorkUnavailable, err)
	}
	if cfg == nil {
		return channels.ErrInternalWorkUnavailable
	}
	sender, err := newZaloStaffAdapter(channel, cfg.EncryptionKey)
	if err != nil {
		return channels.ErrInternalWorkUnavailable
	}
	return sender.SendTrackedStaffText(ctx, recipient, body, true)
}

// SendStaffGroupNotice sends an already resolved internal group alert. The
// account and group must come from ResolveInternalAlertGroup or
// ResolveZaloStaffRecipientChannel, not directly from a request.
func SendStaffGroupNotice(ctx context.Context, target models.Channel, groupID, deliveryKey, body string) error {
	if !target.IsActive || (target.ChannelType != "zalo_oa" && target.ChannelType != "personal_zalo_import") || groupID == "" || deliveryKey == "" {
		return errors.New("invalid Zalo staff group destination")
	}
	return sendInternalWorkAlert(ctx, target, groupID, true, deliveryKey, body)
}

// ResolveZaloStaffRecipientChannel validates the exact configured active Zalo
// account and staff destination for customer handover.
func ResolveZaloStaffRecipientChannel(ctx context.Context, tenantID string, recipient ZaloStaffRecipient) (models.Channel, string, bool, error) {
	return resolveZaloStaffRecipientChannel(ctx, tenantID, recipient, "")
}

func internalGroupBinding(ctx context.Context, tenantID, groupID, inheritedOA string) (string, string, error) {
	var group models.CRMGroup
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", groupID, tenantID).
		Where("COALESCE(TRIM(zalo_group_id), '') <> '' AND COALESCE(TRIM(customer_code), '') = ''").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = crm_groups.id AND tenant_id = crm_groups.tenant_id)").
		Take(&group).Error; err != nil {
		return "", "", err
	}
	channelID, zaloID := group.ChannelID, strings.TrimSpace(group.ZaloGroupID)
	if strings.TrimSpace(channelID) == "" {
		channelID = inheritedOA
		if channelID == "" {
			return "", "", errors.New("configured Zalo group is missing its channel")
		}
	}
	if err := verifyZaloHandoverGroupAliases(ctx, tenantID, group.ID, zaloID); err != nil {
		return "", "", err
	}
	return channelID, zaloID, nil
}

// ResolveInternalAlertGroup applies the same group policy to complaints and
// internal work, both for pending settings and at delivery time.
func ResolveInternalAlertGroup(ctx context.Context, source models.Channel, crmID, personalID, sourceGroupID string, pending map[string]any) (models.Channel, personalzaloalerts.Group, error) {
	sourceGroupID = strings.TrimSpace(sourceGroupID)
	if personalID != "" {
		if crmID != "" || source.ChannelType != "personal_zalo_import" || personalID == sourceGroupID {
			return models.Channel{}, personalzaloalerts.Group{}, personalzaloalerts.ErrGroupUnavailable
		}
		group, err := personalzaloalerts.ValidateGroup(ctx, source, personalID, pending)
		return source, group, err
	}
	oa, id, err := ResolveInternalOAGroup(ctx, source, crmID, pending != nil)
	if err == nil && id == sourceGroupID {
		err = errors.New("internal alert group is the source chat")
	}
	return oa, personalzaloalerts.Group{ID: id}, err
}

// ResolveInternalOAGroup validates an internal group even when configuring an
// inactive OA. Delivery and cross-account sends always require an active OA.
func ResolveInternalOAGroup(ctx context.Context, source models.Channel, groupID string, configuring bool) (models.Channel, string, error) {
	oaID := ""
	if source.ChannelType == "zalo_oa" {
		oaID = source.ID
	}
	channelID, id, err := internalGroupBinding(ctx, source.TenantID, groupID, oaID)
	if err != nil || (oaID != "" && channelID != oaID) {
		return models.Channel{}, "", errors.New("internal OA group unavailable")
	}
	if configuring && channelID == oaID {
		return source, id, nil
	}
	var oa models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND channel_type = ? AND is_active = ?", source.TenantID, channelID, "zalo_oa", true).Take(&oa).Error; err != nil {
		return models.Channel{}, "", errors.New("internal OA group unavailable")
	}
	return oa, id, nil
}

func resolveZaloStaffRecipientChannel(ctx context.Context, tenantID string, recipient ZaloStaffRecipient, inheritedOA string) (models.Channel, string, bool, error) {
	if db.DB == nil || tenantID == "" || recipient.ID == "" {
		return models.Channel{}, "", false, errors.New("no Zalo recipient configured")
	}
	channelID, zaloID := "", ""
	isGroup := recipient.Kind == "group"
	if isGroup {
		var err error
		channelID, zaloID, err = internalGroupBinding(ctx, tenantID, recipient.ID, inheritedOA)
		if err != nil {
			return models.Channel{}, "", false, err
		}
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

// The channel binding belongs to the selected CRM row, but the same Zalo
// group can also appear under a customer-linked CRM or Personal Zalo alias.
func verifyZaloHandoverGroupAliases(ctx context.Context, tenantID, groupID, zaloID string) error {
	database := db.DB.WithContext(ctx)
	var linked int64
	err := database.Table("crm_groups AS other").
		Where("other.tenant_id = ? AND other.id <> ? AND TRIM(other.zalo_group_id) = ?", tenantID, groupID, zaloID).
		Where(`other.archived_at IS NOT NULL OR COALESCE(TRIM(other.customer_code), '') <> ''
			OR EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = other.id)
			OR EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = other.id)
			OR EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = other.id AND tenant_id = other.tenant_id)`).
		Count(&linked).Error
	if err != nil {
		return err
	}
	if linked == 0 {
		err = database.Table("conversations AS mapped").
			Joins("JOIN channels AS binding ON binding.id = mapped.channel_id AND binding.tenant_id = mapped.tenant_id AND binding.channel_type = ?", "personal_zalo_import").
			Where("mapped.tenant_id = ? AND mapped.external_conversation_id = CONCAT('group:', ?)", tenantID, zaloID).
			Where(`COALESCE(TRIM(JSON_UNQUOTE(JSON_EXTRACT(binding.metadata, CONCAT('$.complaint_group_customers.', JSON_QUOTE(mapped.id))))), '') <> ''`).
			Count(&linked).Error
		if err != nil {
			return err
		}
	}
	if linked != 0 {
		return errors.New("configured Zalo group is also linked to a customer or archived group")
	}
	return nil
}
