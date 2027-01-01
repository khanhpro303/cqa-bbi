package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workdeadline"
)

const autoDeadlineChannel = `{"internal_work_alerts":{"enabled":true,"auto_deadline":true}}`

func cleanWorkDue(t *testing.T, tenant string) {
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkDeadline{}) })
}

func managedRow(t *testing.T, tenant, title string) models.ManagedInternalWork {
	t.Helper()
	var row models.ManagedInternalWork
	if err := db.DB.Joins("JOIN customer_cases c ON c.id = managed_internal_works.case_id").
		Where("managed_internal_works.tenant_id = ? AND c.title = ?", tenant, title).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

// next is when a schedule or report of a card runs, nil without one.
func nextWorkRun(t *testing.T, tenant, caseID, kind string) *time.Time {
	t.Helper()
	var rows []models.InternalWorkReminderSchedule
	if err := db.DB.Where("tenant_id = ? AND case_id = ? AND kind = ? AND is_active = ?", tenant, caseID, kind, true).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return nil
	}
	return rows[0].NextRunAt
}

func dueReportRuns(t *testing.T, tenant, batchID string) []models.InternalWorkManagerReport {
	t.Helper()
	var rows []models.InternalWorkManagerReport
	if err := db.DB.Where("tenant_id = ? AND batch_id = ? AND kind = ?", tenant, batchID, casework.ManagedReportDue).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

// Work given in the chat with Đồng nghiệp gets a proposed due time, and the
// people who may move it do so there.
func TestWorkDueInZaloChatMySQL(t *testing.T) {
	f := newDongNghiepFixture(t, "zalo_oa")
	cleanWorkDue(t, f.tenant)
	// 05/01/2027 is a Tuesday: 10:00 in Việt Nam.
	now := time.Date(2027, 1, 5, 3, 0, 0, 0, time.UTC)
	previousClock := dongNghiepClock
	dongNghiepClock = func() time.Time { return now }
	t.Cleanup(func() { dongNghiepClock = previousClock })
	call := func(sender, tool string, args map[string]any) (map[string]any, bool) {
		t.Helper()
		return callDongNghiepTool(t, t.Context(), f.tenant, f.message(sender), tool, args)
	}
	give := func(title string, args map[string]any) (map[string]any, map[string]any) {
		t.Helper()
		args["assignees"], args["title"] = []string{"Mia"}, title
		plan, refused := call(dongNghiepFixtureManager, agents.ToolInternalWorkPlan, args)
		if refused || plan["ready"] != true {
			t.Fatalf("plan = %v", plan)
		}
		return plan["summary"].(map[string]any), plan
	}
	commit := func(plan map[string]any) map[string]any {
		t.Helper()
		now = now.Add(time.Minute)
		created, refused := call(dongNghiepFixtureManager, agents.ToolInternalWorkCommit, map[string]any{"plan_id": plan["plan_id"]})
		if refused {
			t.Fatalf("commit = %v", created)
		}
		return created
	}

	// Switched off: no due time, and the level is not read.
	summary, plan := give("Lau kệ", map[string]any{"due_level": "khan"})
	if summary["due"] != nil || summary["due_suggested_by_ai"] != nil {
		t.Fatalf("summary with the switch off = %v", summary)
	}
	commit(plan)
	if row := managedRow(t, f.tenant, "Lau kệ"); row.DueAt != nil || row.DueSource != "" {
		t.Fatalf("work with the switch off = %+v", row)
	}
	for _, tool := range dongNghiepMCPToolsFor(t, f) {
		if tool.Name == agents.ToolInternalWorkPlan && schemaObject(tool.InputSchema["properties"])["due_level"] != nil {
			t.Fatal("the level is offered with the switch off")
		}
	}

	if err := db.DB.Model(&models.Channel{}).Where("id = ?", f.channel.ID).UpdateColumn("metadata", autoDeadlineChannel).Error; err != nil {
		t.Fatal(err)
	}
	summary, plan = give("Kiểm tồn FF901", map[string]any{"due_level": "trong_ngay", "due_reason": "Khách hỏi tồn"})
	if summary["due_suggested_by_ai"] != true || !strings.Contains(summary["due"].(string), "17:00") || summary["due_reason"] != "Khách hỏi tồn" {
		t.Fatalf("proposed = %v", summary)
	}
	commit(plan)
	row := managedRow(t, f.tenant, "Kiểm tồn FF901")
	closing := time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)
	if row.DueAt == nil || !row.DueAt.Equal(closing) || row.DueSource != workdeadline.SourceAI || row.DueLevel != "trong_ngay" {
		t.Fatalf("work = %+v", row)
	}
	if at := nextWorkRun(t, f.tenant, row.CaseID, "reminder"); at == nil || !at.Equal(closing.Add(-30*time.Minute)) {
		t.Fatalf("reminder at %v", at)
	}
	if reports := dueReportRuns(t, f.tenant, row.BatchID); len(reports) != 1 || !reports[0].NextRunAt.Equal(closing) {
		t.Fatalf("reports = %+v", reports)
	}
	// A stated time wins over the level.
	_, plan = give("Gửi báo giá", map[string]any{"due_level": "khan", "due_at": "2027-01-06 15:00"})
	commit(plan)
	if row := managedRow(t, f.tenant, "Gửi báo giá"); row.DueSource != workdeadline.SourceStated || !row.DueAt.Equal(time.Date(2027, 1, 6, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("stated = %+v", row)
	}

	// Mia may not move the due time of work given to her.
	var given models.CustomerCase
	if err := db.DB.Take(&given, "id = ?", row.CaseID).Error; err != nil {
		t.Fatal(err)
	}
	change := func(sender, ref, due string) (map[string]any, bool) {
		t.Helper()
		return call(sender, agents.ToolInternalWorkReminder, map[string]any{"ref": ref, "due_at": due})
	}
	if body, refused := change(dongNghiepFixtureMia, given.DisplayRef(), "2027-01-06 10:00"); !refused || body["error"] != "permission_denied" {
		t.Fatalf("Mia moved it: %v", body)
	}
	if body, refused := call(dongNghiepFixtureManager, agents.ToolInternalWorkReminder, map[string]any{"ref": given.DisplayRef(), "due_at": "2027-01-06 10:00", "now": true}); !refused || body["error"] != "change_due_at_alone" {
		t.Fatalf("two changes at once = %v", body)
	}
	if body, refused := change(dongNghiepFixtureManager, given.DisplayRef(), "2027-01-04 10:00"); !refused || body["error"] != "due_at_passed" {
		t.Fatalf("a past time = %v", body)
	}
	if body, refused := change(dongNghiepFixtureManager, given.DisplayRef(), "2027-01-06 10:00"); refused {
		t.Fatalf("the assigner was refused: %v", body)
	}
	moved := managedRow(t, f.tenant, "Kiểm tồn FF901")
	want := time.Date(2027, 1, 6, 3, 0, 0, 0, time.UTC)
	if !moved.DueAt.Equal(want) || moved.DueSource != workdeadline.SourceStaff || moved.Version != row.Version+1 {
		t.Fatalf("moved = %+v", moved)
	}
	if at := nextWorkRun(t, f.tenant, row.CaseID, "reminder"); at == nil || !at.Equal(want.Add(-30*time.Minute)) {
		t.Fatalf("reminder at %v", at)
	}
	if reports := dueReportRuns(t, f.tenant, row.BatchID); len(reports) != 1 || !reports[0].NextRunAt.Equal(want) {
		t.Fatalf("reports = %+v", reports)
	}

	// Work a bot recorded: its assignee and managers.
	mine := recordedWork(t, f.tenant, f.channel.ID, f.mia, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
	if body, refused := change(dongNghiepFixtureMia, mine.DisplayRef(), "2027-01-06 15:00"); refused {
		t.Fatalf("Mia was refused: %v", body)
	}
	var deadline models.InternalWorkDeadline
	if err := db.DB.Take(&deadline, "case_id = ?", mine.ID).Error; err != nil || deadline.Source != workdeadline.SourceStaff ||
		!deadline.DueAt.Equal(time.Date(2027, 1, 6, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("deadline = %+v, %v", deadline, err)
	}
	if at := nextWorkRun(t, f.tenant, mine.ID, casework.ScheduleDeadline); at == nil || !at.Equal(deadline.DueAt.Add(-30*time.Minute)) {
		t.Fatalf("reminder at %v", at)
	}
	if body, refused := call(dongNghiepFixtureMia, agents.ToolInternalWorkReminder, map[string]any{"ref": mine.DisplayRef(), "now": true}); !refused || body["error"] != "recorded_work_has_no_reminder" {
		t.Fatalf("a reminder of its own = %v", body)
	}
	if body, refused := change(dongNghiepFixtureManager, mine.DisplayRef(), "none"); refused || body["due_removed"] != true {
		t.Fatalf("removed = %v", body)
	}
	if at := nextWorkRun(t, f.tenant, mine.ID, casework.ScheduleDeadline); at != nil {
		t.Fatalf("still reminded at %v", at)
	}
	theirs := recordedWork(t, f.tenant, f.channel.ID, f.manager, "Quản lý fixture", "Gọi lại đại lý")
	if body, refused := change(dongNghiepFixtureMia, theirs.DisplayRef(), "2027-01-06 15:00"); !refused || body["error"] != "not_found" {
		t.Fatalf("someone else's work = %v", body)
	}
}

// A proposal that waited past its own time is proposed again, not refused.
func TestProposedWorkDueMovesWithTheClockMySQL(t *testing.T) {
	f := newDongNghiepFixture(t, "zalo_oa")
	cleanWorkDue(t, f.tenant)
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", f.channel.ID).UpdateColumn("metadata", autoDeadlineChannel).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 5, 9, 55, 0, 0, time.UTC) // 16:55
	previousClock := dongNghiepClock
	dongNghiepClock = func() time.Time { return now }
	t.Cleanup(func() { dongNghiepClock = previousClock })
	if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: workdeadline.SettingKey,
		ValuePlain: `{"urgent_hours":2,"same_day_cutoff":"16:58","next_day_time":"12:00","normal_days":1,"long_days":3}`}).Error; err != nil {
		t.Fatal(err)
	}
	plan, refused := callDongNghiepTool(t, t.Context(), f.tenant, f.message(dongNghiepFixtureManager), agents.ToolInternalWorkPlan,
		map[string]any{"assignees": []string{"Mia"}, "title": "Gọi lại khách", "due_level": "trong_ngay"})
	if refused {
		t.Fatalf("plan = %v", plan)
	}
	now = now.Add(10 * time.Minute)
	created, refused := callDongNghiepTool(t, t.Context(), f.tenant, f.message(dongNghiepFixtureManager), agents.ToolInternalWorkCommit, map[string]any{"plan_id": plan["plan_id"]})
	if refused || created["due_moved_since_plan"] != true {
		t.Fatalf("commit = %v", created)
	}
	if row := managedRow(t, f.tenant, "Gọi lại khách"); !row.DueAt.Equal(time.Date(2027, 1, 6, 5, 0, 0, 0, time.UTC)) {
		t.Fatalf("due = %v", row.DueAt)
	}
}

func dongNghiepMCPToolsFor(t *testing.T, f dongNghiepFixture) []erpMCPTool {
	t.Helper()
	p := f.message(dongNghiepFixtureManager)
	return withProposedDue(dongNghiepMCPTools(), engine.AutoDeadlineOn(t.Context(), f.tenant, p.ChannelID))
}

// The cards of Hỏi CQA and Telegram propose and move due times too.
func TestAppChatWorkDueMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	cleanWorkDue(t, f.tenant)
	boss := f.member(t, "Quản lý", "owner", `{}`)
	mia := f.member(t, "Bbi Mia Mỹ Anh", "member", `{}`)
	t.Cleanup(func() {
		for _, m := range []any{&models.InternalWorkReminderSchedule{}, &models.InternalWorkManagerReport{}, &models.CustomerCaseEvent{},
			&models.ManagedInternalWork{}, &models.InternalWorkBatch{}, &models.InternalWorkMessageLink{}, &models.CustomerCase{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	var oa models.Channel
	if err := db.DB.Where("tenant_id = ?", f.tenant).Take(&oa).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&oa).Updates(map[string]any{"is_active": true, "metadata": autoDeadlineChannel}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: oa.ID, UserID: mia.id, ZaloUserID: "z-" + mia.id[:8],
		Status: "active", Name: "Bbi Mia Mỹ Anh"}).Error; err != nil {
		t.Fatal(err)
	}
	var got string
	card := func(m *appChatMember, tool string, args gin.H) map[string]any {
		t.Helper()
		_, _, cards := m.ask(gin.H{"text": "Làm giúp"}, toolOnce(&got, tool, args))
		if len(cards) != 1 {
			t.Fatalf("cards = %v, the tool said %s", cards, got)
		}
		return cards[0]
	}
	confirm := func(m *appChatMember, id any) {
		t.Helper()
		if out := m.must(http.MethodPost, "/actions/"+id.(string)+"/confirm", nil, http.StatusOK)["action"].(map[string]any); out["status"] != "done" {
			t.Fatalf("confirmed = %v", out)
		}
	}
	proposed := card(boss, agents.ToolInternalWorkPlan, gin.H{"assignees": []string{"Mia"}, "title": "Lập kế hoạch sale", "due_level": "dai", "due_reason": "Nhiều bước"})
	if text := jsonText(proposed); !strings.Contains(text, "due_suggested") || !strings.Contains(text, "Nhiều bước") {
		t.Fatalf("card = %s", text)
	}
	confirm(boss, proposed["id"])
	row := managedRow(t, f.tenant, "Lập kế hoạch sale")
	if row.DueAt == nil || row.DueSource != workdeadline.SourceAI || row.DueLevel != "dai" {
		t.Fatalf("work = %+v", row)
	}
	var given models.CustomerCase
	if err := db.DB.Take(&given, "id = ?", row.CaseID).Error; err != nil {
		t.Fatal(err)
	}
	due := pkg.ToVN(time.Now().Add(72 * time.Hour)).Truncate(time.Minute)
	args := gin.H{"ref": given.DisplayRef(), "due_at": due.Format("2006-01-02 15:04")}
	if _, _, cards := mia.ask(gin.H{"text": "Dời hạn"}, toolOnce(&got, agents.ToolInternalWorkReminder, args)); len(cards) != 0 || !strings.Contains(got, "permission_denied") {
		t.Fatalf("Mia got %v, %s", cards, got)
	}
	confirm(boss, card(boss, agents.ToolInternalWorkReminder, args)["id"])
	if moved := managedRow(t, f.tenant, "Lập kế hoạch sale"); !moved.DueAt.Equal(due) || moved.DueSource != workdeadline.SourceStaff {
		t.Fatalf("moved = %+v, want %v", moved, due)
	}
	// Recorded work: the person in charge, here removing it.
	mine := recordedWork(t, f.tenant, oa.ID, mia.id, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
	args["ref"] = mine.DisplayRef()
	confirm(mia, card(mia, agents.ToolInternalWorkReminder, args)["id"])
	confirm(mia, card(mia, agents.ToolInternalWorkReminder, gin.H{"ref": mine.DisplayRef(), "due_at": "none"})["id"])
	var deadline models.InternalWorkDeadline
	if err := db.DB.Take(&deadline, "case_id = ?", mine.ID).Error; err != nil || deadline.DueAt != nil || deadline.Source != workdeadline.SourceStaff {
		t.Fatalf("deadline = %+v, %v", deadline, err)
	}
}
