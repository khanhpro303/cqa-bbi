package handlers

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// readingModel answers from what it reads, and keeps the first request of
// each run.
type readingModel struct {
	read  func(ai.ToolChatRequest) ai.ToolChatResponse
	first ai.ToolChatRequest
}

func (m *readingModel) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	if len(req.Messages) == 1 {
		m.first = req
	}
	resp := m.read(req)
	resp.InputTokens, resp.OutputTokens = 1000, 100
	resp.Message = ai.ToolChatMessage{Role: ai.RoleAssistant, Text: resp.Content, ToolCalls: resp.ToolCalls}
	return resp, nil
}

func (m *readingModel) tools() []string {
	var names []string
	for _, tool := range m.first.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// countsStock asks which branch to count unless its prompt or its task says.
func countsStock(req ai.ToolChatRequest) ai.ToolChatResponse {
	if strings.Contains(req.System, "Chỉ kho Quận 7") || strings.Contains(req.Messages[0].Text, "Chỉ kho Quận 7") {
		return modelCalls(agents.ToolFinishTask, map[string]any{"result": "Quận 7: 40 cái"})
	}
	return modelCalls(agents.ToolAskAssigner, map[string]any{"question": "Đếm kho nào?"})
}

func (f *taskERPFixture) newAssistant(t *testing.T, user, name string, more map[string]any) string {
	t.Helper()
	return f.staff(t, user, http.MethodPost, "/my-assistants", assistantDraft(name, more), http.StatusOK)["id"].(string)
}

// work gives an assistant a task and returns how to run it once.
func (f *taskERPFixture) work(t *testing.T, user, assistant, goal string) func() models.AgentTask {
	t.Helper()
	id := f.staff(t, user, http.MethodPost, "/agent-tasks", map[string]any{"agent_id": assistant, "goal": goal}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
	return func() models.AgentTask {
		t.Helper()
		if err := (agenttask.Runner{Store: AgentTaskStore(), Exec: AgentTaskExec(f.cfg)}).Run(t.Context(), f.tenant, id); err != nil {
			t.Fatal(err)
		}
		task, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
}

func (f *taskERPFixture) grant(t *testing.T, user, permissions string) {
	t.Helper()
	if err := db.DB.Where("tenant_id = ? AND user_id = ?", f.tenant, user).Delete(&models.UserTenant{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.UserTenant{UserID: user, TenantID: f.tenant, Role: "member", Permissions: permissions}).Error; err != nil {
		t.Fatal(err)
	}
}

// What the owner answered once is not asked again by the same assistant, and
// is asked again by whoever was not told.
func TestAssistantDoesNotAskTwiceMySQL(t *testing.T) {
	f := personalFixture(t)
	model := &readingModel{read: countsStock}
	installNativeRuntime(t, model)
	if err := db.DB.FirstOrCreate(&models.User{ID: "user-2", Email: "user-2@example.com", PasswordHash: "x", Name: "Đồng nghiệp"}, "id = ?", "user-2").Error; err != nil {
		t.Fatal(err)
	}
	mine, other := f.newAssistant(t, "user-1", "Kho", nil), f.newAssistant(t, "user-1", "Kế toán", nil)
	theirs := f.newAssistant(t, "user-2", "Kho", nil)
	f.grant(t, "user-1", personalGrant)
	f.grant(t, "user-2", personalGrant)

	run := f.work(t, "user-1", mine, "Đếm kho")
	first := run()
	if first.Status != agenttask.WaitingHuman {
		t.Fatalf("the first time: %s %s", first.Status, first.Error)
	}
	f.staff(t, "user-1", http.MethodPost, "/agent-tasks/"+first.ID+"/answer", map[string]any{"text": "Chỉ kho Quận 7"}, http.StatusOK)
	if first = run(); first.Status != agenttask.Succeeded {
		t.Fatalf("once answered: %s %s", first.Status, first.Error)
	}

	second := f.work(t, "user-1", mine, "Đếm kho tuần này")()
	var asked int64
	if err := db.DB.Model(&models.AgentTaskEvent{}).Where("task_id = ? AND kind = ?", second.ID, agenttask.EventAsked).Count(&asked).Error; err != nil {
		t.Fatal(err)
	}
	if second.Status != agenttask.Succeeded || asked != 0 {
		t.Fatalf("the second time: %s, asked %d times", second.Status, asked)
	}
	if !slices.Contains(model.tools(), agents.ToolPastWork) {
		t.Errorf("its tools = %v", model.tools())
	}

	for name, task := range map[string]models.AgentTask{
		"another assistant": f.work(t, "user-1", other, "Đếm kho")(),
		"a colleague's":     f.work(t, "user-2", theirs, "Đếm kho")(),
		"the work was deleted ": func() models.AgentTask {
			f.staff(t, "user-1", http.MethodDelete, "/agent-tasks/"+first.ID, nil, http.StatusOK)
			f.staff(t, "user-1", http.MethodDelete, "/agent-tasks/"+second.ID, nil, http.StatusOK)
			return f.work(t, "user-1", mine, "Đếm kho")()
		}(),
	} {
		if task.Status != agenttask.WaitingHuman {
			t.Errorf("%s: %s, want it to ask", name, task.Status)
		}
	}
}

// What the owner taught the chatbot is in the prompt of their assistants. A
// memory about a customer joins when the task names them, and marks the tree.
func TestAssistantKnowsWhatItsOwnerTaughtMySQL(t *testing.T) {
	f := personalFixture(t)
	model := &readingModel{read: func(ai.ToolChatRequest) ai.ToolChatResponse {
		return modelCalls(agents.ToolFinishTask, map[string]any{"result": "xong"})
	}}
	installNativeRuntime(t, model)
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.AgentMemory{}) })
	mine := f.newAssistant(t, "user-1", "Kho", nil)
	owner, err := agentmemory.ViewerForUser(t.Context(), f.tenant, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []agentmemory.Note{{Content: "Báo cáo luôn có cột mã kho"}, {Content: "S001 trả nợ ngày 15", CustomerCodes: []string{"S001"}}} {
		if _, err := agentmemory.Remember(t.Context(), owner, note); err != nil {
			t.Fatal(err)
		}
	}
	run := func(permissions, goal string) (string, models.AgentTask) {
		t.Helper()
		f.grant(t, "user-1", permissions)
		task := f.work(t, "user-1", mine, goal)()
		if task.Status != agenttask.Succeeded {
			t.Fatalf("%s: %s %s", goal, task.Status, task.Error)
		}
		return model.first.System, task
	}
	if prompt, task := run(personalGrant, "Đối soát S001"); !strings.Contains(prompt, "cột mã kho") || strings.Contains(prompt, "ngày 15") || task.DataPermissions != "" {
		t.Errorf("without CRM, marks %q: %s", task.DataPermissions, prompt)
	}
	withCRM := `{"personal_assistants":"rw","crm":"r"}`
	if prompt, task := run(withCRM, "Đối soát S001"); !strings.Contains(prompt, "ngày 15") || task.DataPermissions != models.PermCRM {
		t.Errorf("with CRM, marks %q: %s", task.DataPermissions, prompt)
	}
	prompt, task := run(withCRM, "Đếm kho")
	if strings.Contains(prompt, "ngày 15") || task.DataPermissions != "" {
		t.Errorf("another task, marks %q: %s", task.DataPermissions, prompt)
	}
	// Only its title names the customer.
	task.Title = "Đối soát S001"
	if got := assistantMemory(t.Context(), agenttask.Turn{Task: task, Input: "Đếm kho"}); !strings.Contains(got, "ngày 15") {
		t.Errorf("named by the title: %s", got)
	}
}

// The company's agents run as before: nothing joins their prompt, and
// past_work stays out of reach even when saved on one.
func TestCompanyAgentsHaveNoAssistantMemoryMySQL(t *testing.T) {
	f := newTaskERPFixture(t, []string{agents.ToolFindPeople})
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.AgentMemory{}) })
	owner, err := agentmemory.ViewerForUser(t.Context(), f.tenant, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentmemory.Remember(t.Context(), owner, agentmemory.Note{Content: "Báo cáo luôn có cột mã kho"}); err != nil {
		t.Fatal(err)
	}
	model := &readingModel{}
	installNativeRuntime(t, model)
	run := func() (string, []string) {
		t.Helper()
		var answer string
		model.read = func(req ai.ToolChatRequest) ai.ToolChatResponse {
			if len(req.Messages) == 1 {
				return modelCalls(agents.ToolPastWork, nil)
			}
			answer = req.Messages[len(req.Messages)-1].Text
			return modelCalls(agents.ToolFinishTask, map[string]any{"result": "Chỉ kho Quận 7"})
		}
		task, err := AgentTaskStore().CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: f.agentID, Goal: "Đếm kho"}, "user-1", agenttask.DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
		if err := (agenttask.Runner{Store: AgentTaskStore(), Exec: AgentTaskExec(f.cfg)}).Run(t.Context(), f.tenant, task.ID); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(answer, `"tasks"`) {
			t.Errorf("past_work answered a company agent: %s", answer)
		}
		return model.first.System, model.tools()
	}
	prompt, tools := run()
	var agent models.AIAgent
	if err := db.DB.Where("id = ?", f.agentID).Take(&agent).Error; err != nil {
		t.Fatal(err)
	}
	saved := agents.FromModel(agent)
	saved.Tools = append(saved.Tools, agents.ToolPastWork)
	if _, err := agents.SaveAgent(t.Context(), f.tenant, "admin", saved); err != nil {
		t.Fatal(err)
	}
	again, toolsAgain := run()
	if want := strings.TrimSpace(agents.Selection{Agent: saved}.SystemPrompt() + "\n\n" + agenttask.Guide(t.Context(), "")); !strings.HasPrefix(prompt, want) || strings.Contains(prompt, "viec_truoc") || strings.Contains(prompt, "tri_nho") || again != prompt {
		t.Errorf("the prompt = %s\n\nthe second time = %s", prompt, again)
	}
	if slices.Contains(tools, agents.ToolPastWork) || !slices.Equal(tools, toolsAgain) {
		t.Errorf("the tools = %v, then %v", tools, toolsAgain)
	}
}
