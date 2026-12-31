package engine

import (
	"context"
	"errors"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ZaloStaff is a staff sender as one Zalo channel knows them. A 1:1 turn
// resolves it once, where the sender is recognised, and everything after reads
// that answer: the tier, the tools, who the AI is told is writing, and what is
// recorded. What writes in someone's name still asks again as it does so.
type ZaloStaff struct {
	// Record is their active staff record (no ID: not staff on this channel).
	Record models.ZaloWhitelist
	// UserID is the CQA account their record is linked to: "" unless the
	// channel links them to exactly one current member of the workspace.
	UserID string
	// Ours: they write from a staff member's own Zalo (models.StaffZaloKey) that
	// belongs to nobody on the staff list now. They are not served, and are
	// never taken for a customer.
	Ours bool
}

// Known reports whether the sender is staff on the channel.
func (s ZaloStaff) Known() bool { return s.Record.ID != "" }

// ResolveZaloStaff recognises the sender of a 1:1 chat from the staff records of
// the channel they write to, on the OA and on personal Zalo alike; the group
// policy (ZaloStaffID) reads the same ones. The channel's own records win: on an
// OA over the older ones that name no channel, on personal Zalo over a link and
// over the owner of the Zalo that writes (db.ZaloStaffPeers).
//
// An error means that the records could not be read, never that the sender is a
// customer: the caller tries the turn again.
func ResolveZaloStaff(ctx context.Context, ch models.Channel, senderID string) (ZaloStaff, error) {
	if db.DB == nil {
		return ZaloStaff{}, errors.New("Zalo staff database unavailable")
	}
	if strings.TrimSpace(senderID) == "" {
		return ZaloStaff{}, nil
	}
	tx := db.DB.WithContext(ctx)
	query := tx.Where("tenant_id = ? AND status = ?", ch.TenantID, "active")
	if ch.ChannelType == "zalo_oa" {
		query = query.Where("zalo_user_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL)", senderID, ch.ID)
	} else {
		var ids []string
		err := tx.Table("(?) AS peer", db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: ch.TenantID, ChannelID: ch.ID, OwnZalo: true})).
			Where("peer.peer_id = ? AND peer.link_account IN ?", senderID, []string{"", ch.ExternalID}).
			Pluck("peer.whitelist_id", &ids).Error
		if err != nil {
			return ZaloStaff{}, err
		}
		if len(ids) == 0 {
			theirs, err := db.StaffZaloSenders(tx, ch, senderID)
			return ZaloStaff{Ours: len(theirs) > 0}, err
		}
		query = query.Where("id IN ?", ids)
	}
	var records []models.ZaloWhitelist
	if err := query.Order("id").Find(&records).Error; err != nil {
		return ZaloStaff{}, err
	}
	own := func(r models.ZaloWhitelist) bool { return r.ChannelID == ch.ID }
	if slices.ContainsFunc(records, own) {
		records = slices.DeleteFunc(records, func(r models.ZaloWhitelist) bool { return !own(r) })
	}
	if len(records) == 0 {
		return ZaloStaff{}, nil
	}
	userID, err := zaloStaffMember(tx, ch.TenantID, records)
	return ZaloStaff{Record: records[0], UserID: userID}, err
}

// zaloStaffMember is the one current member that a sender's records are linked
// to, or "". A record that names no channel proves nobody's account.
func zaloStaffMember(tx *gorm.DB, tenantID string, records []models.ZaloWhitelist) (string, error) {
	userID := ""
	for _, record := range records {
		id := strings.TrimSpace(record.UserID)
		if id == "" || strings.TrimSpace(record.ChannelID) == "" {
			continue
		}
		if userID != "" && userID != id {
			return "", nil
		}
		userID = id
	}
	if userID == "" {
		return "", nil
	}
	var members int64
	err := tx.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", tenantID, userID).Count(&members).Error
	if err != nil || members == 0 {
		return "", err
	}
	return userID, nil
}

// StaffSenderIntentRule adds to rule, what the 1:1 classifier is told besides
// its own prompt, that the sender is staff in their own chat with the bot.
func StaffSenderIntentRule(tenantID, rule string) string {
	return strings.TrimSpace(TaskPromptText(tenantID, PromptStaffSenderIntent) + "\n\n" + rule)
}
