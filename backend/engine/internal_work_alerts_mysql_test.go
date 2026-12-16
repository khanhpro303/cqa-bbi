package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestMySQLInternalWorkAlertRouting(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	sender := &fakeAIFailureSender{groups: map[string]string{}, dms: map[string]string{}}
	savedSender, savedPick := aiFailureSenderFor, pickInternalWorkStream
	aiFailureSenderFor = func(models.Channel) (aiFailureSender, error) { return sender, nil }
	stream := ""
	pickInternalWorkStream = func(context.Context, models.CustomerCase, []InternalWorkStream) string { return stream }
	t.Cleanup(func() {
		aiFailureSenderFor, pickInternalWorkStream = savedSender, savedPick
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.NotificationLog{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA BBI", ExternalID: "oa-" + tenant[:8], IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	kho := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Kho", ZaloGroupID: "zg-kho", ChannelID: oa.ID, CreatedAt: now, UpdatedAt: now}
	def := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Điều phối", ZaloGroupID: "zg-dieu-phoi", ChannelID: oa.ID, CreatedAt: now, UpdatedAt: now}
	customer := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Đại lý A", ZaloGroupID: "zg-khach", ChannelID: oa.ID, CustomerCode: "KH01", CreatedAt: now, UpdatedAt: now}
	chau := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "uid-chau", Name: "Châu", Status: "active", CreatedAt: now, UpdatedAt: now}
	lan := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "uid-lan", Name: "Lan", Status: "active", CreatedAt: now, UpdatedAt: now}
	off := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "uid-off", Name: "Nghỉ", Status: "inactive", CreatedAt: now, UpdatedAt: now}
	oa.Metadata = `{"internal_work_alerts":{"enabled":true,"default_group_id":"` + def.ID + `","streams":[` +
		`{"key":"kho","name":"Kho","group_id":"` + kho.ID + `"},{"key":"giao","name":"Giao hàng","staff_id":"` + lan.ID + `"}]}}`
	for _, row := range []interface{}{&oa, &kho, &def, &customer, &chau, &lan, &off} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	newWork := func(title string, edit func(*models.CustomerCase)) models.CustomerCase {
		w := models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, CaseKind: "internal_work", WorkRef: pkg.NewUUID()[:12],
			SubjectType: "group", SubjectID: "zg-khach", ZaloGroupID: "zg-khach", Title: title, Detail: title, Images: "[]",
			Type: "staff_request", Status: "open", Source: "bot", CreatedAt: now, UpdatedAt: now}
		if edit != nil {
			edit(&w)
		}
		if err := db.DB.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
		return w
	}
	reset := func() {
		for k := range sender.groups {
			delete(sender.groups, k)
		}
		for k := range sender.dms {
			delete(sender.dms, k)
		}
	}
	settings := ParseInternalWorkAlertSettings(oa.Metadata)

	// 1. A tagged employee hears about their work; nobody else does.
	stream = "kho"
	assigned := newWork("Soạn 2 áo FF399", func(w *models.CustomerCase) { w.AssigneeWhitelistID, w.AssigneeName = chau.ID, "Châu" })
	if !NotifyNewInternalWork(ctx, oa, settings, assigned) {
		t.Fatal("assignee alert not delivered")
	}
	if body := sender.dms["uid-chau"]; !strings.Contains(body, "Bạn được giao việc này.") || !strings.Contains(body, "Từ: Nhóm Đại lý A") || !strings.Contains(body, "Luồng: Kho") {
		t.Fatalf("assignee message:\n%s", body)
	}
	if len(sender.groups) != 0 || len(sender.dms) != 1 {
		t.Fatalf("only the assignee should hear: groups=%v dms=%v", sender.groups, sender.dms)
	}
	// A retried turn does not alert again.
	reset()
	if NotifyNewInternalWork(ctx, oa, settings, assigned) || len(sender.dms) != 0 {
		t.Fatal("the same work was announced twice")
	}

	// 2. Unassigned work in a stream with an employee goes to that employee.
	reset()
	stream = "giao"
	if !NotifyNewInternalWork(ctx, oa, settings, newWork("Giao lại đơn 123", nil)) || !strings.Contains(sender.dms["uid-lan"], "Chưa có người phụ trách") {
		t.Fatalf("stream employee: dms=%v groups=%v", sender.dms, sender.groups)
	}

	// 3. Unassigned work in a group-only stream goes to its group; no stream
	// goes to the default group.
	reset()
	stream = "kho"
	if !NotifyNewInternalWork(ctx, oa, settings, newWork("Kiểm tồn găng", nil)) || sender.groups["zg-kho"] == "" {
		t.Fatalf("stream group: %v", sender.groups)
	}
	reset()
	stream = ""
	if !NotifyNewInternalWork(ctx, oa, settings, newWork("Việc chung", nil)) || sender.groups["zg-dieu-phoi"] == "" {
		t.Fatalf("default group: %v", sender.groups)
	}

	// 4. AlsoGroup: the group hears even when the assignee was told.
	reset()
	stream = "kho"
	also := settings
	also.AlsoGroup = true
	if !NotifyNewInternalWork(ctx, oa, also, newWork("Soạn hàng gấp", func(w *models.CustomerCase) { w.AssigneeWhitelistID = chau.ID })) ||
		sender.dms["uid-chau"] == "" || sender.groups["zg-kho"] == "" || strings.Contains(sender.groups["zg-kho"], "Bạn được giao") {
		t.Fatalf("also group: dms=%v groups=%v", sender.dms, sender.groups)
	}

	// 5. An assignee who is not an active employee falls back to the stream.
	reset()
	if !NotifyNewInternalWork(ctx, oa, settings, newWork("Việc của người đã nghỉ", func(w *models.CustomerCase) { w.AssigneeWhitelistID = off.ID })) ||
		len(sender.dms) != 0 || sender.groups["zg-kho"] == "" {
		t.Fatalf("fallback: dms=%v groups=%v", sender.dms, sender.groups)
	}

	// 6. Nothing is sent back into the chat the work came from.
	reset()
	stream = "kho"
	fromKho := newWork("Việc trong nhóm kho", func(w *models.CustomerCase) { w.SubjectID, w.ZaloGroupID = "zg-kho", "zg-kho" })
	if NotifyNewInternalWork(ctx, oa, settings, fromKho) || len(sender.groups) != 0 {
		t.Fatalf("alert went back to its source chat: %v", sender.groups)
	}

	// 7. A failed send releases the claim so a retry can try again.
	reset()
	sender.err = errors.New("zalo down")
	failed := newWork("Việc lúc Zalo lỗi", nil)
	if NotifyNewInternalWork(ctx, oa, settings, failed) {
		t.Fatal("a failed send reported success")
	}
	var reloaded models.CustomerCase
	db.DB.Where("id = ?", failed.ID).Take(&reloaded)
	if reloaded.LastAlertAt != nil {
		t.Fatal("a failed alert kept its claim")
	}
	sender.err = nil
	if !NotifyNewInternalWork(ctx, oa, settings, failed) {
		t.Fatal("retry after failure not delivered")
	}

	// 8. An assignee known on a personal Zalo account is reached through the
	// OA whitelist entry of the same CQA user.
	reset()
	userID := pkg.NewUUID()
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo Lan", ExternalID: "pz-" + tenant[:8],
		IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	personalStaff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, ZaloUserID: "pz-uid-chau", UserID: userID, Name: "Châu", Status: "active", CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&personal).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&personalStaff).Error; err != nil {
		t.Fatal(err)
	}
	db.DB.Model(&models.ZaloWhitelist{}).Where("id = ?", chau.ID).Update("user_id", userID)
	viaUser := newWork("Việc từ Zalo cá nhân", func(w *models.CustomerCase) {
		w.ChannelID, w.AssigneeWhitelistID, w.AssigneeID = personal.ID, personalStaff.ID, userID
	})
	if !NotifyNewInternalWork(ctx, personal, settings, viaUser) || sender.dms["uid-chau"] == "" || sender.dms["pz-uid-chau"] != "" {
		t.Fatalf("personal assignee: dms=%v groups=%v", sender.dms, sender.groups)
	}

	// Saving the setting checks every recipient.
	if err := ValidateInternalWorkAlertTargets(ctx, oa, settings, map[string]any{}); err != nil {
		t.Fatalf("valid setting rejected: %v", err)
	}
	for name, bad := range map[string]InternalWorkAlertSettings{
		"customer group":    {DefaultGroupID: customer.ID},
		"inactive employee": {Streams: []InternalWorkStream{{Key: "x", Name: "X", StaffID: off.ID}}},
		"unknown group":     {DefaultGroupID: pkg.NewUUID()},
	} {
		if ValidateInternalWorkAlertTargets(ctx, oa, bad, map[string]any{}) == nil {
			t.Errorf("%s accepted", name)
		}
	}

	// Handover work is announced only when the channel asks for it.
	if _, _, ok := internalWorkAlertsFor(ctx, tenant, oa.ID, true); ok {
		t.Fatal("handover work announced without include_handover")
	}
	if _, _, ok := internalWorkAlertsFor(ctx, tenant, oa.ID, false); !ok {
		t.Fatal("enabled channel not announced")
	}
}

func TestMySQLPersonalSessionIssuesReachHandoverRecipient(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	sender := &fakeAIFailureSender{groups: map[string]string{}, dms: map[string]string{}}
	savedSender := aiFailureSenderFor
	aiFailureSenderFor = func(models.Channel) (aiFailureSender, error) { return sender, nil }
	t.Cleanup(func() {
		aiFailureSenderFor = savedSender
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.NotificationLog{})
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "oa-" + tenant[:8], IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "uid-hung", Name: "Hùng", Status: "active", CreatedAt: now, UpdatedAt: now}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "CSKH", ZaloGroupID: "zg-cskh", ChannelID: oa.ID, CreatedAt: now, UpdatedAt: now}
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo Lan", ExternalID: "pz-" + tenant[:8], IsActive: true,
		CredentialsEncrypted: []byte("x"), Metadata: `{"personal_zalo_handover_staff_id":"` + staff.ID + `"}`, CreatedAt: now, UpdatedAt: now}
	for _, row := range []interface{}{&oa, &staff, &group, &personal} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	alert := SessionIssueAlert{TenantID: tenant, Channel: personal, SessionID: "s1", CustomerName: "Chị Mai",
		Issues: []SessionIssue{{Type: "delivery", Severity: "high", Detail: "giao trễ"}}, SubjectType: "user", SubjectID: "u1"}
	if !NotifyPersonalSessionIssues(context.Background(), alert) || !strings.Contains(sender.dms["uid-hung"], "giao trễ") {
		t.Fatalf("handover employee did not get the alert: %v", sender.dms)
	}
	alert.Channel.Metadata = `{"handover_alert_group_id":"` + group.ID + `"}`
	if !NotifyPersonalSessionIssues(context.Background(), alert) || sender.groups["zg-cskh"] == "" {
		t.Fatalf("handover group did not get the alert: %v", sender.groups)
	}
	delete(sender.groups, "zg-cskh")
	alert.SubjectType, alert.SubjectID = "group", "zg-cskh"
	if NotifyPersonalSessionIssues(context.Background(), alert) || len(sender.groups) != 0 {
		t.Fatal("alert went back into the session's own group")
	}
	alert.Channel.Metadata = `{}`
	if NotifyPersonalSessionIssues(context.Background(), alert) {
		t.Fatal("a channel without a handover recipient alerted")
	}
}
