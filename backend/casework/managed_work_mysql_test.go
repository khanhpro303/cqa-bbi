package casework_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestManagedWorkMiaChauMySQL(t *testing.T) {
	connectMySQL(t)
	tables := []any{
		&models.User{}, &models.Tenant{}, &models.UserTenant{}, &models.Channel{}, &models.ZaloWhitelist{},
		&models.InternalWorkStaffProfile{}, &models.InternalWorkAssignmentGrant{},
		&models.InternalWorkBatch{}, &models.ManagedInternalWork{}, &models.InternalWorkAttachment{},
		&models.InternalWorkReminderSchedule{}, &models.InternalWorkReminderDelivery{}, &models.InternalWorkManagerReport{},
	}
	if err := db.DB.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenant := pkg.NewUUID()
	oa := pkg.NewUUID()
	manager, mia, chau, member := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{}, &models.ManagedInternalWork{},
			&models.InternalWorkAttachment{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.InternalWorkBatch{},
			&models.InternalWorkAssignmentGrant{}, &models.InternalWorkStaffProfile{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{manager, mia, chau, member}).Delete(&models.User{})
	})
	insert(&models.Tenant{ID: tenant, Name: "Test Đồng nghiệp", Slug: "work-" + tenant, Settings: "{}"})
	insert(&models.Channel{ID: oa, TenantID: tenant, Name: "OA nội bộ thử nghiệm", ChannelType: "zalo_oa", Metadata: "{}", CredentialsEncrypted: []byte("test")})
	for id, name := range map[string]string{manager: "Quản lý", mia: "Bbi Mia Mỹ Anh", chau: "Bbi - Châu Châu", member: "Nhân viên"} {
		insert(&models.User{ID: id, Name: name, Email: id + "@example.test"})
		insert(&models.UserTenant{TenantID: tenant, UserID: id, Role: "member"})
	}
	miaWL, chauWL := pkg.NewUUID(), pkg.NewUUID()
	insert(&models.ZaloWhitelist{ID: miaWL, TenantID: tenant, ChannelID: oa, UserID: mia, Name: "Bbi Mia Mỹ Anh", ZaloUserID: "20001", Status: "active"})
	insert(&models.ZaloWhitelist{ID: chauWL, TenantID: tenant, ChannelID: oa, UserID: chau, Name: "Bbi - Châu Châu", ZaloUserID: "20002", Status: "active"})
	insert(&models.InternalWorkStaffProfile{TenantID: tenant, UserID: mia, ManagerUserID: manager})
	insert(&models.InternalWorkAssignmentGrant{TenantID: tenant, GrantorUserID: manager, AssigneeUserID: chau})

	vn := time.FixedZone("UTC+7", 7*60*60)
	at := time.Date(2026, 12, 12, 14, 0, 0, 0, vn)
	due := at.Add(time.Hour)
	remind := due.Add(-30 * time.Minute)
	files := []models.WorkAttachmentSource{
		{MessageID: "101", Type: "file", Name: "KM2702.pdf", URL: "https://file.zalo.me/KM2702.pdf"},
		{MessageID: "101", Type: "file", Name: "KM2701.pdf", URL: "https://file.zalo.me/KM2701.pdf"},
		{MessageID: "101", Type: "file", Name: "KM2612.pdf", URL: "https://file.zalo.me/KM2612.pdf"},
	}
	input := casework.ManagedCreateInput{
		TenantID: tenant, CreatorUserID: manager, IdempotencyKey: "test-mia-chau", At: at,
		Title: "Thông báo KM2702, KM2701 và KM2612", AssigneeWhitelistIDs: []string{miaWL, chauWL},
		ExpectedWhitelistUsers: map[string]string{miaWL: mia, chauWL: chau}, DueAt: &due, RemindAt: &remind, Attachments: files,
	}
	forbidden := input
	forbidden.CreatorUserID = member
	if _, err := casework.CreateManagedBatch(ctx, forbidden); !errors.Is(err, casework.ErrManagedForbidden) {
		t.Fatalf("ungranted actor error = %v", err)
	}
	stale := input
	stale.ExpectedWhitelistUsers = map[string]string{miaWL: mia, chauWL: member}
	if _, err := casework.CreateManagedBatch(ctx, stale); !errors.Is(err, casework.ErrManagedRecipient) {
		t.Fatalf("relinked identity error = %v", err)
	}
	eligible, err := casework.ListAssignableManagedStaff(ctx, tenant, manager)
	if err != nil || len(eligible) != 2 {
		t.Fatalf("assignable = %+v, %v", eligible, err)
	}
	created, err := casework.CreateManagedBatch(ctx, input)
	if err != nil || len(created.Work) != 2 || created.Repeated {
		t.Fatalf("create = %+v, %v", created, err)
	}
	replay, err := casework.CreateManagedBatch(ctx, input)
	if err != nil || len(replay.Work) != 2 || !replay.Repeated || replay.BatchID != created.BatchID {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	for _, work := range replay.Work {
		if work.AttachmentCount != 3 || work.NextReminderAt == nil || !work.NextReminderAt.Equal(remind) || !work.DueAt.Equal(due) {
			t.Fatalf("work attachments and schedule = %+v", work)
		}
	}

	managerScope := casework.ManagedWorkScope{TenantID: tenant, UserID: manager}
	found, err := casework.FindManagedWork(ctx, managerScope, "KM2702")
	if err != nil || len(found) != 2 || !found[0].CanProgress {
		t.Fatalf("manager lookup = %+v, %v", found, err)
	}
	miaCases, err := casework.ListManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenant, UserID: mia})
	if err != nil || len(miaCases) != 1 || miaCases[0].AssigneeID != mia {
		t.Fatalf("Mia board = %+v, %v", miaCases, err)
	}
	var chauCase casework.ManagedWorkView
	for _, work := range found {
		if work.AssigneeID == chau {
			chauCase = work
		}
	}
	if _, err := casework.GetManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenant, UserID: mia}, chauCase.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("Mia read Châu card error = %v", err)
	}
	progress := casework.ManagedProgressInput{TenantID: tenant, UserID: mia, CaseID: miaCases[0].ID, Status: "resolved", Version: 1, At: at.Add(time.Minute)}
	miaDone, err := casework.UpdateManagedProgress(ctx, progress)
	if err != nil || miaDone.Status != "resolved" || miaDone.NextReminderAt != nil || miaDone.Version != 2 {
		t.Fatalf("Mia done = %+v, %v", miaDone, err)
	}
	if _, err := casework.UpdateManagedProgress(ctx, progress); !errors.Is(err, casework.ErrManagedConflict) {
		t.Fatalf("stale move error = %v", err)
	}
	eta := due.Add(-10 * time.Minute)
	chauETA, err := casework.UpdateManagedProgress(ctx, casework.ManagedProgressInput{
		TenantID: tenant, UserID: chau, CaseID: chauCase.ID, Version: 1, Status: "in_progress", ETA: &eta, At: at.Add(time.Minute),
	})
	if err != nil || chauETA.Status != "in_progress" || chauETA.ETA == nil || !chauETA.ETA.Equal(eta) ||
		chauETA.DueAt == nil || !chauETA.DueAt.Equal(due) || chauETA.NextReminderAt == nil || !chauETA.NextReminderAt.Equal(remind) {
		t.Fatalf("Châu ETA = %+v, %v", chauETA, err)
	}
}
