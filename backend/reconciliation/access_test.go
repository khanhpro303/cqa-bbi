package reconciliation

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func reconciliationAccessFixture(t *testing.T, read func(*gorm.DB)) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	databasePool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = databasePool.Close() })
	if err := database.Callback().Query().After("gorm:query").Register("test:reconciliation-access", read); err != nil {
		t.Fatal(err)
	}
	return database
}

func TestReconciliationPersonalCustomerMustHaveCurrentVerifiedLink(t *testing.T) {
	target := Target{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100", SenderID: "200", Mode: ModeChatbot}
	verifiedAt := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name   string
		mutate func(*models.PersonalZaloIdentityLink, *models.ZaloCustomer)
	}{
		{name: "verified link still valid after invite TTL"},
		{name: "linked to another account", mutate: func(link *models.PersonalZaloIdentityLink, _ *models.ZaloCustomer) { link.AccountExternalID = "300" }},
		{name: "staff link", mutate: func(link *models.PersonalZaloIdentityLink, _ *models.ZaloCustomer) { link.Kind = "staff" }},
		{name: "unverified", mutate: func(link *models.PersonalZaloIdentityLink, _ *models.ZaloCustomer) { link.VerifiedAt = nil }},
		{name: "revoked customer", mutate: func(_ *models.PersonalZaloIdentityLink, customer *models.ZaloCustomer) { customer.Status = "rejected" }},
		{name: "different CRM identity", mutate: func(_ *models.PersonalZaloIdentityLink, customer *models.ZaloCustomer) { customer.ID = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link := models.PersonalZaloIdentityLink{
				TenantID: target.TenantID, ChannelID: target.ChannelID, AccountExternalID: target.AccountExternalID,
				SenderID: &target.SenderID, Kind: "customer", TargetID: "customer", VerifiedAt: &verifiedAt, ExpiresAt: verifiedAt,
			}
			customer := models.ZaloCustomer{ID: "customer", TenantID: target.TenantID, Status: "approved"}
			if tc.mutate != nil {
				tc.mutate(&link, &customer)
			}
			database := reconciliationAccessFixture(t, func(tx *gorm.DB) {
				switch row := tx.Statement.Dest.(type) {
				case *models.PersonalZaloIdentityLink:
					*row = link
				case *[]models.ZaloCustomer:
					*row = []models.ZaloCustomer{customer}
				default:
					t.Fatalf("unexpected query %s", tx.Statement.SQL.String())
				}
			})
			access, err := resolveReconciliationCustomer(database, target)
			if tc.mutate == nil && (err != nil || access.ID != customer.ID) {
				t.Fatalf("verified customer = %v, %v", access.ID, err)
			}
			if tc.mutate != nil && !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("want access denied, got %v", err)
			}
		})
	}
}

func TestReconciliationOARejectsAmbiguousCustomerAndUnlinkedGroup(t *testing.T) {
	target := Target{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100", SenderID: "200", GroupID: "300", Mode: ModeOA}
	customer := models.ZaloCustomer{ID: "customer", TenantID: target.TenantID, Status: "approved", ZaloUserID: target.SenderID}
	group := models.CRMGroup{ID: "crm-group", TenantID: target.TenantID, ChannelID: target.ChannelID, ZaloGroupID: target.GroupID, NeedsManagementExplicit: true}
	database := reconciliationAccessFixture(t, func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *[]models.ZaloCustomer:
			*row = []models.ZaloCustomer{customer, customer}
		case *[]models.CRMGroup:
			if !strings.Contains(tx.Statement.SQL.String(), "`crm_groups`.`archived_at` IS NULL") {
				t.Fatalf("CRM lookup needs archived filter: %s", tx.Statement.SQL.String())
			}
			*row = []models.CRMGroup{group}
		case *models.CRMGroupCustomer, *models.CRMGroupZaloMember:
			tx.AddError(gorm.ErrRecordNotFound)
		default:
			t.Fatalf("unexpected query %s", tx.Statement.SQL.String())
		}
	})
	if _, err := resolveReconciliationCustomer(database, target); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("ambiguous OA identity: got %v", err)
	}
	if _, err := resolveReconciliationGroup(database, target, customer.ID); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("unlinked group membership: got %v", err)
	}
}

func TestReconciliationCurrentCodesDoNotFallbackOnReadErrorOrPartialMatch(t *testing.T) {
	readErr := errors.New("DB read failed")
	for _, tc := range []struct {
		name      string
		rows      []string
		requested string
		err       error
		want      string
		wantErr   error
	}{
		{name: "legacy row with no multi-code mapping", want: "QA71"},
		{name: "exact current code with CRM display name", rows: []string{"qa71 - Cửa hàng A"}, want: "QA71"},
		{name: "legacy field cannot override current mapping", rows: []string{"QA720001"}, requested: "QA71", wantErr: ErrAccessDenied},
		{name: "failed read may hide a revoked code", err: readErr, wantErr: readErr},
		{name: "ambiguous with multiple stores", rows: []string{"QA71", "QA72"}, wantErr: ErrCustomerCodeRequired},
		{name: "unique four-character prefix", rows: []string{"QA710001", "QA72"}, requested: "qa71", want: "QA710001"},
		{name: "ambiguous matching prefix", rows: []string{"QA710001", "QA710002"}, requested: "QA71", wantErr: ErrCustomerCodeRequired},
		{name: "exact long code selects one store", rows: []string{"QA710001", "QA710002"}, requested: "QA710001", want: "QA710001"},
		{name: "inexact long code cannot select a store", rows: []string{"QA710001", "QA710002"}, requested: "QA710", wantErr: ErrAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database := reconciliationAccessFixture(t, func(tx *gorm.DB) {
				rows := tx.Statement.Dest.(*[]string)
				*rows = tc.rows
				if tc.err != nil {
					tx.AddError(tc.err)
				}
			})
			codes, err := readCurrentCodes(database.Model(&models.ZaloCustomerCode{}), "QA71")
			var got string
			if err == nil {
				got, err = selectReconciliationCode(codes, tc.requested)
			}
			if got != tc.want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("code check: got %q, %v; want %q, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestReconciliationAuthorizeRechecksExplicitGroupAndCustomerCode(t *testing.T) {
	target := Target{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100", SenderID: "200", GroupID: "300", Mode: ModeOA}
	channel := models.Channel{ID: target.ChannelID, TenantID: target.TenantID, ExternalID: target.AccountExternalID, ChannelType: "zalo_oa", IsActive: true, AutoReplyEnabled: true}
	customer := models.ZaloCustomer{ID: "customer", TenantID: target.TenantID, Status: "approved", ZaloUserID: target.SenderID, CustomerCode: "QA72", NeedsManagement: true}
	group := models.CRMGroup{ID: "crm-group", TenantID: target.TenantID, ChannelID: target.ChannelID, ZaloGroupID: target.GroupID, CustomerCode: "QA71", NeedsManagementExplicit: true}
	customerCodes := []string{"QA72", "QA71"}
	database := reconciliationAccessFixture(t, func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *models.Channel:
			*row = channel
		case *models.AppSetting:
			tx.AddError(gorm.ErrRecordNotFound)
		case *[]models.ZaloCustomer:
			*row = []models.ZaloCustomer{customer}
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{group}
		case *models.CRMGroupCustomer:
			tx.AddError(gorm.ErrRecordNotFound)
		case *models.CRMGroupZaloMember:
			*row = models.CRMGroupZaloMember{GroupID: group.ID, ZaloGroupID: target.GroupID, ChannelID: target.ChannelID, AccountExternalID: target.AccountExternalID, SenderID: target.SenderID}
		case *[]string:
			if tx.Statement.Table == "zalo_customer_codes" {
				*row = customerCodes
			}
		default:
			t.Fatalf("unexpected query %s", tx.Statement.SQL.String())
		}
	})
	access, err := Authorize(t.Context(), database, target)
	if err != nil || access.CustomerCode != "QA71" || access.CRMGroupID != group.ID || access.CustomerID != customer.ID {
		t.Fatalf("roster-linked customer in managed group denied: %#v, %v", access, err)
	}
	outsideGroup := target
	outsideGroup.RequestedCode = "QA72"
	if _, err := Authorize(t.Context(), database, outsideGroup); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("customer code outside current group granted: %v", err)
	}
	group.NeedsManagement = true
	group.NeedsManagementExplicit = false
	if _, err := Authorize(t.Context(), database, target); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("inherited group label granted attachment permission: %v", err)
	}
	group.NeedsManagementExplicit = true
	customerCodes = []string{"QA72"}
	if _, err := Authorize(t.Context(), database, target); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("removed customer code still granted: %v", err)
	}
}

func TestReconciliationPersonalModesFollowCurrentChannelSwitches(t *testing.T) {
	channel := models.Channel{PersonalZaloAutoReplyEnabled: true, Metadata: `{"personal_zalo_group_reply_enabled":true,"sync_scope":"direct"}`}
	target := Target{Mode: ModeChatbot, AccountExternalID: "100"}
	if !channelAllowsReconciliation(channel, target) {
		t.Fatal("direct chatbot disabled for approved direct scope")
	}
	target.GroupID = "300"
	if channelAllowsReconciliation(channel, target) {
		t.Fatal("group chatbot escaped direct-only scope")
	}
	channel.PersonalZaloAutoReplyEnabled = false
	channel.Metadata = `{"chatbot_mode":"internbot","internbot_enabled":true,"internbot_config_version":"version","internbot_supervisor_account_id":"100","supervisor_group_id":"400"}`
	target.Mode = ModeInternbot
	if channelAllowsReconciliation(channel, target) {
		t.Fatal("Internbot must not use the source-group reconciliation sender")
	}
	target.GroupID = ""
	if !channelAllowsReconciliation(channel, target) {
		t.Fatal("enabled Internbot direct reconciliation denied")
	}
	target.GroupID = "400"
	if channelAllowsReconciliation(channel, target) {
		t.Fatal("managed file tool is not for the supervisor group")
	}
}
