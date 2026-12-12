package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The manager who assigned work hears back without asking: one message per
// round of updates, and who is not done at the deadline.
func TestMySQLDongNghiepManagerReports(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	ctx := context.Background()
	// Updates are made "two minutes ago" so the one-minute grouping is due
	// for the dispatcher, which runs on the real clock.
	now := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
	managerUser, miaUser, chauUser := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA test",
		ExternalID: "oa-" + tenant[:8], CredentialsEncrypted: []byte("test"), IsActive: true, Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	rows := []any{
		&models.Tenant{ID: tenant, Name: "Đồng nghiệp báo cáo", Slug: "dn-report-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&oa,
	}
	whitelist := map[string]string{}
	for _, person := range []struct{ id, name, uid, role string }{
		{managerUser, "Chị Linh", "uid-manager", "owner"}, {miaUser, "Bbi Mia Mỹ Anh", "uid-mia", "member"}, {chauUser, "Bbi - Châu Châu", "uid-chau", "member"},
	} {
		whitelistID := pkg.NewUUID()
		whitelist[person.id] = whitelistID
		rows = append(rows,
			&models.User{ID: person.id, Email: person.id + "@test.invalid", PasswordHash: "test", Name: person.name, CreatedAt: now, UpdatedAt: now},
			&models.UserTenant{TenantID: tenant, UserID: person.id, Role: person.role, Permissions: "{}"},
			&models.ZaloWhitelist{ID: whitelistID, TenantID: tenant, ChannelID: oa.ID, UserID: person.id, ZaloUserID: person.uid,
				Name: person.name, Status: "active", CreatedAt: now, UpdatedAt: now})
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	fake := &fakeDongNghiepReminderSender{}
	savedSender := dongNghiepReminderSenderFor
	dongNghiepReminderSenderFor = func(models.Channel) (dongNghiepReminderSender, error) { return fake, nil }
	t.Cleanup(func() {
		dongNghiepReminderSenderFor = savedSender
		for _, model := range []any{&models.InternalWorkManagerReport{}, &models.CustomerCaseEvent{}, &models.InternalWorkReminderDelivery{},
			&models.InternalWorkReminderSchedule{}, &models.ManagedInternalWork{}, &models.InternalWorkBatch{}, &models.CustomerCase{},
			&models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id IN ?", []string{managerUser, miaUser, chauUser}).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	due := now.Add(time.Hour)
	created, err := casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{
		TenantID: tenant, CreatorUserID: managerUser, IdempotencyKey: "report-test", Title: "Báo khách 3 CTKM KM2702, KM2701, KM2612",
		Detail: "Hạn 15:00 hôm nay.", DueAt: &due, At: now, SourceChannelID: oa.ID,
		AssigneeWhitelistIDs:   []string{whitelist[miaUser], whitelist[chauUser]},
		ExpectedWhitelistUsers: map[string]string{whitelist[miaUser]: miaUser, whitelist[chauUser]: chauUser},
	})
	if err != nil || len(created.Work) != 2 {
		t.Fatalf("batch = %+v err=%v", created, err)
	}
	work := map[string]casework.ManagedWorkView{}
	var updateBy func(actor, owner, status, note string, eta *time.Time)
	for _, item := range created.Work {
		work[item.AssigneeID] = item
	}
	scheduler := &Scheduler{}
	managerMessages := func() []string {
		var out []string
		for i, recipient := range fake.recipients {
			if recipient == "uid-manager" {
				out = append(out, fake.messages[i])
			}
		}
		return out
	}
	scheduler.dispatchDongNghiepReminders()
	if got := managerMessages(); len(got) != 0 {
		t.Fatalf("manager told before any update: %q", got)
	}
	if body := strings.Join(fake.messages, "\n---\n"); !strings.Contains(body, "Bạn được giao việc") || !strings.Contains(body, "Người giao: Chị Linh") {
		t.Fatalf("assigned messages:\n%s", body)
	}

	updateBy = func(actor, owner, status, note string, eta *time.Time) {
		t.Helper()
		current, err := casework.GetManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenant, UserID: actor}, work[owner].ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := casework.UpdateManagedProgress(ctx, casework.ManagedProgressInput{TenantID: tenant, UserID: actor,
			CaseID: current.ID, Version: current.Version, Status: status, Note: note, ETA: eta, At: now}); err != nil {
			t.Fatal(err)
		}
	}
	update := func(userID, status, note string, eta *time.Time) { updateBy(userID, userID, status, note, eta) }
	update(miaUser, "resolved", "", nil)
	scheduler.dispatchDongNghiepReminders()
	got := managerMessages()
	if len(got) != 1 || !strings.Contains(got[0], "Cập nhật việc: Báo khách 3 CTKM") ||
		!strings.Contains(got[0], "• Bbi Mia Mỹ Anh · Đã xong") || !strings.Contains(got[0], "đã xong 1/2") ||
		strings.Contains(got[0], "Tất cả đã xong") {
		t.Fatalf("progress report = %q", got)
	}
	scheduler.dispatchDongNghiepReminders()
	if len(managerMessages()) != 1 {
		t.Fatalf("progress report sent twice: %q", managerMessages())
	}

	eta := now.Add(50 * time.Minute)
	update(chauUser, "in_progress", "còn 2 khách chưa nghe máy", &eta)
	scheduler.dispatchDongNghiepReminders()
	got = managerMessages()
	if len(got) != 2 || !strings.Contains(got[1], "Bbi - Châu Châu · Đang làm · dự kiến") ||
		!strings.Contains(got[1], "“còn 2 khách chưa nghe máy”") {
		t.Fatalf("second progress report = %q", got)
	}

	// The deadline comes with Châu still working.
	if err := db.DB.Model(&models.InternalWorkManagerReport{}).Where("tenant_id = ? AND kind = ?", tenant, casework.ManagedReportDue).
		Update("next_run_at", now).Error; err != nil {
		t.Fatal(err)
	}
	scheduler.dispatchDongNghiepReminders()
	got = managerMessages()
	if len(got) != 3 || !strings.Contains(got[2], "Tới hạn") || !strings.Contains(got[2], "Đã xong 1/2. Chưa xong:") ||
		!strings.Contains(got[2], "Bbi - Châu Châu") || strings.Contains(got[2], "Bbi Mia Mỹ Anh") {
		t.Fatalf("due report = %q", got)
	}

	// The manager updating their own work tells nobody; Châu finishing does.
	updateBy(managerUser, chauUser, "", "Đã nhắc Châu qua điện thoại", nil)
	update(chauUser, "resolved", "", nil)
	scheduler.dispatchDongNghiepReminders()
	got = managerMessages()
	if len(got) != 4 || !strings.Contains(got[3], "✅ Tất cả đã xong.") || strings.Contains(got[3], "Đã nhắc Châu") {
		t.Fatalf("final report = %q", got)
	}
	var reports []models.InternalWorkManagerReport
	if err := db.DB.Where("tenant_id = ?", tenant).Find(&reports).Error; err != nil {
		t.Fatal(err)
	}
	for _, report := range reports {
		if report.NextRunAt != nil || report.LastStatus != "sent" {
			t.Fatalf("report left owed: %+v", report)
		}
	}
}
