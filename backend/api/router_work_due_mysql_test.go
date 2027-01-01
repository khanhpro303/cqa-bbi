package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// Who may move a due time on the web, and what moves with it.
func TestWorkDueRoutesMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	tenant, owner, mia, chau := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkDeadline{}, &models.InternalWorkReminderSchedule{}, &models.InternalWorkManagerReport{},
			&models.InternalWorkBoardRank{}, &models.InternalWorkBoardList{}, &models.ManagedInternalWork{}, &models.InternalWorkBatch{},
			&models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.AppSetting{}, &models.ActivityLog{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{owner, mia, chau}).Delete(&models.User{})
	})
	insert(&models.Tenant{ID: tenant, Name: "Work due", Slug: tenant, Settings: "{}"})
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "oa-" + tenant[:8], IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("x")}
	insert(&channel)
	middleware.SetJWTSecret("internal-work-due-testing-secret")
	tokens := map[string]string{}
	for id, role := range map[string]string{owner: "owner", mia: "member", chau: "member"} {
		insert(&models.User{ID: id, Email: id + "@example.test", PasswordHash: "fixture", Name: role})
		insert(&models.UserTenant{UserID: id, TenantID: tenant, Role: role})
		insert(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, UserID: id, ZaloUserID: "z-" + id[:8], Name: role + id[:4], Status: "active"})
		token, err := middleware.GenerateAccessToken(id, id+"@example.test", false)
		if err != nil {
			t.Fatal(err)
		}
		tokens[id] = token
	}
	router := SetupRouter(&config.Config{RateLimitPerIP: 200})
	request := func(user, method, path string, body any, want int) map[string]any {
		t.Helper()
		var reader io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = strings.NewReader(string(encoded))
		}
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+path, reader)
		req.Header.Set("Authorization", "Bearer "+tokens[user])
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s %v: got %d, want %d: %s", method, path, body, res.Code, want, res.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(res.Body.Bytes(), &out)
		return out
	}

	// Lengths of the levels.
	if got := request(owner, http.MethodGet, "/settings/work-deadlines", nil, http.StatusOK); got["urgent_hours"] != float64(2) || got["same_day_cutoff"] != "15:00" {
		t.Fatalf("defaults = %v", got)
	}
	lengths := map[string]any{"urgent_hours": 3, "same_day_cutoff": "14:00", "next_day_time": "11:00", "normal_days": 2, "long_days": 5}
	request(mia, http.MethodPut, "/settings/work-deadlines", lengths, http.StatusForbidden)
	request(owner, http.MethodPut, "/settings/work-deadlines", map[string]any{"urgent_hours": 0, "same_day_cutoff": "25:00"}, http.StatusBadRequest)
	request(owner, http.MethodPut, "/settings/work-deadlines", lengths, http.StatusOK)
	if got, err := workdeadline.LoadSettings(t.Context(), db.DB, tenant); err != nil || got.UrgentHours != 3 || got.LongDays != 5 {
		t.Fatalf("saved = %+v, %v", got, err)
	}

	// The create form suggests only while a channel has the switch on.
	suggest := map[string]any{"title": "Kiểm tồn FF901"}
	if got := request(owner, http.MethodGet, "/managed-internal-work/options", nil, http.StatusOK); got["can_suggest_due"] != false {
		t.Fatalf("options = %v", got["can_suggest_due"])
	}
	request(owner, http.MethodPost, "/managed-internal-work/suggest-due", suggest, http.StatusForbidden)
	if err := db.DB.Model(&channel).Update("metadata", `{"internal_work_alerts":{"enabled":true,"auto_deadline":true}}`).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(owner, http.MethodGet, "/managed-internal-work/options", nil, http.StatusOK); got["can_suggest_due"] != true {
		t.Fatalf("options = %v", got["can_suggest_due"])
	}
	// Without a model the level is the normal one.
	if got := request(owner, http.MethodPost, "/managed-internal-work/suggest-due", suggest, http.StatusOK); got["due_level"] != "thuong" || got["due_at"] == nil || got["due_reason"] == "" {
		t.Fatalf("suggested = %v", got)
	}

	// One batch of two cards.
	now := time.Now().UTC().Truncate(time.Second)
	// Evenings, so that working days do not move the reminders.
	evening := func(days int) time.Time {
		day := now.In(workdeadline.Location).AddDate(0, 0, days)
		return time.Date(day.Year(), day.Month(), day.Day(), 20, 0, 0, 0, workdeadline.Location).UTC()
	}
	first, later, last := evening(1), evening(2), evening(3)
	batch, err := casework.CreateManagedBatch(t.Context(), casework.ManagedCreateInput{TenantID: tenant, CreatorUserID: owner, IdempotencyKey: "due",
		Title: "Kiểm kho", AssigneeUserIDs: []string{mia, chau}, DueAt: &first, RemindAt: ptrTime(first.Add(-2 * time.Hour)),
		DueSource: workdeadline.SourceAI, DueLevel: "trong_ngay", DueReason: "Kiểm tồn"})
	if err != nil {
		t.Fatal(err)
	}
	cards := map[string]casework.ManagedWorkView{}
	for _, work := range batch.Work {
		cards[work.AssigneeID] = work
	}
	report := func() *time.Time {
		t.Helper()
		var rows []models.InternalWorkManagerReport
		if err := db.DB.Where("tenant_id = ? AND batch_id = ? AND kind = ?", tenant, batch.BatchID, casework.ManagedReportDue).Find(&rows).Error; err != nil || len(rows) != 1 {
			t.Fatalf("%d due reports, %v", len(rows), err)
		}
		return rows[0].NextRunAt
	}
	reminder := func(id, kind string) *time.Time {
		t.Helper()
		var rows []models.InternalWorkReminderSchedule
		if err := db.DB.Where("tenant_id = ? AND case_id = ? AND kind = ? AND is_active = ?", tenant, id, kind, true).Find(&rows).Error; err != nil || len(rows) > 1 {
			t.Fatalf("%d schedules, %v", len(rows), err)
		}
		if len(rows) == 0 {
			return nil
		}
		return rows[0].NextRunAt
	}
	same := func(name string, got *time.Time, want time.Time) {
		t.Helper()
		if got == nil || !got.Equal(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}
	managed := "/managed-internal-work/"
	patch := func(user, id string, version uint64, due string, want int) map[string]any {
		t.Helper()
		return request(user, http.MethodPatch, managed+id, map[string]any{"version": version, "due_at": due}, want)
	}
	patch(mia, cards[mia].ID, cards[mia].Version, later.Format(time.RFC3339), http.StatusForbidden)
	patch(chau, cards[mia].ID, cards[mia].Version, later.Format(time.RFC3339), http.StatusNotFound)
	patch(owner, cards[mia].ID, cards[mia].Version, now.Add(-time.Hour).Format(time.RFC3339), http.StatusBadRequest)
	patch(owner, cards[mia].ID, cards[mia].Version, "ngày mai", http.StatusBadRequest)
	patch(owner, cards[mia].ID, cards[mia].Version+7, later.Format(time.RFC3339), http.StatusConflict)
	same("report before", report(), first)
	patch(owner, cards[mia].ID, cards[mia].Version, later.Format(time.RFC3339), http.StatusOK)
	// The other card still is due first; Mia's reminder keeps its two hours.
	same("report after one card moved", report(), first)
	same("reminder", reminder(cards[mia].ID, "reminder"), later.Add(-2*time.Hour))
	same("the other reminder", reminder(cards[chau].ID, "reminder"), first.Add(-2*time.Hour))
	patch(owner, cards[chau].ID, cards[chau].Version, last.Format(time.RFC3339), http.StatusOK)
	same("report after both moved", report(), later)
	var row models.ManagedInternalWork
	if err := db.DB.Take(&row, "case_id = ?", cards[mia].ID).Error; err != nil || row.DueSource != workdeadline.SourceStaff || row.DueLevel != "" {
		t.Fatalf("row = %+v, %v", row, err)
	}
	patch(owner, cards[mia].ID, row.Version, "", http.StatusOK)
	same("report after one lost its due time", report(), last)

	// A reminder in working hours stays in them when the work is due as they
	// start. One that ended because the work was closed comes back with the next
	// due time, one that a person stopped does not.
	monday := evening(2)
	for monday.In(workdeadline.Location).Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, 1)
	}
	hour := func(days, hour, minute int) time.Time {
		day := monday.In(workdeadline.Location).AddDate(0, 0, days)
		return time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, workdeadline.Location).UTC()
	}
	one, err := casework.CreateManagedBatch(t.Context(), casework.ManagedCreateInput{TenantID: tenant, CreatorUserID: owner, IdempotencyKey: "hours",
		Title: "Giao mẫu", AssigneeUserIDs: []string{mia}, DueAt: ptrTime(hour(0, 10, 0)), RemindAt: ptrTime(hour(0, 9, 30))})
	if err != nil {
		t.Fatal(err)
	}
	card := one.Work[0].ID
	version := func() uint64 {
		t.Helper()
		var row models.ManagedInternalWork
		if err := db.DB.Take(&row, "case_id = ?", card).Error; err != nil {
			t.Fatal(err)
		}
		return row.Version
	}
	patch(owner, card, version(), hour(1, 8, 10).Format(time.RFC3339), http.StatusOK)
	same("reminder before opening time", reminder(card, "reminder"), hour(1, 8, 0))
	for _, status := range []string{"resolved", "open"} {
		request(owner, http.MethodPatch, managed+card, map[string]any{"version": version(), "status": status}, http.StatusOK)
	}
	if at := reminder(card, "reminder"); at != nil {
		t.Fatalf("closed work is reminded of at %v", at)
	}
	patch(owner, card, version(), hour(2, 15, 0).Format(time.RFC3339), http.StatusOK)
	same("reminder after reopening", reminder(card, "reminder"), hour(2, 14, 30))
	request(owner, http.MethodPut, managed+card+"/reminder", map[string]any{"version": version()}, http.StatusOK)
	patch(owner, card, version(), hour(3, 15, 0).Format(time.RFC3339), http.StatusOK)
	if at := reminder(card, "reminder"); at != nil {
		t.Fatalf("a stopped reminder came back at %v", at)
	}
	request(owner, http.MethodDelete, "/internal-work/"+card, nil, http.StatusNoContent)

	// Work a bot recorded.
	recorded := func(title, assignee string) models.CustomerCase {
		t.Helper()
		work, err := casework.Save(t.Context(), casework.Input{TenantID: tenant, ChannelID: channel.ID, ThreadType: "group", ThreadID: "g-" + title, SenderID: "khach",
			ReporterName: "Khách", TurnID: pkg.NewUUID(), Source: "zalo_oa", Title: title, Detail: title, At: now.Add(-time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Model(&work).UpdateColumn("assignee_id", assignee).Error; err != nil {
			t.Fatal(err)
		}
		return work
	}
	mine, theirs := recorded("soan-ao", mia), recorded("goi-lai", chau)
	edit := func(user, id string, body map[string]any, want int) map[string]any {
		t.Helper()
		return request(user, http.MethodPatch, "/internal-work/"+id, body, want)
	}
	edit(mia, theirs.ID, map[string]any{"due_at": later.Format(time.RFC3339)}, http.StatusNotFound)
	edit(mia, mine.ID, map[string]any{"due_at": later.Format(time.RFC3339), "status": "resolved"}, http.StatusBadRequest)
	edit(mia, mine.ID, map[string]any{"due_at": now.Add(-time.Hour).Format(time.RFC3339)}, http.StatusBadRequest)
	changed := edit(mia, mine.ID, map[string]any{"due_at": later.Format(time.RFC3339)}, http.StatusOK)["case"].(map[string]any)
	if changed["due_source"] != "staff" || changed["due_at"] == nil {
		t.Fatalf("changed = %v", changed)
	}
	if reminder(mine.ID, casework.ScheduleDeadline) == nil {
		t.Fatal("no reminder of the new due time")
	}
	// Someone who still saw the work without a due time does not overwrite it.
	edit(owner, mine.ID, map[string]any{"due_at": last.Format(time.RFC3339), "seen_due_at": ""}, http.StatusConflict)
	edit(owner, mine.ID, map[string]any{"due_at": later.Add(time.Hour).Format(time.RFC3339), "seen_due_at": changed["due_at"]}, http.StatusOK)
	// Both kinds show their due time on the board and in the details.
	board := request(mia, http.MethodGet, "/managed-internal-work", nil, http.StatusOK)
	seen := map[string]any{}
	for _, item := range board["items"].([]any) {
		item := item.(map[string]any)
		seen[item["id"].(string)] = item["due_at"]
	}
	if seen[mine.ID] == nil || len(seen) != 2 {
		t.Fatalf("board = %v", seen)
	}
	if detail := request(mia, http.MethodGet, "/internal-work/"+mine.ID, nil, http.StatusOK)["case"].(map[string]any); detail["due_at"] == nil {
		t.Fatalf("detail = %v", detail)
	}
	edit(owner, mine.ID, map[string]any{"status": "resolved"}, http.StatusOK)
	if at := reminder(mine.ID, casework.ScheduleDeadline); at != nil {
		t.Fatalf("finished work is reminded of at %v", at)
	}
	edit(mia, mine.ID, map[string]any{"due_at": last.Format(time.RFC3339)}, http.StatusForbidden)
	edit(mia, mine.ID, map[string]any{"status": "in_progress"}, http.StatusOK)
	if reminder(mine.ID, casework.ScheduleDeadline) == nil {
		t.Fatal("reopened work is not reminded of")
	}
	edit(mia, mine.ID, map[string]any{"due_at": ""}, http.StatusOK)
	if at := reminder(mine.ID, casework.ScheduleDeadline); at != nil {
		t.Fatalf("work without a due time is reminded of at %v", at)
	}

	// Deleted work leaves nothing behind.
	request(owner, http.MethodDelete, "/internal-work/"+mine.ID, nil, http.StatusNoContent)
	var left int64
	if err := db.DB.Model(&models.InternalWorkDeadline{}).Where("case_id = ?", mine.ID).Count(&left).Error; err != nil || left != 0 {
		t.Fatalf("%d due times of deleted work, %v", left, err)
	}
}

func ptrTime(at time.Time) *time.Time { return &at }
