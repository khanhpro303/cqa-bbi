package casework_test

import (
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type alertReplyFixture struct {
	tenant, channel, user string
	staff, other          models.ZaloWhitelist
}

func newAlertReplyFixture(t *testing.T) alertReplyFixture {
	t.Helper()
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.Tenant{}, &models.User{}, &models.UserTenant{}, &models.Channel{}, &models.ZaloWhitelist{},
		&models.PersonalZaloIdentityLink{}, &models.InternalWorkAttachment{}, &models.InternalWorkAlertMessage{}); err != nil {
		t.Fatal(err)
	}
	f := alertReplyFixture{tenant: pkg.NewUUID(), channel: pkg.NewUUID(), user: pkg.NewUUID()}
	f.staff = models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, UserID: f.user, ZaloUserID: "33001", Name: "Bình", Status: "active"}
	f.other = models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, UserID: pkg.NewUUID(), ZaloUserID: "33002", Name: "Lan", Status: "active"}
	t.Cleanup(func() {
		for _, m := range []any{&models.InternalWorkAlertMessage{}, &models.InternalWorkAttachment{}, &models.CustomerCaseEvent{},
			&models.CustomerCase{}, &models.ZaloWhitelist{}, &models.UserTenant{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
		db.DB.Where("id IN ?", []string{f.user, f.other.UserID}).Delete(&models.User{})
		db.DB.Where("id = ?", f.tenant).Delete(&models.Tenant{})
	})
	for _, row := range []any{
		&models.Tenant{ID: f.tenant, Name: "t", Slug: f.tenant, Settings: "{}"},
		&models.Channel{ID: f.channel, TenantID: f.tenant, ChannelType: "personal_zalo_import", ExternalID: "33000", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"},
		&models.User{ID: f.user, Email: f.user + "@example.test"},
		&models.User{ID: f.other.UserID, Email: f.other.UserID + "@example.test"},
		&models.UserTenant{TenantID: f.tenant, UserID: f.user, Role: "member", Permissions: "{}"},
		&models.UserTenant{TenantID: f.tenant, UserID: f.other.UserID, Role: "member", Permissions: "{}"},
		&f.staff, &f.other,
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// alertedWork is work from a customer group whose alert went to a private chat.
func (f alertReplyFixture) alertedWork(t *testing.T, messageID string, edit func(*models.CustomerCase)) models.CustomerCase {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	work := models.CustomerCase{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, CaseKind: casework.Kind, WorkRef: pkg.NewUUID()[:12],
		SubjectType: "group", SubjectID: "33900", ZaloGroupID: "33900", ZaloUserID: "33002", Title: "Tìm link shop", Images: "[]", Status: "open",
		AssigneeWhitelistID: f.staff.ID, AssigneeName: "Bình", CreatedAt: now, UpdatedAt: now}
	if edit != nil {
		edit(&work)
	}
	if err := db.DB.Create(&work).Error; err != nil {
		t.Fatal(err)
	}
	if err := casework.SaveAlertMessage(t.Context(), work, f.channel, "33001", messageID); err != nil {
		t.Fatal(err)
	}
	return work
}

func (f alertReplyFixture) reply(sender, quoted, turn string) casework.AlertReply {
	return casework.AlertReply{TenantID: f.tenant, ChannelID: f.channel, SenderID: sender, QuotedID: quoted, TurnID: turn, Text: "Cho em xin link shop"}
}

func alertReplyEvents(t *testing.T, workID string) []models.CustomerCaseEvent {
	t.Helper()
	var events []models.CustomerCaseEvent
	if err := db.DB.Where("case_id = ?", workID).Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	return events
}

func TestRecordAlertReplyNotesTheAlertedWorkOnceMySQL(t *testing.T) {
	f := newAlertReplyFixture(t)
	work := f.alertedWork(t, "alert-1", nil)

	first, err := casework.RecordAlertReply(t.Context(), f.reply("33001", "alert-1", "turn-1"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := casework.RecordAlertReply(t.Context(), f.reply("33001", "alert-1", "turn-1"))
	if err != nil {
		t.Fatal(err)
	}

	if first.Status != casework.AlertReplyNoted || first.Work.ID != work.ID || first.StaffName != "Bình" {
		t.Fatalf("first reply: %+v", first)
	}
	if again.Status != casework.AlertReplyNoted || again.Event.ID != first.Event.ID {
		t.Fatalf("a retried turn wrote another note: %+v", again)
	}
	events := alertReplyEvents(t, work.ID)
	if len(events) != 1 || events[0].Kind != "followup" || events[0].Actor != "staff" || events[0].ActorName != "Bình" ||
		events[0].ZaloUserID != "33001" || events[0].Text != "Cho em xin link shop" {
		t.Fatalf("events: %+v", events)
	}
}

func TestRecordAlertReplyRefusesWhoMayNotNoteMySQL(t *testing.T) {
	f := newAlertReplyFixture(t)
	noAccount := func(t *testing.T) {
		if err := db.DB.Model(&f.staff).Update("user_id", "").Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Model(&f.staff).Update("user_id", f.user) })
	}
	leftTenant := func(t *testing.T) {
		if err := db.DB.Where("tenant_id = ? AND user_id = ?", f.tenant, f.user).Delete(&models.UserTenant{}).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			db.DB.Create(&models.UserTenant{TenantID: f.tenant, UserID: f.user, Role: "member", Permissions: "{}"})
		})
	}
	for _, tc := range []struct {
		name   string
		sender string
		edit   func(*models.CustomerCase)
		before func(*testing.T)
		want   casework.AlertReplyStatus
	}{
		{name: "assignee without a CQA account", sender: "33001", before: noAccount, want: casework.AlertReplyNoAccount},
		{name: "assignee who left the workspace", sender: "33001", before: leftTenant, want: casework.AlertReplyNoAccount},
		{name: "work reassigned to someone else", sender: "33001", edit: func(w *models.CustomerCase) { w.AssigneeWhitelistID = f.other.ID }, want: casework.AlertReplyNotAssignee},
		{name: "work without a person in charge", sender: "33001", edit: func(w *models.CustomerCase) { w.AssigneeWhitelistID, w.AssigneeName = "", "" }, want: casework.AlertReplyNotAssignee},
		{name: "closed work", sender: "33001", edit: func(w *models.CustomerCase) { w.Status = "resolved" }, want: casework.AlertReplyClosed},
		{name: "same message id quoted in another chat", sender: "33002", want: casework.AlertReplyUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := pkg.NewUUID()
			work := f.alertedWork(t, id, tc.edit)
			if tc.before != nil {
				tc.before(t)
			}

			got, err := casework.RecordAlertReply(t.Context(), f.reply(tc.sender, id, "turn-"+id))

			if err != nil || got.Status != tc.want {
				t.Fatalf("status=%q err=%v, want %q", got.Status, err, tc.want)
			}
			if events := alertReplyEvents(t, work.ID); len(events) != 0 {
				t.Fatalf("refused reply was written: %+v", events)
			}
		})
	}
}

func TestRecordAlertReplyKnowsTheAssigneeByTheirAccountMySQL(t *testing.T) {
	f := newAlertReplyFixture(t)
	for name, edit := range map[string]func(*models.CustomerCase){
		"assigned as a CQA user": func(w *models.CustomerCase) { w.AssigneeWhitelistID, w.AssigneeID = "", f.user },
		"assigned by their entry on another account": func(w *models.CustomerCase) {
			oa := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelType: "zalo_oa", ExternalID: "44000", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"}
			if err := db.DB.Create(&oa).Error; err != nil {
				t.Fatal(err)
			}
			twin := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: oa.ID, UserID: f.user, ZaloUserID: "44001", Name: "Bình OA", Status: "active"}
			if err := db.DB.Create(&twin).Error; err != nil {
				t.Fatal(err)
			}
			w.AssigneeWhitelistID = twin.ID
		},
	} {
		t.Run(name, func(t *testing.T) {
			id := pkg.NewUUID()
			f.alertedWork(t, id, edit)

			got, err := casework.RecordAlertReply(t.Context(), f.reply("33001", id, "turn-"+id))

			if err != nil || got.Status != casework.AlertReplyNoted {
				t.Fatalf("status=%q err=%v", got.Status, err)
			}
		})
	}
}

func TestRecordAlertReplyNotesConcurrentDeliveriesOnceMySQL(t *testing.T) {
	f := newAlertReplyFixture(t)
	work := f.alertedWork(t, "alert-concurrent", nil)

	const deliveries = 8
	start := make(chan struct{})
	errs := make(chan error, deliveries)
	var wg sync.WaitGroup
	for range deliveries {
		wg.Go(func() {
			<-start
			_, err := casework.RecordAlertReply(t.Context(), f.reply("33001", "alert-concurrent", "same-turn"))
			errs <- err
		})
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if events := alertReplyEvents(t, work.ID); len(events) != 1 {
		t.Fatalf("one message left %d notes", len(events))
	}
}

// An assignee's note on work from Đồng nghiệp reaches whoever assigned it in
// their next progress report, once however often Zalo sends the message.
func TestRecordAlertReplyReportsToTheAssignerMySQL(t *testing.T) {
	f := newAlertReplyFixture(t)
	if err := db.DB.AutoMigrate(&models.ManagedInternalWork{}, &models.InternalWorkDeadline{}, &models.InternalWorkManagerReport{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.InternalWorkManagerReport{})
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.ManagedInternalWork{})
	})
	if err := db.DB.Model(&models.User{}).Where("id = ?", f.other.UserID).Update("name", "Chị Lan").Error; err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ creator, want string }{
		"assigned by someone else": {f.other.UserID, "Chị Lan"},
		"assigned to oneself":      {f.user, ""},
	} {
		t.Run(name, func(t *testing.T) {
			id := pkg.NewUUID()
			work := f.alertedWork(t, id, func(w *models.CustomerCase) { w.WorkSource = casework.ManagedWorkSource })
			managed := models.ManagedInternalWork{CaseID: work.ID, TenantID: f.tenant, CreatorUserID: tc.creator, BatchID: pkg.NewUUID(),
				Version: 1, CreatedAt: work.CreatedAt, UpdatedAt: work.UpdatedAt}
			if err := db.DB.Create(&managed).Error; err != nil {
				t.Fatal(err)
			}

			var got casework.AlertReplyResult
			for range 2 {
				var err error
				if got, err = casework.RecordAlertReply(t.Context(), f.reply("33001", id, "turn-"+id)); err != nil {
					t.Fatal(err)
				}
			}

			if got.Status != casework.AlertReplyNoted || got.AssignerName != tc.want {
				t.Fatalf("status=%q assigner=%q, want %q", got.Status, got.AssignerName, tc.want)
			}
			var reports []models.InternalWorkManagerReport
			if err := db.DB.Where("batch_id = ?", managed.BatchID).Find(&reports).Error; err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(reports) != 0 {
					t.Fatalf("a report to the writer themselves: %+v", reports)
				}
				return
			}
			if len(reports) != 1 || reports[0].CreatorUserID != tc.creator {
				t.Fatalf("reports: %+v", reports)
			}
			if changes := casework.DecodeManagedReportChanges(reports[0].Changes); len(changes) != 1 || changes[0].CaseID != work.ID || changes[0].Note != "Cho em xin link shop" {
				t.Fatalf("changes: %+v", changes)
			}
		})
	}
}
