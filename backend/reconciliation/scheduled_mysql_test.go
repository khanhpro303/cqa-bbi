package reconciliation

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Needs MySQL 8 or MariaDB, e.g.
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./reconciliation -run MySQL
func connectScheduledMySQL(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(); err != nil {
			t.Fatal(err)
		}
	}
}

type scheduledFixture struct {
	tenantID, channelID, customerID, groupID string
}

func seedScheduled(t *testing.T, metadata string) scheduledFixture {
	t.Helper()
	now := time.Now()
	f := scheduledFixture{tenantID: pkg.NewUUID(), channelID: pkg.NewUUID(), customerID: pkg.NewUUID(), groupID: pkg.NewUUID()}
	must := func(v interface{}) {
		t.Helper()
		if err := db.DB.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	sender := "700001"
	must(&models.Tenant{ID: f.tenantID, Name: "t", Slug: "t-" + f.tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	must(&models.Channel{ID: f.channelID, TenantID: f.tenantID, ChannelType: "personal_zalo_import", Name: "Zalo BBI", ExternalID: "500001",
		CredentialsEncrypted: []byte("x"), Metadata: metadata, IsActive: true, PersonalZaloAutoReplyEnabled: true, CreatedAt: now, UpdatedAt: now})
	if err := agentswitch.Set(db.DB, f.tenantID, true); err != nil {
		t.Fatal(err)
	}
	must(&models.ZaloCustomer{ID: f.customerID, TenantID: f.tenantID, Name: "Anh Hùng", Status: "approved", CustomerCode: "KH01",
		NeedsManagement: true, CreatedAt: now, UpdatedAt: now})
	must(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: f.tenantID, ChannelID: f.channelID, AccountExternalID: "500001",
		Kind: "customer", TargetID: f.customerID, SenderID: &sender, VerifiedAt: &now, ExpiresAt: now.Add(time.Hour), CreatedAt: now})
	must(&models.PersonalZaloThreadApproval{ChannelID: f.channelID, AccountExternalID: "500001", ThreadType: "user", ThreadID: sender,
		DisplayName: "Anh Hùng", Status: "approved", Present: true, FirstSeenAt: now})
	must(&models.CRMGroup{ID: f.groupID, TenantID: f.tenantID, Name: "CH Hùng", ZaloGroupID: "900001", ChannelID: f.channelID,
		CustomerCode: "KH01", NeedsManagementExplicit: true, CreatedAt: now, UpdatedAt: now})
	must(&models.PersonalZaloThreadApproval{ChannelID: f.channelID, AccountExternalID: "500001", ThreadType: "group", ThreadID: "900001",
		DisplayName: "CH Hùng", Status: "approved", Present: true, FirstSeenAt: now})
	return f
}

func reasonOf(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	code, _ := ScheduledReason(err)
	return code
}

func TestAuthorizeScheduledFollowsChatbotRulesMySQL(t *testing.T) {
	connectScheduledMySQL(t)
	ctx := context.Background()
	f := seedScheduled(t, `{"chatbot_mode":"chatbot","personal_zalo_group_reply_enabled":true}`)

	direct := ScheduledRecipient{Via: ViaDirect, CustomerID: f.customerID, CustomerCode: "kh01"}
	dest, err := AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, direct)
	if err != nil || dest.ThreadID != "700001" || dest.IsGroup || dest.Mode != ModeChatbot || dest.CustomerCode != "KH01" {
		t.Fatalf("direct: %+v %v", dest, err)
	}
	group := ScheduledRecipient{Via: ViaGroup, CRMGroupID: f.groupID, CustomerCode: "KH01"}
	dest, err = AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, group)
	if err != nil || dest.ThreadID != "900001" || !dest.IsGroup {
		t.Fatalf("group: %+v %v", dest, err)
	}
	if got := reasonOf(t, ScheduledCodeManaged(ctx, db.DB, f.tenantID, "KH01")); got != "" {
		t.Fatalf("email code check: %s", got)
	}

	// A code the customer does not own is refused.
	other := direct
	other.CustomerCode = "KH99"
	if _, err := AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, other); reasonOf(t, err) != "code_not_linked" {
		t.Fatalf("foreign code: %v", err)
	}
	if got := reasonOf(t, ScheduledCodeManaged(ctx, db.DB, f.tenantID, "KH99")); got != "code_not_in_crm" {
		t.Fatalf("unknown code for email: %s", got)
	}

	// Without the "Cần quản lý" labels nothing goes out.
	db.DB.Model(&models.ZaloCustomer{}).Where("id = ?", f.customerID).Update("needs_management", false)
	db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.groupID).Update("needs_management", false)
	if _, err := AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, direct); reasonOf(t, err) != "not_managed" {
		t.Fatalf("unlabelled customer: %v", err)
	}
	if _, err := AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, group); reasonOf(t, err) != "group_not_managed" {
		t.Fatalf("unlabelled group: %v", err)
	}
	if got := reasonOf(t, ScheduledCodeManaged(ctx, db.DB, f.tenantID, "KH01")); got != "not_managed" {
		t.Fatalf("unlabelled code for email: %s", got)
	}
	db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.groupID).Update("needs_management", true)
	db.DB.Model(&models.ZaloCustomer{}).Where("id = ?", f.customerID).Update("needs_management", true)

	// An unapproved chat thread blocks the 1:1 send.
	db.DB.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ? AND thread_type = ?", f.channelID, "user").Update("status", "pending")
	if _, err := AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, direct); reasonOf(t, err) != "thread_not_approved" {
		t.Fatalf("pending thread: %v", err)
	}
}

// An Internbot channel sends each customer's file as a draft to its
// supervisor group, after the same customer checks as the Chatbot; an
// Internbot channel without a supervisor group cannot send.
func TestAuthorizeScheduledInternbotDraftsToSupervisorsMySQL(t *testing.T) {
	connectScheduledMySQL(t)
	ctx := context.Background()
	unready := seedScheduled(t, `{"chatbot_mode":"internbot","internbot_enabled":true}`)
	direct := ScheduledRecipient{Via: ViaDirect, CustomerID: unready.customerID, CustomerCode: "KH01"}
	if _, err := AuthorizeScheduled(ctx, db.DB, unready.tenantID, unready.channelID, direct); reasonOf(t, err) != "internbot_not_ready" {
		t.Fatalf("Internbot without supervisor group: %v", err)
	}

	f := seedScheduled(t, `{"chatbot_mode":"internbot","internbot_enabled":true,"internbot_config_version":"v1","supervisor_group_id":"800001"}`)
	// Internbot runs with auto-reply off and unapproved customer chats.
	db.DB.Model(&models.Channel{}).Where("id = ?", f.channelID).Update("personal_zalo_auto_reply_enabled", false)
	db.DB.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ?", f.channelID).Update("status", "pending")
	var channel models.Channel
	db.DB.Where("id = ?", f.channelID).Take(&channel)
	if mode, err := ScheduledSenderMode(ctx, db.DB, channel); err != nil || mode != ModeInternbot {
		t.Fatalf("sender mode: %q %v", mode, err)
	}
	direct.CustomerID = f.customerID
	dest, err := AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, direct)
	if err != nil || !dest.SupervisorDraft || dest.ThreadID != "800001" || !dest.IsGroup ||
		dest.CustomerThreadID != "700001" || dest.CustomerIsGroup || dest.Mode != ModeInternbot {
		t.Fatalf("direct: %+v %v", dest, err)
	}
	group := ScheduledRecipient{Via: ViaGroup, CRMGroupID: f.groupID, CustomerCode: "KH01"}
	dest, err = AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, group)
	if err != nil || dest.ThreadID != "800001" || dest.CustomerThreadID != "900001" || !dest.CustomerIsGroup {
		t.Fatalf("group: %+v %v", dest, err)
	}
	// Customer checks still apply.
	db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.groupID).Update("needs_management", false)
	if _, err := AuthorizeScheduled(ctx, db.DB, f.tenantID, f.channelID, group); reasonOf(t, err) != "group_not_managed" {
		t.Fatalf("unlabelled group: %v", err)
	}
	// A debt workbook picked for the customer's group is never redirected.
	db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.groupID).Update("needs_management", true)
	if _, err := AuthorizeScheduledCustomerDebtGroup(ctx, db.DB, f.tenantID, f.channelID, f.groupID, "KH01"); reasonOf(t, err) != "internbot_mode" {
		t.Fatalf("debt workbook via Internbot: %v", err)
	}
}

func TestAuthorizeScheduledGroupNeedsGroupRepliesMySQL(t *testing.T) {
	connectScheduledMySQL(t)
	f := seedScheduled(t, `{"chatbot_mode":"chatbot"}`)
	_, err := AuthorizeScheduled(context.Background(), db.DB, f.tenantID, f.channelID, ScheduledRecipient{Via: ViaGroup, CRMGroupID: f.groupID, CustomerCode: "KH01"})
	if reasonOf(t, err) != "group_reply_off" {
		t.Fatalf("group replies off: %v", err)
	}
}

func TestAuthorizeScheduledCustomerDebtRequiresExactCloudifyGroupMySQL(t *testing.T) {
	connectScheduledMySQL(t)
	f := seedScheduled(t, `{"chatbot_mode":"chatbot","personal_zalo_group_reply_enabled":true}`)
	ctx := context.Background()
	const code = "S001_1 - Tài khoản phụ"
	if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.groupID).Update("customer_code", code).Error; err != nil {
		t.Fatal(err)
	}
	dest, err := AuthorizeScheduledCustomerDebtGroup(ctx, db.DB, f.tenantID, f.channelID, f.groupID, code)
	if err != nil || dest.ThreadID != "900001" || dest.CustomerCode != code {
		t.Fatalf("exact assigned account: %+v %v", dest, err)
	}
	for _, wrong := range []string{"S001_1", "S001 - Tài khoản chính", "S001_1 - Người nhận khác"} {
		if _, err := AuthorizeScheduledCustomerDebtGroup(ctx, db.DB, f.tenantID, f.channelID, f.groupID, wrong); reasonOf(t, err) != "code_not_linked" {
			t.Errorf("accepted unrelated account %s: %v", wrong, err)
		}
	}
	for _, acct := range []string{code, "S001_2 - Tài khoản khác"} {
		if err := db.DB.Create(&models.CRMGroupCustomerCode{
			ID: pkg.NewUUID(), TenantID: f.tenantID, GroupID: f.groupID, CustomerCode: acct,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := AuthorizeScheduledCustomerDebtGroup(ctx, db.DB, f.tenantID, f.channelID, f.groupID, code); reasonOf(t, err) != "code_not_linked" {
		t.Errorf("accepted multi-customer group: %v", err)
	}
}
