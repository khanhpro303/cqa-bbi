package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// ZaloGroupAccess is the maximum authority of one inbound group message.
// Channel switches, thread approval and per-tool permissions still apply.
// The zero value never authorizes a turn.
//
// An allowed sender has one of two roles: Staff, or (not Staff, in a
// customer group) the group's customer, served under CustomerCodes.
type ZaloGroupAccess struct {
	CustomerCodes            []string
	Allowed, Internal, Staff bool
	CRMGroupID               string
	GroupUpdatedMillis       int64
	// StaffID is the staff key the policy matched (see ZaloStaffID), so a
	// surface names staff from it instead of looking staff up again. Which
	// record matched is not part of a turn's access Fingerprint; Staff is.
	StaffID string `json:"-"`
}

// ResolveZaloGroupAccess is the one sender policy for group chats on every
// surface (Zalo OA, personal Zalo Chatbot and Internbot). A CRM group with a
// mã KH is that customer's care room: whoever is not staff writes as the
// group's customer and is served under the group's codes, never their own
// (user rules: Internbot = Chatbot, every channel is only a surface). A group
// code identifies the conversation; the sender only decides staff or not.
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
	staff, err := zaloGroupStaff(tx, ch, senderID)
	if err != nil {
		return deny, err
	}
	access := ZaloGroupAccess{CRMGroupID: group.ID, CustomerCodes: codes, Internal: group.BotInternal, Staff: staff != "", StaffID: staff}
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
	if access.Staff {
		// Staff use the bot here only when assigned to the group in CRM, or
		// on personal Zalo when synced as a member of this group chat.
		var count int64
		if err := tx.Model(&models.CRMGroupEmployee{}).Where("group_id = ? AND zalo_whitelist_id = ?", group.ID, staff).Count(&count).Error; err != nil {
			return deny, err
		}
		if count == 0 && ch.ChannelType == "personal_zalo_import" {
			if err := tx.Model(&models.CRMGroupZaloMember{}).Where("group_id = ? AND zalo_group_id = ? AND channel_id = ? AND account_external_id = ? AND sender_id = ?", group.ID, groupID, ch.ID, ch.ExternalID, senderID).Count(&count).Error; err != nil {
				return deny, err
			}
		}
		if count != 1 {
			return deny, nil
		}
	} else if ours, err := isSiblingZalo(tx, ch, senderID); err != nil || ours {
		// Our other bot in the same group: answering it, or taking what it
		// writes as the customer's order, would have two bots talk to each other.
		// Or a colleague's own Zalo that has no owner in the workspace now: we
		// do not know whom to serve, only that it is no customer.
		return deny, err
	}
	access.Allowed = true
	return access, nil
}

// ZaloOwnerStaffPrefix marks a staff key that is a personal Zalo account's
// owner (a CQA user id) rather than a whitelist record.
const ZaloOwnerStaffPrefix = "owner:"

// ZaloStaffID returns the staff key of a staff sender on this channel, or "":
// the one staff definition for every surface. The key is the active whitelist
// record, or ZaloOwnerStaffPrefix + user id for the owner of one of a personal
// channel's accounts, or of the staff member's own Zalo that writes, when they
// have no such record. Whether staff may use the bot in a particular group is
// ResolveZaloGroupAccess's question.
func ZaloStaffID(ctx context.Context, ch models.Channel, senderID string) (string, error) {
	if db.DB == nil {
		return "", errors.New("Zalo staff database unavailable")
	}
	return zaloGroupStaff(db.DB.WithContext(ctx), ch, senderID)
}

// ZaloStaffIDTx is ZaloStaffID inside the caller's transaction.
func ZaloStaffIDTx(tx *gorm.DB, ch models.Channel, senderID string) (string, error) {
	return zaloGroupStaff(tx, ch, senderID)
}

// zaloGroupStaff returns the staff key of a staff sender (see ZaloStaffID), or "".
// The OA and personal account use different sender namespaces. A personal
// account can only reuse an OA identity through a verified, account-bound link
// (db.ZaloStaffPeers).
func zaloGroupStaff(tx *gorm.DB, ch models.Channel, senderID string) (string, error) {
	var staff []string
	var q *gorm.DB
	if ch.ChannelType == "zalo_oa" {
		q = tx.Model(&models.ZaloWhitelist{}).Select("id").
			Where("tenant_id = ? AND zalo_user_id = ? AND status = ?", ch.TenantID, senderID, "active").
			Where("(channel_id = ? OR channel_id = '' OR channel_id IS NULL)", ch.ID)
	} else {
		if ch.ExternalID == "" {
			return "", errors.New("missing personal Zalo account")
		}
		q = tx.Table("(?) AS peer", db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: ch.TenantID, ChannelID: ch.ID, OwnZalo: true})).
			Select("peer.whitelist_id").Where("peer.peer_id = ? AND peer.link_account IN ?", senderID, []string{"", ch.ExternalID})
	}
	if err := q.Limit(2).Find(&staff).Error; err != nil {
		return "", err
	}
	if len(staff) > 1 {
		return "", errors.New("ambiguous Zalo staff identity")
	}
	if len(staff) == 1 {
		return staff[0], nil
	}
	if ch.ChannelType == "zalo_oa" {
		return "", nil
	}
	return zaloAccountOwner(tx, ch, senderID)
}

// isSiblingZalo tells whether a sender is another account of the workspace that
// writes for us: a bot, or a staff member's own Zalo. A sender who is staff may
// write from either, so callers ask for staff first.
func isSiblingZalo(tx *gorm.DB, ch models.Channel, senderID string) (bool, error) {
	var bots int64
	if err := db.SiblingZaloBots(tx, ch, senderID).Count(&bots).Error; err != nil || bots > 0 {
		return bots > 0, err
	}
	theirs, err := db.StaffZaloSenders(tx, ch, senderID)
	return len(theirs) > 0, err
}

// IsCompanyZaloSender tells whether a group sender writes for us rather than
// as the customer: staff, or another account of the workspace (a bot, typed by
// hand or sent by the bot, or a colleague's own Zalo). It labels who said what
// in a group's history.
func IsCompanyZaloSender(ctx context.Context, ch models.Channel, senderID string) (bool, error) {
	staff, err := ZaloStaffID(ctx, ch, senderID)
	if err != nil || staff != "" {
		return staff != "", err
	}
	return isSiblingZalo(db.DB.WithContext(ctx), ch, senderID)
}

// zaloAccountOwner returns "owner:<user id>" when the sender is one of the
// channel's own personal Zalo accounts, or a staff member's own Zalo, and its
// owner is still a CQA member of the tenant (Kênh chat › Chủ tài khoản): staff
// writing from that account.
func zaloAccountOwner(tx *gorm.DB, ch models.Channel, senderID string) (string, error) {
	owners, err := db.ZaloAccountOwners(tx, ch, senderID)
	if err != nil {
		return "", err
	}
	if owners[senderID] != "" {
		return ZaloOwnerStaffPrefix + owners[senderID], nil
	}
	theirs, err := db.StaffZaloSenders(tx, ch, senderID)
	if err != nil || theirs[senderID] == "" {
		return "", err // A former member's account grants nothing.
	}
	// Nor does that of someone whose staff records were all turned off: who is
	// on the list is told by db.ZaloStaffPeers before this. The account speaks
	// for those who never had a record.
	var statuses []string
	if err := tx.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND user_id = ?", ch.TenantID, theirs[senderID]).
		Distinct().Pluck("status", &statuses).Error; err != nil {
		return "", err
	}
	if len(statuses) > 0 && !slices.Contains(statuses, "active") {
		return "", nil
	}
	return ZaloOwnerStaffPrefix + theirs[senderID], nil
}

// CurrentZaloGroupChannel reloads mutable switches before a group write or
// reply. It never follows a personal Zalo account that has been replaced.
// serving is false once the channel no longer serves the group; err is a
// database error, which a caller that can retry must not read as "no".
func CurrentZaloGroupChannel(ctx context.Context, ch models.Channel, groupID string) (latest models.Channel, serving bool, err error) {
	tx := db.DB.WithContext(ctx)
	err = tx.Where("id = ? AND tenant_id = ? AND channel_type = ? AND external_id = ? AND is_active = ?", ch.ID, ch.TenantID, ch.ChannelType, ch.ExternalID, true).Take(&latest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return latest, false, nil
	}
	if err != nil {
		return latest, false, err
	}
	if on, err := agentswitch.Enabled(tx, ch.TenantID); err != nil || !on {
		return latest, false, err
	}
	if ch.ChannelType == "zalo_oa" {
		return latest, latest.AutoReplyEnabled, nil
	}
	var approved int64
	if err := tx.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ? AND status = ? AND present = ?", ch.ID, ch.ExternalID, "group", groupID, "approved", true).Count(&approved).Error; err != nil || approved != 1 {
		return latest, false, err
	}
	var meta struct {
		Reply bool   `json:"personal_zalo_group_reply_enabled"`
		Scope string `json:"sync_scope"`
		Mode  string `json:"chatbot_mode"`
	}
	return latest, latest.PersonalZaloAutoReplyEnabled && json.Unmarshal([]byte(latest.Metadata), &meta) == nil && meta.Reply && meta.Scope != "direct" && meta.Mode != "internbot", nil
}

// StillMatches prevents delivering the result of a turn to a reclassified
// group, or after the sender's role or set of shops has changed. A database
// error is returned as such, never as "no": the caller retries the turn
// instead of dropping its answer or its work.
func (a ZaloGroupAccess) StillMatches(ctx context.Context, ch models.Channel, groupID, senderID string) (bool, error) {
	current, err := ResolveZaloGroupAccess(ctx, ch, groupID, senderID)
	if err != nil {
		return false, err
	}
	return a.Matches(current), nil
}

// ZaloGroupCustomerNow reports whether, right now, the channel still serves
// the Zalo group and the shared policy admits the sender as the customer of
// that group under exactly these codes: allowed, not staff, a customer group,
// resolved to the same CRM record (crmGroupID) the caller's ERP permissions
// come from. Every surface asks it right before acting on a group customer's
// word outside the chat, e.g. before a payment report reads or writes Cloudify.
// A database error is returned as such, never as "no".
func ZaloGroupCustomerNow(ctx context.Context, tenantID, channelID, groupID, crmGroupID, senderID string, codes []string) (bool, error) {
	if groupID == "" || crmGroupID == "" || senderID == "" || len(codes) == 0 {
		return false, nil
	}
	if db.DB == nil {
		return false, errors.New("database unavailable")
	}
	var ch models.Channel
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", channelID, tenantID).Take(&ch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	latest, ok, err := CurrentZaloGroupChannel(ctx, ch, groupID)
	if err != nil || !ok {
		return false, err
	}
	access, err := ResolveZaloGroupAccess(ctx, latest, groupID, senderID)
	if err != nil || !access.Allowed || access.Staff || access.Internal || access.CRMGroupID != crmGroupID {
		return false, err
	}
	want, got := slices.Clone(codes), slices.Clone(access.CustomerCodes)
	slices.Sort(want)
	slices.Sort(got)
	return slices.Equal(want, got), nil
}

// Matches: both accesses admit the sender and have the same fingerprint
// (group, role, codes, group edit time).
func (a ZaloGroupAccess) Matches(current ZaloGroupAccess) bool {
	return a.Allowed && current.Allowed && a.Fingerprint() == current.Fingerprint()
}

// Fingerprint identifies an access wherever one is signed or keyed (a
// delivery token, a chat history scope) and is what Matches compares: every
// field except StaffID, which only names the staff record that matched. It
// is versioned, so changing what an access is made of changes every
// fingerprint on purpose, never by adding an unrelated field.
func (a ZaloGroupAccess) Fingerprint() string {
	codes := a.CustomerCodes
	if len(codes) == 0 {
		codes = nil
	}
	data, _ := json.Marshal(struct {
		Version            int      `json:"v"`
		CustomerCodes      []string `json:"codes"`
		Allowed            bool     `json:"allowed"`
		Internal           bool     `json:"internal"`
		Staff              bool     `json:"staff"`
		CRMGroupID         string   `json:"crm_group"`
		GroupUpdatedMillis int64    `json:"group_updated"`
	}{1, codes, a.Allowed, a.Internal, a.Staff, a.CRMGroupID, a.GroupUpdatedMillis})
	sum := sha256.Sum256(data)
	return "v1:" + hex.EncodeToString(sum[:])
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
// group or brand that the group no longer grants. A database error is
// returned as such.
func CurrentZaloGroupERPGrant(ctx context.Context, p *GroupPermissionContext, crmGroupID string) (bool, error) {
	current, err := ResolveCRMGroupERPPermissions(ctx, p.TenantID, crmGroupID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	LimitZaloGroupResources(&current)
	if len(current.Groups) != 1 || current.Groups[0].GroupID != crmGroupID {
		return false, nil
	}
	for _, signedGroup := range p.Groups {
		if signedGroup.GroupID != crmGroupID {
			return false, nil
		}
		for _, signed := range signedGroup.Resources {
			if !signed.IsEnabled {
				continue
			}
			index := slices.IndexFunc(current.Groups[0].Resources, func(live ResourcePermission) bool {
				return live.Resource == signed.Resource && live.IsEnabled
			})
			if index < 0 || !sameZaloGroupResource(signed, current.Groups[0].Resources[index]) {
				return false, nil
			}
		}
	}
	return true, nil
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
