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
	// OwnZalo adds staff members' own Zalos (models.StaffZaloKey): who writes to
	// the channel. Whom to write to stays the Zalo that the company linked there.
	OwnZalo bool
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
// Zalo IDs differ per account, so staff are recorded on a channel in more than
// one way, and a query on zalo_whitelist.channel_id alone misses the others:
//   - an active whitelist record of the channel itself (link_account = "");
//   - on personal Zalo, a verified identity link to an active whitelist record
//     of an OA or of the same channel; link_account is the account it is bound to;
//   - with OwnZalo, a staff member's own Zalo that the personal Zalo channel has
//     seen (models.PersonalZaloSiblingIdentity) and whose owner is a current
//     member with such a record; link_account as above. StaffZaloSenders also
//     has the ones without.
//
// They count in this order when several name the same peer, and a peer is one
// row. With OwnZalo one person can have several peers.
func ZaloStaffPeers(tx *gorm.DB, scope ZaloStaffScope) *gorm.DB {
	own, linked, lock := "", "", ""
	args := []any{scope.TenantID}
	if scope.ChannelID != "" {
		own, linked = " AND w.channel_id = ?", " AND l.channel_id = ?"
		args = append(args, scope.ChannelID)
	}
	args = slices.Repeat(args, 2)
	if scope.Lock {
		lock = " FOR SHARE"
	}
	// The channel's own record comes first, whoever else names the peer.
	const noOwnRecord = `NOT EXISTS (SELECT 1 FROM zalo_whitelist own
				WHERE own.tenant_id = l.tenant_id AND own.channel_id = l.channel_id
					AND own.zalo_user_id = l.sender_id AND own.status = 'active')`
	peers := `(SELECT w.id AS whitelist_id, w.channel_id, w.zalo_user_id AS peer_id,
			TRIM(w.user_id) AS user_id, w.name, '' AS link_account
		FROM zalo_whitelist w
		WHERE w.tenant_id = ?` + own + ` AND w.status = 'active' AND TRIM(w.zalo_user_id) <> ''` + lock + `)
		UNION ALL
		(SELECT w.id, l.channel_id, l.sender_id, TRIM(w.user_id), w.name, l.account_external_id
		FROM personal_zalo_identity_links l
		JOIN channels account ON account.id = l.channel_id AND account.tenant_id = l.tenant_id
			AND account.channel_type = 'personal_zalo_import' AND account.external_id = l.account_external_id
		JOIN zalo_whitelist w ON w.id = l.target_id AND w.tenant_id = l.tenant_id
			AND w.status = 'active' AND TRIM(w.zalo_user_id) <> ''
		JOIN channels source ON source.id = w.channel_id AND source.tenant_id = w.tenant_id
			AND (source.id = account.id OR source.channel_type = 'zalo_oa')
		WHERE l.tenant_id = ?` + linked + ` AND l.kind = 'staff' AND l.verified_at IS NOT NULL AND l.sender_id <> ''
			AND ` + noOwnRecord + lock + `)`
	if scope.OwnZalo {
		args = append(args, args[:len(args)/2]...)
		peers += `
		UNION ALL
		(SELECT w.id, l.channel_id, l.sender_id, TRIM(w.user_id), w.name, l.account_external_id
		FROM personal_zalo_identity_links l
		JOIN channels account ON account.id = l.channel_id AND account.tenant_id = l.tenant_id
			AND account.channel_type = 'personal_zalo_import' AND account.external_id = l.account_external_id
		JOIN channels theirs ON ` + siblingStaffZalo("theirs", "l") + `
		JOIN user_tenants member ON member.tenant_id = l.tenant_id AND JSON_CONTAINS(theirs.metadata,
			JSON_OBJECT('account_external_id', theirs.external_id, 'user_id', member.user_id), '$.account_owners')
		JOIN zalo_whitelist w ON w.id = (SELECT record.id FROM zalo_whitelist record
			JOIN channels source ON source.id = record.channel_id AND source.tenant_id = record.tenant_id
				AND (source.id = l.channel_id OR source.channel_type = 'zalo_oa')
			WHERE record.tenant_id = l.tenant_id AND record.status = 'active' AND TRIM(record.zalo_user_id) <> ''
				AND TRIM(record.user_id) = member.user_id
			ORDER BY record.channel_id = l.channel_id DESC, record.id LIMIT 1)
		WHERE l.tenant_id = ?` + linked + ` AND l.sender_id <> ''
			AND ` + noOwnRecord + `
			AND NOT EXISTS (SELECT 1 FROM personal_zalo_identity_links named
				JOIN zalo_whitelist record ON record.id = named.target_id AND record.tenant_id = named.tenant_id
					AND record.status = 'active' AND TRIM(record.zalo_user_id) <> ''
				JOIN channels source ON source.id = record.channel_id AND source.tenant_id = record.tenant_id
					AND (source.id = l.channel_id OR source.channel_type = 'zalo_oa')
				WHERE named.tenant_id = l.tenant_id AND named.channel_id = l.channel_id AND named.account_external_id = l.account_external_id
					AND named.sender_id = l.sender_id AND named.kind = 'staff' AND named.verified_at IS NOT NULL)` + lock + `)`
	}
	return tx.Raw(peers, args...)
}

// siblingStaffZalo is the SQL condition that the channel is a staff member's own
// Zalo, seen by another account through the sibling link. The link has to be of
// the Zalo that the channel has now.
func siblingStaffZalo(channel, link string) string {
	return strings.NewReplacer("{c}", channel, "{l}", link).Replace(`{c}.id = {l}.target_id AND {c}.tenant_id = {l}.tenant_id
			AND {l}.kind = '` + models.PersonalZaloSiblingIdentity + `' AND {c}.channel_type = 'personal_zalo_import'
			AND {c}.external_id = {l}.target_account_id AND {c}.external_id <> ''
			AND JSON_EXTRACT({c}.metadata, '$.` + models.StaffZaloKey + `') = TRUE`)
}

// StaffZaloSenders maps the people who write to ch from a staff member's own
// Zalo (models.StaffZaloKey), by their Zalo ID there, to that member's CQA user;
// "" when the Zalo has no owner in the workspace now. With or without one, such
// a sender is never a customer. senderIDs limits the answer to these people.
func StaffZaloSenders(tx *gorm.DB, ch models.Channel, senderIDs ...string) (map[string]string, error) {
	senders := map[string]string{}
	if ch.ChannelType == "zalo_oa" || ch.ExternalID == "" {
		return senders, nil // Only personal Zalo tells its accounts apart.
	}
	query := tx.Table("channels").Select("channels.id, channels.tenant_id, channels.external_id, channels.metadata, seen.sender_id").
		Joins("JOIN personal_zalo_identity_links AS seen ON "+siblingStaffZalo("channels", "seen")).
		Where("seen.tenant_id = ? AND seen.channel_id = ? AND seen.account_external_id = ? AND seen.sender_id <> ''",
			ch.TenantID, ch.ID, ch.ExternalID)
	if len(senderIDs) > 0 {
		query = query.Where("seen.sender_id IN ?", senderIDs)
	}
	var seen []struct{ ID, TenantID, ExternalID, Metadata, SenderID string }
	if err := query.Find(&seen).Error; err != nil || len(seen) == 0 {
		return senders, err
	}
	zalos := make([]models.Channel, len(seen))
	for i, row := range seen {
		zalos[i] = models.Channel{ID: row.ID, TenantID: row.TenantID, ExternalID: row.ExternalID, Metadata: row.Metadata}
	}
	owners, err := StaffZaloOwners(tx, zalos...)
	if err != nil {
		return nil, err
	}
	for _, row := range seen {
		senders[row.SenderID] = owners[row.ID]
	}
	return senders, nil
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
