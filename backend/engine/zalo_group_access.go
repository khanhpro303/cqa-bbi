package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// ZaloGroupAccess is the maximum authority of one inbound group message.
// Channel switches, thread approval and per-tool permissions still apply.
// The zero value never authorizes a turn.
type ZaloGroupAccess struct {
	CustomerCodes                   []string
	Allowed, Internal, Staff, Guest bool
	CRMGroupID                      string
	GroupUpdatedMillis              int64
}

// ResolveZaloGroupAccess is shared by OA and personal Zalo. A group code
// identifies the conversation, never the person who sent a message.
func ResolveZaloGroupAccess(ctx context.Context, ch models.Channel, groupID, senderID string) (ZaloGroupAccess, error) {
	var deny ZaloGroupAccess
	if !ch.IsActive || ch.ID == "" || ch.TenantID == "" || strings.TrimSpace(groupID) == "" || strings.TrimSpace(senderID) == "" ||
		(ch.ChannelType != "zalo_oa" && ch.ChannelType != "personal_zalo_import") {
		return deny, nil
	}
	if db.DB == nil {
		return deny, errors.New("Zalo group access database unavailable")
	}
	tx := db.DB.WithContext(ctx)
	var groups []models.CRMGroup
	if err := tx.Select("id", "bot_internal", "customer_code", "updated_at").Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ?", ch.TenantID, ch.ID, groupID).Limit(2).Find(&groups).Error; err != nil || len(groups) != 1 {
		return deny, err
	}
	group := groups[0]
	var codes []string
	if err := tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id = ? AND TRIM(customer_code) <> ''", ch.TenantID, group.ID).Order("is_primary DESC, customer_code ASC").Pluck("customer_code", &codes).Error; err != nil {
		return deny, err
	}
	for i := range codes {
		codes[i] = strings.TrimSpace(codes[i])
		if codes[i] == "" {
			return deny, nil
		}
	}
	if len(codes) == 0 && strings.TrimSpace(group.CustomerCode) != "" {
		codes = []string{strings.TrimSpace(group.CustomerCode)}
	}
	hasCode := len(codes) > 0
	// Neither type, or conflicting data left by an import: fail closed.
	if hasCode == group.BotInternal {
		return deny, nil
	}
	staff, customer, err := zaloGroupIdentities(tx, ch, senderID)
	if err != nil {
		return deny, err
	}
	access := ZaloGroupAccess{CRMGroupID: group.ID, CustomerCodes: codes, Internal: group.BotInternal, Staff: staff != ""}
	if !group.UpdatedAt.IsZero() {
		access.GroupUpdatedMillis = group.UpdatedAt.UnixMilli()
	}
	if group.BotInternal {
		// Also fail closed on legacy groups and concurrent membership edits.
		// A customer linked to this room can see replies to a staff member.
		var members int64
		if err := tx.Model(&models.CRMGroupCustomer{}).Where("group_id = ?", group.ID).Count(&members).Error; err != nil || members != 0 {
			return deny, err
		}
		access.Allowed = access.Staff
		return access, nil
	}
	var count int64
	if access.Staff {
		err = tx.Model(&models.CRMGroupEmployee{}).Where("group_id = ? AND zalo_whitelist_id = ?", group.ID, staff).Count(&count).Error
		if err != nil {
			return deny, err
		}
	} else if customer != "" {
		err = tx.Model(&models.CRMGroupCustomer{}).Where("group_id = ? AND zalo_customer_id = ?", group.ID, customer).Count(&count).Error
		if err != nil {
			return deny, err
		}
	}
	if count == 0 && ch.ChannelType == "personal_zalo_import" && (access.Staff || customer != "") {
		err = tx.Model(&models.CRMGroupZaloMember{}).Where("group_id = ? AND zalo_group_id = ? AND channel_id = ? AND account_external_id = ? AND sender_id = ?", group.ID, groupID, ch.ID, ch.ExternalID, senderID).Count(&count).Error
		if err != nil {
			return deny, err
		}
	}
	if access.Staff && count != 1 {
		return deny, nil
	}
	// Group links survive a code change. A verified customer may only inherit
	// the group's full ERP scope when every shop still belongs to them.
	if count == 1 && customer != "" {
		var owned []string
		if err := tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND zalo_customer_id = ?", ch.TenantID, customer).Pluck("customer_code", &owned).Error; err != nil {
			return deny, err
		}
		if len(owned) == 0 {
			if err := tx.Model(&models.ZaloCustomer{}).Where("tenant_id = ? AND id = ? AND status = ?", ch.TenantID, customer, "approved").Pluck("customer_code", &owned).Error; err != nil {
				return deny, err
			}
		}
		for _, code := range codes {
			if !slices.Contains(owned, code) {
				count = 0
				break
			}
		}
	}
	access.Allowed = true
	access.Guest = count != 1
	return access, nil
}

// The OA and personal account use different sender namespaces. A personal
// account can only reuse an OA identity through a verified, account-bound link.
func zaloGroupIdentities(tx *gorm.DB, ch models.Channel, senderID string) (string, string, error) {
	var staff []string
	q := tx.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ? AND status = ?", ch.TenantID, senderID, "active")
	if ch.ChannelType == "zalo_oa" {
		q = q.Where("(channel_id = ? OR channel_id = '' OR channel_id IS NULL)", ch.ID)
	} else {
		if ch.ExternalID == "" {
			return "", "", errors.New("missing personal Zalo account")
		}
		q = q.Where("channel_id = ?", ch.ID)
	}
	if err := q.Limit(2).Pluck("id", &staff).Error; err != nil {
		return "", "", err
	}
	if len(staff) > 1 {
		return "", "", errors.New("ambiguous Zalo staff identity")
	}
	if len(staff) == 1 {
		return staff[0], "", nil
	}
	customers := tx.Model(&models.ZaloCustomer{}).Where("tenant_id = ? AND status = ?", ch.TenantID, "approved")
	if ch.ChannelType == "zalo_oa" {
		customers = customers.Where("zalo_user_id = ?", senderID)
	} else {
		var links []models.PersonalZaloIdentityLink
		if err := tx.Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND sender_id = ? AND verified_at IS NOT NULL", ch.TenantID, ch.ID, ch.ExternalID, senderID).Find(&links).Error; err != nil {
			return "", "", err
		}
		var target string
		for _, l := range links {
			switch l.Kind {
			case "staff":
				var n int64
				err := tx.Model(&models.ZaloWhitelist{}).Joins("JOIN channels AS source ON source.id = zalo_whitelist.channel_id AND source.tenant_id = zalo_whitelist.tenant_id").
					Where("zalo_whitelist.id = ? AND zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ? AND zalo_whitelist.zalo_user_id <> '' AND (source.id = ? OR source.channel_type = ?)", l.TargetID, ch.TenantID, "active", ch.ID, "zalo_oa").Count(&n).Error
				if err != nil {
					return "", "", err
				}
				if n == 1 {
					return l.TargetID, "", nil
				}
			case "customer":
				target = l.TargetID
			}
		}
		if target == "" {
			return "", "", nil
		}
		customers = customers.Where("id = ?", target)
	}
	var ids []string
	if err := customers.Limit(2).Pluck("id", &ids).Error; err != nil {
		return "", "", err
	}
	if len(ids) == 1 {
		return "", ids[0], nil
	}
	return "", "", nil
}

// CurrentZaloGroupChannel reloads mutable switches before a guest write or
// reply. It never follows a personal Zalo account that has been replaced.
func CurrentZaloGroupChannel(ctx context.Context, ch models.Channel, groupID string) (models.Channel, bool) {
	var latest models.Channel
	tx := db.DB.WithContext(ctx)
	if err := tx.Where("id = ? AND tenant_id = ? AND channel_type = ? AND external_id = ? AND is_active = ?", ch.ID, ch.TenantID, ch.ChannelType, ch.ExternalID, true).Take(&latest).Error; err != nil {
		return latest, false
	}
	var settings []models.AppSetting
	if err := tx.Where("tenant_id = ? AND setting_key = ?", ch.TenantID, "chatbot_active").Find(&settings).Error; err != nil || (len(settings) > 0 && settings[0].ValuePlain != "true") {
		return latest, false
	}
	if ch.ChannelType == "zalo_oa" {
		return latest, latest.AutoReplyEnabled
	}
	var approved int64
	if err := tx.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ? AND status = ? AND present = ?", ch.ID, ch.ExternalID, "group", groupID, "approved", true).Count(&approved).Error; err != nil || approved != 1 {
		return latest, false
	}
	var meta struct {
		Reply bool   `json:"personal_zalo_group_reply_enabled"`
		Scope string `json:"sync_scope"`
		Mode  string `json:"chatbot_mode"`
	}
	return latest, latest.PersonalZaloAutoReplyEnabled && json.Unmarshal([]byte(latest.Metadata), &meta) == nil && meta.Reply && meta.Scope != "direct" && meta.Mode != "internbot"
}

// StillMatches prevents delivering the result of a turn to a reclassified
// group, or after the sender's role or set of shops has changed.
func (a ZaloGroupAccess) StillMatches(ctx context.Context, ch models.Channel, groupID, senderID string) bool {
	current, err := ResolveZaloGroupAccess(ctx, ch, groupID, senderID)
	return err == nil && a.Matches(current)
}

func (a ZaloGroupAccess) Matches(current ZaloGroupAccess) bool {
	return a.Allowed && current.Allowed && a.CRMGroupID == current.CRMGroupID &&
		a.GroupUpdatedMillis == current.GroupUpdatedMillis && a.Internal == current.Internal && a.Staff == current.Staff && a.Guest == current.Guest &&
		slices.Equal(a.CustomerCodes, current.CustomerCodes)
}

// ZaloGroupResource is the ceiling for both transports, including verified
// members. Customer profiles and debt belong in verified direct chats.
func ZaloGroupResource(resource string) bool {
	switch resource {
	case "products", "product_variants", "inventory", "orders", "order_create", "order_update":
		return true
	}
	return false
}

// LimitZaloGroupResources only narrows permissions granted by CRM.
func LimitZaloGroupResources(p *GroupPermissionContext) {
	for i := range p.Groups {
		group := &p.Groups[i]
		group.Resources = slices.DeleteFunc(group.Resources, func(r ResourcePermission) bool {
			return !ZaloGroupResource(r.Resource)
		})
	}
}

// CurrentZaloGroupERPGrant makes revoking or narrowing a CRM group's ERP grant
// effective before the signed turn expires. A token may stay more restrictive
// than current CRM configuration, but it can never retain a resource, product
// group or brand that the group no longer grants.
func CurrentZaloGroupERPGrant(ctx context.Context, p *GroupPermissionContext, crmGroupID string) bool {
	current, err := ResolveCRMGroupERPPermissions(ctx, p.TenantID, crmGroupID)
	if err != nil {
		return false
	}
	LimitZaloGroupResources(&current)
	if len(current.Groups) != 1 || current.Groups[0].GroupID != crmGroupID {
		return false
	}
	for _, signedGroup := range p.Groups {
		if signedGroup.GroupID != crmGroupID {
			return false
		}
		for _, signed := range signedGroup.Resources {
			if !signed.IsEnabled {
				continue
			}
			index := slices.IndexFunc(current.Groups[0].Resources, func(live ResourcePermission) bool {
				return live.Resource == signed.Resource && live.IsEnabled
			})
			if index < 0 || !sameZaloGroupResource(signed, current.Groups[0].Resources[index]) {
				return false
			}
		}
	}
	return true
}

func sameZaloGroupResource(signed, current ResourcePermission) bool {
	normalize := func(values []string) []string {
		out := make([]string, 0, len(values))
		for _, value := range values {
			if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
				out = append(out, value)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return signed.Resource == current.Resource && signed.ScopeType == current.ScopeType &&
		signed.AllBrands == current.AllBrands &&
		slices.Equal(normalize(signed.ProductGroups), normalize(current.ProductGroups)) &&
		slices.Equal(normalize(signed.Brands), normalize(current.Brands))
}
