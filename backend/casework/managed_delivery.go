package casework

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	managedDeliveryOA       = "zalo_oa"
	managedDeliveryPersonal = "personal_zalo_import"
)

var managedPersonalZaloUID = regexp.MustCompile(`^[0-9]{1,64}$`)

// ManagedWorkDeliveryChannelEligible checks a channel's current delivery mode.
// OA delivery uses its channel credentials. Personal Zalo uses the gateway's
// Chatbot account, never the Internbot draft lane.
func ManagedWorkDeliveryChannelEligible(ch models.Channel) bool {
	if !ch.IsActive {
		return false
	}
	switch ch.ChannelType {
	case managedDeliveryOA:
		return true
	case managedDeliveryPersonal:
		var metadata struct {
			ChatbotMode string `json:"chatbot_mode"`
		}
		return ch.PersonalZaloAutoReplyEnabled && managedPersonalZaloUID.MatchString(ch.ExternalID) &&
			(ch.Metadata == "" || json.Unmarshal([]byte(ch.Metadata), &metadata) == nil) &&
			(metadata.ChatbotMode == "" || metadata.ChatbotMode == "chatbot")
	default:
		return false
	}
}

func managedDeliveryChannel(tx *gorm.DB, tenantID, channelID string, lock bool) (models.Channel, error) {
	var ch models.Channel
	query := tx.Where("tenant_id = ? AND id = ?", tenantID, channelID)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	err := query.Take(&ch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !ManagedWorkDeliveryChannelEligible(ch) {
		err = ErrManagedRecipient
	}
	return ch, err
}

// ResolveManagedWorkDeliveryTarget resolves one recipient on the chosen bot.
func ResolveManagedWorkDeliveryTarget(ctx context.Context, tenantID, channelID, userID string) (models.ManagedWorkDeliveryTarget, error) {
	target, _, err := resolveManagedWorkDeliveryTarget(db.DB.WithContext(ctx), tenantID, channelID, userID, false)
	return target, err
}

// CurrentManagedWorkDeliveryTarget revalidates the exact confirmed recipient.
// A relink, deactivated bot, or withdrawn DM approval requires a new choice.
func CurrentManagedWorkDeliveryTarget(ctx context.Context, tenantID, userID string, target models.ManagedWorkDeliveryTarget) (models.Channel, error) {
	current, ch, err := resolveManagedWorkDeliveryTarget(db.DB.WithContext(ctx), tenantID, target.ChannelID, userID, false)
	if err == nil && current != target {
		err = ErrManagedRecipient
	}
	return ch, err
}

func resolveManagedWorkDeliveryTarget(tx *gorm.DB, tenantID, channelID, userID string, lock bool) (models.ManagedWorkDeliveryTarget, models.Channel, error) {
	if _, err := managedMember(tx, tenantID, userID, lock); err != nil {
		return models.ManagedWorkDeliveryTarget{}, models.Channel{}, err
	}
	ch, err := managedDeliveryChannel(tx, tenantID, channelID, lock)
	if err != nil {
		return models.ManagedWorkDeliveryTarget{}, ch, err
	}
	target, err := managedDeliveryTargetForChannel(tx, ch, userID, lock)
	return target, ch, err
}

func managedDeliveryTargetForChannel(tx *gorm.DB, ch models.Channel, userID string, lock bool) (models.ManagedWorkDeliveryTarget, error) {
	target := models.ManagedWorkDeliveryTarget{ChannelID: ch.ID, ChannelType: ch.ChannelType, AccountExternalID: ch.ExternalID}
	var active []models.ZaloWhitelist
	direct := tx.Where("tenant_id = ? AND channel_id = ? AND user_id = ? AND status = ? AND TRIM(zalo_user_id) <> ''",
		ch.TenantID, ch.ID, userID, "active").Order("id")
	if lock {
		direct = direct.Clauses(clause.Locking{Strength: "SHARE"})
	}
	if err := direct.Find(&active).Error; err != nil {
		return target, err
	}
	candidates := make(map[string]models.ManagedWorkDeliveryTarget, len(active))
	for _, item := range active {
		if _, found := candidates[item.ZaloUserID]; found {
			continue
		}
		candidate := target
		candidate.RecipientID, candidate.IdentityKind, candidate.IdentityID, candidate.WhitelistID = item.ZaloUserID, "whitelist", item.ID, item.ID
		candidates[item.ZaloUserID] = candidate
	}
	if ch.ChannelType == managedDeliveryPersonal {
		var linked []struct {
			ID, TargetID, SenderID string
		}
		links := tx.Table("personal_zalo_identity_links AS l").Select("l.id, l.target_id, l.sender_id").
			Joins("JOIN zalo_whitelist w ON w.id = l.target_id AND w.tenant_id = l.tenant_id").
			Joins("JOIN channels source ON source.id = w.channel_id AND source.tenant_id = w.tenant_id").
			Where("l.tenant_id = ? AND l.channel_id = ? AND l.account_external_id = ? AND l.kind = ? AND l.verified_at IS NOT NULL AND l.sender_id IS NOT NULL", ch.TenantID, ch.ID, ch.ExternalID, "staff").
			Where("w.user_id = ? AND w.status = ? AND w.zalo_user_id <> '' AND (source.id = ? OR source.channel_type = ?)",
				userID, "active", ch.ID, managedDeliveryOA)
		if lock {
			links = links.Clauses(clause.Locking{Strength: "SHARE"})
		}
		if err := links.Scan(&linked).Error; err != nil {
			return target, err
		}
		for _, item := range linked {
			if _, direct := candidates[item.SenderID]; direct {
				continue
			}
			candidate := target
			candidate.RecipientID, candidate.IdentityKind, candidate.IdentityID, candidate.WhitelistID = item.SenderID, "staff_link", item.ID, item.TargetID
			candidates[item.SenderID] = candidate
		}
		for uid := range candidates {
			if !managedPersonalZaloUID.MatchString(uid) || uid == ch.ExternalID {
				delete(candidates, uid)
				continue
			}
			approval := tx.Where("channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ? AND status = ? AND present = ?",
				ch.ID, ch.ExternalID, "user", uid, "approved", true)
			if lock {
				approval = approval.Clauses(clause.Locking{Strength: "SHARE"})
			}
			var row models.PersonalZaloThreadApproval
			if err := approval.Select("channel_id").Take(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
				delete(candidates, uid)
			} else if err != nil {
				return target, err
			}
		}
	}
	if len(candidates) != 1 {
		return target, ErrManagedRecipient
	}
	for _, candidate := range candidates {
		target = candidate
	}
	if target.RecipientID == "" || len(target.RecipientID) > 128 || strings.TrimSpace(target.RecipientID) != target.RecipientID {
		return target, ErrManagedRecipient
	}
	// A channel-local whitelist has precedence for the same peer on inbound
	// staff resolution. Do not send to a peer bound to a different user there.
	var conflict int64
	err := tx.Model(&models.ZaloWhitelist{}).
		Where("tenant_id = ? AND channel_id = ? AND zalo_user_id = ? AND status = ? AND (user_id <> ? OR user_id IS NULL)",
			ch.TenantID, ch.ID, target.RecipientID, "active", userID).Count(&conflict).Error
	if err == nil && conflict != 0 {
		err = ErrManagedRecipient
	}
	return target, err
}

// ListAssignableManagedStaffForChannel preserves assignment scope while
// limiting direct-chat choices to staff reachable through the current bot.
func ListAssignableManagedStaffForChannel(ctx context.Context, tenantID, actorID, channelID string) ([]ManagedEmployee, error) {
	tx := db.DB.WithContext(ctx)
	actor, err := managedMember(tx, tenantID, actorID, false)
	if err != nil {
		return nil, err
	}
	var ch models.Channel
	if channelID != "" {
		ch, err = managedDeliveryChannel(tx, tenantID, channelID, false)
		if err != nil {
			return nil, err
		}
	}
	eligible := managedAssignableUsers(tx.Session(&gorm.Session{NewDB: true}), actor).Select("user_tenants.user_id")
	var rows []ManagedEmployee
	if err := tx.Table("users").
		Select("users.id AS user_id, COALESCE(NULLIF(TRIM(users.name), ''), users.email) AS name, p.job_title, p.department").
		Joins("LEFT JOIN internal_work_staff_profiles p ON p.tenant_id = ? AND p.user_id = users.id", tenantID).
		Where("users.id IN (?)", eligible).Order("name, users.id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ManagedEmployee, 0, len(rows))
	var whitelistIDs []string
	for _, row := range rows {
		var target models.ManagedWorkDeliveryTarget
		if channelID == "" {
			target, err = eligibleManagedTarget(tx, tenantID, row.UserID, false, true)
		} else {
			target, err = managedDeliveryTargetForChannel(tx, ch, row.UserID, false)
		}
		if errors.Is(err, ErrManagedRecipient) {
			continue
		}
		if err != nil {
			return nil, err
		}
		row.WhitelistID = target.WhitelistID
		out = append(out, row)
		whitelistIDs = append(whitelistIDs, target.WhitelistID)
	}
	if len(whitelistIDs) == 0 {
		return out, nil
	}
	var whitelist []models.ZaloWhitelist
	if err := tx.Select("id", "name").Where("tenant_id = ? AND id IN ?", tenantID, whitelistIDs).Find(&whitelist).Error; err != nil {
		return nil, err
	}
	displayNames := make(map[string]string, len(whitelist))
	for _, item := range whitelist {
		displayNames[item.ID] = strings.TrimSpace(item.Name)
	}
	for i := range out {
		if name := displayNames[out[i].WhitelistID]; name != "" {
			out[i].Name = name
		}
	}
	slices.SortFunc(out, func(a, b ManagedEmployee) int {
		if name := strings.Compare(a.Name, b.Name); name != 0 {
			return name
		}
		return strings.Compare(a.UserID, b.UserID)
	})
	return out, nil
}
