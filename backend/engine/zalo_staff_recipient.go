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

// ResolveZaloStaffRecipient keeps the existing public entry point on the shared policy.
func ResolveZaloStaffRecipient(ctx context.Context, tenantID string, recipient ZaloStaffRecipient) (models.Channel, string, bool, error) {
	return ResolveZaloStaffRecipientChannel(ctx, tenantID, recipient)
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
	if oa.ChannelType == "personal_zalo_import" {
		cfg, err := config.Load()
		if err != nil {
			return false
		}
		sent, _ := NotifyConfiguredZaloStaffHandover(ctx, cfg, alert, recipient, originatingGroupID, turnID)
		return sent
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
		alert := alert.identified(ctx)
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
	if err := db.CheckInternalZaloGroup(db.DB.WithContext(ctx), tenantID, zaloID); err != nil {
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
	inherited := ""
	if source.ChannelType == "zalo_oa" {
		inherited = source.ID
	}
	channelID, id, err := internalGroupBinding(ctx, source.TenantID, crmID, inherited)
	if err != nil || id == sourceGroupID {
		return models.Channel{}, personalzaloalerts.Group{}, personalzaloalerts.ErrGroupUnavailable
	}
	if channelID == source.ID && pending != nil {
		if source.ChannelType == "personal_zalo_import" {
			group, e := personalzaloalerts.ValidateGroup(ctx, source, id, pending)
			return source, group, e
		}
		if source.ChannelType == "zalo_oa" {
			return source, personalzaloalerts.Group{ID: id}, nil
		}
	}
	var target models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id=? AND id=? AND is_active=? AND channel_type IN ?", source.TenantID, channelID, true, []string{"zalo_oa", "personal_zalo_import"}).Take(&target).Error; err != nil {
		return models.Channel{}, personalzaloalerts.Group{}, err
	}
	if target.ChannelType == "personal_zalo_import" {
		group, err := personalzaloalerts.ValidateGroup(ctx, target, id, nil)
		return target, group, err
	}
	return target, personalzaloalerts.Group{ID: id}, nil
}

func resolveZaloStaffRecipientChannel(ctx context.Context, tenantID string, recipient ZaloStaffRecipient, inheritedOA string) (models.Channel, string, bool, error) {
	if db.DB == nil || tenantID == "" || recipient.ID == "" {
		return models.Channel{}, "", false, errors.New("no Zalo recipient configured")
	}
	channelID, zaloID := "", ""
	isGroup := recipient.Kind == "group"
	if isGroup {
		source := models.Channel{TenantID: tenantID}
		if inheritedOA != "" {
			source.ID = inheritedOA
			source.ChannelType = "zalo_oa"
		}
		target, group, err := ResolveInternalAlertGroup(ctx, source, recipient.ID, "", "", nil)
		return target, group.ID, true, err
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
		// Unbound legacy whitelist IDs belong to the sole OA. A personal
		// account always needs an explicit account-scoped identity.
		oa, err := singleActiveOA(ctx, tenantID, "")
		return oa, zaloID, false, err
	}
	var channel models.Channel
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND is_active = ? AND channel_type IN ?",
		tenantID, channelID, true, []string{"zalo_oa", "personal_zalo_import"})
	if err := query.Take(&channel).Error; err != nil {
		return models.Channel{}, "", false, err
	}
	if channel.ChannelType == "personal_zalo_import" {
		if err := personalzaloalerts.ValidateStaff(ctx, channel, recipient.ID, zaloID); err != nil {
			return models.Channel{}, "", false, err
		}
	}
	return channel, zaloID, isGroup, nil
}
