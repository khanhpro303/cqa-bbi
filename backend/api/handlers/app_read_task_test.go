package handlers

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm/schema"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func appReaderOnTask(ownerUserID string, may func(string, string) bool) appReadPerson {
	return appReadPerson{tenantID: "t", userID: "u", may: may, task: &models.AgentTask{ID: "task", OwnerUserID: ownerUserID, CreatedBy: "u"}}
}

// A task's own grant reads the app; one signed for a chat as well does not.
func TestAppReadTaskGrant(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*engine.GroupPermissionContext)
		want   bool
	}{
		"task":             {func(*engine.GroupPermissionContext) {}, true},
		"no task":          {func(p *engine.GroupPermissionContext) { p.AgentTaskID = "" }, false},
		"a staff member":   {func(p *engine.GroupPermissionContext) { p.StaffUserID = "u" }, false},
		"a staff record":   {func(p *engine.GroupPermissionContext) { p.StaffID = "s" }, false},
		"a Zalo chat":      {func(p *engine.GroupPermissionContext) { p.ChannelID = "c" }, false},
		"a Zalo account":   {func(p *engine.GroupPermissionContext) { p.ZaloUserID = "z" }, false},
		"the in-app chat":  {func(p *engine.GroupPermissionContext) { p.AppChatTurnID = "a" }, false},
		"the test console": {func(p *engine.GroupPermissionContext) { p.DryRun = true }, false},
	} {
		p := engine.GroupPermissionContext{TenantID: "t", AgentType: agents.TierPrivate, AgentKey: "kho", AgentTaskID: "task", AgentTools: []string{agents.ToolAppRead}}
		c.change(&p)
		if got := appReadTaskGrant(&p); got != c.want {
			t.Errorf("%s = %t", name, got)
		}
	}
}

// Whoever opens the tree needs the right the module was read with. No mark is
// GivenFiles: it alone would leave the web open.
func TestAppReadMarksTheTask(t *testing.T) {
	everything := func(string, string) bool { return true }
	want := map[string]string{"quality_checks": "jobs,messages", "notifications": "jobs", "crm_customers": "crm", "jobs": "jobs,crm", "internal_work": models.PermPersonalAssistants}
	for _, m := range appReadModules() {
		marks := m.taskMarks(appReaderOnTask("u", everything))
		if len(marks) == 0 || slices.Contains(marks, agenttask.GivenFiles) || slices.Contains(marks, "") {
			t.Errorf("%s marks %q", m.key, marks)
		}
		if w, ok := want[m.key]; ok && strings.Join(marks, ",") != w {
			t.Errorf("%s marks %q, want %s", m.key, marks, w)
		}
	}
	// Read with fewer rights, a module holds less, and asks for less.
	for key, permission := range map[string]string{"notifications": "logs", "jobs": "jobs"} {
		only := func(asked, _ string) bool { return asked == permission }
		i := slices.IndexFunc(appReadModules(), func(m appReadModule) bool { return m.key == key })
		if marks := appReadModules()[i].taskMarks(appReaderOnTask("", only)); !slices.Equal(marks, []string{permission}) {
			t.Errorf("%s read with %s marks %q", key, permission, marks)
		}
	}
}

// An agent the company shares is not shown the giver's own board of work; an
// assistant of theirs is. Nothing else differs.
func TestAppReadModulesOnTasks(t *testing.T) {
	everything := func(string, string) bool { return true }
	grant := &engine.GroupPermissionContext{TenantID: "t", AgentType: agents.TierPrivate, AgentKey: "kho", AgentTaskID: "task", AgentTools: (agents.Agent{}).TaskTools()}
	keys := func(owner string) (out []string) {
		for _, m := range appReadModulesFor(t.Context(), appReaderOnTask(owner, everything), grant) {
			out = append(out, m.key)
		}
		return out
	}
	var all []string
	for _, m := range appReadModules() {
		all = append(all, m.key)
	}
	if got := keys("u"); !slices.Equal(got, all) {
		t.Errorf("an assistant reads %v, want %v", got, all)
	}
	if got, want := keys(""), slices.DeleteFunc(slices.Clone(all), func(key string) bool { return key == "internal_work" }); !slices.Equal(got, want) {
		t.Errorf("a company agent reads %v, want %v", got, want)
	}
}

// Every mark one tree can get fits its column: a mark that does not would
// refuse the read (Store.NoteDataRead).
func TestDataMarksFitTheTask(t *testing.T) {
	task, err := schema.Parse(&models.AgentTask{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	room := task.LookUpField("DataPermissions").Size
	everything := func(string, string) bool { return true }
	for name, owner := range map[string]string{"a company agent": "", "an assistant": "u"} {
		marks := map[string]bool{agenttask.GivenFiles: true, models.PermMessages: true}
		for _, tool := range agents.Catalog() {
			if !tool.Tasks {
				continue
			}
			for _, permission := range agents.CustomerDataPermissions(tool.Name) {
				marks[permission] = true
			}
		}
		reader := appReaderOnTask(owner, everything)
		for _, m := range appReadModules() {
			if !m.onTask(reader) {
				continue
			}
			for _, permission := range m.taskMarks(reader) {
				marks[permission] = true
			}
		}
		size := len(marks) - 1
		for permission := range marks {
			size += len(permission)
		}
		if size > room {
			t.Errorf("%s: %d marks take %d characters, the column has %d: %v", name, len(marks), size, room, marks)
		}
	}
}

// The tool speaks to an agent on a task of who gave it, not of a chat, and
// says what it costs an agent that may search the web, or have it searched.
func TestAppReadIsWordedForTasks(t *testing.T) {
	tool := appReadMCPTool(appReadModules())
	for name, c := range map[string]struct {
		tools []string
		web   string
	}{
		"no web":                {[]string{agents.ToolAppRead}, ""},
		"the web":               {[]string{agents.ToolAppRead, agents.ToolSearchWeb}, "gọi search_web trước"},
		"teammates":             {[]string{agents.ToolAppRead, agents.ToolDelegateTask}, "giao đồng đội tìm web trước"},
		"the web and teammates": {[]string{agents.ToolAppRead, agents.ToolDelegateTask, agents.ToolSearchWeb}, "gọi search_web trước"},
	} {
		got := appReadTaskTool(tool, &engine.GroupPermissionContext{AgentTools: c.tools}).Description
		if strings.Contains(got, "đang chat") || !strings.Contains(got, "thay người giao việc") || !strings.Contains(got, "crm_customers") {
			t.Errorf("%s: %s", name, got)
		}
		if strings.Contains(got, "không ra web được nữa") != (c.web != "") || !strings.Contains(got, c.web) {
			t.Errorf("%s: want %q in %s", name, c.web, got)
		}
	}
	if !strings.Contains(tool.Description, "nhân viên đang chat") {
		t.Errorf("in a chat: %s", tool.Description)
	}
	if got := appReadTaskWords.Replace(errAppReadDenied.Error()); got != "not_allowed" {
		t.Errorf("the refusal's code = %s", got)
	}
}
