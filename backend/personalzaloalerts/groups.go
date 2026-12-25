package personalzaloalerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// HandoverGroupKey stores a personal Zalo thread ID rather than a CRM group ID.
const HandoverGroupKey = "personal_zalo_handover_group_id"

// ConfirmedGroupsKey contains staff-only destinations confirmed by an owner or admin.
const ConfirmedGroupsKey = "personal_zalo_alert_confirmed_groups"

// maxStaffMembers is the gateway's limit for one staff notice.
const maxStaffMembers = 1000

// HandoverGroup reads the selected personal Zalo alert destination.
func HandoverGroup(metadata string) string {
	var settings struct {
		GroupID string `json:"personal_zalo_handover_group_id"`
	}
	if json.Unmarshal([]byte(metadata), &settings) != nil {
		return ""
	}
	return strings.TrimSpace(settings.GroupID)
}

var (
	ErrConfirmationRequired = errors.New("confirm that the personal Zalo alert group contains only staff")
	ErrGroupUnavailable     = errors.New("choose an approved internal group in this personal Zalo channel")
	// ErrNoLinkedStaff is shown to the person who set up the notice.
	ErrNoLinkedStaff = errors.New("chưa có nhân viên nào được liên kết với tài khoản Zalo này. Liên kết nhân viên trong phần cài đặt kênh, hoặc chọn kênh Zalo đã liên kết nhân viên")
	personalZaloID   = regexp.MustCompile("^[0-9]{1,64}$")
)

type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func ListGroups(ctx context.Context, channel models.Channel, confirmedOnly bool) ([]Group, error) {
	groups := make([]Group, 0)
	if !validChannelBinding(channel) {
		return groups, nil
	}
	if db.DB == nil {
		return nil, errors.New("personal Zalo alert groups are unavailable")
	}

	candidates := eligibleGroups(db.DB.WithContext(ctx), channel)
	if confirmedOnly {
		candidates = withConfirmedGroup(candidates)
	}
	err := candidates.Order("name, id").Scan(&groups).Error
	return groups, err
}

// ValidateGroup uses the same recipient policy for configuration and delivery.
// While a channel is being saved, pendingMetadata is the merged metadata that
// would take effect with the selected alert group.
func ValidateGroup(ctx context.Context, channel models.Channel, groupID string, pendingMetadata map[string]any) (Group, error) {
	if db.DB == nil {
		return Group{}, ErrGroupUnavailable
	}
	return ValidateGroupTx(db.DB.WithContext(ctx), channel, groupID, pendingMetadata)
}

func ValidateGroupTx(tx *gorm.DB, channel models.Channel, groupID string, pendingMetadata map[string]any) (Group, error) {
	if !validChannelBinding(channel) || !personalZaloID.MatchString(groupID) || groupID == channel.ExternalID {
		return Group{}, ErrGroupUnavailable
	}
	query := eligibleGroups(tx, channel).
		Where("approval.thread_id = ?", groupID)
	if pendingMetadata == nil {
		query = withConfirmedGroup(query).Where("channel.is_active = ?", true)
	} else {
		confirmed, err := ConfirmedGroups(pendingMetadata[ConfirmedGroupsKey])
		if err != nil || !slices.Contains(confirmed, groupID) {
			return Group{}, ErrConfirmationRequired
		}
	}

	var group Group
	result := query.Limit(1).Scan(&group)
	if result.Error != nil {
		return Group{}, result.Error
	}
	if result.RowsAffected == 0 {
		return Group{}, ErrGroupUnavailable
	}
	return group, nil
}

func validChannelBinding(channel models.Channel) bool {
	return channel.ChannelType == "personal_zalo_import" && channel.TenantID != "" && channel.ID != "" &&
		personalZaloID.MatchString(channel.ExternalID)
}

func eligibleGroups(database *gorm.DB, channel models.Channel) *gorm.DB {
	// Eligibility is keyed by the raw group ID. A second CRM alias, including
	// an archived one, may identify an apparently unlinked group as a customer chat.
	return database.Table("personal_zalo_thread_approvals AS approval").
		Select("approval.thread_id AS id, COALESCE(NULLIF(TRIM(approval.display_name), ''), approval.thread_id) AS name").
		Joins("JOIN channels AS channel ON channel.id = approval.channel_id AND channel.external_id = approval.account_external_id").
		Where("channel.tenant_id = ? AND channel.id = ? AND channel.external_id = ? AND channel.channel_type = ?",
			channel.TenantID, channel.ID, channel.ExternalID, "personal_zalo_import").
		Where("approval.thread_type = ? AND approval.status = ? AND approval.present = ?", "group", "approved", true).
		Where("REGEXP_LIKE(approval.thread_id, ?, 'c') AND approval.thread_id <> channel.external_id", "^[0-9]{1,64}$").
		Where(`NOT EXISTS (
			SELECT 1 FROM crm_groups AS crm_group
			WHERE crm_group.tenant_id = channel.tenant_id AND TRIM(crm_group.zalo_group_id) = approval.thread_id
				AND (crm_group.archived_at IS NOT NULL OR COALESCE(TRIM(crm_group.customer_code), '') <> ''
					OR EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_group.id)
					OR EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_group.id)
                    OR EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = crm_group.id AND tenant_id = crm_group.tenant_id))
		)`)
}

func withConfirmedGroup(query *gorm.DB) *gorm.DB {
	return query.Where(`JSON_CONTAINS(
        IF(JSON_VALID(channel.metadata), channel.metadata, '{}'),
        JSON_QUOTE(approval.thread_id), ?
    ) = 1`, "$."+ConfirmedGroupsKey)
}

func ConfirmedGroups(raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, ErrConfirmationRequired
	}
	var ids []string
	if err := json.Unmarshal(encoded, &ids); err != nil {
		return nil, ErrConfirmationRequired
	}
	for _, id := range ids {
		if !personalZaloID.MatchString(id) {
			return nil, ErrConfirmationRequired
		}
	}
	return ids, nil
}

// ValidateStaff binds a staff DM to one active whitelist record and the
// account's current approved roster. A saved route is never proof of access.
func ValidateStaff(ctx context.Context, ch models.Channel, staffID, uid string) error {
	if !validChannelBinding(ch) || staffID == "" || !zaloNoticeID.MatchString(uid) || uid == ch.ExternalID {
		return ErrGroupUnavailable
	}
	var ids []string
	err := db.DB.WithContext(ctx).Table("zalo_whitelist w").
		Joins("JOIN channels c ON c.id=w.channel_id AND c.tenant_id=w.tenant_id").
		Joins("JOIN personal_zalo_thread_approvals a ON a.channel_id=c.id AND a.account_external_id=c.external_id AND a.thread_id=w.zalo_user_id").
		Where("c.id=? AND c.tenant_id=? AND c.external_id=? AND c.channel_type=? AND c.is_active=?", ch.ID, ch.TenantID, ch.ExternalID, "personal_zalo_import", true).
		Where("w.status=? AND w.zalo_user_id=? AND a.thread_type=? AND a.present=? AND a.status=?", "active", uid, "user", true, "approved").
		Limit(2).Pluck("w.id", &ids).Error
	if err != nil {
		return err
	}
	if len(ids) != 1 || ids[0] != staffID {
		return ErrGroupUnavailable
	}
	return nil
}

// ApprovedPeer also covers a verified staff link whose whitelist record
// belongs to another account. The caller must verify that link separately.
func ApprovedPeer(ctx context.Context, ch models.Channel, uid string) bool {
	if !validChannelBinding(ch) || uid == ch.ExternalID || !personalZaloID.MatchString(uid) {
		return false
	}
	var n int64
	return db.DB.WithContext(ctx).Model(&models.PersonalZaloThreadApproval{}).
		Where("channel_id=? AND account_external_id=? AND thread_id=? AND thread_type=? AND status=? AND present=?", ch.ID, ch.ExternalID, uid, "user", "approved", true).Count(&n).Error == nil && n == 1
}

// Keep bot bindings separate from staff. The gateway checks each binding
// against the connected account and still requires a staff member in the group.
func groupBotChannels(ctx context.Context, channel models.Channel) (map[string]string, error) {
	var bots []models.Channel
	err := db.DB.WithContext(ctx).Select("id", "external_id").
		Where("tenant_id = ? AND channel_type = ? AND is_active = ?", channel.TenantID, "personal_zalo_import", true).
		Where("id <> ? AND external_id <> ?", channel.ID, channel.ExternalID).
		// A paused legacy Chatbot has no mode. Only a bot session linked to
		// this account's imported conversation distinguishes it from a plain import.
		Where(`(personal_zalo_auto_reply_enabled = ? OR JSON_UNQUOTE(JSON_EXTRACT(metadata, '$.chatbot_mode')) IN ?
			OR (JSON_EXTRACT(metadata, '$.chatbot_mode') IS NULL AND EXISTS (
				SELECT 1 FROM conversations AS c
				JOIN chat_sessions AS s ON s.conversation_id = c.id AND s.tenant_id = c.tenant_id AND s.channel_id = c.channel_id
				WHERE c.tenant_id = channels.tenant_id AND c.channel_id = channels.id
					AND s.source = ? AND JSON_UNQUOTE(JSON_EXTRACT(c.metadata, '$.account_external_id')) = channels.external_id
			)))`, true, []string{"chatbot", "internbot"}, models.ChatSessionSourcePersonalZalo).
		Find(&bots).Error
	if err != nil {
		return nil, err
	}
	bindings := make(map[string]string, len(bots))
	for _, bot := range bots {
		if personalZaloID.MatchString(bot.ExternalID) {
			bindings[bot.ID] = bot.ExternalID
		}
	}
	return bindings, nil
}

// verifiedStaffMemberIDs lists the Zalo IDs, as this account sees them, of
// everyone the shared staff definition accepts on the channel: its own
// whitelist, staff linked from an OA whitelist and its account owners. A record
// still tied to a CQA user who left the workspace does not count. only, when
// set, limits the staff (not the owners) to these IDs.
func verifiedStaffMemberIDs(ctx context.Context, channel models.Channel, only []string) ([]string, error) {
	tx := db.DB.WithContext(ctx)
	var ids []string
	err := tx.Table("(?) AS peer", db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: channel.TenantID, ChannelID: channel.ID})).
		Joins("LEFT JOIN user_tenants AS staff ON staff.tenant_id = ? AND staff.user_id = peer.user_id", channel.TenantID).
		Where("peer.link_account IN ?", []string{"", channel.ExternalID}).
		Where("peer.user_id = '' OR staff.user_id IS NOT NULL").
		Pluck("peer.peer_id", &ids).Error
	if err != nil {
		return nil, err
	}
	if len(only) > 0 {
		ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(only, id) })
	}
	// The caller may hold the channel across several sends; owners are read as
	// they are now, like the records above.
	var current models.Channel
	if err := tx.Select("id", "tenant_id", "metadata").
		Take(&current, "id = ? AND tenant_id = ?", channel.ID, channel.TenantID).Error; err != nil {
		return nil, err
	}
	owners, err := db.ZaloAccountOwners(tx, current)
	if err != nil {
		return nil, err
	}
	for account := range owners {
		ids = append(ids, account)
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return id == channel.ExternalID || !personalZaloID.MatchString(id) })
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return nil, ErrNoLinkedStaff
	}
	if len(ids) > maxStaffMembers {
		return nil, fmt.Errorf("personal Zalo channel has more than %d linked staff", maxStaffMembers)
	}
	return ids, nil
}
