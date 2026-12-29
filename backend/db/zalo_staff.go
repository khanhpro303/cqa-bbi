package db

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// ZaloStaffScope selects which Zalo accounts ZaloStaffPeers reads.
type ZaloStaffScope struct {
	TenantID  string
	ChannelID string // "" = every channel of the tenant
	// Lock keeps the staff records and links stable until the transaction ends.
	Lock bool
}

// ZaloStaffPeers is the one definition of "a staff member as a Zalo account
// sees them", as a subquery to join or select from:
//
//	tx.Table("(?) AS peer", db.ZaloStaffPeers(tx, scope))
//
// Columns: whitelist_id, channel_id, peer_id (their Zalo ID on that channel),
// user_id (their CQA user, "" without one), name, and link_account.
//
// Zalo IDs differ per account, so staff are recorded on a channel in one of
// two ways, and a query on zalo_whitelist.channel_id alone misses the second:
//   - an active whitelist record of the channel itself (link_account = "");
//   - on personal Zalo, a verified identity link to an active whitelist record
//     of an OA or of the same channel; link_account is the account it is bound to.
//
// The channel's own record wins when both name the same peer.
func ZaloStaffPeers(tx *gorm.DB, scope ZaloStaffScope) *gorm.DB {
	own, linked, lock := "", "", ""
	args := []any{scope.TenantID}
	if scope.ChannelID != "" {
		own, linked = " AND w.channel_id = ?", " AND l.channel_id = ?"
		args = append(args, scope.ChannelID)
	}
	args = append(args, args...)
	if scope.Lock {
		lock = " FOR SHARE"
	}
	return tx.Raw(`(SELECT w.id AS whitelist_id, w.channel_id, w.zalo_user_id AS peer_id,
			TRIM(w.user_id) AS user_id, w.name, '' AS link_account
		FROM zalo_whitelist w
		WHERE w.tenant_id = ?`+own+` AND w.status = 'active' AND TRIM(w.zalo_user_id) <> ''`+lock+`)
		UNION ALL
		(SELECT w.id, l.channel_id, l.sender_id, TRIM(w.user_id), w.name, l.account_external_id
		FROM personal_zalo_identity_links l
		JOIN channels account ON account.id = l.channel_id AND account.tenant_id = l.tenant_id
			AND account.channel_type = 'personal_zalo_import' AND account.external_id = l.account_external_id
		JOIN zalo_whitelist w ON w.id = l.target_id AND w.tenant_id = l.tenant_id
			AND w.status = 'active' AND TRIM(w.zalo_user_id) <> ''
		JOIN channels source ON source.id = w.channel_id AND source.tenant_id = w.tenant_id
			AND (source.id = account.id OR source.channel_type = 'zalo_oa')
		WHERE l.tenant_id = ?`+linked+` AND l.kind = 'staff' AND l.verified_at IS NOT NULL AND l.sender_id <> ''
			AND NOT EXISTS (SELECT 1 FROM zalo_whitelist own
				WHERE own.tenant_id = l.tenant_id AND own.channel_id = l.channel_id
					AND own.zalo_user_id = l.sender_id AND own.status = 'active')`+lock+`)`, args...)
}

// StaffZaloOwners maps the channels whose account is a staff member's own Zalo
// (models.StaffZaloKey) to that member. A channel with the mark that is missing
// here has no owner in the workspace: it is nobody's to write with, and still
// not the company's. The channels are of one tenant.
func StaffZaloOwners(tx *gorm.DB, channels ...models.Channel) (map[string]string, error) {
	named := map[string]string{}
	var users []string
	for _, ch := range channels {
		if ch.ExternalID == "" || !ch.StaffZalo() {
			continue
		}
		// Who writes as whom is decided here, so only the exact keys count, and
		// a list that cannot be read names nobody.
		var metadata map[string]json.RawMessage
		var owners []map[string]any
		_ = json.Unmarshal([]byte(ch.Metadata), &metadata)
		_ = json.Unmarshal(metadata["account_owners"], &owners)
		for _, owner := range owners {
			if userID, _ := owner["user_id"].(string); userID != "" && owner["account_external_id"] == ch.ExternalID {
				named[ch.ID] = userID
				users = append(users, userID)
				break
			}
		}
	}
	if len(named) == 0 {
		return named, nil
	}
	var present []string
	if err := tx.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id IN ?", channels[0].TenantID, users).Pluck("user_id", &present).Error; err != nil {
		return nil, err
	}
	maps.DeleteFunc(named, func(_, userID string) bool { return !slices.Contains(present, userID) })
	return named, nil
}

// OwnZaloChannels are the channels whose account is userID's own Zalo, as
// StaffZaloOwners says, as a query on channels. userID is a member of the
// workspace.
func OwnZaloChannels(tx *gorm.DB, tenantID, userID string) *gorm.DB {
	return tx.Model(&models.Channel{}).
		Where("tenant_id = ? AND channel_type = ? AND external_id <> ''", tenantID, "personal_zalo_import").
		Where("JSON_EXTRACT(metadata, '$."+models.StaffZaloKey+"') = TRUE").
		Where("JSON_CONTAINS(metadata, JSON_OBJECT('account_external_id', external_id, 'user_id', ?), '$.account_owners')", userID)
}

// ZaloAccountOwners maps the channel's own personal Zalo accounts to their
// owners' CQA user IDs (Kênh chat › Chủ tài khoản). An owner who left the
// tenant is omitted. accounts limits the answer to these accounts.
func ZaloAccountOwners(tx *gorm.DB, ch models.Channel, accounts ...string) (map[string]string, error) {
	owners := map[string]string{}
	if strings.TrimSpace(ch.Metadata) == "" {
		return owners, nil
	}
	var meta struct {
		Owners []struct {
			AccountExternalID string `json:"account_external_id"`
			UserID            string `json:"user_id"`
		} `json:"account_owners"`
	}
	if err := json.Unmarshal([]byte(ch.Metadata), &meta); err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, account := range accounts {
		wanted[account] = true
	}
	users := make([]string, 0, len(meta.Owners))
	for _, owner := range meta.Owners {
		if owner.AccountExternalID == "" || owner.UserID == "" || (len(accounts) > 0 && !wanted[owner.AccountExternalID]) {
			continue
		}
		if _, listed := owners[owner.AccountExternalID]; !listed {
			owners[owner.AccountExternalID] = owner.UserID
			users = append(users, owner.UserID)
		}
	}
	if len(users) == 0 {
		return owners, nil
	}
	var current []string
	if err := tx.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id IN ?", ch.TenantID, users).
		Pluck("user_id", &current).Error; err != nil {
		return nil, err
	}
	members := make(map[string]bool, len(current))
	for _, id := range current {
		members[id] = true
	}
	for account, user := range owners {
		if !members[user] {
			delete(owners, account)
		}
	}
	return owners, nil
}
