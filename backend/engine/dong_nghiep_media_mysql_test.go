package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type dongNghiepFakeMedia struct {
	group, recipient, name string
}

type dongNghiepFakeOA struct {
	groupID       string
	members       []channels.GMFGroupMember
	mentions      []string
	direct        []string
	media         []dongNghiepFakeMedia
	uncertainName string
	retryOnceName string
	onRoster      func()
}

func (oa *dongNghiepFakeOA) SendTextMessage(_ context.Context, to, _ string) error {
	oa.direct = append(oa.direct, to)
	return nil
}

func (oa *dongNghiepFakeOA) GetInternalWorkGroupPage(_ context.Context, group string, skip, count int) (channels.GMFGroupMembersData, error) {
	if group != oa.groupID {
		return channels.GMFGroupMembersData{}, errors.New("wrong group")
	}
	members := oa.members[skip:min(skip+count, len(oa.members))]
	if oa.onRoster != nil {
		callback := oa.onRoster
		oa.onRoster = nil
		callback()
	}
	return channels.GMFGroupMembersData{Offset: skip, Count: count, Total: len(oa.members), MemberCount: len(members), Members: members}, nil
}

func (oa *dongNghiepFakeOA) SendInternalWorkMention(ctx context.Context, group, uid, text string, authorize func(context.Context) error) (string, error) {
	if err := authorize(ctx); err != nil {
		return "", err
	}
	if group != oa.groupID || !strings.Contains(text, "KM2702") {
		return "", errors.New("incorrect test mention")
	}
	oa.mentions = append(oa.mentions, uid)
	return fmt.Sprintf("mention-%d", len(oa.mentions)), nil
}

func (oa *dongNghiepFakeOA) SendInternalWorkMedia(ctx context.Context, to string, group bool, name string, data []byte, authorize func(context.Context) error) (string, error) {
	if err := authorize(ctx); err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("empty media")
	}
	if err := authorize(ctx); err != nil {
		return "", err
	}
	entry := dongNghiepFakeMedia{recipient: to, name: name}
	if group {
		entry.group = to
	}
	oa.media = append(oa.media, entry)
	if name == oa.uncertainName {
		return "", channels.ErrInternalWorkSendUnconfirmed
	}
	if name == oa.retryOnceName {
		oa.retryOnceName = ""
		return "", channels.ErrInternalWorkUnavailable
	}
	return fmt.Sprintf("media-%d", len(oa.media)), nil
}

func TestMySQLDongNghiepMiaChauNativeThreePDFsAndGroupMentions(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 12, 6, 50, 0, 0, time.UTC)
	due, reminder := at.Add(70*time.Minute), at.Add(40*time.Minute)
	owner, mia, chau := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	const miaZalo, chauZalo = "10001", "10002"
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "16500", Metadata: "{}", CredentialsEncrypted: []byte("mock")}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloGroupID: "gmf-123", Name: "Nhóm Đồng nghiệp thử nghiệm"}
	miaWL := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, UserID: mia, ZaloUserID: miaZalo, Name: "Bbi Mia Mỹ Anh", Status: "active"}
	chauWL := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, UserID: chau, ZaloUserID: chauZalo, Name: "Bbi - Châu Châu", Status: "active"}
	save := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	save(&models.Tenant{ID: tenant, Name: "Đồng nghiệp media fixture", Slug: "dong-media-" + tenant[:8], Settings: "{}"})
	save(&oa)
	save(&group)
	for _, user := range []string{owner, mia, chau} {
		role := "member"
		if user == owner {
			role = "owner"
		}
		save(&models.User{ID: user, Email: user + "@test.invalid", Name: user})
		save(&models.UserTenant{TenantID: tenant, UserID: user, Role: role})
	}
	for _, employee := range []models.ZaloWhitelist{miaWL, chauWL} {
		save(&employee)
		save(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: employee.ID})
	}
	t.Cleanup(func() {
		db.DB.Where("group_id = ?", group.ID).Delete(&models.CRMGroupEmployee{})
		for _, entry := range []any{&models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{},
			&models.InternalWorkAttachment{}, &models.CustomerCaseEvent{}, &models.ManagedInternalWork{}, &models.InternalWorkBatch{},
			&models.CustomerCase{}, &models.CRMGroup{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(entry)
		}
		db.DB.Where("id IN ?", []string{owner, mia, chau}).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	fake := &dongNghiepFakeOA{groupID: group.ZaloGroupID, members: []channels.GMFGroupMember{{OAID: oa.ExternalID}, {UserID: miaZalo}, {UserID: chauZalo}}}
	savedSender, savedLoad := dongNghiepReminderSenderFor, loadDongNghiepMedia
	dongNghiepReminderSenderFor = func(_ models.Channel) (dongNghiepReminderSender, error) { return fake, nil }
	loadDongNghiepMedia = func(_ context.Context, a models.InternalWorkAttachment) ([]byte, error) {
		// Per-card archive copies can differ behind a remote URL. Group
		// idempotency must follow the original upload, without opening again.
		return []byte("%PDF-fixture: " + a.Name + " " + a.ID), nil
	}
	t.Cleanup(func() { dongNghiepReminderSenderFor, loadDongNghiepMedia = savedSender, savedLoad })

	files := []models.WorkAttachmentSource{}
	for _, name := range []string{"KM2702.pdf", "KM2701.pdf", "KM2612.pdf"} {
		files = append(files, models.WorkAttachmentSource{MessageID: "fixture", Name: name, Type: "file", URL: "https://file.zalo.me/" + name})
	}
	input := casework.ManagedCreateInput{
		TenantID: tenant, CreatorUserID: owner, IdempotencyKey: "group-fixture", At: at,
		Title: "Thông báo khách KM2702, KM2701, KM2612", AssigneeUserIDs: []string{mia, chau},
		DeliveryGroupID: group.ID, DueAt: &due, RemindAt: &reminder, Attachments: files,
	}
	batch, err := casework.CreateManagedBatch(ctx, input)
	if err != nil || len(batch.Work) != 2 {
		t.Fatalf("batch = %+v, %v", batch, err)
	}
	run := func(batchID, kind string, runAt time.Time) {
		t.Helper()
		var schedules []models.InternalWorkReminderSchedule
		err := db.DB.Model(&models.InternalWorkReminderSchedule{}).
			Joins("JOIN managed_internal_works m ON m.case_id = internal_work_reminder_schedules.case_id").
			Where("m.tenant_id = ? AND m.batch_id = ? AND internal_work_reminder_schedules.kind = ?", tenant, batchID, kind).
			Order("internal_work_reminder_schedules.id").Find(&schedules).Error
		if err != nil {
			t.Fatal(err)
		}
		if len(schedules) == 0 {
			t.Fatalf("missing %s schedules", kind)
		}
		for _, schedule := range schedules {
			(&Scheduler{}).dispatchDongNghiepReminder(ctx, schedule.ID, runAt)
		}
	}
	run(batch.BatchID, "assigned", at.Add(time.Minute))
	run(batch.BatchID, "assigned", at.Add(2*time.Minute))
	if len(fake.mentions) != 2 || fake.mentions[0] == fake.mentions[1] ||
		!strings.Contains(strings.Join(fake.mentions, ","), miaZalo) || !strings.Contains(strings.Join(fake.mentions, ","), chauZalo) {
		t.Fatalf("initial native mentions = %v", fake.mentions)
	}
	if len(fake.media) != len(files) || len(fake.direct) != 0 {
		t.Fatalf("group only, three shared uploads once = %+v / %v", fake.media, fake.direct)
	}
	names := map[string]bool{}
	for _, part := range fake.media {
		if part.group != group.ZaloGroupID {
			t.Fatalf("media routed to %+v", part)
		}
		names[part.name] = true
	}
	for _, file := range files {
		if !names[file.Name] {
			t.Fatalf("missing native %s", file.Name)
		}
	}
	eta := due.Add(-10 * time.Minute)
	for _, work := range batch.Work {
		update := casework.ManagedProgressInput{TenantID: tenant, UserID: work.AssigneeID, CaseID: work.ID, Version: work.Version, At: at.Add(20 * time.Minute), Status: "resolved"}
		if work.AssigneeID == chau {
			update.Status, update.ETA = "in_progress", &eta
		}
		if _, err := casework.UpdateManagedProgress(ctx, update); err != nil {
			t.Fatal(err)
		}
	}
	run(batch.BatchID, "reminder", reminder)
	if len(fake.mentions) != 3 || fake.mentions[2] != chauZalo || len(fake.media) != 3 {
		t.Fatalf("14:30 follow-up mentions = %v, media = %+v", fake.mentions, fake.media)
	}

	// A roster change before send must expose neither task text nor files.
	input.IdempotencyKey = "unsafe-fixture"
	blocked, err := casework.CreateManagedBatch(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	fake.members = append(fake.members, channels.GMFGroupMember{UserID: "99999"})
	run(blocked.BatchID, "assigned", at.Add(time.Minute))
	if len(fake.mentions) != 3 || len(fake.media) != 3 {
		t.Fatal("group with unverified live member received work")
	}
	fake.members = fake.members[:len(fake.members)-1]
	input.IdempotencyKey = "roster-authorization-race"
	raced, err := casework.CreateManagedBatch(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	fake.onRoster = func() {
		if err := db.DB.Model(&group).Update("customer_code", "test-customer").Error; err != nil {
			t.Fatal(err)
		}
	}
	run(raced.BatchID, "assigned", at.Add(time.Minute))
	if len(fake.mentions) != 3 || len(fake.media) != 3 || len(fake.direct) != 0 {
		t.Fatal("group gained a customer link while its roster was being read")
	}
	if err := db.DB.Model(&group).Update("customer_code", "").Error; err != nil {
		t.Fatal(err)
	}
	grant := models.InternalWorkAssignmentGrant{TenantID: tenant, GrantorUserID: mia, AssigneeUserID: chau}
	save(&grant)
	t.Cleanup(func() { db.DB.Delete(&grant) })
	outside := input
	outside.CreatorUserID, outside.AssigneeUserIDs, outside.IdempotencyKey = mia, []string{chau}, "member-grant"
	// Mia is allowed to assign Châu privately, but cannot send into a
	// group she has left. The check applies to discovery and direct create.
	if err := db.DB.Where("group_id = ? AND zalo_whitelist_id = ?", group.ID, miaWL.ID).Delete(&models.CRMGroupEmployee{}).Error; err != nil {
		t.Fatal(err)
	}
	groups, err := casework.ListManagedWorkDeliveryGroups(ctx, tenant, mia)
	if err != nil || len(groups) != 0 {
		t.Fatalf("outside actor group list = %+v, %v", groups, err)
	}
	if _, err := casework.CreateManagedBatch(ctx, outside); !errors.Is(err, casework.ErrManagedGroupDestination) {
		t.Fatalf("outside actor group create = %v", err)
	}
	save(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: miaWL.ID})

	// Private deliveries still send native files and record an ambiguous part
	// without replaying it when the scheduler sees the occurrence again.
	input.IdempotencyKey, input.DeliveryGroupID, input.AssigneeUserIDs = "private-fixture", "", []string{chau}
	private, err := casework.CreateManagedBatch(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	fake.uncertainName = "KM2701.pdf"
	run(private.BatchID, "assigned", at.Add(time.Minute))
	run(private.BatchID, "assigned", at.Add(2*time.Minute))
	if len(fake.direct) != 1 || fake.direct[0] != chauZalo || len(fake.media) != 6 {
		t.Fatalf("private dispatch = %v / %+v", fake.direct, fake.media)
	}
	var receipt models.InternalWorkReminderDelivery
	err = db.DB.Where("tenant_id = ? AND case_id = ? AND attachment_name = ?", tenant, private.Work[0].ID, fake.uncertainName).Take(&receipt).Error
	if err != nil || receipt.Status != "unconfirmed" || receipt.MessageID != "" {
		t.Fatalf("ambiguous receipt = %+v, %v", receipt, err)
	}

	input.IdempotencyKey, input.DeliveryGroupID = "retry-fixture", group.ID
	retried, err := casework.CreateManagedBatch(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	fake.retryOnceName, fake.uncertainName = "KM2701.pdf", "KM2612.pdf"
	beforeMedia, beforeMentions := len(fake.media), len(fake.mentions)
	run(retried.BatchID, "assigned", at.Add(time.Minute))
	run(retried.BatchID, "assigned", at.Add(time.Minute+dongNghiepReminderRetry))
	run(retried.BatchID, "assigned", at.Add(time.Minute+2*dongNghiepReminderRetry))
	counts := map[string]int{}
	for _, item := range fake.media[beforeMedia:] {
		counts[item.name]++
	}
	if len(fake.mentions) != beforeMentions+1 || counts["KM2702.pdf"] != 1 || counts["KM2701.pdf"] != 2 || counts["KM2612.pdf"] != 1 {
		t.Fatalf("retry duplicated a confirmed or ambiguous send: mentions=%v PDF attempts=%v", fake.mentions, counts)
	}
	var retriedParts []models.InternalWorkReminderDelivery
	if err := db.DB.Where("tenant_id = ? AND occurrence_key LIKE ?", tenant, retried.BatchID+":group-media:%").Find(&retriedParts).Error; err != nil {
		t.Fatal(err)
	}
	if len(retriedParts) != 3 {
		t.Fatalf("expected one receipt per PDF, got %+v", retriedParts)
	}
	for _, part := range retriedParts {
		status, attempts := "sent", counts[part.AttachmentName]
		if part.AttachmentName == fake.uncertainName {
			status = "unconfirmed"
		}
		if part.Status != status || part.AttemptCount != attempts {
			t.Fatalf("unexpected receipt %+v", part)
		}
	}
}
