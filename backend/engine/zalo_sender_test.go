package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Every notice to staff names who wrote the same way: a staff member as one,
// with a title that does not call them a customer.
func TestNoticesNameStaffAsStaff(t *testing.T) {
	at := time.Date(2026, 12, 30, 18, 38, 0, 0, time.UTC)
	handover := BuildHandoverAlertMessage(HandoverAlert{Staff: true, CustomerName: "Minh Khôi", Message: "bao nhiêu phòng ban"}, at)
	work := BuildHandoverAlertMessage(HandoverAlert{Staff: true, CustomerName: "Minh Khôi", WorkRef: "12"}, at)
	session := BuildSessionIssueAlertMessage(SessionIssueAlert{Staff: true, CustomerName: "Minh Khôi", Issues: []SessionIssue{{Type: "staff_request", Detail: "cần kế toán", Evidence: "cho em gặp kế toán"}}}, at)
	report := BuildCaseAlertMessage(CaseAlert{Kind: "followup", Staff: true, ReporterName: "Minh Khôi", Evidence: "vẫn chưa được", ImageCount: 1}, at)
	for name, msg := range map[string]string{"handover": handover, "work": work, "session": session, "case": report} {
		if !strings.Contains(msg, "\nNhân viên: Minh Khôi\n") || strings.Contains(strings.ReplaceAll(msg, "trang Insights khách", ""), "hách") || strings.Contains(msg, "chưa xác minh") {
			t.Errorf("%s:\n%s", name, msg)
		}
	}
	if !strings.HasPrefix(handover, "🔔 Nhân viên cần hỗ trợ\n") || !strings.HasPrefix(work, "🔔 Nhân viên cần hỗ trợ · Việc #12\n") {
		t.Errorf("titles:\n%s\n%s", handover, work)
	}
	if got := senderLine(true, " "); got != "Nhân viên: (chưa có tên trong danh sách nhân viên)\n" {
		t.Errorf("a nameless staff member = %q", got)
	}
	if got := senderLine(false, " "); got != "Khách: (chưa xác minh)\n" {
		t.Errorf("a stranger = %q", got)
	}
}

// Without the staff list a notice goes out with what the turn knew.
func TestSenderUnknownWithoutDatabase(t *testing.T) {
	saved := db.DB
	db.DB = nil
	t.Cleanup(func() { db.DB = saved })
	ch := models.Channel{ID: "c", TenantID: "t", ChannelType: "zalo_oa"}
	got := HandoverAlert{Channel: ch, ZaloUserID: "1", CustomerName: "Anh Bình", CustomerCode: "KH1", ChatGroup: "Shop"}.identified(t.Context())
	if got.Staff || got.CustomerName != "Anh Bình" || got.CustomerCode != "KH1" || got.ChatGroup != "Shop" {
		t.Errorf("alert = %+v", got)
	}
}

// A sender is who the bot serves them as, on an OA and on a personal account:
// staff before anything else, the customer of the group, the approved customer
// of a 1:1 chat. Whoever is none of these has no name.
func zaloSendersMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	now := time.Now()
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "oa-" + tenant, IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Personal", ChannelType: "personal_zalo_import", ExternalID: "9900", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	member := func(ch models.Channel, zalo, name, status string) *models.ZaloWhitelist {
		return &models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, ZaloUserID: zalo, Name: name, Status: status, CreatedAt: now, UpdatedAt: now}
	}
	customer := func(zalo, name, code, status string) *models.ZaloCustomer {
		return &models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: zalo, Name: name, CustomerCode: code, Status: status, CreatedAt: now, UpdatedAt: now}
	}
	linked, waiting := customer("", "Chị Hoa", "KH2", "approved"), customer("", "Chị Đào", "KH3", "approved")
	link := func(target *models.ZaloCustomer, zalo, account string, verified *time.Time) *models.PersonalZaloIdentityLink {
		return &models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, AccountExternalID: account, Kind: "customer",
			TargetID: target.ID, SenderID: &zalo, VerifiedAt: verified, ExpiresAt: now.Add(time.Hour), CreatedAt: now}
	}
	group := func(ch models.Channel, zalo, name, code string) *models.CRMGroup {
		return &models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, ZaloGroupID: zalo, Name: name, CustomerCode: code, CreatedAt: now, UpdatedAt: now}
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{}, &models.NotificationLog{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "T", Slug: tenant, Settings: "{}"}, &oa, &personal,
		member(oa, "101", "Lan", "active"), member(oa, "102", "Cũ", "revoked"), member(personal, "201", "Minh Khôi", "active"),
		customer("103", "Anh Bình", "KH1", "approved"), customer("104", "Chờ duyệt", "", "pending_approval"), linked, waiting,
		link(linked, "203", personal.ExternalID, &now), link(waiting, "204", personal.ExternalID, nil),
		group(oa, "g-oa", "Shop Minh", "S1"), group(personal, "g-pz", "Shop Tú", "S2"),
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		ch            models.Channel
		sender, group string
		want          ZaloSender
	}{
		"staff on the OA":             {oa, "101", "", ZaloSender{Staff: true, Name: "Lan"}},
		"revoked staff":               {oa, "102", "", ZaloSender{}},
		"a customer of the OA":        {oa, "103", "", ZaloSender{Name: "Anh Bình", CustomerCode: "KH1"}},
		"a customer not approved":     {oa, "104", "", ZaloSender{}},
		"a stranger":                  {oa, "105", "", ZaloSender{}},
		"staff on personal Zalo":      {personal, "201", "", ZaloSender{Staff: true, Name: "Minh Khôi"}},
		"OA staff not linked there":   {personal, "101", "", ZaloSender{}},
		"a customer linked there":     {personal, "203", "", ZaloSender{Name: "Chị Hoa", CustomerCode: "KH2"}},
		"a link nobody verified":      {personal, "204", "", ZaloSender{}},
		"someone in a customer group": {oa, "105", "g-oa", ZaloSender{Name: "Shop Minh", CustomerCode: "S1", GroupName: "Shop Minh"}},
		"staff in a customer group":   {personal, "201", "g-pz", ZaloSender{Staff: true, Name: "Minh Khôi", GroupName: "Shop Tú"}},
		"a group CRM does not have":   {personal, "205", "g-none", ZaloSender{}},
	} {
		if got, err := ResolveZaloSender(t.Context(), c.ch, c.sender, c.group); err != nil || got != c.want {
			t.Errorf("%s = %+v, %v; want %+v", name, got, err, c.want)
		}
	}
	other := oa
	other.TenantID = pkg.NewUUID()
	if got, err := ResolveZaloSender(t.Context(), other, "101", ""); err != nil || got != (ZaloSender{}) {
		t.Errorf("another company sees %+v, %v", got, err)
	}
	// What is sent names them, whatever the turn passed on.
	alert := HandoverAlert{TenantID: tenant, Channel: personal, ZaloUserID: "201", CustomerName: "Khách lẻ", CustomerCode: "KH9", Message: "bao nhiêu phòng ban"}
	if got := alert.identified(t.Context()); !got.Staff || got.CustomerName != "Minh Khôi" || got.CustomerCode != "" {
		t.Errorf("a staff member's alert = %+v", got)
	}
	// A staff member nobody named keeps the name the turn knew.
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", tenant, "101").Update("name", "").Error; err != nil {
		t.Fatal(err)
	}
	if got := (HandoverAlert{Channel: oa, ZaloUserID: "101", Staff: true, CustomerName: "Lan"}).identified(t.Context()); !got.Staff || got.CustomerName != "Lan" {
		t.Errorf("a nameless staff member's alert = %+v", got)
	}
	if got := (CaseAlert{Channel: personal, ZaloUserID: "201", CustomerName: "Shop Minh"}).identified(t.Context()); got.Staff || got.CustomerName != "Shop Minh" {
		t.Errorf("a case about a customer = %+v", got)
	}
	if got := (CaseAlert{Channel: personal, ZaloUserID: "201"}).identified(t.Context()); !got.Staff || got.ReporterName != "Minh Khôi" {
		t.Errorf("a case of the staff member's own = %+v", got)
	}
	if got := (CaseAlert{Channel: oa, ZaloUserID: "101", ReporterName: "Lan", CustomerName: "Lan"}).identified(t.Context()); !got.Staff || got.CustomerName != "" || got.ReporterName != "Lan" {
		t.Errorf("a case a staff member reported in a 1:1 chat = %+v", got)
	}
	if got := (CaseAlert{Channel: oa, ZaloUserID: "103", ReporterName: "Anh Bình", CustomerName: "Anh Bình"}).identified(t.Context()); got.Staff || got.CustomerName != "Anh Bình" {
		t.Errorf("a customer's own case = %+v", got)
	}
	if got := (SessionIssueAlert{Channel: personal, ZaloUserID: "201", SubjectType: "group", CustomerName: "Shop Tú"}).identified(t.Context()); got.Staff || got.CustomerName != "Shop Tú" {
		t.Errorf("a group's session = %+v", got)
	}
	t.Run("sent", func(t *testing.T) {
		saved := db.RedisClient
		db.RedisClient = unansweredHandoverTestRedis(t)
		t.Cleanup(func() { db.RedisClient = saved })
		sender := &bodySender{}
		if !NotifyPersonalZaloHandover(t.Context(), sender, alert, "manager", true, pkg.NewUUID()) ||
			!strings.HasPrefix(sender.body, "🔔 Nhân viên cần hỗ trợ\nNhân viên: Minh Khôi\n") || strings.Contains(sender.body, "chưa xác minh") {
			t.Errorf("sent:\n%s", sender.body)
		}
		stranger := HandoverAlert{TenantID: tenant, Channel: oa, ZaloUserID: "105", Message: "alo"}
		if !NotifyPersonalZaloHandover(t.Context(), sender, stranger, "manager", true, pkg.NewUUID()) || !strings.Contains(sender.body, "\nKhách: (chưa xác minh)\n") {
			t.Errorf("a stranger is sent as:\n%s", sender.body)
		}
	})
}

type bodySender struct{ body string }

func (s *bodySender) SendTrackedGroupMessage(_ context.Context, _, text string) (string, error) {
	s.body = text
	return "receipt", nil
}

func (s *bodySender) SendTextMessage(_ context.Context, _, text string) error {
	s.body = text
	return nil
}
