package handlers

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestZaloOAComplaintUsesOnlyTheReceivingChannelMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupEmployee{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.AppSetting{}, &models.Conversation{}, &models.Message{}); err != nil {
		t.Fatal(err)
	}
	tenant, oa, personal := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	createFacebookOAuthTenant(t, database, tenant)
	if err := agentswitch.Set(database, tenant, true); err != nil {
		t.Fatal(err)
	}
	const groupID = "same-zalo-id"
	for _, row := range []any{
		&models.Channel{ID: oa, TenantID: tenant, ChannelType: "zalo_oa", IsActive: true, AutoReplyEnabled: true, CredentialsEncrypted: []byte("{}"), Metadata: `{"complaint_cases":true}`},
		&models.Channel{ID: personal, TenantID: tenant, ChannelType: "personal_zalo_import", IsActive: true, CredentialsEncrypted: []byte("{}"), Metadata: "{}"},
		&models.CRMGroup{ID: "a-other-channel", TenantID: tenant, ChannelID: personal, ZaloGroupID: groupID, Name: "Nhóm khác", CustomerCode: "KH-SAI"},
		&models.CRMGroup{ID: "z-this-channel", TenantID: tenant, ChannelID: oa, ZaloGroupID: groupID, Name: "Nhóm OA đúng", CustomerCode: "KH-DUNG"},
		&models.ZaloWhitelist{ID: "staff-link", TenantID: tenant, ChannelID: oa, ZaloUserID: "staff", Status: "active"},
		&models.CRMGroupEmployee{GroupID: "z-this-channel", ZaloWhitelistID: "staff-link"},
		&models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal, CaseKind: customercases.CaseKindComplaint, SubjectType: "group", SubjectID: groupID,
			ZaloGroupID: groupID, CustomerCode: "KH-DUNG", Title: "Chỉ thuộc nhóm khác", Images: "[]", Status: customercases.StatusOpen},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	grant := &engine.GroupPermissionContext{TenantID: tenant, ChannelID: oa, ZaloUserID: "staff", ZaloGroupID: groupID, GroupChat: true, AgentType: "public", Complaints: true, CustomerCode: "KH-SAI",
		ComplaintCRMGroupID: "a-other-channel", ComplaintCustomerCode: "KH-SAI"}
	if report, refused, err := complaintReport(t.Context(), grant, complaintArgs{Title: "Mã của kênh khác"}); err != nil || refused == "" {
		t.Fatalf("accepted stale cross-channel scope: %+v / %v", report, err)
	}
	grant.CustomerCode, grant.ComplaintCRMGroupID, grant.ComplaintCustomerCode = "KH-DUNG", "z-this-channel", "KH-DUNG"
	report, refused, err := complaintReport(t.Context(), grant, complaintArgs{Title: "Thiếu hàng trong kiện"})
	if err != nil || refused != "" || report.ChannelID != oa || report.SubjectType != "group" || report.SubjectID != groupID || report.CustomerCode != "KH-DUNG" || report.ChatGroup != "Nhóm OA đúng" {
		t.Fatalf("OA complaint scope: %+v / %q", report, refused)
	}
	// A database error while filing it under the group is "not recorded
	// yet" (the tool answers complaint_unavailable), never a refusal that the
	// model would pass on as "this group cannot report".
	var fail atomic.Bool
	const failName = "test:fail-complaint-crm-group-read"
	if err := database.Callback().Query().Before("gorm:query").Register(failName, func(q *gorm.DB) {
		if _, group := q.Statement.Dest.(*models.CRMGroup); group && fail.Load() && slices.Equal(q.Statement.Selects, []string{"name"}) {
			q.AddError(errors.New("injected CRM group read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Callback().Query().Remove(failName) }()
	fail.Store(true)
	if _, refused, err := complaintReport(t.Context(), grant, complaintArgs{Title: "Thiếu hàng trong kiện"}); err == nil || refused != "" ||
		!strings.Contains(err.Error(), "injected CRM group read failure") {
		t.Fatalf("a failed CRM group read: refused=%q err=%v", refused, err)
	}
	fail.Store(false)

	report.SkipStaffAlert = true
	out, err := customercases.Record(t.Context(), report)
	if err != nil || out.Action != customercases.ActionCreated || out.Case.ChannelID != oa || out.Case.CustomerCode != "KH-DUNG" {
		t.Fatalf("saved complaint: %+v / %v", out, err)
	}
	prompt := customercases.BotContext(t.Context(), tenant, oa, "group", groupID, "KH-DUNG", func(cases string) string { return cases })
	if !strings.Contains(prompt, report.Title) || strings.Contains(prompt, "Chỉ thuộc nhóm khác") {
		t.Fatalf("wrong group cases entered the OA prompt: %q", prompt)
	}
	if err := database.Where("id = ?", "z-this-channel").Delete(&models.CRMGroup{}).Error; err != nil {
		t.Fatal(err)
	}
	if report, refused, err := complaintReport(t.Context(), grant, complaintArgs{Title: "Thiếu hàng"}); err != nil || refused == "" {
		t.Fatalf("OA complaint fell back to a mapping on another channel: %+v / %v", report, err)
	}
}
