package engine

import (
	"cmp"
	"context"
	"log"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ZaloSender is who wrote to a bot on Zalo, as the notices to staff name them.
type ZaloSender struct {
	// Staff: a staff member of the channel. Otherwise a customer, or somebody
	// the company does not know while Name is empty.
	Staff bool
	Name  string
	// CustomerCode is the mã KH the bot serves a customer under.
	CustomerCode string
	// GroupName is what CRM calls the group they wrote in.
	GroupName string
}

// ResolveZaloSender names a sender by the records that decide how the bot
// serves them, on every surface: staff by ZaloStaffID; whoever else writes in a
// customer's group as that customer (ResolveZaloGroupAccess); in a 1:1 chat the
// approved customer of the OA, or the one a verified link names on personal
// Zalo. Every notice asks here when it is sent, so none depends on what the turn
// that raised it passed on.
func ResolveZaloSender(ctx context.Context, ch models.Channel, senderID, zaloGroupID string) (ZaloSender, error) {
	var out ZaloSender
	senderID, zaloGroupID = strings.TrimSpace(senderID), strings.TrimSpace(zaloGroupID)
	if db.DB == nil || senderID == "" || ch.ID == "" || ch.TenantID == "" ||
		(ch.ChannelType != "zalo_oa" && ch.ChannelType != "personal_zalo_import") {
		return out, nil
	}
	tx := db.DB.WithContext(ctx)
	if zaloGroupID != "" {
		var names []string
		if err := tx.Model(&models.CRMGroup{}).Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ?", ch.TenantID, ch.ID, zaloGroupID).
			Limit(1).Pluck("name", &names).Error; err != nil {
			return out, err
		}
		if len(names) == 1 {
			out.GroupName = strings.TrimSpace(names[0])
		}
	}
	staff, err := zaloGroupStaff(tx, ch, senderID)
	if err != nil {
		return out, err
	}
	if staff != "" {
		out.Staff = true
		out.Name, err = zaloStaffName(tx, ch.TenantID, staff)
		return out, err
	}
	if zaloGroupID != "" {
		access, err := ResolveZaloGroupAccess(ctx, ch, zaloGroupID, senderID)
		if err == nil && access.Allowed && len(access.CustomerCodes) > 0 {
			out.Name, out.CustomerCode = out.GroupName, access.CustomerCodes[0]
		}
		return out, err
	}
	query := tx.Model(&models.ZaloCustomer{}).Where("tenant_id = ? AND status = ?", ch.TenantID, "approved")
	if ch.ChannelType == "zalo_oa" {
		query = query.Where("zalo_user_id = ?", senderID)
	} else {
		query = query.Where("id IN (?)", tx.Model(&models.PersonalZaloIdentityLink{}).Select("target_id").
			Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND kind = ? AND sender_id = ? AND verified_at IS NOT NULL",
				ch.TenantID, ch.ID, ch.ExternalID, "customer", senderID))
	}
	var customers []models.ZaloCustomer
	if err := query.Select("name", "customer_code").Order("id").Limit(1).Find(&customers).Error; err != nil || len(customers) == 0 {
		return out, err
	}
	out.Name, out.CustomerCode = strings.TrimSpace(customers[0].Name), strings.TrimSpace(customers[0].CustomerCode)
	return out, nil
}

// zaloStaffName is the name of a staff key (see ZaloStaffID).
func zaloStaffName(tx *gorm.DB, tenantID, staff string) (string, error) {
	query := tx.Model(&models.ZaloWhitelist{}).Where("id = ? AND tenant_id = ?", staff, tenantID)
	if userID, owner := strings.CutPrefix(staff, ZaloOwnerStaffPrefix); owner {
		query = tx.Model(&models.User{}).Where("id = ?", userID)
	}
	var names []string
	if err := query.Limit(1).Pluck("name", &names).Error; err != nil || len(names) == 0 {
		return "", err
	}
	return strings.TrimSpace(names[0]), nil
}

// senderNoun is what a notice to staff calls who wrote.
func senderNoun(staff bool) string {
	if staff {
		return "Nhân viên"
	}
	return "Khách"
}

// senderLine is the line of a notice to staff that says who it is about.
func senderLine(staff bool, name string) string {
	name = strings.TrimSpace(name)
	switch {
	case staff && name == "":
		name = "(chưa có tên trong danh sách nhân viên)"
	case name == "":
		name = "(chưa xác minh)"
	}
	return senderNoun(staff) + ": " + name + "\n"
}

// identified is the alert with its writer named by ResolveZaloSender. When that
// cannot be read, they stay as the turn that raised the alert knew them.
func (a HandoverAlert) identified(ctx context.Context) HandoverAlert {
	sender, err := ResolveZaloSender(ctx, a.Channel, a.ZaloUserID, a.ZaloGroupID)
	if err != nil {
		log.Printf("[handover-alert] channel %s: name the sender: %v", a.Channel.ID, err)
	}
	if sender.Staff || sender.Name != "" {
		a.Staff, a.CustomerName, a.CustomerCode = sender.Staff, cmp.Or(sender.Name, a.CustomerName), sender.CustomerCode
	}
	if sender.GroupName != "" {
		a.ChatGroup = sender.GroupName
	}
	return a
}

// identified does so for a session of a 1:1 chat; a group's session already
// carries the group.
func (a SessionIssueAlert) identified(ctx context.Context) SessionIssueAlert {
	if a.SubjectType == "group" {
		return a
	}
	sender, err := ResolveZaloSender(ctx, a.Channel, a.ZaloUserID, "")
	if err != nil {
		log.Printf("[issue-alert] channel %s: name the sender: %v", a.Channel.ID, err)
	}
	if sender.Staff || (sender.Name != "" && strings.TrimSpace(a.CustomerName) == "") {
		a.Staff, a.CustomerName, a.CustomerCode = sender.Staff, cmp.Or(sender.Name, a.CustomerName), sender.CustomerCode
	}
	return a
}

// identified names who reported a case that has no customer. A case with one is
// about them, whoever reported it; the reporter's own name is no customer's
// (complaintReport puts it there in a 1:1 chat).
func (a CaseAlert) identified(ctx context.Context) CaseAlert {
	name, reporter := strings.TrimSpace(a.CustomerName), strings.TrimSpace(a.ReporterName)
	if name != "" && (name != reporter || strings.TrimSpace(a.CustomerCode) != "") {
		return a
	}
	sender, err := ResolveZaloSender(ctx, a.Channel, a.ZaloUserID, a.SourceGroupID)
	if err != nil {
		log.Printf("[case-alert] channel %s: name the sender: %v", a.Channel.ID, err)
	}
	if sender.Staff || (sender.Name != "" && reporter == "") {
		a.Staff, a.CustomerName, a.ReporterName = sender.Staff, "", cmp.Or(sender.Name, reporter)
	}
	return a
}
