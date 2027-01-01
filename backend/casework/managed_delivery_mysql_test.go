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
)

func TestManagedWorkRoutesAndReminderOverrideMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(
		&models.User{}, &models.Tenant{}, &models.UserTenant{}, &models.Channel{}, &models.ZaloWhitelist{},
		&models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{},
		&models.InternalWorkStaffProfile{}, &models.InternalWorkAssignmentGrant{},
		&models.InternalWorkBatch{}, &models.ManagedInternalWork{}, &models.InternalWorkDeadline{}, &models.InternalWorkAttachment{},
		&models.InternalWorkReminderSchedule{}, &models.InternalWorkReminderDelivery{}, &models.InternalWorkManagerReport{},
	); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenant, person, oa, manager, staff := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	at := time.Now().UTC().Truncate(time.Second)
	due, remind := at.Add(time.Hour), at.Add(20*time.Minute)
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{}, &models.InternalWorkManagerReport{},
			&models.ManagedInternalWork{}, &models.InternalWorkAttachment{}, &models.CustomerCaseEvent{}, &models.CustomerCase{},
			&models.InternalWorkBatch{}, &models.InternalWorkAssignmentGrant{}, &models.InternalWorkStaffProfile{},
			&models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{manager, staff}).Delete(&models.User{})
	})
	insert(&models.Tenant{ID: tenant, Name: "Test bot destinations", Slug: "target-" + tenant, Settings: "{}"})
	for _, account := range []models.Channel{
		{ID: person, TenantID: tenant, Name: "Personal", ChannelType: "personal_zalo_import", ExternalID: "31001", Metadata: `{"chatbot_mode":"chatbot"}`, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("test")},
		{ID: oa, TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "41001", Metadata: "{}", CredentialsEncrypted: []byte("test")},
	} {
		insert(&account)
	}
	for _, person := range []struct{ id, name, role string }{{manager, "Quản lý", "admin"}, {staff, "Châu", "member"}} {
		insert(&models.User{ID: person.id, Name: person.name, Email: person.id + "@example.test"})
		insert(&models.UserTenant{TenantID: tenant, UserID: person.id, Role: person.role})
	}
	addWhitelist := func(bot, user, uid string) models.ZaloWhitelist {
		w := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot, UserID: user, ZaloUserID: uid, Status: "active"}
		insert(&w)
		return w
	}
	approve := func(uid string) {
		insert(&models.PersonalZaloThreadApproval{ChannelID: person, AccountExternalID: "31001", ThreadType: "user",
			ThreadID: uid, Status: "approved", Present: true, FirstSeenAt: at})
	}
	addWhitelist(person, manager, "31002")
	staffPersonal := addWhitelist(person, staff, "31003")
	if err := db.DB.Model(&staffPersonal).Update("name", "Bbi - Châu Châu").Error; err != nil {
		t.Fatal(err)
	}
	approve("31002")
	approve("31003")
	eligible, err := casework.ListAssignableManagedStaffForChannel(ctx, tenant, manager, person)
	if err != nil || len(eligible) != 2 || eligible[0].UserID != staff || eligible[0].Name != "Bbi - Châu Châu" {
		t.Fatalf("personal candidates = %+v, %v", eligible, err)
	}
	preview, err := casework.ResolveManagedWorkDeliveryTarget(ctx, tenant, person, staff)
	if err != nil || preview.RecipientID != "31003" || preview.IdentityID != staffPersonal.ID {
		t.Fatalf("personal preview = %+v, %v", preview, err)
	}
	input := casework.ManagedCreateInput{
		TenantID: tenant, CreatorUserID: manager, IdempotencyKey: "personal",
		SourceChannelID: person, SourceThreadType: "user", SourceThreadID: "31002",
		Title: "Thông báo ảnh cho nhóm S056", AssigneeUserIDs: []string{staff}, At: at, DueAt: &due, RemindAt: &remind,
		ExpectedAssignmentTargets: map[string]models.ManagedWorkDeliveryTarget{staff: preview},
	}
	bogusSource := input
	bogusSource.SourceThreadID = "31003"
	if _, err := casework.CreateManagedBatch(ctx, bogusSource); !errors.Is(err, casework.ErrManagedRecipient) {
		t.Fatalf("wrong report peer error = %v", err)
	}
	created, err := casework.CreateManagedBatch(ctx, input)
	if err != nil || len(created.Work) != 1 {
		t.Fatalf("create = %+v, %v", created, err)
	}
	work := created.Work[0]
	if work.AssigneeID != staff || work.AssigneeZaloID != "" || work.AssignmentChannelID != person ||
		work.ReminderChannelID != "" || work.NextReminderAt == nil || !work.NextReminderAt.Equal(remind) {
		t.Fatalf("personal work = %+v", work)
	}
	var batch models.InternalWorkBatch
	if err := db.DB.First(&batch, "id = ?", created.BatchID).Error; err != nil || batch.ReportTarget == nil ||
		batch.ReportTarget.ChannelID != person || batch.ReportTarget.RecipientID != "31002" {
		t.Fatalf("report recipient = %+v, %v", batch.ReportTarget, err)
	}
	var managed models.ManagedInternalWork
	if err := db.DB.First(&managed, "case_id = ?", work.ID).Error; err != nil || managed.AssignmentTarget == nil ||
		*managed.AssignmentTarget != preview || managed.ReminderTarget != nil {
		t.Fatalf("assignment snapshot = %+v, %v", managed, err)
	}

	reminder := casework.ManagedReminderInput{TenantID: tenant, UserID: manager, CaseID: work.ID, Version: work.Version, At: at.Add(time.Minute), ReminderChannelID: &oa}
	if _, err := casework.UpdateManagedReminder(ctx, reminder); !errors.Is(err, casework.ErrManagedRecipient) {
		t.Fatalf("OA without linked recipient error = %v", err)
	}
	staffOA := addWhitelist(oa, staff, "41003")
	addWhitelist(oa, manager, "41002")
	schedule := db.DB.Model(&models.InternalWorkReminderSchedule{}).Where("case_id = ? AND kind = ?", work.ID, "reminder")
	if err := schedule.Updates(map[string]any{"claim_token": "test-claim", "claimed_until": at.Add(5 * time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := casework.UpdateManagedReminder(ctx, reminder); !errors.Is(err, casework.ErrManagedConflict) {
		t.Fatalf("retarget active claim error = %v", err)
	}
	if err := schedule.Updates(map[string]any{"claim_token": "", "claimed_until": nil}).Error; err != nil {
		t.Fatal(err)
	}
	changed, err := casework.UpdateManagedReminder(ctx, reminder)
	if err != nil || changed.AssignmentChannelID != person || changed.ReminderChannelID != oa ||
		changed.NextReminderAt == nil || !changed.NextReminderAt.Equal(remind) {
		t.Fatalf("cross-channel reminder = %+v, %v", changed, err)
	}
	if err := db.DB.First(&managed, "case_id = ?", work.ID).Error; err != nil || managed.ReminderTarget == nil ||
		managed.ReminderTarget.RecipientID != "41003" || managed.AssignmentTarget.RecipientID != "31003" {
		t.Fatalf("stored independent targets = %+v, %v", managed, err)
	}
	empty := ""
	reminder.ReminderChannelID, reminder.Version = &empty, changed.Version
	reset, err := casework.UpdateManagedReminder(ctx, reminder)
	if err != nil || reset.ReminderChannelID != "" || reset.NextReminderAt == nil || !reset.NextReminderAt.Equal(remind) {
		t.Fatalf("reset reminder channel = %+v, %v", reset, err)
	}
	var resetManaged models.ManagedInternalWork
	if err := db.DB.First(&resetManaged, "case_id = ?", work.ID).Error; err != nil || resetManaged.ReminderTarget != nil {
		t.Fatalf("override was not cleared from storage = %+v, %v", resetManaged.ReminderTarget, err)
	}
	done, err := casework.UpdateManagedProgress(ctx, casework.ManagedProgressInput{
		TenantID: tenant, UserID: staff, CaseID: work.ID, Version: reset.Version, At: at.Add(2 * time.Minute), Status: "resolved",
	})
	if err != nil || done.Status != "resolved" || done.NextReminderAt != nil {
		t.Fatalf("personal assignee progress = %+v, %v", done, err)
	}

	// A verified personal staff link may refer to an OA whitelist row, but
	// the DM still uses the peer on the personal bot. The old snapshot is
	// invalid after withdrawal and must never resolve to the replacement.
	if err := db.DB.Model(&staffPersonal).Update("status", "pending").Error; err != nil {
		t.Fatal(err)
	}
	newPeer := "31004"
	approve(newPeer)
	insert(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: person, AccountExternalID: "31001",
		Kind: "staff", TargetID: staffOA.ID, SenderID: &newPeer, VerifiedAt: &at, ExpiresAt: due})
	if _, err := casework.CurrentManagedWorkDeliveryTarget(ctx, tenant, staff, preview); !errors.Is(err, casework.ErrManagedRecipient) {
		t.Fatalf("stale personal identity = %v", err)
	}
	linked, err := casework.ResolveManagedWorkDeliveryTarget(ctx, tenant, person, staff)
	if err != nil || linked.RecipientID != newPeer || linked.WhitelistID != staffOA.ID {
		t.Fatalf("verified linked peer = %+v, %v", linked, err)
	}
	oaInput := input
	oaInput.IdempotencyKey, oaInput.SourceChannelID, oaInput.SourceThreadID = "oa", oa, "41002"
	oaInput.ExpectedAssignmentTargets, oaInput.ReminderChannelID = nil, person
	oaCreated, err := casework.CreateManagedBatch(ctx, oaInput)
	if err != nil || len(oaCreated.Work) != 1 || oaCreated.Work[0].AssignmentChannelID != oa ||
		oaCreated.Work[0].AssigneeZaloID != "41003" || oaCreated.Work[0].ReminderChannelID != person {
		t.Fatalf("OA still sends initial work = %+v, %v", oaCreated, err)
	}
}
