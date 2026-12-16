package crmowners

import (
	"errors"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestGuestOwnerStaysScopedToItsGroupAndAccountMySQL(t *testing.T) {
	database := ownersDatabase(t)
	if err := database.AutoMigrate(
		&models.Channel{}, &models.CRMGroupZaloMember{}, &models.ZaloWhitelist{},
		&models.PersonalZaloIdentityLink{}, &models.CRMGroupCustomer{},
	); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	channels := []models.Channel{
		{ID: "personal-1", TenantID: "t1", ChannelType: "personal_zalo_import", Name: "Máy 1", ExternalID: "9001", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: `{}`},
		{ID: "personal-2", TenantID: "t1", ChannelType: "personal_zalo_import", Name: "Máy 2", ExternalID: "9002", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: `{}`},
		{ID: "personal-3", TenantID: "t2", ChannelType: "personal_zalo_import", Name: "Tenant khác", ExternalID: "9003", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: `{}`},
	}
	for i := range channels {
		channels[i].CreatedAt, channels[i].UpdatedAt = now, now
		if err := database.Create(&channels[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	groups := []models.CRMGroup{
		{ID: "guest-group", TenantID: "t1", Name: "Nhóm khách", ChannelID: "personal-1", ZaloGroupID: "7001", CreatedAt: now, UpdatedAt: now},
		{ID: "other-group", TenantID: "t1", Name: "Nhóm khác", ChannelID: "personal-2", ZaloGroupID: "7002", CreatedAt: now, UpdatedAt: now},
		{ID: "other-tenant-group", TenantID: "t2", Name: "Tenant khác", ChannelID: "personal-3", ZaloGroupID: "7003", CreatedAt: now, UpdatedAt: now},
	}
	for i := range groups {
		groups[i].ManagementRosterAt = &now
		if err := database.Create(&groups[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	approved := models.ZaloCustomer{ID: "approved", TenantID: "t1", Name: "Khách đã duyệt", Status: Approved, CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&approved).Error; err != nil {
		t.Fatal(err)
	}
	verifiedAt, approvedSender := now, "333"
	if err := database.Create(&models.PersonalZaloIdentityLink{
		ID: "approved-link", TenantID: "t1", ChannelID: "personal-1", AccountExternalID: "9001",
		Kind: "customer", TargetID: approved.ID, SenderID: &approvedSender, VerifiedAt: &verifiedAt,
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	staff := models.ZaloWhitelist{ID: "staff", TenantID: "t1", ChannelID: "personal-1", UserID: "staff-user", ZaloUserID: "222", Name: "Nhân viên", Status: "active", CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&staff).Error; err != nil {
		t.Fatal(err)
	}
	for _, member := range []models.CRMGroupZaloMember{
		{GroupID: "guest-group", ChannelID: "personal-1", AccountExternalID: "9001", ZaloGroupID: "7001", SenderID: "111", Name: "Chủ chưa xác thực"},
		{GroupID: "guest-group", ChannelID: "personal-1", AccountExternalID: "9001", ZaloGroupID: "7001", SenderID: "222", Name: "Nhân viên"},
		{GroupID: "guest-group", ChannelID: "personal-1", AccountExternalID: "9001", ZaloGroupID: "7001", SenderID: "333", Name: "Khách đã duyệt"},
		{GroupID: "other-group", ChannelID: "personal-2", AccountExternalID: "9002", ZaloGroupID: "7002", SenderID: "111", Name: "Cùng UID ở máy khác"},
		{GroupID: "other-tenant-group", ChannelID: "personal-3", AccountExternalID: "9003", ZaloGroupID: "7003", SenderID: "111", Name: "Cùng UID ở tenant khác"},
	} {
		if err := database.Create(&member).Error; err != nil {
			t.Fatal(err)
		}
	}

	roster, err := db.CRMGroupOwnerRoster(database, "t1", "guest-group")
	if err != nil {
		t.Fatal(err)
	}
	if len(roster) != 2 {
		t.Fatalf("owner roster = %#v", roster)
	}
	bySender := make(map[string]db.CRMGroupOwnerRosterMember, len(roster))
	for _, member := range roster {
		bySender[member.Guest.SenderID] = member
	}
	if bySender["111"].Approved || !bySender["333"].Approved {
		t.Fatalf("owner roster = %#v", roster)
	}
	guest := bySender["111"].Guest
	guestID := GuestID(guest)
	if err := SetRecipients(t.Context(), database, "t1", "guest-group", nil, []string{guestID}, "operator"); err != nil {
		t.Fatal(err)
	}
	owners, err := ByGroup(t.Context(), database, "t1", []string{"guest-group"})
	if err != nil || len(owners["guest-group"]) != 1 {
		t.Fatalf("owners = %#v, err = %v", owners, err)
	}
	owner := owners["guest-group"][0]
	if owner.CustomerID != guestID || owner.Guest != guest || owner.CustomerCode != "" || owner.ZaloUserID != "" {
		t.Fatalf("guest owner = %#v", owner)
	}
	var customerCount int64
	if err := database.Model(&models.ZaloCustomer{}).Where("id = ?", guestID).Count(&customerCount).Error; err != nil || customerCount != 0 {
		t.Fatalf("guest became a CRM customer: count=%d err=%v", customerCount, err)
	}
	if !ChatHidesPrices(t.Context(), database, "t1", "personal-1", "7001") {
		t.Fatal("guest-owned group did not hide prices")
	}
	private, err := PrivateOnlyGuest(t.Context(), database, channels[0], "111")
	if err != nil || !private {
		t.Fatalf("private-only guest = %v, %v", private, err)
	}
	if private, err = PrivateOnlyGuest(t.Context(), database, channels[1], "111"); err != nil || private {
		t.Fatalf("same UID on another account inherited private-only access: %v, %v", private, err)
	}
	otherRoster, err := db.CRMGroupOwnerRoster(database, "t1", "other-group")
	if err != nil || len(otherRoster) != 1 {
		t.Fatalf("other roster = %#v, err = %v", otherRoster, err)
	}
	if err := SetRecipients(t.Context(), database, "t1", "guest-group", nil, []string{GuestID(otherRoster[0].Guest)}, "operator"); !errors.Is(err, ErrGuestUnavailable) {
		t.Fatalf("guest from another group/account accepted: %v", err)
	}
	otherTenantRoster, err := db.CRMGroupOwnerRoster(database, "t2", "other-tenant-group")
	if err != nil || len(otherTenantRoster) != 1 {
		t.Fatalf("other tenant roster = %#v, err = %v", otherTenantRoster, err)
	}
	if err := SetRecipients(t.Context(), database, "t1", "guest-group", nil, []string{GuestID(otherTenantRoster[0].Guest)}, "operator"); !errors.Is(err, ErrGuestUnavailable) {
		t.Fatalf("guest from another tenant accepted: %v", err)
	}
	if err := database.Model(&groups[0]).Update("management_roster_at", now.Add(-2*db.CRMGroupOwnerRosterMaxAge)).Error; err != nil {
		t.Fatal(err)
	}
	if err := SetRecipients(t.Context(), database, "t1", "guest-group", nil, []string{guestID}, "operator"); !errors.Is(err, ErrGuestUnavailable) {
		t.Fatalf("stale roster authorized a guest: %v", err)
	}
}
