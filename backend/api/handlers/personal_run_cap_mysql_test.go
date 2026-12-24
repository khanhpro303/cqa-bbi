package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// scriptedModel answers call after call from its script; each costs usd.
type scriptedModel struct {
	usd    float64
	calls  int
	script func(call int) ai.ToolChatResponse
}

func (m *scriptedModel) ChatWithTools(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	m.calls++
	resp := m.script(m.calls)
	resp.InputTokens, resp.OutputTokens, resp.ReportedCostUSD = 1000, 100, &m.usd
	resp.Message = ai.ToolChatMessage{Role: ai.RoleAssistant, Text: resp.Content, ToolCalls: resp.ToolCalls}
	return resp, nil
}

func modelCalls(tool string, args map[string]any) ai.ToolChatResponse {
	raw, _ := json.Marshal(args)
	return ai.ToolChatResponse{ToolCalls: []ai.ToolCall{{ID: pkg.NewUUID(), Name: tool, Arguments: raw}}}
}

func modelSays(text string) ai.ToolChatResponse {
	return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: text}}
}

func writesFile(int) ai.ToolChatResponse {
	return modelCalls(agents.ToolCreateFile, map[string]any{"name": "ton-kho", "format": "txt", "content": "40 cái"})
}

// personalRun gives user-1's assistant work with a budget of usd and returns
// what runs it, with the task as it is after the run.
func (f *taskERPFixture) personalRun(t *testing.T, usd float64) (task models.AgentTask, run func() models.AgentTask) {
	t.Helper()
	mine := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Kho", map[string]any{"tools": []string{agents.ToolCreateFile}}), http.StatusOK)["id"].(string)
	id := f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": mine, "goal": "Đếm kho", "budget_usd": usd}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Updates(map[string]any{"role": "member", "permissions": personalGrant}).Error; err != nil {
		t.Fatal(err)
	}
	read := func() models.AgentTask {
		t.Helper()
		task, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	return read(), func() models.AgentTask {
		t.Helper()
		if err := (agenttask.Runner{Store: AgentTaskStore(), Exec: AgentTaskExec(f.cfg)}).Run(t.Context(), f.tenant, id); err != nil {
			t.Fatal(err)
		}
		return read()
	}
}

func (f *taskERPFixture) lastRunNote(t *testing.T, id string) string {
	t.Helper()
	var line models.AgentTaskEvent
	if err := db.DB.Where("task_id = ? AND kind = ?", id, agenttask.EventRun).Order("id DESC").Take(&line).Error; err != nil {
		t.Fatal(err)
	}
	return line.Text
}

// A personal assistant's run stops at the budget of its work, within one model
// call, and the next one asks the owner; what the calls cost is counted once.
func TestPersonalRunStopsAtItsBudgetMySQL(t *testing.T) {
	f := personalFixture(t)
	model := &scriptedModel{usd: 0.3, script: writesFile}
	installNativeRuntime(t, model)
	task, run := f.personalRun(t, 0.5)

	stopped := run()
	if model.calls != 2 || stopped.Status != agenttask.Queued || stopped.SpentUSD < 0.599 || stopped.SpentUSD > 0.601 {
		t.Fatalf("%d calls, task %s, spent %v; want 2 calls and the task queued to ask", model.calls, stopped.Status, stopped.SpentUSD)
	}
	if note := f.lastRunNote(t, task.ID); !strings.Contains(note, errRunOverBudget.Error()) {
		t.Errorf("history says %q", note)
	}
	asked := run()
	if q, ok := agenttask.ReadQuestion(asked.Question); model.calls != 2 || asked.Status != agenttask.WaitingHuman || !ok || q.Kind != agenttask.AskBudget {
		t.Errorf("%d calls, task %s, question %+v", model.calls, asked.Status, q)
	}
	if asked.SpentUSD != stopped.SpentUSD {
		t.Errorf("asking cost %v", asked.SpentUSD-stopped.SpentUSD)
	}
}

// Runs of one tree at the same time share the budget: what a colleague's run
// spends meanwhile counts for this one.
func TestPersonalRunSeesTheRestOfItsTreeMySQL(t *testing.T) {
	f := personalFixture(t)
	model := &scriptedModel{usd: 0.1}
	installNativeRuntime(t, model)
	task, run := f.personalRun(t, 0.5)
	model.script = func(call int) ai.ToolChatResponse {
		if call == 1 {
			if err := AgentTaskStore().AddSpend(t.Context(), task, 0.45); err != nil {
				t.Error(err)
			}
		}
		return writesFile(call)
	}
	if stopped := run(); model.calls != 1 || stopped.Status != agenttask.Queued {
		t.Errorf("%d calls, task %s", model.calls, stopped.Status)
	}
}

// A run that has delivered or asked by the time the budget is used up is not
// an error: only its closing words are left out.
func TestPersonalRunOverBudgetKeepsWhatItDidMySQL(t *testing.T) {
	for name, c := range map[string]struct {
		first  ai.ToolChatResponse
		status string
	}{
		"finished": {modelCalls(agents.ToolFinishTask, map[string]any{"result": "40 cái"}), agenttask.Succeeded},
		"asked":    {modelCalls(agents.ToolAskAssigner, map[string]any{"question": "Kho nào?"}), agenttask.WaitingHuman},
	} {
		t.Run(name, func(t *testing.T) {
			f := personalFixture(t)
			model := &scriptedModel{usd: 0.6, script: func(int) ai.ToolChatResponse { return c.first }}
			installNativeRuntime(t, model)
			task, run := f.personalRun(t, 0.5)
			after := run()
			if model.calls != 1 || after.Status != c.status || after.SpentUSD < 0.599 {
				t.Errorf("%d calls, task %s, spent %v", model.calls, after.Status, after.SpentUSD)
			}
			if note := f.lastRunNote(t, task.ID); note != "" {
				t.Errorf("history says %q", note)
			}
		})
	}
}

// The company's agents run as before: their budget is read between runs, and
// what a run cost is counted when it ends.
func TestCompanyRunKeepsItsBudgetRuleMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{agents.ToolCreateFile})
	store := AgentTaskStore()
	task, err := store.CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: f.agentID, Goal: "Đếm kho", BudgetUSD: 0.5}, "user-1", agenttask.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{usd: 0.3, script: func(call int) ai.ToolChatResponse {
		if now, err := store.Get(t.Context(), f.tenant, task.ID); err != nil || now.SpentUSD != 0 {
			t.Errorf("call %d: spent %v (%v) before the run ended", call, now.SpentUSD, err)
		}
		if call < 4 {
			return writesFile(call)
		}
		return modelSays("40 cái")
	}}
	installNativeRuntime(t, model)
	if err := (agenttask.Runner{Store: store, Exec: AgentTaskExec(f.cfg)}).Run(t.Context(), f.tenant, task.ID); err != nil {
		t.Fatal(err)
	}
	if done, err := store.Get(t.Context(), f.tenant, task.ID); err != nil || model.calls != 4 || done.Status != agenttask.Succeeded || done.SpentUSD < 1.199 || done.SpentUSD > 1.201 {
		t.Errorf("%d calls, task %s, spent %v (%v)", model.calls, done.Status, done.SpentUSD, err)
	}
}

// Runs of one work stop at its budget together: the owner raises it once, and
// all of them go on. A question of another kind still waits for its answer.
func TestPersonalRaiseWakesAllThatStoppedMySQL(t *testing.T) {
	f := personalFixture(t)
	root, _ := f.personalRun(t, 0.5)
	store := AgentTaskStore()
	tasks := map[string]models.AgentTask{}
	for _, title := range []string{"Đếm Quận 7", "Đếm Thủ Đức", "Đếm Bình Tân"} {
		if _, ok, err := store.Claim(t.Context(), f.tenant, root.ID, time.Now(), time.Minute); err != nil || !ok && len(tasks) == 0 {
			t.Fatal(ok, err)
		}
		child, err := store.Delegate(t.Context(), root.ID, agenttask.NewTask{TenantID: f.tenant, AgentID: root.AgentID, Title: title, Goal: title}, agenttask.DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
		kind := agenttask.AskBudget
		if title == "Đếm Bình Tân" {
			kind = agenttask.AskQuestion
		}
		if _, _, err := store.Claim(t.Context(), f.tenant, child.ID, time.Now(), time.Minute); err != nil {
			t.Fatal(err)
		}
		if tasks[title], err = store.Ask(t.Context(), f.tenant, child.ID, "system", agenttask.Question{Kind: kind, Text: "Nâng?"}, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AddSpend(t.Context(), root, 0.6); err != nil {
		t.Fatal(err)
	}
	f.staff(t, "user-1", http.MethodPost, "/agent-tasks/"+tasks["Đếm Quận 7"].ID+"/answer", map[string]any{"budget_usd": 2}, http.StatusOK)
	for title, want := range map[string]string{"Đếm Quận 7": agenttask.Queued, "Đếm Thủ Đức": agenttask.Queued, "Đếm Bình Tân": agenttask.WaitingHuman} {
		now, err := store.Get(t.Context(), f.tenant, tasks[title].ID)
		if err != nil || now.Status != want {
			t.Errorf("%s: %s (%v), want %s", title, now.Status, err, want)
		}
	}
	var line models.AgentTaskEvent
	if err := db.DB.Where("task_id = ? AND kind = ?", tasks["Đếm Thủ Đức"].ID, agenttask.EventAnswered).Take(&line).Error; err != nil || line.Text != "Nâng ngân sách lên 2.00 USD" {
		t.Errorf("history says %q (%v)", line.Text, err)
	}
}
