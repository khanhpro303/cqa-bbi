package agenttask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fixture struct {
	store  Store
	tenant string
	user   string
	lead   agents.Agent // gives work to helper
	helper agents.Agent
}

func mysqlFixture(t *testing.T) fixture {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN is required")
	}
	gdb, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := gdb.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sql.Close() })
	if err := gdb.AutoMigrate(&models.AppSetting{}, &models.AgentTask{}, &models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTaskFileReading{}, &models.AgentTaskChat{}, &models.AgentTaskNotice{}, &models.AIAgent{},
		&models.AppSetting{}, &models.Tenant{}, &models.User{}, &models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = gdb
	t.Cleanup(func() { db.DB = previous })
	f := fixture{store: Store{DB: gdb}, tenant: uuid.NewString(), user: uuid.NewString()}
	now := time.Now()
	if err := gdb.Create(&models.Tenant{ID: f.tenant, Name: "Fixture", Slug: "fixture-" + f.tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Create(&models.User{ID: f.user, Email: "dieu-phoi-" + f.user[:8] + "@example.test", PasswordHash: "x", Name: "Điều phối", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Create(&models.UserTenant{UserID: f.user, TenantID: f.tenant, Role: "admin"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := agentswitch.Set(gdb, f.tenant, true); err != nil {
		t.Fatal(err)
	}
	save := func(a agents.Agent) agents.Agent {
		var row models.AIAgent
		a.TenantID, a.Runtime, a.Audience, a.IsActive = f.tenant, agents.RuntimeNative, "staff", true
		a.ApplyTo(&row)
		row.ID, row.TenantID, row.CreatedAt, row.UpdatedAt = uuid.NewString(), f.tenant, now, now
		if err := gdb.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return agents.FromModel(row)
	}
	f.helper = save(agents.Agent{Key: "ke-toan", Name: "Kế toán", Description: "Đối soát công nợ", Tools: []string{agents.ToolCreateFile, agents.ToolLookupDebt}})
	f.lead = save(agents.Agent{Key: "truong-nhom", Name: "Trưởng nhóm", Tools: []string{agents.ToolSendEmail, agents.ToolFindPeople},
		Options: agents.Options{Delegates: []string{f.helper.ID}}})
	return f
}

func (f fixture) root(t *testing.T, goal string, limits Limits) models.AgentTask {
	t.Helper()
	task, err := f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: f.lead.ID, Goal: goal}, f.user, limits)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func (f fixture) claim(t *testing.T, id string) models.AgentTask {
	t.Helper()
	task, ok, err := f.store.Claim(t.Context(), f.tenant, id, time.Now(), time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim %s: %v %v", id, ok, err)
	}
	return task
}

func (f fixture) status(t *testing.T, id string) string {
	t.Helper()
	task, err := f.store.Get(t.Context(), f.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	return task.Status
}

func args(v map[string]any) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for k, x := range v {
		raw, _ := json.Marshal(x)
		out[k] = raw
	}
	return out
}

// Work given while AI Agents is off stays queued and starts once it is on.
func TestTaskWaitsWhileAgentsAreOffMySQL(t *testing.T) {
	f := mysqlFixture(t)
	root := f.root(t, "Đối soát công nợ", Limits{MaxDepth: 1, MaxChildren: 2, MaxTree: 3, MaxRuns: 5, RunToolCalls: 5, HumanWaitHours: 1, BudgetUSD: 1})
	if err := agentswitch.Set(f.store.DB, f.tenant, false); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := f.store.Claim(t.Context(), f.tenant, root.ID, time.Now(), time.Minute); err != nil || ok {
		t.Fatalf("claimed while off: %v %v", ok, err)
	}
	if got := f.status(t, root.ID); got != Queued {
		t.Fatalf("status while off = %s", got)
	}
	if err := agentswitch.Set(f.store.DB, f.tenant, true); err != nil {
		t.Fatal(err)
	}
	f.claim(t, root.ID)
}

func TestDelegateGuardsMySQL(t *testing.T) {
	f := mysqlFixture(t)
	ctx := t.Context()
	limits := Limits{MaxDepth: 1, MaxChildren: 2, MaxTree: 3, MaxRuns: 5, RunToolCalls: 5, HumanWaitHours: 1, BudgetUSD: 1}
	root := f.root(t, "Đối soát công nợ tháng 11", limits)
	sub := func(parent, goal string) (models.AgentTask, error) {
		return f.store.Delegate(ctx, parent, NewTask{TenantID: f.tenant, AgentID: f.helper.ID, Goal: goal}, limits)
	}
	if _, err := sub(root.ID, "Lấy công nợ"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("a queued task gave work: %v", err)
	}
	f.claim(t, root.ID)
	child, err := sub(root.ID, "Lấy công nợ")
	if err != nil {
		t.Fatal(err)
	}
	if child.Depth != 1 || child.RootID != root.ID || child.AssignerKind != AssignerAgent || child.CreatedBy != f.user {
		t.Fatalf("child = %+v", child)
	}
	if _, err := sub(root.ID, "  lấy   CÔNG nợ "); !errors.Is(err, ErrLoop) {
		t.Fatalf("same goal twice to the same agent: %v", err)
	}
	f.claim(t, child.ID)
	if _, err := sub(child.ID, "Việc cháu"); !errors.Is(err, ErrDepth) {
		t.Fatalf("depth limit: %v", err)
	}
	if _, err := sub(root.ID, "Lập file"); err != nil {
		t.Fatal(err)
	}
	if _, err := sub(root.ID, "Việc thứ ba"); !errors.Is(err, ErrTree) && !errors.Is(err, ErrChildren) {
		t.Fatalf("tree/children limit: %v", err)
	}
	if err := f.store.AddSpend(ctx, child, 1.5); err != nil {
		t.Fatal(err)
	}
	limits.MaxTree, limits.MaxChildren = 10, 10
	if _, err := sub(root.ID, "Việc thứ tư"); !errors.Is(err, ErrBudget) {
		t.Fatalf("budget: %v", err)
	}
	r, _ := f.store.Get(ctx, f.tenant, root.ID)
	if r.SpentUSD < 1.5 {
		t.Fatalf("root spend = %v, want the child's cost", r.SpentUSD)
	}
}

func TestWaitWakesParentAndCancelStopsSubtreeMySQL(t *testing.T) {
	f := mysqlFixture(t)
	ctx := t.Context()
	limits := DefaultLimits()
	root := f.root(t, "Tổng hợp", limits)
	f.claim(t, root.ID)
	a, _ := f.store.Delegate(ctx, root.ID, NewTask{TenantID: f.tenant, AgentID: f.helper.ID, Goal: "A"}, limits)
	b, _ := f.store.Delegate(ctx, root.ID, NewTask{TenantID: f.tenant, AgentID: f.helper.ID, Goal: "B"}, limits)
	if waiting, err := f.store.WaitChildren(ctx, f.tenant, root.ID, AgentActor(f.lead.ID)); err != nil || !waiting {
		t.Fatalf("wait: %v %v", waiting, err)
	}
	f.claim(t, a.ID)
	if _, err := f.store.Finish(ctx, f.tenant, a.ID, Succeeded, "xong A", AgentActor(f.helper.ID)); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, root.ID); got != WaitingChildren {
		t.Fatalf("parent woke with an open child: %s", got)
	}
	f.claim(t, b.ID)
	if _, err := f.store.Finish(ctx, f.tenant, b.ID, Failed, "lỗi B", AgentActor(f.helper.ID)); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, root.ID); got != Queued {
		t.Fatalf("parent after its children ended = %s, want queued", got)
	}
	events, _ := f.store.Events(ctx, f.tenant, []string{root.ID}, 50)
	done := 0
	for _, e := range events {
		if e.Kind == EventChildDone {
			done++
		}
	}
	if done != 2 {
		t.Fatalf("child_done events = %d", done)
	}

	// Cancel stops the task and every open task under it.
	f.claim(t, root.ID)
	c, _ := f.store.Delegate(ctx, root.ID, NewTask{TenantID: f.tenant, AgentID: f.helper.ID, Goal: "C"}, limits)
	if err := f.store.Cancel(ctx, f.tenant, root.ID, UserActor(f.user)); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{root.ID: Cancelled, c.ID: Cancelled, a.ID: Succeeded, b.ID: Failed} {
		if got := f.status(t, id); got != want {
			t.Errorf("%s = %s, want %s", id, got, want)
		}
	}
	if err := f.store.Cancel(ctx, f.tenant, root.ID, UserActor(f.user)); !errors.Is(err, ErrEnded) {
		t.Fatalf("cancel twice: %v", err)
	}
}

type fakeMailer struct {
	sent atomic.Int32
	last Mail
}

func (m *fakeMailer) Ready(context.Context, string) error { return nil }
func (m *fakeMailer) Send(_ context.Context, _ string, mail Mail) error {
	m.sent.Add(1)
	m.last = mail
	return nil
}

func TestEmailWaitsForApprovalAndSendsOnceMySQL(t *testing.T) {
	f := mysqlFixture(t)
	ctx := t.Context()
	mailer := &fakeMailer{}
	box := Toolbox{Store: f.store, Mailer: mailer}
	root := f.root(t, "Gửi file cho sếp", DefaultLimits())
	f.claim(t, root.ID)
	caller := Caller{TenantID: f.tenant, TaskID: root.ID, AgentKey: f.lead.Key}

	if res := box.Call(ctx, Caller{TenantID: f.tenant, TaskID: root.ID, AgentKey: f.helper.Key}, agents.ToolFindPeople, nil); !res.IsError {
		t.Fatalf("another agent used this task's tools: %s", res.Text)
	}
	file := box.Call(ctx, caller, agents.ToolCreateFile, args(map[string]any{
		"name": "doi-soat", "format": "xlsx", "columns": []string{"Khách", "Công nợ"}, "rows": [][]any{{"A", 1000}, {"B", 2500}},
	}))
	if file.IsError {
		t.Fatal(file.Text)
	}
	var created struct {
		FileID string `json:"file_id"`
		Name   string `json:"name"`
	}
	_ = json.Unmarshal([]byte(file.Text), &created)
	if created.Name != "doi-soat.xlsx" {
		t.Fatalf("file = %s", file.Text)
	}
	people := box.Call(ctx, caller, agents.ToolFindPeople, args(map[string]any{"query": "điều"}))
	if people.IsError || !strings.Contains(people.Text, "@example.test") {
		t.Fatalf("find_people = %s", people.Text)
	}
	var found struct{ People []Person }
	_ = json.Unmarshal([]byte(people.Text), &found)
	boss := found.People[0].Email

	refused := box.Call(ctx, caller, agents.ToolSendEmail, args(map[string]any{"to": []string{"nguoi-ngoai@example.org"}, "subject": "x", "body": "y"}))
	if !refused.IsError || !strings.Contains(refused.Text, "recipient_refused") {
		t.Fatalf("email outside the company: %s", refused.Text)
	}
	// The giver's own file bears the name of the one made from it.
	given := models.AgentTaskFile{ID: uuid.NewString(), TenantID: f.tenant, TaskID: root.ID, Name: created.Name, ContentType: "text/plain", Data: []byte("x"), Size: 1, UploadedBy: "user-1", CreatedAt: time.Now()}
	if err := f.store.DB.Create(&given).Error; err != nil {
		t.Fatal(err)
	}
	held := box.Call(ctx, caller, agents.ToolSendEmail, args(map[string]any{
		"to": []string{strings.ToUpper(boss)}, "subject": "Đối soát T11", "body": "Gửi anh file.", "file_ids": []string{created.FileID, given.ID},
	}))
	if held.IsError || mailer.sent.Load() != 0 || f.status(t, root.ID) != WaitingHuman {
		t.Fatalf("email sent or not held: %s sent=%d", held.Text, mailer.sent.Load())
	}
	pending, err := f.store.Get(ctx, f.tenant, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	q, ok := ReadQuestion(pending.Question)
	if !ok || q.Action == nil || q.Action.ID == "" {
		t.Fatalf("missing approval ID: %+v", q)
	}
	if !strings.Contains(q.Text, "kèm doi-soat.xlsx, doi-soat.xlsx (file gốc bạn đã gửi)") {
		t.Errorf("the approval does not tell the two files apart: %s", q.Text)
	}
	// While AI Agents is off the email stays waiting for its approval.
	if err := agentswitch.Set(f.store.DB, f.tenant, false); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ApproveAction(ctx, f.tenant, root.ID, f.user, q.Action.ID, "", box.RunAction); !errors.Is(err, agentswitch.ErrOff) ||
		mailer.sent.Load() != 0 || f.status(t, root.ID) != WaitingHuman {
		t.Fatalf("approval while AI Agents is off: %v, sent %d, %s", err, mailer.sent.Load(), f.status(t, root.ID))
	}
	if err := agentswitch.Set(f.store.DB, f.tenant, true); err != nil {
		t.Fatal(err)
	}
	requestCtx, cancelRequest := context.WithCancel(ctx)
	defer cancelRequest()
	run := func(sendCtx context.Context, task models.AgentTask, action Action) (string, error) {
		cancelRequest()
		if err := sendCtx.Err(); err != nil {
			t.Fatalf("sender lost its context when the request ended: %v", err)
		}
		if got := f.status(t, root.ID); got != SendingAction {
			t.Fatalf("before send = %s, want sending_action", got)
		}
		if err := f.store.ApproveAction(sendCtx, f.tenant, root.ID, f.user, action.ID, "", box.RunAction); !errors.Is(err, ErrNotWaiting) {
			t.Fatalf("approval during send: %v", err)
		}
		return box.RunAction(sendCtx, task, action)
	}
	if err := f.store.ApproveAction(requestCtx, f.tenant, root.ID, f.user, q.Action.ID, "", run); err != nil {
		t.Fatal(err)
	}
	if mailer.sent.Load() != 1 || len(mailer.last.Files) != 2 || mailer.last.To[0] != boss {
		t.Fatalf("sent %d, last %+v", mailer.sent.Load(), mailer.last.To)
	}
	if got := f.status(t, root.ID); got != Queued {
		t.Fatalf("after approval = %s, want queued", got)
	}
	f.claim(t, root.ID)
	if _, err := f.store.Ask(ctx, f.tenant, root.ID, systemActor, q, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ApproveAction(ctx, f.tenant, root.ID, f.user, q.Action.ID, "", box.RunAction); !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("old approval replayed on new draft: %v", err)
	}

	pending, err = f.store.Get(ctx, f.tenant, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	q, ok = ReadQuestion(pending.Question)
	if !ok || q.Action == nil {
		t.Fatal("new draft missing")
	}
	if _, _, err := f.store.answer(ctx, f.tenant, root.ID, f.user, q.Action.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	// Simulate an interruption after approval committed and before the result was saved.
	if err := f.store.ExpireWaits(ctx, time.Now().Add(actionWait+time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ApproveAction(ctx, f.tenant, root.ID, f.user, q.Action.ID, "", box.RunAction); !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("approval replayed after interrupted send: %v", err)
	}
	if got := f.status(t, root.ID); got != Failed || mailer.sent.Load() != 1 {
		t.Fatalf("after interrupted approval = %s, sent=%d", got, mailer.sent.Load())
	}

	expired := f.root(t, "Bản duyệt đã hết hạn", DefaultLimits())
	f.claim(t, expired.ID)
	if _, err := f.store.Ask(ctx, f.tenant, expired.ID, systemActor, q, -time.Second); err != nil {
		t.Fatal(err)
	}
	pending, err = f.store.Get(ctx, f.tenant, expired.ID)
	if err != nil {
		t.Fatal(err)
	}
	q, ok = ReadQuestion(pending.Question)
	if !ok || q.Action == nil {
		t.Fatal("expired draft missing")
	}
	if err := f.store.ApproveAction(ctx, f.tenant, expired.ID, f.user, q.Action.ID, "", box.RunAction); !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("approval succeeded after deadline before expiration poll: %v", err)
	}
}

func TestBudgetAnswerInsideLockMySQL(t *testing.T) {
	f := mysqlFixture(t)
	ctx := t.Context()
	root := f.root(t, "Việc tốn tiền", DefaultLimits())
	f.claim(t, root.ID)
	if _, err := f.store.Ask(ctx, f.tenant, root.ID, systemActor, Question{Kind: AskBudget, Text: "Nâng?"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// The root waits on itself: raising its budget must go through the lock
	// the answer holds, not a second connection.
	if _, err := f.store.Answer(ctx, f.tenant, root.ID, f.user, func(tx Store, task models.AgentTask, _ Question) (string, any, error) {
		return "ok", nil, tx.RaiseBudget(ctx, f.tenant, task.RootID, 5)
	}); err != nil {
		t.Fatal(err)
	}
	r, _ := f.store.Get(ctx, f.tenant, root.ID)
	if r.BudgetUSD != 5 || r.Status != Queued {
		t.Fatalf("root = %v %s", r.BudgetUSD, r.Status)
	}
}

// The runner drives a whole tree with a scripted model: the lead gives
// work, waits, the helper makes a file and finishes, the lead resumes and
// finishes with the helper's result.
func TestRunnerDrivesATreeMySQL(t *testing.T) {
	f := mysqlFixture(t)
	ctx := t.Context()
	box := Toolbox{Store: f.store, Mailer: &fakeMailer{}}
	var turns []Turn
	exec := func(ctx context.Context, turn Turn) (Outcome, error) {
		turns = append(turns, turn)
		c := Caller{TenantID: turn.Task.TenantID, TaskID: turn.Task.ID, AgentKey: turn.Agent.Key}
		call := func(name string, a map[string]any) Result {
			if !strings.Contains(strings.Join(turn.Agent.Tools, ","), name) {
				t.Fatalf("run of %s called %s outside its tools %v", turn.Agent.Key, name, turn.Agent.Tools)
			}
			return box.Call(ctx, c, name, args(a))
		}
		switch {
		case turn.Agent.ID == f.helper.ID:
			call(agents.ToolCreateFile, map[string]any{"name": "cong-no", "format": "csv", "columns": []string{"KH", "Nợ"}, "rows": [][]any{{"A", 1}}})
			call(agents.ToolFinishTask, map[string]any{"result": "Công nợ: A nợ 1"})
		case turn.Task.Runs == 1:
			if res := call(agents.ToolDelegateTask, map[string]any{"agent": f.helper.Key, "goal": "Lấy công nợ"}); res.IsError {
				t.Fatal(res.Text)
			}
			call(agents.ToolWaitForTasks, nil)
		default:
			if !strings.Contains(turn.Input, "Công nợ: A nợ 1") {
				t.Fatalf("the lead's brief lacks the helper's result:\n%s", turn.Input)
			}
			return Outcome{Text: "Tổng hợp: A nợ 1", CostUSD: 0.01}, nil
		}
		return Outcome{Text: "", CostUSD: 0.01, SessionID: "run:x"}, nil
	}
	runner := Runner{Store: f.store, Exec: exec}
	root := f.root(t, "Đối soát và báo cáo", DefaultLimits())
	for range 6 {
		ready, err := f.store.Ready(ctx, time.Now(), false, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range ready {
			if x.TenantID == f.tenant {
				if err := runner.Run(ctx, x.TenantID, x.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	r, _ := f.store.Get(ctx, f.tenant, root.ID)
	if r.Status != Succeeded || r.Result != "Tổng hợp: A nợ 1" || r.Runs != 2 {
		t.Fatalf("root = %s %q runs=%d", r.Status, r.Result, r.Runs)
	}
	if len(turns) != 3 {
		t.Fatalf("turns = %d", len(turns))
	}
	if r.SpentUSD < 0.029 {
		t.Fatalf("tree spend = %v", r.SpentUSD)
	}
	files, _ := f.store.Files(ctx, f.tenant, root.ID)
	if len(files) != 1 || files[0].Name != "cong-no.csv" {
		t.Fatalf("files = %+v", files)
	}
	// The helper's run got only its task-safe tools and the task tools: no
	// ERP tool that needs a chat, no delegation (it has no teammates).
	helperTools := strings.Join(turns[1].Agent.Tools, ",")
	if strings.Contains(helperTools, agents.ToolLookupDebt) || strings.Contains(helperTools, agents.ToolDelegateTask) || !strings.Contains(helperTools, agents.ToolCreateFile) {
		t.Fatalf("helper tools = %s", helperTools)
	}

	// Retention drops the ended tree with its history, its files and what was
	// read in them; a reading that comes later finds no file to stay with. What
	// it says is not for the server's log.
	var logged bytes.Buffer
	logs := Store{DB: f.store.DB.Session(&gorm.Session{Logger: logger.New(log.New(&logged, "", 0), logger.Config{LogLevel: logger.Info})})}
	logs.keepReading(ctx, files[0], 1, Seen{Text: "chép"})
	if logged.Len() > 0 {
		t.Errorf("logged %s", logged.String())
	}
	if kept, err := f.store.readings(ctx, files[0]); err != nil || kept[1].Text != "chép" {
		t.Fatalf("readings = %v, %v", kept, err)
	}
	old := time.Now().AddDate(0, 0, -400)
	f.store.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Update("updated_at", old)
	if err := f.store.Prune(ctx, agentsession.Policies{Default: agentsession.Policy{StepsDays: 7, RunsDays: 30}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var left int64
	f.store.DB.Model(&models.AgentTaskFile{}).Where("tenant_id = ?", f.tenant).Count(&left)
	f.store.keepReading(ctx, files[0], 2, Seen{Text: "chép"})
	if kept, err := f.store.readings(ctx, files[0]); err != nil || len(kept) != 0 {
		t.Errorf("readings of a pruned file = %v, %v", kept, err)
	}
	if _, err := f.store.Get(ctx, f.tenant, root.ID); !errors.Is(err, ErrNotFound) || left != 0 {
		t.Fatalf("pruned tree still there: %v files=%d", err, left)
	}
}

func TestRunnerAsksForBudgetMySQL(t *testing.T) {
	f := mysqlFixture(t)
	ctx := t.Context()
	runner := Runner{Store: f.store, Exec: func(context.Context, Turn) (Outcome, error) {
		return Outcome{CostUSD: 3}, errors.New("model timeout")
	}}
	root := f.root(t, "Đắt", DefaultLimits())
	if err := runner.Run(ctx, f.tenant, root.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, root.ID); got != Queued {
		t.Fatalf("a failed run with runs left = %s, want queued", got)
	}
	if err := runner.Run(ctx, f.tenant, root.ID); err != nil {
		t.Fatal(err)
	}
	r, _ := f.store.Get(ctx, f.tenant, root.ID)
	q, ok := ReadQuestion(r.Question)
	if r.Status != WaitingHuman || !ok || q.Kind != AskBudget || q.BudgetUSD != r.BudgetUSD || q.SpentUSD != r.SpentUSD {
		t.Fatalf("over budget = %s %+v", r.Status, q)
	}
}
