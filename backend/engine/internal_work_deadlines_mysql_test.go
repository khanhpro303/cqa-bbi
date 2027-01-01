package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// deadlineWorld is an OA whose bot records work and gives it due times.
type deadlineWorld struct {
	tenant string
	oa     models.Channel
	chau   models.ZaloWhitelist
	lan    models.ZaloWhitelist
	kho    models.CRMGroup
	sender *fakeAIFailureSender
	picks  int
	answer string // what the classifier says
}

func newDeadlineWorld(t *testing.T, alerts string) *deadlineWorld {
	t.Helper()
	tenant := connectAIUsageMySQL(t)
	w := &deadlineWorld{tenant: tenant, sender: &fakeAIFailureSender{groups: map[string]string{}, dms: map[string]string{}}}
	savedSender, savedPick, savedClassify := aiFailureSenderFor, pickInternalWorkStream, classifyInternalWork
	savedName, savedCopy, savedVerify := nameInternalWorkTitle, summarizeInternalWorkCopy, verifyInternalWorkStaff
	savedAnnounce, savedNew := announceInternalWorkNote, announceNewInternalWork
	announceNewInternalWork = func(context.Context, models.CustomerCase, bool) {}
	aiFailureSenderFor = func(models.Channel) (aiFailureSender, error) { return w.sender, nil }
	announceInternalWorkNote = func(context.Context, InternalWorkTurn, casework.Result) {}
	pickInternalWorkStream = func(context.Context, models.CustomerCase, []InternalWorkStream) string { w.picks++; return "kho" }
	classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, staff []InternalWorkMention) (internalWorkDecision, error) {
		return parseInternalWorkDecision(w.answer, turn, candidates, staff)
	}
	nameInternalWorkTitle = func(context.Context, InternalWorkTurn) string { return "Kiểm tồn FF901" }
	summarizeInternalWorkCopy = func(context.Context, InternalWorkTurn, bool) internalWorkCopySummary {
		return internalWorkCopySummary{Title: "Kiểm tồn FF901", Detail: "Kiểm tồn FF901 cho khách."}
	}
	verifyInternalWorkStaff = func(_ context.Context, _, _, _ string, people []casework.AssigneeCandidate) ([]casework.AssigneeCandidate, error) {
		var staff []casework.AssigneeCandidate
		for _, person := range people {
			if strings.HasPrefix(person.ZaloID, "uid-") {
				staff = append(staff, person)
			}
		}
		return staff, nil
	}
	t.Cleanup(func() {
		aiFailureSenderFor, pickInternalWorkStream, classifyInternalWork = savedSender, savedPick, savedClassify
		nameInternalWorkTitle, summarizeInternalWorkCopy, verifyInternalWorkStaff = savedName, savedCopy, savedVerify
		announceInternalWorkNote, announceNewInternalWork = savedAnnounce, savedNew
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		for _, row := range []any{&models.NotificationLog{}, &models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{},
			&models.InternalWorkDeadline{}, &models.InternalWorkMessageLink{}, &models.CustomerCaseEvent{}, &models.CustomerCase{},
			&models.ZaloWhitelist{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	now := time.Now()
	w.oa = models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA BBI", ExternalID: "oa-" + tenant[:8], IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	w.kho = models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Kho", ZaloGroupID: "zg-kho", ChannelID: w.oa.ID, CreatedAt: now, UpdatedAt: now}
	w.chau = models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: w.oa.ID, ZaloUserID: "uid-chau", Name: "Châu", Status: "active", CreatedAt: now, UpdatedAt: now}
	w.lan = models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: w.oa.ID, ZaloUserID: "uid-lan", Name: "Lan", Status: "active", CreatedAt: now, UpdatedAt: now}
	w.oa.Metadata = `{"internal_work_alerts":{` + alerts + `"streams":[{"key":"kho","name":"Kho","group_id":"` + w.kho.ID + `"}]}}`
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}, &w.oa, &w.kho, &w.chau, &w.lan} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// track is one turn in a customer's group of the OA.
func (w *deadlineWorld) track(t *testing.T, sender, text, answer string, at time.Time) casework.Result {
	t.Helper()
	w.answer = answer
	id := pkg.NewUUID()
	got, err := TrackInternalWorkOutcome(t.Context(), InternalWorkTurn{TenantID: w.tenant, ChannelID: w.oa.ID, ThreadType: "group", ThreadID: "zg-khach",
		SenderID: sender, TurnID: id, Source: "zalo_oa", Text: text, At: at, MessageIDs: []string{id}, EvaluateNew: true,
		LinkEvidence: caselink.Evidence{Messages: []caselink.Message{{ID: id, Text: text}}}})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (w *deadlineWorld) deadline(t *testing.T, caseID string) (models.InternalWorkDeadline, models.InternalWorkReminderSchedule) {
	t.Helper()
	var rows []models.InternalWorkDeadline
	var schedules []models.InternalWorkReminderSchedule
	if err := db.DB.Where("tenant_id = ? AND case_id = ?", w.tenant, caseID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Where("tenant_id = ? AND case_id = ?", w.tenant, caseID).Find(&schedules).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) > 1 || len(schedules) > 1 {
		t.Fatalf("%d due times, %d schedules of one work", len(rows), len(schedules))
	}
	var row models.InternalWorkDeadline
	var schedule models.InternalWorkReminderSchedule
	if len(rows) == 1 {
		row = rows[0]
	}
	if len(schedules) == 1 {
		schedule = schedules[0]
	}
	return row, schedule
}

// run is the minute job at one moment; it returns the messages sent.
func (w *deadlineWorld) run(t *testing.T, at time.Time) []string {
	t.Helper()
	clear(w.sender.dms)
	clear(w.sender.groups)
	dispatchInternalWorkDeadlines(t.Context(), func() time.Time { return at })
	var sent []string
	for to, body := range w.sender.dms {
		sent = append(sent, to+"\n"+body)
	}
	for to, body := range w.sender.groups {
		sent = append(sent, to+"\n"+body)
	}
	return sent
}

func vnTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", value, workdeadline.Location)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func wantDue(t *testing.T, name string, got *time.Time, want string) {
	t.Helper()
	text := ""
	if got != nil {
		text = got.In(workdeadline.Location).Format("2006-01-02 15:04")
	}
	if text != want {
		t.Fatalf("%s = %q, want %q", name, text, want)
	}
}

const (
	alertsOnDue  = `"enabled":true,"auto_deadline":true,`
	stockCheck   = "Nhờ kho kiểm tồn FF901 giúp em"
	stockAnswer  = `{"action":"create","existing":0,"title":"Kiểm tồn FF901","detail":"Kho kiểm tồn FF901","evidence":"kiểm tồn FF901","due_level":"trong_ngay","due_reason":"Kiểm tồn cho khách","due_stated":"","due_quote":""}`
	quoteRequest = "Trước 3h chiều mai gửi báo giá"
	quoteAnswer  = `{"action":"create","existing":0,"title":"Gửi báo giá","detail":"Gửi báo giá cho khách","evidence":"gửi báo giá","due_level":"trong_ngay","due_reason":"Báo giá","due_stated":"2027-01-06 15:00","due_quote":"Trước 3h chiều mai"}`
)

// The due times of the brief: 05/01/2027 is a Tuesday, 09/01/2027 a Saturday.
func TestInternalWorkGetsDeadlineMySQL(t *testing.T) {
	for _, tc := range []struct {
		name, alerts, text, answer, at string
		due, source, level, reminder   string
	}{
		{"level picked by AI", alertsOnDue, stockCheck, stockAnswer, "2027-01-05 10:00", "2027-01-05 17:00", "ai", "trong_ngay", "2027-01-05 16:30"},
		{"Saturday 16:00, Sunday off", alertsOnDue, stockCheck, stockAnswer, "2027-01-09 16:00", "2027-01-11 12:00", "ai", "trong_ngay", "2027-01-11 11:30"},
		{"time stated in the message", alertsOnDue, quoteRequest, quoteAnswer, "2027-01-05 10:00", "2027-01-06 15:00", "stated", "", "2027-01-06 14:30"},
		{"a level of its own invention", alertsOnDue, stockCheck, strings.Replace(stockAnswer, `"trong_ngay"`, `"sieu_gap"`, 1), "2027-01-05 10:00", "2027-01-06 17:00", "ai", "thuong", "2027-01-06 16:30"},
		{"only to remember", alertsOnDue, stockCheck, strings.Replace(stockAnswer, `"trong_ngay"`, `"khong_han"`, 1), "2027-01-05 10:00", "", "ai", "khong_han", ""},
		{"a stated time without its words", alertsOnDue, stockCheck, strings.Replace(stockAnswer, `"due_stated":""`, `"due_stated":"2027-01-08 09:00"`, 1), "2027-01-05 10:00", "2027-01-05 17:00", "ai", "trong_ngay", "2027-01-05 16:30"},
		{"staff are not messaged", `"auto_deadline":true,`, stockCheck, stockAnswer, "2027-01-05 10:00", "2027-01-05 17:00", "ai", "trong_ngay", ""},
		{"switched off", `"enabled":true,`, stockCheck, stockAnswer, "2027-01-05 10:00", "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newDeadlineWorld(t, tc.alerts)
			got := w.track(t, "khach-1", tc.text, tc.answer, vnTime(t, tc.at))
			if got.Event.Kind != "opened" {
				t.Fatalf("event = %q", got.Event.Kind)
			}
			row, schedule := w.deadline(t, got.Work.ID)
			wantDue(t, "due", row.DueAt, tc.due)
			wantDue(t, "reminder", schedule.NextRunAt, tc.reminder)
			if row.Source != tc.source || row.Level != tc.level || tc.source != "" && row.Reason == "" && tc.level != "khong_han" {
				t.Fatalf("deadline = %+v", row)
			}
			if tc.source == "" && row.CaseID != "" {
				t.Fatalf("a due time with the switch off: %+v", row)
			}
			var managed int64
			if err := db.DB.Model(&models.ManagedInternalWork{}).Where("case_id = ?", got.Work.ID).Count(&managed).Error; err != nil || managed != 0 {
				t.Fatalf("%d rows of assigned work, %v", managed, err)
			}
		})
	}
}

// Without an answer of the model the work is still saved, due like normal work.
func TestInternalWorkDeadlineWithoutModelMySQL(t *testing.T) {
	w := newDeadlineWorld(t, alertsOnDue)
	classifyInternalWork = func(context.Context, InternalWorkTurn, []models.CustomerCase, []InternalWorkMention) (internalWorkDecision, error) {
		return internalWorkDecision{}, context.DeadlineExceeded
	}
	got, err := TrackInternalWork(t.Context(), InternalWorkTurn{TenantID: w.tenant, ChannelID: w.oa.ID, ThreadType: "group", ThreadID: "zg-khach",
		SenderID: "khach-1", TurnID: pkg.NewUUID(), Source: "zalo_oa", Handover: true, Text: stockCheck, StaffAction: "Kiểm tồn FF901", At: vnTime(t, "2027-01-05 10:00")})
	if err != nil {
		t.Fatal(err)
	}
	row, schedule := w.deadline(t, got.ID)
	wantDue(t, "due", row.DueAt, "2027-01-06 17:00")
	// The channel does not tell staff of work handed over by the bot.
	if row.Source != "ai" || row.Level != "thuong" || schedule.ID != "" {
		t.Fatalf("deadline = %+v, schedule = %+v", row, schedule)
	}
}

// A later message may move the due time, until someone sets it in the app.
func TestInternalWorkDeadlinePriorityMySQL(t *testing.T) {
	w := newDeadlineWorld(t, alertsOnDue)
	got := w.track(t, "khach-1", stockCheck, stockAnswer, vnTime(t, "2027-01-05 10:00"))
	ref := "#" + got.Work.DisplayRef()
	followup := func(sender, stated, quote string) models.InternalWorkDeadline {
		t.Helper()
		answer := `{"action":"update","existing":1,"title":"","detail":"Đổi hạn","evidence":"` + quote + `","due_level":"khan","due_reason":"Gấp","due_stated":"` + stated + `","due_quote":"` + quote + `"}`
		next := w.track(t, sender, ref+" "+quote, answer, vnTime(t, "2027-01-05 10:30"))
		if next.Event.Kind != "followup" || next.Work.ID != got.Work.ID {
			t.Fatalf("follow-up = %q on %s", next.Event.Kind, next.Work.ID)
		}
		row, schedule := w.deadline(t, got.Work.ID)
		if row.DueAt != nil && (schedule.NextRunAt == nil || !schedule.NextRunAt.Equal(row.DueAt.Add(-30*time.Minute))) {
			t.Fatalf("reminder at %v, due %v", schedule.NextRunAt, row.DueAt)
		}
		return row
	}
	if row := followup("khach-1", "", "khách hối rồi"); row.Source != "ai" {
		t.Fatalf("a follow-up without a time changed it: %+v", row)
	}
	// A time that the message does not hold is not taken from the history.
	w.track(t, "khach-1", ref+" làm nhanh nha", `{"action":"update","existing":1,"title":"","detail":"Khách hối","evidence":"làm nhanh nha","due_level":"khan","due_reason":"Gấp","due_stated":"2027-01-06 15:00","due_quote":"trước 3h chiều mai"}`, vnTime(t, "2027-01-05 10:20"))
	if row, _ := w.deadline(t, got.Work.ID); row.Source != "ai" {
		t.Fatalf("a due time of another message was taken: %+v", row)
	}
	row := followup("khach-1", "2027-01-06 09:00", "trước 9h sáng mai")
	wantDue(t, "stated by the customer", row.DueAt, "2027-01-06 09:00")
	row = followup("uid-lan", "2027-01-06 14:00", "trước 2h chiều mai")
	wantDue(t, "stated by staff", row.DueAt, "2027-01-06 14:00")
	row = followup("khach-1", "2027-01-05 13:00", "trước 1h chiều nay")
	wantDue(t, "a customer after staff", row.DueAt, "2027-01-06 14:00")

	// Staff sets it on the page or in a chat.
	admin := models.User{ID: pkg.NewUUID(), Email: w.tenant + "@example.test", Name: "Admin"}
	if err := db.DB.Create(&admin).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.UserTenant{UserID: admin.ID, TenantID: w.tenant, Role: "admin"}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", w.tenant).Delete(&models.UserTenant{})
		db.DB.Delete(&admin)
	})
	due := vnTime(t, "2027-01-07 11:00")
	view, err := ChangeWorkDeadline(t.Context(), casework.DeadlineChange{TenantID: w.tenant, UserID: admin.ID, CaseID: got.Work.ID, DueAt: &due, At: vnTime(t, "2027-01-05 11:00")})
	if err != nil || view.DueSource != "staff" {
		t.Fatalf("changed = %+v, %v", view, err)
	}
	row = followup("uid-lan", "2027-01-06 16:00", "trước 4h chiều mai")
	wantDue(t, "after staff set it", row.DueAt, "2027-01-07 11:00")
	if row.Source != "staff" {
		t.Fatalf("source = %q", row.Source)
	}
	// Only the moved times send: none at the old one.
	if sent := w.run(t, vnTime(t, "2027-01-06 13:30")); len(sent) != 0 {
		t.Fatalf("sent for an old due time: %q", sent)
	}
	if sent := w.run(t, vnTime(t, "2027-01-07 10:30")); len(sent) != 1 {
		t.Fatalf("sent = %q", sent)
	}
}

func TestInternalWorkDeadlineRemindersMySQL(t *testing.T) {
	w := newDeadlineWorld(t, alertsOnDue)
	assign := func(id string) {
		t.Helper()
		if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", id).UpdateColumns(map[string]any{"assignee_whitelist_id": w.chau.ID, "assignee_name": "Châu"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	got := w.track(t, "khach-1", stockCheck, stockAnswer, vnTime(t, "2027-01-05 10:00"))
	assign(got.Work.ID)
	picks := w.picks
	for _, step := range []struct {
		at   string
		want string // "" sends nothing
	}{
		{"2027-01-05 16:29", ""},
		{"2027-01-05 16:30", "sắp tới hạn"},
		{"2027-01-05 16:31", ""},
		{"2027-01-05 17:00", "tới hạn"},
		{"2027-01-05 17:01", ""},
		{"2027-01-05 21:00", ""},
		{"2027-01-06 08:00", "quá hạn"},
		{"2027-01-06 08:01", ""},
		{"2027-01-07 08:00", "quá hạn"},
		{"2027-01-08 08:00", "quá hạn"},
		{"2027-01-09 08:00", ""},
		{"2027-01-11 08:00", ""},
	} {
		sent := w.run(t, vnTime(t, step.at))
		if step.want == "" {
			if len(sent) != 0 {
				t.Fatalf("%s sent %q", step.at, sent)
			}
			continue
		}
		if len(sent) != 1 || !strings.HasPrefix(sent[0], "uid-chau\n") || !strings.Contains(strings.ToLower(sent[0]), step.want) ||
			!strings.Contains(sent[0], "AI đề xuất") || !strings.Contains(sent[0], got.Work.DisplayRef()) {
			t.Fatalf("%s sent %q, want %q", step.at, sent, step.want)
		}
	}
	if w.picks != picks {
		t.Fatalf("the model was asked for a stream %d more times", w.picks-picks)
	}

	// Nobody in charge: the stream is picked once, then reused.
	open := w.track(t, "khach-2", stockCheck, stockAnswer, vnTime(t, "2027-01-12 10:00"))
	picks = w.picks
	for _, at := range []string{"2027-01-12 16:30", "2027-01-12 17:00"} {
		if sent := w.run(t, vnTime(t, at)); len(sent) != 1 || !strings.HasPrefix(sent[0], "zg-kho\n") {
			t.Fatalf("%s sent %q", at, sent)
		}
	}
	if w.picks != picks+1 {
		t.Fatalf("the stream was picked %d times", w.picks-picks)
	}

	// Done before it is due: silence; opened again: what is left.
	status := func(id, to, at string) {
		t.Helper()
		if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", id).Update("status", to).Error; err != nil {
			t.Fatal(err)
		}
		if err := casework.StatusChangedTx(db.DB, w.tenant, id, to, vnTime(t, at)); err != nil {
			t.Fatal(err)
		}
	}
	done := w.track(t, "khach-3", stockCheck, stockAnswer, vnTime(t, "2027-01-19 10:00"))
	assign(done.Work.ID)
	status(open.Work.ID, "cancelled", "2027-01-19 10:00")
	status(done.Work.ID, "resolved", "2027-01-19 11:00")
	if sent := w.run(t, vnTime(t, "2027-01-19 16:30")); len(sent) != 0 {
		t.Fatalf("closed work sent %q", sent)
	}
	status(done.Work.ID, "in_progress", "2027-01-19 16:45")
	if sent := w.run(t, vnTime(t, "2027-01-19 17:00")); len(sent) != 1 {
		t.Fatalf("reopened work sent %q", sent)
	}

	// The channel stops telling staff about work: so do the reminders.
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", w.oa.ID).UpdateColumn("metadata", `{"internal_work_alerts":{"auto_deadline":true}}`).Error; err != nil {
		t.Fatal(err)
	}
	if sent := w.run(t, vnTime(t, "2027-01-20 08:00")); len(sent) != 0 {
		t.Fatalf("a channel switched off sent %q", sent)
	}
}
