package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// setTask moves a task to status, waiting on q if any.
func (f *taskERPFixture) setTask(t *testing.T, id, status string, q *agenttask.Question) {
	t.Helper()
	set := map[string]any{"status": status, "question": nil, "wait_until": nil}
	if q != nil {
		until := time.Now().Add(time.Hour)
		q.Until = &until
		question, _ := json.Marshal(q)
		set["question"], set["wait_until"] = question, until
	}
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumns(set).Error; err != nil {
		t.Fatal(err)
	}
}

// The giver sends more files to work already given, alone or with an answer.
// The next run is told of them; only the giver may send them.
func TestMoreFilesForAPersonalTaskMySQL(t *testing.T) {
	f := personalFixture(t)
	mine := f.newAssistant(t, "user-1", "Trợ lý", nil)
	id := f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": mine, "goal": "Đối chiếu"}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
	names := func() (out []string) {
		t.Helper()
		files, err := AgentTaskStore().Files(t.Context(), f.tenant, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if file.UploadedBy != "user-1" || file.TaskID != id {
				t.Errorf("file = %+v", file)
			}
			out = append(out, file.Name)
		}
		return out
	}
	more, answer := "/agent-tasks/"+id+"/files", "/agent-tasks/"+id+"/answer"
	add := func(files ...givenFile) (int, map[string]any) {
		return f.sendTo(t, more, "none", "user-1", "member", personalGrant, nil, files...)
	}
	if code, out := add(givenFile{"kỳ 1.csv", "Mã;Tiền\nDH1;1\n"}, givenFile{"kỳ 2.csv", "Mã;Tiền\nDH2;2\n"}); code != http.StatusOK {
		t.Fatalf("more files = %d %v", code, out)
	}
	if got := strings.Join(names(), ","); got != "kỳ 1.csv,kỳ 2.csv" {
		t.Errorf("files = %s", got)
	}
	if root, err := AgentTaskStore().Get(t.Context(), f.tenant, id); err != nil || !agenttask.HoldsGivenFiles(root) || root.Status != agenttask.Queued {
		t.Errorf("task = %+v, %v", root, err)
	}
	f.runTask(t, id, func(call taskToolCall, _ []string) {
		if !strings.Contains(f.input, "Người giao gửi thêm file: kỳ 1.csv, kỳ 2.csv") || !strings.Contains(f.input, "kỳ 2.csv · file_id ") {
			t.Errorf("the run is not told: %s", f.input)
		}
		// The run at work read its files already.
		if code, out := add(givenFile{"muộn.txt", "chữ"}); code != http.StatusConflict || out["error"] != "agent_task_running" {
			t.Errorf("while it runs = %d %v", code, out)
		}
	})

	f.setTask(t, id, agenttask.WaitingHuman, &agenttask.Question{Kind: agenttask.AskQuestion, Text: "Kỳ 3 đâu?"})
	if code, out := f.sendTo(t, answer, "answer", "user-1", "member", personalGrant, map[string]any{"text": "Đây"}, givenFile{"hỏng.xlsx", "chữ"}); code != http.StatusBadRequest || out["reason"] != "broken" {
		t.Errorf("an answer with a broken file = %d %v", code, out)
	}
	if task, _ := AgentTaskStore().Get(t.Context(), f.tenant, id); task.Status != agenttask.WaitingHuman {
		t.Errorf("a refused answer left the task %s", task.Status)
	}
	if code, out := f.sendTo(t, answer, "answer", "user-1", "member", personalGrant, map[string]any{}, givenFile{"kỳ 3.csv", "Mã;Tiền\nDH3;3\n"}); code != http.StatusOK {
		t.Errorf("an answer of a file = %d %v", code, out)
	}
	if got := strings.Join(names(), ","); got != "kỳ 1.csv,kỳ 2.csv,kỳ 3.csv" {
		t.Errorf("files = %s", got)
	}
	// Answered already: neither the answer nor its file counts.
	if code, out := f.sendTo(t, answer, "answer", "user-1", "member", personalGrant, map[string]any{"text": "Nữa"}, givenFile{"kỳ 4.csv", "Mã\nDH4\n"}); code != http.StatusConflict || len(names()) != 3 {
		t.Errorf("a second answer = %d %v, files %v", code, out, names())
	}
	f.setTask(t, id, agenttask.WaitingHuman, &agenttask.Question{Kind: agenttask.AskBudget, Text: "Thêm tiền?"})
	if code, out := f.sendTo(t, answer, "answer", "user-1", "member", personalGrant, map[string]any{"budget_usd": 3}, givenFile{"a.txt", "a"}); code != http.StatusBadRequest {
		t.Errorf("files with a budget = %d %v", code, out)
	}

	for name, c := range map[string]struct {
		user, role, grant string
		want              int
	}{
		"a colleague": {"user-2", "member", personalGrant, http.StatusNotFound},
		"a manager":   {"user-2", "member", managerGrant, http.StatusForbidden},
		"the owner":   {"user-2", "owner", bothGrants, http.StatusForbidden},
	} {
		if code, out := f.sendTo(t, more, "none", c.user, c.role, c.grant, nil, givenFile{"a.txt", "a"}); code != c.want {
			t.Errorf("%s sends a file = %d %v", name, code, out)
		}
	}
	if code, out := add(); code != http.StatusBadRequest {
		t.Errorf("no file = %d %v", code, out)
	}
	// A file named by its sender is added once.
	person := workspacePerson{tenantID: f.tenant, userID: "user-1", agentTaskGrant: agentTaskGrant{role: "member", permissions: personalGrant}}
	for range 2 {
		if err := addAgentTaskFiles(t.Context(), person, id, []agenttask.GivenFile{{ID: "tin-1/0", Name: "zalo.txt", Data: []byte("a")}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := names(); len(got) != 4 || got[3] != "zalo.txt" {
		t.Errorf("files = %v", got)
	}
	many := make([]models.AgentTaskFile, 27)
	for i := range many {
		many[i] = models.AgentTaskFile{Name: "a.txt", ContentType: "text/plain", Data: []byte("a")}
	}
	if err := AgentTaskStore().AddFiles(t.Context(), f.tenant, id, "user-1", many); err == nil || !strings.Contains(err.Error(), "30 file") {
		t.Errorf("a 31st file: %v", err)
	}
	f.setTask(t, id, agenttask.Succeeded, nil)
	if code, out := add(givenFile{"a.txt", "a"}); code != http.StatusConflict {
		t.Errorf("after it ended = %d %v", code, out)
	}

	company, err := AgentTaskStore().CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: f.agentID, Goal: "Đọc"}, "user-1", agenttask.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if code, out := f.sendTo(t, "/agent-tasks/"+company.ID+"/files", "none", "user-1", "member", bothGrants, nil, givenFile{"a.txt", "a"}); code != http.StatusBadRequest || out["error"] != "agent_task_files_refused" {
		t.Errorf("for the company's agent = %d %v", code, out)
	}
}

// An approval the person lost the right to give while it was on its way sends
// nothing, and they are told so.
func TestApprovalThatIsNotTriedSaysSoMySQL(t *testing.T) {
	f := personalFixture(t)
	mine := f.newAssistant(t, "user-1", "Trợ lý", nil)
	id := f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": mine, "goal": "Gửi thư"}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
	action := &agenttask.Action{ID: pkg.NewUUID(), Tool: agents.ToolSendEmail, Args: json.RawMessage(`{}`), Summary: "Gửi thư"}
	f.setTask(t, id, agenttask.WaitingHuman, &agenttask.Question{Kind: agenttask.AskApproval, Text: "Gửi?", Action: action})
	// Another part of the tree reads customers' data once the approval is taken.
	const hook = "test:read_more"
	if err := db.DB.Callback().Update().After("gorm:update").Register(hook, func(tx *gorm.DB) {
		if set, ok := tx.Statement.Dest.(map[string]any); ok && set["status"] == agenttask.SendingAction {
			_ = tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumn("data_permissions", models.PermCRM).Error)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Update().Remove(hook) })
	code, body := f.as("user-1", "member", personalGrant, http.MethodPost, "/agent-tasks/"+id+"/answer", map[string]any{"decision": "approve", "approval_id": action.ID})
	if code != http.StatusForbidden || !strings.Contains(body, "agent_task_restricted") {
		t.Errorf("approve = %d %s", code, body)
	}
	task, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
	if err != nil || task.Status != agenttask.Queued {
		t.Errorf("task = %s, %v", task.Status, err)
	}
	events, err := AgentTaskStore().Events(t.Context(), f.tenant, []string{id}, 0)
	if last := events[len(events)-1]; err != nil || last.Kind != agenttask.EventActionResult || !strings.Contains(last.Text, "chưa gửi gì") {
		t.Errorf("history = %+v, %v", last, err)
	}
	var approved int64
	db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", f.tenant, "agent_tasks.answer").Count(&approved)
	if approved != 0 {
		t.Error("the activity log says it was approved")
	}
}

// A person who leaves the company leaves no work behind, however much there
// was; when it cannot be stopped, they are still a member.
func TestRemovedMemberLeavesNoWorkMySQL(t *testing.T) {
	f := personalFixture(t)
	f.grant(t, "user-1", personalGrant)
	mine := f.newAssistant(t, "user-1", "Trợ lý", nil)
	const n = 230 // more than a page lists
	now := time.Now()
	tasks := make([]models.AgentTask, n)
	for i := range tasks {
		id := pkg.NewUUID()
		tasks[i] = models.AgentTask{ID: id, RootID: id, TenantID: f.tenant, AgentID: mine, OwnerUserID: "user-1", CreatedBy: "user-1", Title: "Việc", Goal: "x", Status: agenttask.Queued, CreatedAt: now, UpdatedAt: now}
	}
	if err := db.DB.Create(&tasks).Error; err != nil {
		t.Fatal(err)
	}
	open := func() (count int64) {
		db.DB.Model(&models.AgentTask{}).Where("tenant_id = ? AND owner_user_id = ? AND status IN ?", f.tenant, "user-1", agenttask.Open).Count(&count)
		return count
	}
	remove := func() int {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set("tenant_id", f.tenant)
			c.Set("user_id", "boss")
			c.Set("tenant_role", "owner")
		})
		r.DELETE("/users/:userId", RemoveUserFromTenant)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/users/user-1", nil))
		return w.Code
	}
	const hook = "test:fail_cancel"
	if err := db.DB.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if set, ok := tx.Statement.Dest.(map[string]any); ok && set["status"] == agenttask.Cancelled {
			_ = tx.AddError(gorm.ErrInvalidTransaction)
		}
	}); err != nil {
		t.Fatal(err)
	}
	code := remove()
	_ = db.DB.Callback().Update().Remove(hook)
	var member int64
	db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Count(&member)
	if code != http.StatusInternalServerError || member != 1 || open() != n {
		t.Errorf("a removal that failed = %d, member %d, open %d", code, member, open())
	}
	if code := remove(); code != http.StatusOK || open() != 0 {
		t.Errorf("removal = %d, %d tasks still open", code, open())
	}
}
