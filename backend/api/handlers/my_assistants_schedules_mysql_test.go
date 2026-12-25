package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// scheduleFixture is a workspace without schedules of others in the way: the
// loop serves every company.
func scheduleFixture(t *testing.T) chatFixture {
	t.Helper()
	f := newChatFixture(t)
	if err := db.DB.AutoMigrate(&models.AssistantSchedule{}); err != nil {
		t.Fatal(err)
	}
	clean := func() { db.DB.Where("1 = 1").Delete(&models.AssistantSchedule{}) }
	clean()
	t.Cleanup(clean)
	return f
}

func daily(assistant, at string, more map[string]any) map[string]any {
	draft := map[string]any{"assistant_id": assistant, "title": "Tồn kho sáng", "goal": "Liệt kê mã sắp hết", "expected": "Bảng", "on": true,
		"when": map[string]any{"repeat": "daily", "time": at}}
	for key, value := range more {
		draft[key] = value
	}
	return draft
}

// due makes a schedule's time come at at.
func (f chatFixture) due(t *testing.T, id string, at time.Time) {
	t.Helper()
	if err := db.DB.Model(&models.AssistantSchedule{}).Where("id = ?", id).UpdateColumn("next_run_at", at.Truncate(time.Second)).Error; err != nil {
		t.Fatal(err)
	}
}

func (f chatFixture) scheduled(t *testing.T, id string) models.AssistantSchedule {
	t.Helper()
	var sch models.AssistantSchedule
	if err := db.DB.Where("id = ?", id).Take(&sch).Error; err != nil {
		t.Fatal(err)
	}
	return sch
}

// tick looks at the due schedules at now.
func (f chatFixture) tick(t *testing.T, now time.Time) {
	t.Helper()
	if err := runDueSchedules(t.Context(), now); err != nil {
		t.Fatal(err)
	}
}

func (f chatFixture) end(t *testing.T, taskID string) {
	t.Helper()
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", taskID).UpdateColumn("status", agenttask.Succeeded).Error; err != nil {
		t.Fatal(err)
	}
}

// A person keeps schedules of their own assistants, within the company's
// limit; nobody else reads or changes them.
func TestAssistantSchedulesOnThePageMySQL(t *testing.T) {
	f := scheduleFixture(t)
	mine, theirs := f.newAssistant(t, "user-1", "Kho", nil), f.newAssistant(t, "user-2", "Kho", nil)
	const page = "/my-assistants/schedules"
	first := f.staff(t, "user-1", http.MethodPost, page, daily(mine, "08:00", nil), http.StatusOK)
	id := first["id"].(string)
	if when := first["when"].(map[string]any); when["repeat"] != "weekly" || len(when["weekdays"].([]any)) != 7 || first["on"] != true || first["next_run_at"] == nil {
		t.Errorf("made %v", first)
	}
	for field, draft := range map[string]map[string]any{
		"goal":       daily(mine, "08:00", map[string]any{"goal": " "}),
		"date":       daily(mine, "", map[string]any{"when": map[string]any{"repeat": "once", "date": "2020-01-01", "time": "08:00"}}),
		"time":       daily(mine, "25:00", nil),
		"budget_usd": daily(mine, "08:00", map[string]any{"budget_usd": 50}),
		"chat_id":    daily(mine, "08:00", map[string]any{"chat_id": "of-another"}),
	} {
		if out := f.staff(t, "user-1", http.MethodPost, page, draft, http.StatusBadRequest); out["field"] != field || out["message"] == "" {
			t.Errorf("a wrong %s: %v", field, out)
		}
	}
	f.staff(t, "user-1", http.MethodPost, page, daily(theirs, "08:00", nil), http.StatusNotFound)
	f.staff(t, "user-2", http.MethodPut, page+"/"+id, daily(theirs, "08:00", nil), http.StatusNotFound)
	f.staff(t, "user-2", http.MethodDelete, page+"/"+id, nil, http.StatusNotFound)
	if out := f.staff(t, "user-2", http.MethodGet, page, nil, http.StatusOK); len(out["schedules"].([]any)) != 0 {
		t.Errorf("another person reads %v", out)
	}

	// Off, then on again, with what it did last kept.
	if err := db.DB.Model(&models.AssistantSchedule{}).Where("id = ?", id).UpdateColumn("last_task_id", "gone").Error; err != nil {
		t.Fatal(err)
	}
	if off := f.staff(t, "user-1", http.MethodPut, page+"/"+id, daily(mine, "08:00", map[string]any{"on": false}), http.StatusOK); off["on"] != false || off["next_run_at"] != nil {
		t.Errorf("off = %v", off)
	}
	f.staff(t, "user-1", http.MethodPut, page+"/"+id, daily(mine, "09:30", nil), http.StatusOK)
	if sch := f.scheduled(t, id); sch.NextRunAt == nil || sch.LastTaskID != "gone" || agenttask.ReadScheduleRule(sch).Time != "09:30" {
		t.Errorf("on again = %+v", sch)
	}
	if out := f.staff(t, "user-1", http.MethodGet, page, nil, http.StatusOK); len(out["schedules"].([]any)) != 1 || out["time_zone"] == "" {
		t.Errorf("list = %v", out)
	}
	out := f.staff(t, "user-1", http.MethodGet, "/my-assistants/chats", nil, http.StatusOK)
	if chats := out["chats"].([]any); len(chats) != 1 || chats[0].(map[string]any)["can_write"] != true || chats[0].(map[string]any)["kind"] != "zalo_oa" {
		t.Errorf("chats = %v", chats)
	}

	for range 2 {
		f.staff(t, "user-1", http.MethodPost, page, daily(mine, "10:00", nil), http.StatusOK)
	}
	if out := f.staff(t, "user-1", http.MethodPost, page, daily(mine, "11:00", nil), http.StatusConflict); out["error"] != "too_many_schedules" {
		t.Errorf("a fourth: %v", out)
	}
	f.staff(t, "user-1", http.MethodDelete, page+"/"+id, nil, http.StatusOK)

	// An assistant takes its schedules along, and so does a member who leaves.
	f.staff(t, "user-2", http.MethodPost, page, daily(theirs, "08:00", nil), http.StatusOK)
	f.staff(t, "user-1", http.MethodDelete, "/my-assistants/"+mine, nil, http.StatusOK)
	if out := f.staff(t, "user-1", http.MethodGet, page, nil, http.StatusOK); len(out["schedules"].([]any)) != 0 {
		t.Errorf("left after the assistant: %v", out)
	}
	if err := agents.DeletePersonalAgentsOf(db.DB, f.tenant, "user-2"); err != nil {
		t.Fatal(err)
	}
	var left int64
	if db.DB.Model(&models.AssistantSchedule{}).Where("tenant_id = ?", f.tenant).Count(&left); left != 0 {
		t.Errorf("%d schedules left of who is gone", left)
	}
}

// A due time gives the work once, as the person would, and never piles it up.
func TestDueSchedulesGiveWorkMySQL(t *testing.T) {
	f := scheduleFixture(t)
	assistant := f.newAssistant(t, "user-1", "Kho", nil)
	var chat models.AssistantChat
	if err := db.DB.Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Take(&chat).Error; err != nil {
		t.Fatal(err)
	}
	add := func(user, assistant string) string {
		return f.staff(t, user, http.MethodPost, "/my-assistants/schedules", daily(assistant, "08:00", nil), http.StatusOK)["id"].(string)
	}
	id := f.staff(t, "user-1", http.MethodPost, "/my-assistants/schedules", daily(assistant, "08:00", map[string]any{"chat_id": chat.ID, "budget_usd": 1.5}), http.StatusOK)["id"].(string)

	now, times := time.Now(), 0
	due := func(id string) {
		times++ // each is another time of the schedule
		f.due(t, id, now.Add(-time.Duration(times)*time.Second))
	}
	f.tick(t, now)
	if sch := f.scheduled(t, id); sch.LastTaskID != "" {
		t.Fatal("ran before its time")
	}
	due(id)
	waiting := f.scheduled(t, id)
	f.tick(t, now)
	sch := f.scheduled(t, id)
	var task models.AgentTask
	if err := db.DB.Where("id = ?", sch.LastTaskID).Take(&task).Error; err != nil {
		t.Fatal(err)
	}
	if task.OwnerUserID != "user-1" || task.CreatedBy != "user-1" || task.AgentID != assistant || task.Goal != "Liệt kê mã sắp hết" || task.BudgetUSD != 1.5 ||
		!strings.HasPrefix(task.Expected, "Bảng\n\nViệc này do lịch tự giao, lần ") || strings.Contains(task.Expected, "{") {
		t.Errorf("task = %+v", task)
	}
	if !sch.NextRunAt.After(now) || sch.LastRunAt == nil || sch.Note != "" {
		t.Errorf("after it ran = %+v", sch)
	}
	var told int64
	if db.DB.Model(&models.AgentTaskChat{}).Where("root_id = ? AND chat_id = ?", task.ID, chat.ID).Count(&told); told != 1 {
		t.Error("the bot is not to report it")
	}

	// The server stopped after the give: the time gives nothing more.
	if err := db.DB.Save(&waiting).Error; err != nil {
		t.Fatal(err)
	}
	f.tick(t, now)
	if sch := f.scheduled(t, id); sch.LastTaskID != task.ID || !sch.NextRunAt.After(now) {
		t.Errorf("after a restart = %+v", sch)
	}

	// The next time waits for the last work, and is passed by at length.
	due(id)
	f.tick(t, now)
	if sch := f.scheduled(t, id); sch.LastTaskID != task.ID || sch.NextRunAt.After(now) || !strings.Contains(sch.Note, "đang chờ: việc của lần trước chưa xong") {
		t.Errorf("with the last work open = %+v", sch)
	}
	f.tick(t, now.Add(scheduleLate+time.Hour))
	if sch := f.scheduled(t, id); sch.LastTaskID != task.ID || !sch.NextRunAt.After(now) || !strings.HasPrefix(sch.Note, "Bỏ qua lần ") {
		t.Errorf("passed by = %+v", sch)
	}

	// While work of a schedule is being done, others wait, whoever's they are;
	// work that waits for its owner holds nobody else up.
	f.member(t, "user-2", personalGrant)
	other := add("user-2", f.newAssistant(t, "user-2", "Kho", nil))
	due(other)
	f.tick(t, now)
	if sch := f.scheduled(t, other); sch.LastTaskID != "" || !strings.Contains(sch.Note, "đang bận") {
		t.Errorf("beside other scheduled work = %+v", sch)
	}
	f.waits(t, task.ID, agenttask.Question{Kind: agenttask.AskQuestion, Text: "Kho nào?"})
	f.tick(t, now)
	given := f.scheduled(t, other)
	if given.LastTaskID == "" || given.Note != "" {
		t.Errorf("once there is room = %+v", given)
	}
	f.end(t, given.LastTaskID)

	// The person's own open work: one place is left while two are allowed.
	second := add("user-1", assistant)
	due(second)
	f.tick(t, now)
	ran := f.scheduled(t, second)
	if ran.LastTaskID == "" {
		t.Fatalf("with a place left = %+v", ran)
	}
	f.end(t, task.ID)
	f.end(t, ran.LastTaskID)
	for _, goal := range []string{"Một", "Hai"} {
		f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": assistant, "goal": goal}, http.StatusCreated)
	}
	due(second)
	f.tick(t, now)
	if sch := f.scheduled(t, second); sch.LastTaskID != ran.LastTaskID || !strings.Contains(sch.Note, "đủ số việc mở") {
		t.Errorf("with no place left = %+v", sch)
	}
	if err := db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).UpdateColumn("status", agenttask.Succeeded).Error; err != nil {
		t.Fatal(err)
	}

	// What refuses the person's click refuses the schedule, and says so.
	for why, change := range map[string]func(){
		"trợ lý đang tắt": func() {
			db.DB.Model(&models.AIAgent{}).Where("id = ?", assistant).UpdateColumn("is_active", false)
		},
		"không còn quyền": func() { f.member(t, "user-1", `{}`) },
	} {
		due(second)
		change()
		f.tick(t, now)
		if sch := f.scheduled(t, second); sch.LastTaskID != ran.LastTaskID || !sch.NextRunAt.After(now) || !strings.Contains(sch.Note, why) {
			t.Errorf("%s = %+v", why, sch)
		}
		f.member(t, "user-1", personalGrant)
		db.DB.Model(&models.AIAgent{}).Where("id = ?", assistant).UpdateColumn("is_active", true)
	}
	limits := agenttask.DefaultLimits()
	limits.PersonalSchedulesOff = true
	if err := agenttask.SaveLimits(t.Context(), db.DB, f.tenant, limits); err != nil {
		t.Fatal(err)
	}
	due(second)
	f.tick(t, now)
	if sch := f.scheduled(t, second); sch.LastTaskID != ran.LastTaskID || !strings.Contains(sch.Note, "tắt lịch") {
		t.Errorf("with schedules off = %+v", sch)
	}
	f.staff(t, "user-1", http.MethodPost, "/my-assistants/schedules", daily(assistant, "08:00", nil), http.StatusConflict)
	if err := agenttask.SaveLimits(t.Context(), db.DB, f.tenant, agenttask.Limits{}); err != nil {
		t.Fatal(err)
	}

	if err := db.DB.Where("id IN ?", []string{id, other}).Delete(&models.AssistantSchedule{}).Error; err != nil {
		t.Fatal(err)
	}

	// Agents off for the company: nothing moves, and a day later it is late.
	due(second)
	before := f.scheduled(t, second)
	if err := agentswitch.Set(db.DB, f.tenant, false); err != nil {
		t.Fatal(err)
	}
	f.tick(t, now)
	if sch := f.scheduled(t, second); !sch.NextRunAt.Equal(*before.NextRunAt) {
		t.Errorf("with agents off = %+v", sch)
	}
	if err := agentswitch.Set(db.DB, f.tenant, true); err != nil {
		t.Fatal(err)
	}
	f.tick(t, now.Add(24*time.Hour))
	if sch := f.scheduled(t, second); sch.LastTaskID != ran.LastTaskID || !strings.Contains(sch.Note, "quá giờ hẹn") {
		t.Errorf("late = %+v", sch)
	}

	// A single time is over once it ran.
	at := now.Add(2 * time.Hour).In(agenttask.ScheduleZone(f.tenant))
	once := f.staff(t, "user-1", http.MethodPost, "/my-assistants/schedules", daily(assistant, "", map[string]any{
		"when": map[string]any{"repeat": "once", "date": at.Format(time.DateOnly), "time": at.Format("15:04")}}), http.StatusOK)["id"].(string)
	f.tick(t, at.Add(time.Minute))
	if sch := f.scheduled(t, once); sch.LastTaskID == "" || sch.NextRunAt != nil {
		t.Errorf("a single time = %+v", sch)
	}
}

// By chat a person sets, changes and stops schedules, and hears back there.
func TestAssistantSchedulesByChatMySQL(t *testing.T) {
	f := scheduleFixture(t)
	f.ok(t, "user-1", "m1", agents.ToolSaveMyAssistant, map[string]any{"name": "Kho", "instructions": "Lo tồn kho."})
	const tool = agents.ToolSaveMyAssistantSchedule
	morning := map[string]any{"assistant": "kho", "title": "Tồn sáng", "goal": "Liệt kê mã sắp hết", "repeat": "weekly", "weekdays": []int{1, 2, 3, 4, 5}, "time": "08:00"}
	made := f.ok(t, "user-1", "m2", tool, morning)
	line := made["saved"].(map[string]any)
	id := line["schedule_id"].(string)
	if made["created"] != true || line["next_run"] == nil || made["now"] == nil || line["reports_in_this_chat"] != true || !strings.Contains(made["notice"].(string), "7 ngày") {
		t.Errorf("made %v", made)
	}
	if again := f.ok(t, "user-1", "m2", tool, morning)["saved"].(map[string]any); again["schedule_id"] != id {
		t.Errorf("the same message made %v", again)
	}
	evening := map[string]any{"assistant": "Kho", "goal": "Liệt kê mã sắp hết", "repeat": "daily", "time": "17:00", "report_here": false}
	if second := f.ok(t, "user-1", "m2", tool, evening)["saved"].(map[string]any); second["schedule_id"] == id || second["reports_in_this_chat"] != false {
		t.Errorf("another time of the same message = %v", second)
	}
	if list := f.ok(t, "user-1", "m3", agents.ToolMyAssistants, nil); len(list["schedules"].([]any)) != 2 {
		t.Errorf("schedules = %v", list["schedules"])
	}
	changed := f.ok(t, "user-1", "m3", tool, map[string]any{"schedule_id": id, "time": "09:15"})
	if line := changed["saved"].(map[string]any); changed["created"] != false || line["goal"] != "Liệt kê mã sắp hết" || !strings.HasPrefix(line["next_run"].(string), "09:15") || line["reports_in_this_chat"] != true {
		t.Errorf("changed = %v", changed)
	}
	if off := f.ok(t, "user-1", "m4", tool, map[string]any{"schedule_id": id, "on": false})["saved"].(map[string]any); off["on"] != false || off["next_run"] != nil {
		t.Errorf("off = %v", off)
	}
	f.refused(t, "user-2", "m4", tool, map[string]any{"schedule_id": id, "on": true}, "schedule_not_found")
	f.refused(t, "user-1", "m5", tool, map[string]any{"goal": "x", "repeat": "daily", "time": "08:00"}, "assistant_not_found")
	f.refused(t, "user-1", "m5", tool, map[string]any{"assistant": "Kho", "goal": "x", "repeat": "once", "date": "2020-01-01", "time": "08:00"}, "invalid_assistant")
	f.ok(t, "user-1", "m5", tool, map[string]any{"assistant": "Kho", "goal": "x", "repeat": "monthly", "month_day": 0, "time": "08:00"})
	f.refused(t, "user-1", "m6", tool, map[string]any{"assistant": "Kho", "goal": "y", "repeat": "daily", "time": "10:00"}, "too_many_schedules")
}
