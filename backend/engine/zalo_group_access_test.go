package engine

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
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
			// Every surface: a customer group serves each non-staff sender as
			// the group's customer, whether or not they are verified or linked.
			check := func(sender string, allowed, internal, staff bool) {
				t.Helper()
				a, err := ResolveZaloGroupAccess(t.Context(), ch, group.ZaloGroupID, sender)
				if err != nil || a.Allowed != allowed || (allowed && (a.CRMGroupID != group.ID || a.Internal != internal || a.Staff != staff)) {
					t.Fatalf("sender %q got %+v, error %v, want allowed=%v internal=%v staff=%v", sender, a, err, allowed, internal, staff)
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
			check(staff.ZaloUserID, false, false, false)
			create(&group)
			check("unknown", false, false, false)
			check(staff.ZaloUserID, false, false, false)
			update("bot_internal", true)
			check("unknown", false, false, false)
			check(customer.ZaloUserID, false, false, false)
			check(staff.ZaloUserID, true, true, true)
			// An internal label cannot override conflicting legacy CRM links.
			linked := models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID}
			create(&linked)
			check(staff.ZaloUserID, false, false, false)
			if err := tx.Where("group_id = ? AND zalo_customer_id = ?", group.ID, customer.ID).Delete(&linked).Error; err != nil {
				t.Fatal(err)
			}
			code := models.CRMGroupCustomerCode{TenantID: tenant, GroupID: group.ID, ID: pkg.NewUUID(), CustomerCode: "S001", IsPrimary: true}
			create(&code)
			check(staff.ZaloUserID, false, false, false)
			update("bot_internal", false)
			check("unknown", true, false, false)
			check(staff.ZaloUserID, false, false, false)
			create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: staff.ID})
			check(staff.ZaloUserID, true, false, true)
			// A customer's verification, CRM membership and own codes never
			// change their role here: they write as this group's customer.
			check(customer.ZaloUserID, true, false, false)
			create(&models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID})
			extra := models.CRMGroupCustomerCode{TenantID: tenant, GroupID: group.ID, ID: pkg.NewUUID(), CustomerCode: "S002"}
			create(&extra)
			check(customer.ZaloUserID, true, false, false)
			if a, err := ResolveZaloGroupAccess(t.Context(), ch, group.ZaloGroupID, "unknown"); err != nil || strings.Join(a.CustomerCodes, ",") != "S001,S002" {
				t.Fatalf("group codes %+v, error %v", a.CustomerCodes, err)
			}
			if err := tx.Delete(&extra).Error; err != nil {
				t.Fatal(err)
			}
			if err := tx.Model(&customer).Update("status", "rejected").Error; err != nil {
				t.Fatal(err)
			}
			check(customer.ZaloUserID, true, false, false)
			if kind == "personal_zalo_import" {
				// Personal Zalo staff are recognised through a verified,
				// account-bound link to an active whitelist record.
				sender := pkg.NewUUID()
				check(sender, true, false, false)
				now := time.Now()
				create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, AccountExternalID: ch.ExternalID, SenderID: &sender, Kind: "staff", TargetID: staff.ID, VerifiedAt: &now, ExpiresAt: now})
				check(sender, true, false, true)
				old := ch.ExternalID
				ch.ExternalID = "other-account"
				check(sender, true, false, false)
				ch.ExternalID = old
			}
			if err := tx.Delete(&code).Error; err != nil {
				t.Fatal(err)
			}
			check("unknown", false, false, false)
			update("customer_code", "S001")
			check("unknown", true, false, false)
			check("", false, false, false)
			if err := tx.Delete(&group).Error; err != nil {
				t.Fatal(err)
			}
			check(staff.ZaloUserID, false, false, false)
		})
	}
}

// A group customer's word (e.g. a payment report) is acted on only while the
// channel still serves the group and the sender is still its customer under
// the same codes, through the same CRM record.
func TestZaloGroupCustomerNowMySQL(t *testing.T) {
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
	ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: pkg.NewUUID(), IsActive: true, AutoReplyEnabled: true,
		Name: "OA", Metadata: "{}", CredentialsEncrypted: []byte("test")}
	create(&ch)
	group := models.CRMGroup{TenantID: tenant, ID: pkg.NewUUID(), ChannelID: ch.ID, Name: "Group", ZaloGroupID: pkg.NewUUID(), CustomerCode: "S001"}
	create(&group)
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, ZaloUserID: pkg.NewUUID(), Status: "active"}
	create(&staff)
	create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: staff.ID})
	create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: agentswitch.SettingKey, ValuePlain: "true"})
	now := func(sender string, codes ...string) bool {
		t.Helper()
		ok, err := ZaloGroupCustomerNow(t.Context(), tenant, ch.ID, group.ZaloGroupID, group.ID, sender, codes)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !now("member", "S001") {
		t.Fatal("a member of the customer group was refused")
	}
	if now("member", "S002") || now("member") {
		t.Fatal("a report granted under other codes was accepted")
	}
	if now(staff.ZaloUserID, "S001") {
		t.Fatal("staff spoke for the group's customer")
	}
	// Permissions read from another CRM record with the same codes (the
	// group was relinked to a new record) do not authorize this group.
	if ok, err := ZaloGroupCustomerNow(t.Context(), tenant, ch.ID, group.ZaloGroupID, pkg.NewUUID(), "member", []string{"S001"}); err != nil || ok {
		t.Fatal("a report authorized by another CRM record was accepted")
	}
	if err := tx.Model(&ch).Update("auto_reply_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if now("member", "S001") {
		t.Fatal("a paused channel still acted for the group")
	}
}

// A database error while rechecking that a channel still serves a group is
// an error, never "no": a caller that can retry (a queued turn filing a
// complaint) must not drop the turn as if the group were no longer served.
func TestCurrentZaloGroupChannelReportsDatabaseErrorsMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	real := db.DB
	tx := real.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	db.DB = tx
	defer func() { tx.Rollback(); db.DB = real }()
	if err := tx.Create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: pkg.NewUUID(), IsActive: true, AutoReplyEnabled: true,
		Name: "OA", Metadata: "{}", CredentialsEncrypted: []byte("test")}
	if err := tx.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}
	if err := agentswitch.Set(tx, tenant, true); err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	const name = "test:fail-chatbot-active-read"
	if err := real.Callback().Query().Before("gorm:query").Register(name, func(q *gorm.DB) {
		if _, settings := q.Statement.Dest.(*models.AppSetting); settings && fail.Load() {
			q.AddError(errors.New("injected settings read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = real.Callback().Query().Remove(name) }()

	if _, serving, err := CurrentZaloGroupChannel(t.Context(), ch, "group"); err != nil || !serving {
		t.Fatalf("serving channel: serving=%v err=%v", serving, err)
	}
	fail.Store(true)
	if _, serving, err := CurrentZaloGroupChannel(t.Context(), ch, "group"); err == nil || serving {
		t.Fatalf("a failed read was reported as a plain answer: serving=%v err=%v", serving, err)
	}
	fail.Store(false)
	gone := ch
	gone.ID = pkg.NewUUID()
	if _, serving, err := CurrentZaloGroupChannel(t.Context(), gone, "group"); err != nil || serving {
		t.Fatalf("a missing channel: serving=%v err=%v", serving, err)
	}
}
