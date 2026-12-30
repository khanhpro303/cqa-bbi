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

func TestDongNghiepDeliveryErrorClassification(t *testing.T) {
	for _, text := range []string{
		"zalo send message api error -201: permission denied",
		"403 forbidden",
		"invalid recipient",
	} {
		if dongNghiepDeliveryUnconfirmed(errors.New(text)) {
			t.Errorf("%q is a confirmed rejection", text)
		}
	}
	for _, text := range []string{
		"context deadline exceeded",
		"read tcp: connection reset by peer",
		"Zalo did not confirm direct message delivery",
	} {
		if !dongNghiepDeliveryUnconfirmed(errors.New(text)) {
			t.Errorf("%q has an uncertain delivery result", text)
		}
	}
}

func TestDongNghiepOccurrenceKeyKeepsRetriesIdempotent(t *testing.T) {
	schedule := models.InternalWorkReminderSchedule{ID: "schedule", Version: 4, RunCount: 2}
	if got := dongNghiepOccurrenceKey(schedule); got != "schedule:v4:r3" {
		t.Fatalf("occurrence key = %q", got)
	}
}

func TestDongNghiepAssignedBodyUsesReceiptLanguage(t *testing.T) {
	work := models.CustomerCase{WorkRef: "IW-001", Title: "Gửi CTKM"}
	body := dongNghiepReminderBody(context.Background(),
		models.InternalWorkReminderSchedule{Kind: "assigned"}, work, models.ManagedInternalWork{}, dongNghiepDestination{})
	if !strings.Contains(body, "Bạn được giao việc") || !strings.Contains(body, "phản hồi khi đã nhận việc") ||
		strings.Contains(body, "Bạn đã xong chưa?") {
		t.Fatalf("assigned body:\n%s", body)
	}
}

type fakeDongNghiepReminderSender struct {
	recipients []string
	messages   []string
	err        error
}

func (s *fakeDongNghiepReminderSender) SendTextMessage(_ context.Context, recipient, message string) error {
	s.recipients = append(s.recipients, recipient)
	s.messages = append(s.messages, message)
	return s.err
}

func TestMySQLDongNghiepReminderSkipsCompletedMiaAndSendsThreePDFsOnlyToChau(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	now := time.Now().UTC().Truncate(time.Second)
	creatorUser, miaUser, chauUser := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	tenantRow := models.Tenant{ID: tenant, Name: "Đồng nghiệp test", Slug: "dong-nghiep-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}
	creator := models.User{ID: creatorUser, Email: creatorUser + "@test.invalid", PasswordHash: "test", Name: "Quản lý", CreatedAt: now, UpdatedAt: now}
	mia := models.User{ID: miaUser, Email: miaUser + "@test.invalid", PasswordHash: "test", Name: "Mia Mỹ Anh", CreatedAt: now, UpdatedAt: now}
	chau := models.User{ID: chauUser, Email: chauUser + "@test.invalid", PasswordHash: "test", Name: "Châu Châu", CreatedAt: now, UpdatedAt: now}
	oa := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA test",
		ExternalID: "oa-" + tenant[:8], CredentialsEncrypted: []byte("test"), IsActive: true,
		Metadata: "{}", CreatedAt: now, UpdatedAt: now,
	}
	miaWhitelist := models.ZaloWhitelist{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, UserID: miaUser,
		ZaloUserID: "uid-mia", Name: "Bbi Mia Mỹ Anh", Status: "active", CreatedAt: now, UpdatedAt: now,
	}
	chauWhitelist := models.ZaloWhitelist{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, UserID: chauUser,
		ZaloUserID: "uid-chau", Name: "Bbi - Châu Châu", Status: "active", CreatedAt: now, UpdatedAt: now,
	}
	batchID := pkg.NewUUID()
	dueAt := now.Add(30 * time.Minute)
	miaCase := reminderTestWork(tenant, oa.ID, batchID, miaWhitelist, "resolved", now)
	chauCase := reminderTestWork(tenant, oa.ID, batchID, chauWhitelist, "open", now)
	miaManaged := reminderTestManaged(miaCase, batchID, creatorUser, dueAt, now)
	chauManaged := reminderTestManaged(chauCase, batchID, creatorUser, dueAt, now)
	miaSchedule := reminderTestSchedule(tenant, miaCase.ID, now)
	chauSchedule := reminderTestSchedule(tenant, chauCase.ID, now)

	rows := []any{
		&tenantRow, &creator, &mia, &chau,
		&models.UserTenant{TenantID: tenant, UserID: creatorUser, Role: "owner", Permissions: "{}"},
		&models.UserTenant{TenantID: tenant, UserID: miaUser, Role: "member", Permissions: "{}"},
		&models.UserTenant{TenantID: tenant, UserID: chauUser, Role: "member", Permissions: "{}"},
		&oa, &miaWhitelist, &chauWhitelist, &miaCase, &chauCase, &miaManaged, &chauManaged, &miaSchedule, &chauSchedule,
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"CTKM_KM2702.pdf", "CTKM_KM2701.pdf", "CTKM_KM2612.pdf"} {
		item := models.InternalWorkAttachment{
			ID: strings.Repeat(string(rune('a'+i)), 32), TenantID: tenant, CaseID: chauCase.ID,
			MessageID: "message-" + name, Type: "file", Name: name, SourceURL: "https://files.test/" + name,
			CreatedAt: now.Add(time.Duration(i) * time.Second),
		}
		if err := db.DB.Create(&item).Error; err != nil {
			t.Fatal(err)
		}
	}

	fake := &fakeDongNghiepReminderSender{}
	savedSender := dongNghiepReminderSenderFor
	dongNghiepReminderSenderFor = func(models.Channel) (dongNghiepReminderSender, error) { return fake, nil }
	t.Cleanup(func() {
		dongNghiepReminderSenderFor = savedSender
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkReminderDelivery{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkReminderSchedule{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkAttachment{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ManagedInternalWork{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.UserTenant{})
		db.DB.Where("id IN ?", []string{creatorUser, miaUser, chauUser}).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	scheduler := &Scheduler{}
	scheduler.dispatchDongNghiepReminders()
	if len(fake.recipients) != 1 || fake.recipients[0] != "uid-chau" {
		t.Fatalf("recipients = %v; want only Châu", fake.recipients)
	}
	message := fake.messages[0]
	for _, expected := range []string{
		"KM2702, KM2701, KM2612",
		"CTKM_KM2702.pdf",
		"CTKM_KM2701.pdf",
		"CTKM_KM2612.pdf",
		"Bạn đã xong chưa?",
	} {
		if !strings.Contains(message, expected) {
			t.Errorf("message missing %q:\n%s", expected, message)
		}
	}

	var miaDelivery, chauDelivery models.InternalWorkReminderDelivery
	if err := db.DB.Where("schedule_id = ?", miaSchedule.ID).Take(&miaDelivery).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Where("schedule_id = ?", chauSchedule.ID).Take(&chauDelivery).Error; err != nil {
		t.Fatal(err)
	}
	if miaDelivery.Status != "skipped" || chauDelivery.Status != "sent" {
		t.Fatalf("delivery statuses: Mia=%q Châu=%q", miaDelivery.Status, chauDelivery.Status)
	}
	var schedules []models.InternalWorkReminderSchedule
	if err := db.DB.Where("id IN ?", []string{miaSchedule.ID, chauSchedule.ID}).Find(&schedules).Error; err != nil {
		t.Fatal(err)
	}
	for _, schedule := range schedules {
		if schedule.IsActive {
			t.Errorf("schedule %s stayed active", schedule.ID)
		}
	}

	scheduler.dispatchDongNghiepReminders()
	if len(fake.recipients) != 1 {
		t.Fatalf("completed occurrence sent twice: %v", fake.recipients)
	}

	// Simulate completion after the dispatcher prepared the message but before
	// the outbound call. The just-in-time guard must leave a durable skipped
	// receipt and never invoke the sender.
	raceCase := reminderTestWork(tenant, oa.ID, batchID, chauWhitelist, "open", now)
	raceManaged := reminderTestManaged(raceCase, batchID, creatorUser, dueAt, now)
	raceSchedule := reminderTestSchedule(tenant, raceCase.ID, now)
	for _, row := range []any{&raceCase, &raceManaged, &raceSchedule} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	dongNghiepReminderSenderFor = func(models.Channel) (dongNghiepReminderSender, error) {
		if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", raceCase.ID).
			Update("status", "resolved").Error; err != nil {
			t.Fatal(err)
		}
		return fake, nil
	}
	scheduler.dispatchDongNghiepReminders()
	if len(fake.recipients) != 1 {
		t.Fatalf("completion race still sent: %v", fake.recipients)
	}
	var raceDelivery models.InternalWorkReminderDelivery
	if err := db.DB.Where("schedule_id = ?", raceSchedule.ID).Take(&raceDelivery).Error; err != nil {
		t.Fatal(err)
	}
	if raceDelivery.Status != "skipped" {
		t.Fatalf("completion race delivery status = %q", raceDelivery.Status)
	}

	// Zalo keeps refusing the same recipient (for example an employee who
	// never followed the OA). The bot tries three times, records why in the
	// card history and stops calling Zalo for that occurrence.
	refusedCase := reminderTestWork(tenant, oa.ID, batchID, chauWhitelist, "open", now)
	refusedManaged := reminderTestManaged(refusedCase, batchID, creatorUser, dueAt, now)
	refusedSchedule := reminderTestSchedule(tenant, refusedCase.ID, now)
	for _, row := range []any{&refusedCase, &refusedManaged, &refusedSchedule} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	refusing := &fakeDongNghiepReminderSender{err: errors.New("zalo send message api error -230: user has not interacted with the OA")}
	dongNghiepReminderSenderFor = func(models.Channel) (dongNghiepReminderSender, error) { return refusing, nil }
	for attempt := 1; attempt <= 4; attempt++ {
		past := time.Now().Add(-time.Second)
		if err := db.DB.Model(&models.InternalWorkReminderSchedule{}).Where("id = ? AND is_active = ?", refusedSchedule.ID, true).
			Update("next_run_at", past).Error; err != nil {
			t.Fatal(err)
		}
		scheduler.dispatchDongNghiepReminders()
	}
	if len(refusing.recipients) != dongNghiepReminderMaxAttempts {
		t.Fatalf("refused reminder sent %d times, want %d", len(refusing.recipients), dongNghiepReminderMaxAttempts)
	}
	var refusedDelivery models.InternalWorkReminderDelivery
	if err := db.DB.Where("schedule_id = ?", refusedSchedule.ID).Take(&refusedDelivery).Error; err != nil {
		t.Fatal(err)
	}
	var refusedAfter models.InternalWorkReminderSchedule
	if err := db.DB.Where("id = ?", refusedSchedule.ID).Take(&refusedAfter).Error; err != nil {
		t.Fatal(err)
	}
	if refusedDelivery.Status != "failed" || refusedDelivery.AttemptCount != dongNghiepReminderMaxAttempts || refusedAfter.IsActive {
		t.Fatalf("refused delivery = %s attempts %d, schedule active=%v", refusedDelivery.Status, refusedDelivery.AttemptCount, refusedAfter.IsActive)
	}
	var notes int64
	if err := db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND text LIKE ?", refusedCase.ID, "Không gửi được tin nhắc việc sau 3 lần thử%").
		Count(&notes).Error; err != nil || notes != 1 {
		t.Fatalf("refusal history notes = %d, err=%v", notes, err)
	}
}

func reminderTestWork(tenant, channel, batch string, staff models.ZaloWhitelist, status string, now time.Time) models.CustomerCase {
	return models.CustomerCase{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, CaseKind: "internal_work",
		WorkRef: pkg.NewUUID()[:12], WorkSource: "dong_nghiep", SubjectType: "user", SubjectID: "assigner",
		ReporterName: "Quản lý", Type: "staff_request", Severity: "medium",
		Title:  "Thông báo 3 CTKM cho khách phụ trách",
		Detail: "Thông báo khách về KM2702, KM2701, KM2612",
		Images: "[]", Status: status, Source: "staff",
		AssigneeID: staff.UserID, AssigneeWhitelistID: staff.ID, AssigneeZaloID: staff.ZaloUserID, AssigneeName: staff.Name,
		CreatedAt: now, UpdatedAt: now,
	}
}

func reminderTestManaged(work models.CustomerCase, batch, creator string, dueAt, now time.Time) models.ManagedInternalWork {
	return models.ManagedInternalWork{
		CaseID: work.ID, TenantID: work.TenantID, BatchID: batch, CreatorUserID: creator,
		DueAt: &dueAt, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
}

func reminderTestSchedule(tenant, caseID string, now time.Time) models.InternalWorkReminderSchedule {
	runAt := now.Add(-time.Second)
	return models.InternalWorkReminderSchedule{
		ID: pkg.NewUUID(), TenantID: tenant, CaseID: caseID, Kind: "reminder", NextRunAt: &runAt,
		MaxRuns: 1, IsActive: true, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
}
