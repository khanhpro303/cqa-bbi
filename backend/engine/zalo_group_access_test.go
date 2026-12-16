package engine

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestZaloGroupAccessMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	real := db.DB
	tx := real.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	db.DB = tx
	defer func() { tx.Rollback(); db.DB = real }()
	create := func(row any) {
		t.Helper()
		if err := tx.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"})
	for _, kind := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(kind, func(t *testing.T) {
			ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: kind, ExternalID: pkg.NewUUID(), IsActive: true, Name: "Group test", Metadata: "{}", CredentialsEncrypted: []byte("test")}
			create(&ch)
			group := models.CRMGroup{TenantID: tenant, ID: pkg.NewUUID(), ChannelID: ch.ID, Name: "Group", ZaloGroupID: pkg.NewUUID()}
			check := func(sender string, allowed, internal, staff, guest bool) {
				t.Helper()
				a, err := ResolveZaloGroupAccess(t.Context(), ch, group.ZaloGroupID, sender)
				if err != nil || a.Allowed != allowed || (allowed && (a.CRMGroupID != group.ID || a.Internal != internal || a.Staff != staff || a.Guest != guest)) {
					t.Fatalf("sender %q got %+v, error %v, want allowed=%v internal=%v staff=%v guest=%v", sender, a, err, allowed, internal, staff, guest)
				}
			}
			update := func(k string, v any) {
				t.Helper()
				if err := tx.Model(&group).Update(k, v).Error; err != nil {
					t.Fatal(err)
				}
			}
			staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, ZaloUserID: pkg.NewUUID(), Status: "active"}
			customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: pkg.NewUUID(), Status: "approved", Name: "Customer", CustomerCode: "S001"}
			create(&staff)
			create(&customer)
			check(staff.ZaloUserID, false, false, false, false)
			create(&group)
			check("unknown", false, false, false, false)
			check(staff.ZaloUserID, false, false, false, false)
			update("bot_internal", true)
			check("unknown", false, false, false, false)
			check(customer.ZaloUserID, false, false, false, false)
			check(staff.ZaloUserID, true, true, true, false)
			// An internal label cannot override conflicting legacy CRM links.
			linked := models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID}
			create(&linked)
			check(staff.ZaloUserID, false, false, false, false)
			if err := tx.Where("group_id = ? AND zalo_customer_id = ?", group.ID, customer.ID).Delete(&linked).Error; err != nil {
				t.Fatal(err)
			}
			code := models.CRMGroupCustomerCode{TenantID: tenant, GroupID: group.ID, ID: pkg.NewUUID(), CustomerCode: "S001", IsPrimary: true}
			create(&code)
			check(staff.ZaloUserID, false, false, false, false)
			update("bot_internal", false)
			check("unknown", true, false, false, true)
			check(staff.ZaloUserID, false, false, false, false)
			create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: staff.ID})
			check(staff.ZaloUserID, true, false, true, false)
			check(customer.ZaloUserID, true, false, false, true)
			create(&models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID})
			if kind == "personal_zalo_import" {
				check(customer.ZaloUserID, true, false, false, true)
				now := time.Now()
				link := models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, AccountExternalID: ch.ExternalID, SenderID: &customer.ZaloUserID, Kind: "customer", TargetID: customer.ID, VerifiedAt: &now, ExpiresAt: now}
				create(&link)
				old := ch.ExternalID
				ch.ExternalID = "other-account"
				check(customer.ZaloUserID, true, false, false, true)
				ch.ExternalID = old
			}
			check(customer.ZaloUserID, true, false, false, false)
			extra := models.CRMGroupCustomerCode{TenantID: tenant, GroupID: group.ID, ID: pkg.NewUUID(), CustomerCode: "S002"}
			create(&extra)
			check(customer.ZaloUserID, true, false, false, true)
			create(&models.ZaloCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, ZaloCustomerID: customer.ID, CustomerCode: "S001"})
			create(&models.ZaloCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, ZaloCustomerID: customer.ID, CustomerCode: "S002"})
			check(customer.ZaloUserID, true, false, false, false)
			if err := tx.Delete(&extra).Error; err != nil {
				t.Fatal(err)
			}
			if err := tx.Model(&customer).Update("status", "rejected").Error; err != nil {
				t.Fatal(err)
			}
			check(customer.ZaloUserID, true, false, false, true)
			if err := tx.Delete(&code).Error; err != nil {
				t.Fatal(err)
			}
			check("unknown", false, false, false, false)
			update("customer_code", "S001")
			check("unknown", true, false, false, true)
			check("", false, false, false, false)
			if err := tx.Delete(&group).Error; err != nil {
				t.Fatal(err)
			}
			check(staff.ZaloUserID, false, false, false, false)
		})
	}
}
