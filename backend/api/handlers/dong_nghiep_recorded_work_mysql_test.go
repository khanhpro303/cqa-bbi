package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// recordedWork is work a bot noted in a customer's group, with assignee in
// charge.
func recordedWork(t *testing.T, tenant, channelID, assigneeID, assigneeName, title string) models.CustomerCase {
	t.Helper()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ActivityLog{})
	})
	work, err := casework.Save(t.Context(), casework.Input{TenantID: tenant, ChannelID: channelID, ThreadType: "group", ThreadID: "g-" + uuid.NewString()[:8],
		SenderID: "khach-1", ReporterName: "Anh Tuấn", TurnID: uuid.NewString(), Source: "zalo_oa", Title: title, Detail: "Khách hẹn lấy lúc 16h",
		At: time.Now().UTC().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&work).UpdateColumns(map[string]any{"assignee_id": assigneeID, "assignee_name": assigneeName}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Take(&work, "id = ?", work.ID).Error; err != nil {
		t.Fatal(err)
	}
	return work
}

func caseEvents(t *testing.T, caseID string) (events []models.CustomerCaseEvent) {
	t.Helper()
	if err := db.DB.Where("case_id = ? AND kind <> ?", caseID, "opened").Order("created_at, kind DESC").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	return events
}

// Work the bot recorded from a chat is found and moved on by its assignee in
// their own chat with the bot, by the rules of the web page.
func TestDongNghiepRecordedWorkMySQL(t *testing.T) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) {
			useTestRedis(t)
			f := newDongNghiepFixture(t, channelType)
			call := func(p *engine.GroupPermissionContext, tool string, args map[string]any) (map[string]any, bool) {
				t.Helper()
				return callDongNghiepTool(t, t.Context(), f.tenant, p, tool, args)
			}
			refuse := func(sender, tool, code string, args map[string]any) map[string]any {
				t.Helper()
				body, refused := call(f.message(sender), tool, args)
				if !refused || body["error"] != code {
					t.Fatalf("%s %v = %v, want %s", tool, args, body, code)
				}
				return body
			}
			find := func(sender string, args map[string]any) map[string]map[string]any {
				t.Helper()
				body, refused := call(f.message(sender), agents.ToolInternalWorkFind, args)
				if refused {
					t.Fatalf("find %v = %v", args, body)
				}
				found := map[string]map[string]any{}
				for _, item := range body["items"].([]any) {
					item := item.(map[string]any)
					found[item["ref"].(string)] = item
				}
				return found
			}

			mine := recordedWork(t, f.tenant, f.channel.ID, f.mia, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
			bosses := recordedWork(t, f.tenant, f.channel.ID, f.manager, "Quản lý fixture", "Gọi lại đại lý Minh Phát")
			nobodys := recordedWork(t, f.tenant, f.channel.ID, "", "", "Kiểm tồn FF818")
			plan, _ := call(f.message(dongNghiepFixtureManager), agents.ToolInternalWorkPlan, map[string]any{"assignees": []string{"Mia"}, "title": "Kiểm kho"})
			created, refused := call(f.message(dongNghiepFixtureManager), agents.ToolInternalWorkCommit, map[string]any{"plan_id": plan["plan_id"]})
			if refused {
				t.Fatalf("commit = %v", created)
			}
			given := created["created"].([]any)[0].(map[string]any)["ref"].(string)

			// Each person sees what the board shows them.
			for _, seen := range []struct {
				sender string
				args   map[string]any
				refs   []string
			}{
				{dongNghiepFixtureMia, nil, []string{given, mine.DisplayRef()}},
				{dongNghiepFixtureMia, map[string]any{"mine": "assigned_to_me"}, []string{given, mine.DisplayRef()}},
				{dongNghiepFixtureMia, map[string]any{"source": "recorded"}, []string{mine.DisplayRef()}},
				{dongNghiepFixtureMia, map[string]any{"source": "assigned"}, []string{given}},
				{dongNghiepFixtureMia, map[string]any{"query": bosses.DisplayRef()}, nil},
				{dongNghiepFixtureMia, map[string]any{"query": mine.WorkRef}, []string{mine.DisplayRef()}},
				{dongNghiepFixtureManager, nil, []string{given, mine.DisplayRef(), bosses.DisplayRef(), nobodys.DisplayRef()}},
				{dongNghiepFixtureManager, map[string]any{"mine": "assigned_by_me"}, []string{given}},
			} {
				found := find(seen.sender, seen.args)
				if len(found) != len(seen.refs) {
					t.Fatalf("%s found %v with %v, want %v", seen.sender, found, seen.args, seen.refs)
				}
				for _, ref := range seen.refs {
					if found[ref] == nil {
						t.Fatalf("%s did not find %s with %v: %v", seen.sender, ref, seen.args, found)
					}
				}
			}
			refuse(dongNghiepFixtureMia, agents.ToolInternalWorkFind, "invalid_request", map[string]any{"source": "other"})
			// The bot is told that nobody assigned it.
			found := find(dongNghiepFixtureMia, nil)
			if brief := found[mine.DisplayRef()]; brief["recorded_from_chat"] != true || brief["reported_by"] != "Anh Tuấn" || brief["assigned_by"] != nil {
				t.Fatalf("recorded work = %v", brief)
			}
			if brief := found[given]; brief["recorded_from_chat"] != nil || brief["reported_by"] != nil || brief["assigned_by"] != "Quản lý fixture" {
				t.Fatalf("assigned work = %v", brief)
			}
			if body, _ := call(f.message(dongNghiepFixtureManager), agents.ToolInternalWorkFind, map[string]any{"limit": 2}); body["maybe_more"] != true {
				t.Fatalf("a cut list = %v", body)
			}
			if body, _ := call(f.message(dongNghiepFixtureMia), agents.ToolInternalWorkFind, nil); body["maybe_more"] != nil {
				t.Fatalf("a whole list = %v", body)
			}

			// Newer recorded work does not push assigned work out of a short list,
			// and the code is found as the bot's messages write it.
			for _, sender := range []string{dongNghiepFixtureMia, dongNghiepFixtureManager} {
				body, _ := call(f.message(sender), agents.ToolInternalWorkFind, map[string]any{"limit": 1})
				if first := body["items"].([]any)[0].(map[string]any); first["ref"] != given {
					t.Fatalf("a short list = %v, want %s", body, given)
				}
			}
			if found := find(dongNghiepFixtureMia, map[string]any{"query": "#" + mine.DisplayRef()}); len(found) != 1 {
				t.Fatalf("found by #code = %v", found)
			}

			// What it cannot hold is refused with the way out, and nothing is written.
			later := time.Now().Add(26 * time.Hour).Format("2006-01-02 15:04")
			body := refuse(dongNghiepFixtureMia, agents.ToolInternalWorkProgress, "recorded_work_has_no_eta",
				map[string]any{"ref": mine.DisplayRef(), "status": "in_progress", "eta": later})
			if !strings.Contains(body["message"].(string), "note") {
				t.Fatalf("refusal = %v", body)
			}
			refuse(dongNghiepFixtureManager, agents.ToolInternalWorkReminder, "recorded_work_has_no_reminder", map[string]any{"ref": mine.DisplayRef(), "now": true})
			// To someone else it does not exist.
			refuse(dongNghiepFixtureMia, agents.ToolInternalWorkProgress, "not_found", map[string]any{"ref": bosses.DisplayRef(), "status": "resolved"})
			if events := append(caseEvents(t, mine.ID), caseEvents(t, bosses.ID)...); len(events) != 0 {
				t.Fatalf("refused changes wrote %+v", events)
			}

			done := f.message(dongNghiepFixtureMia)
			report := map[string]any{"ref": "#" + mine.DisplayRef(), "status": "resolved", "note": "Đã gửi kho"}
			body, refused = call(done, agents.ToolInternalWorkProgress, report)
			if refused || body["assigner_notified"] != false || body["updated"].([]any)[0].(map[string]any)["status"] != "Đã xong" {
				t.Fatalf("progress = %v", body)
			}
			// The board and the history show it as a change made on the web.
			board, err := casework.ListManagedWork(t.Context(), casework.ManagedWorkScope{TenantID: f.tenant, UserID: f.mia})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range board {
				if item.ID == mine.ID && (item.Status != "resolved" || item.ResolvedAt == nil || !item.UpdatedAt.After(mine.UpdatedAt)) {
					t.Fatalf("board = %+v", item)
				}
			}
			events := caseEvents(t, mine.ID)
			if len(events) != 2 || events[0].Kind != "status" || events[0].Text != "Mới, chưa xử lý → Đã xử lý xong" || events[1].Kind != "note" ||
				events[1].Text != "Đã gửi kho" || events[0].Actor != "staff" || events[0].ActorName != "Bbi Mia Mỹ Anh" {
				t.Fatalf("history = %+v", events)
			}
			if n := f.count(t, &models.InternalWorkManagerReport{}, "1 = 1"); n != 0 {
				t.Fatalf("%d reports to an assigner there is none of", n)
			}
			if n := f.count(t, &models.ActivityLog{}, "resource_id = ? AND user_id = ? AND action = ?", mine.ID, f.mia, "customer_case.updated"); n != 1 {
				t.Fatalf("%d lines in the activity log", n)
			}
			// The queue runs the message again: written once.
			again := *done
			again.Retry = true
			if body, refused := call(&again, agents.ToolInternalWorkProgress, report); refused || body["already_updated"] != true || len(caseEvents(t, mine.ID)) != 2 {
				t.Fatalf("the same message again = %v", body)
			}
			// As on the web, the assignee may open it again, and an admin may move anyone's.
			for _, change := range []struct{ sender, ref, status string }{
				{dongNghiepFixtureMia, mine.DisplayRef(), "in_progress"}, {dongNghiepFixtureManager, mine.DisplayRef(), "cancelled"},
				{dongNghiepFixtureManager, nobodys.DisplayRef(), "in_progress"},
			} {
				if body, refused := call(f.message(change.sender), agents.ToolInternalWorkProgress, map[string]any{"ref": change.ref, "status": change.status}); refused {
					t.Fatalf("%+v = %v", change, body)
				}
			}
			var last models.CustomerCase
			if err := db.DB.Take(&last, "id = ?", mine.ID).Error; err != nil || last.Status != "cancelled" || last.ResolvedAt == nil {
				t.Fatalf("work = %+v, %v", last, err)
			}
		})
	}
}

// An update of recorded work names what the person saw, and is all or nothing.
func TestUpdateRecordedWorkMySQL(t *testing.T) {
	f := newDongNghiepFixture(t, "zalo_oa")
	work := recordedWork(t, f.tenant, f.channel.ID, f.mia, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
	change := casework.ManagedProgressInput{TenantID: f.tenant, UserID: f.mia, CaseID: work.ID, Status: "in_progress", Version: casework.RecordedRevision(work),
		At: work.UpdatedAt.Add(-time.Minute)}
	refused := errors.New("no longer staff")
	failing := change
	failing.Confirm = func(*gorm.DB, string, *time.Time) error { return refused }
	if _, err := customercases.UpdateRecordedWork(t.Context(), failing); !errors.Is(err, refused) {
		t.Fatalf("refused at the end = %v", err)
	}
	moved, err := customercases.UpdateRecordedWork(t.Context(), change)
	if err != nil || moved.Status != "in_progress" || moved.Revision() <= change.Version || !moved.CanProgress || moved.CanManage {
		t.Fatalf("moved = %+v, %v", moved, err)
	}
	change.Status = "resolved"
	if _, err := customercases.UpdateRecordedWork(t.Context(), change); !errors.Is(err, casework.ErrManagedConflict) {
		t.Fatalf("a change over a newer one = %v", err)
	}
	if events := caseEvents(t, work.ID); len(events) != 1 {
		t.Fatalf("history = %+v", events)
	}
	// The check of the chat locks its channel, so it runs before the work is
	// locked: another connection can still lock the work meanwhile.
	free := change
	free.Status, free.Note, free.Version = "", "Khách hẹn chiều", moved.Revision()
	free.Confirm = func(*gorm.DB, string, *time.Time) error {
		return db.DB.Transaction(func(other *gorm.DB) error {
			return other.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).Take(&models.CustomerCase{}, "id = ?", work.ID).Error
		})
	}
	noted, err := customercases.UpdateRecordedWork(t.Context(), free)
	if err != nil || noted.Status != "in_progress" || noted.Revision() <= moved.Revision() {
		t.Fatalf("noted = %+v, %v", noted, err)
	}
	moved = noted
	eta, position := time.Now().Add(time.Hour), int64(1)
	for name, wrong := range map[string]func(*casework.ManagedProgressInput){
		"no change": func(in *casework.ManagedProgressInput) { in.Status = "" },
		"status":    func(in *casework.ManagedProgressInput) { in.Status = "done" },
		"eta":       func(in *casework.ManagedProgressInput) { in.ETA = &eta },
		"position":  func(in *casework.ManagedProgressInput) { in.Position = &position },
		"revision":  func(in *casework.ManagedProgressInput) { in.Version = 0 },
		"long note": func(in *casework.ManagedProgressInput) { in.Note = strings.Repeat("ă", 4001) },
	} {
		in := change
		in.Version = moved.Revision()
		wrong(&in)
		if _, err := customercases.UpdateRecordedWork(t.Context(), in); !errors.Is(err, casework.ErrManagedInvalid) {
			t.Errorf("%s = %v", name, err)
		}
	}
	// Assigned work goes only through its versioned update, and nobody else's
	// work exists.
	batch, err := casework.CreateManagedBatch(t.Context(), casework.ManagedCreateInput{TenantID: f.tenant, CreatorUserID: f.manager, IdempotencyKey: "k",
		Title: "Kiểm kho", AssigneeUserIDs: []string{f.mia}})
	if err != nil {
		t.Fatal(err)
	}
	bosses := recordedWork(t, f.tenant, f.channel.ID, f.manager, "Quản lý fixture", "Gọi lại đại lý")
	for _, id := range []string{batch.Work[0].ID, bosses.ID, uuid.NewString()} {
		if _, err := customercases.UpdateRecordedWork(t.Context(), casework.ManagedProgressInput{TenantID: f.tenant, UserID: f.mia, CaseID: id, Status: "resolved", Version: 1}); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("work %s = %v", id, err)
		}
	}
}

// The in-app chat and Telegram, which share its cards, do the same.
func TestAppChatRecordedWorkMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	mia := f.member(t, "Bbi Mia Mỹ Anh", "member", `{}`)
	chau := f.member(t, "Bbi Châu Châu", "member", `{}`)
	t.Cleanup(func() {
		for _, m := range []any{&models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}, &models.CustomerCase{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	work := recordedWork(t, f.tenant, pkg.NewUUID(), mia.id, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
	ref := work.DisplayRef()
	var got string
	mia.ask(gin.H{"text": "Việc của tôi"}, toolOnce(&got, agents.ToolInternalWorkFind, gin.H{}))
	if !strings.Contains(got, ref) || !strings.Contains(got, "recorded_from_chat") {
		t.Errorf("Mia's work = %s", got)
	}
	chau.ask(gin.H{"text": "Việc của tôi"}, toolOnce(&got, agents.ToolInternalWorkFind, gin.H{}))
	if strings.Contains(got, ref) {
		t.Errorf("a colleague sees %s", got)
	}
	card := func(m *appChatMember, tool string, args gin.H, want int) string {
		t.Helper()
		_, _, cards := m.ask(gin.H{"text": "Cập nhật"}, toolOnce(&got, tool, args))
		if len(cards) != want {
			t.Fatalf("cards = %v, the tool said %s", cards, got)
		}
		if want == 0 {
			return ""
		}
		return cards[0]["id"].(string)
	}
	confirm := func(id, want string) {
		t.Helper()
		if out := mia.must(http.MethodPost, "/actions/"+id+"/confirm", nil, http.StatusOK)["action"].(map[string]any); out["status"] != want {
			t.Fatalf("confirmed = %v, want %s", out, want)
		}
	}
	card(chau, agents.ToolInternalWorkProgress, gin.H{"ref": ref, "status": "resolved"}, 0)
	card(mia, agents.ToolInternalWorkProgress, gin.H{"ref": ref, "eta": pkg.ToVN(time.Now().Add(time.Hour)).Format("2006-01-02 15:04")}, 0)
	if !strings.Contains(got, "recorded_work_has_no_eta") || !strings.Contains(got, "ghi giờ hẹn vào note") {
		t.Errorf("an expected time = %s", got)
	}
	card(mia, agents.ToolInternalWorkReminder, gin.H{"ref": ref, "now": true}, 0)
	if !strings.Contains(got, "recorded_work_has_no_reminder") {
		t.Errorf("a reminder = %s", got)
	}

	first := card(mia, agents.ToolInternalWorkProgress, gin.H{"ref": ref, "status": "in_progress"}, 1)
	second := card(mia, agents.ToolInternalWorkProgress, gin.H{"ref": ref, "note": "Khách hẹn chiều"}, 1)
	confirm(first, "done")
	confirm(second, "done")
	if events := caseEvents(t, work.ID); len(events) != 2 {
		t.Fatalf("history = %+v", events)
	}
	// A card made before someone else changed the work does not go over it.
	stale := card(mia, agents.ToolInternalWorkProgress, gin.H{"ref": ref, "status": "resolved"}, 1)
	if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", work.ID).Updates(map[string]any{"status": "cancelled", "updated_at": time.Now().Add(time.Second)}).Error; err != nil {
		t.Fatal(err)
	}
	confirm(stale, "failed")
	var now models.CustomerCase
	if err := db.DB.Take(&now, "id = ?", work.ID).Error; err != nil || now.Status != "cancelled" {
		t.Fatalf("work = %s, %v", fmt.Sprint(now.Status), err)
	}
}
