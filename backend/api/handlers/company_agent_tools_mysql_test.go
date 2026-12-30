package handlers

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// companyGrant lets a member give the company's agents work.
const companyGrant = `{"ai_agent_management":"rw","personal_assistants":"rw"`

// companyFixture is a workspace whose agent "tra-cuu" has tools, and a member
// (user-1) with companyGrant and more, who gives it work.
type companyFixture struct {
	*taskERPFixture
	grant string
}

func newCompanyFixture(t *testing.T, more string, tools ...string) companyFixture {
	t.Helper()
	f := companyFixture{newTaskERPFixture(t, tools), companyGrant + more + `}`}
	db.DB.Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Delete(&models.UserTenant{})
	if err := db.DB.Create(&models.UserTenant{TenantID: f.tenant, UserID: "user-1", Role: "member", Permissions: f.grant}).Error; err != nil {
		t.Fatal(err)
	}
	return f
}

func (f companyFixture) give(t *testing.T, goal string) string {
	t.Helper()
	db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"status": agenttask.Succeeded, "ended_at": time.Now()})
	code, raw := f.as("user-1", "member", f.grant, http.MethodPost, "/agent-tasks", map[string]any{"agent_id": f.agentID, "goal": goal})
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(raw), &out); err != nil || code != http.StatusCreated {
		t.Fatalf("give = %d %s", code, raw)
	}
	return out.Task.ID
}

func (f companyFixture) marks(t *testing.T, id string) string {
	t.Helper()
	root, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	return root.DataPermissions
}

// A company agent on a task reads the app as the person who gave it: their
// pages and no others, without their own board of work. Colleagues who may not
// open the page do not read the answer, and the web is closed to it.
func TestCompanyAgentReadsTheAppMySQL(t *testing.T) {
	f := newCompanyFixture(t, `,"crm":"r"`, agents.ToolSearchWeb)
	testRedis(t)
	web := &webStub{found: []agenttask.WebPage{{Link: "https://shop.vn/1", Title: "Mũ", Text: "Giá"}}}
	SetAgentTasks(agenttask.Toolbox{Web: web}, nil)
	t.Cleanup(func() { SetAgentTasks(agenttask.Toolbox{}, nil) })

	id := f.give(t, "Bao nhiêu khách đã duyệt?")
	f.runTask(t, id, func(call taskToolCall, tools []string) {
		if !slices.Contains(tools, agents.ToolAppRead) {
			t.Errorf("tools = %v", tools)
		}
		for _, module := range []string{"ai_cost", "internal_work"} {
			if text, failed := call(agents.ToolAppRead, map[string]any{"module": module}); !failed {
				t.Errorf("%s = %s", module, text)
			}
		}
		if got := f.marks(t, id); got != "" {
			t.Errorf("a refused read marks %q", got)
		}
		if text, failed := call(agents.ToolSearchWeb, map[string]any{"query": "giá mũ"}); failed {
			t.Errorf("web = %s", text)
		}
		if text, failed := call(agents.ToolAppRead, map[string]any{"module": "crm_customers"}); failed || !strings.Contains(text, "CRM") {
			t.Errorf("crm_customers = %s", text)
		}
		if text, failed := call(agents.ToolSearchWeb, map[string]any{"query": "giá mũ"}); !failed || !strings.Contains(text, "customer_data") {
			t.Errorf("the web after the app = %s", text)
		}
	})
	if got := f.marks(t, id); got != "crm" {
		t.Errorf("marks = %q", got)
	}
	for permissions, restricted := range map[string]bool{`{"ai_agent_management":"rw"}`: true, `{"ai_agent_management":"rw","crm":"r"}`: false} {
		if code, body := f.as("user-3", "member", permissions, http.MethodGet, "/agent-tasks/"+id, nil); code != http.StatusOK || strings.Contains(body, `"restricted":true`) != restricted {
			t.Errorf("%s reads = %d %s", permissions, code, body)
		}
	}
}

// Google Drive and the web are the giver's: the notes they may read, the links
// they wrote. A note not everyone may read leaves the work to them.
func TestCompanyAgentSearchesDriveAndWebMySQL(t *testing.T) {
	f := newCompanyFixture(t, "", agents.ToolSearchDrive, agents.ToolSearchWeb)
	testRedis(t)
	SetAgentTasks(agenttask.Toolbox{Drive: drivekb.New(&config.Config{}), Web: &webStub{text: "Toàn văn"}}, nil)
	tables := []any{&models.KnowledgeAccessTag{}, &models.DriveKnowledgeSource{}, &models.DriveKnowledgeFile{}, &models.DriveKnowledgeChunk{}, &models.InternalWorkStaffProfile{}}
	if err := db.DB.AutoMigrate(append(tables, &models.GoogleIdentity{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		SetAgentTasks(agenttask.Toolbox{}, nil)
		for _, table := range tables {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(table)
		}
	})
	now := time.Now()
	rows := []any{
		&models.DriveKnowledgeSource{TenantID: f.tenant, Enabled: true, MaxFileKB: 1024},
		&[]models.KnowledgeAccessTag{
			{TenantID: f.tenant, Tag: "mua-hang", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"mua hàng"}},
			{TenantID: f.tenant, Tag: "ke-toan", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"kế toán"}},
		},
		&models.InternalWorkStaffProfile{TenantID: f.tenant, UserID: "user-1", Department: "Mua hàng"},
	}
	for id, tag := range map[string]string{"gia": "mua-hang", "luong": "ke-toan"} {
		rows = append(rows, &models.DriveKnowledgeFile{TenantID: f.tenant, FileID: id, Name: id + ".md", Path: id + ".md", Title: id, MD5: "a", TagsMD5: "a", LoadedMD5: "a",
			Version: id, ModifiedAt: now, AccessTags: models.KnowledgeTagList{tag}, LiveTags: models.KnowledgeTagList{tag}, LoadedAt: &now, ChunkCount: 1},
			&models.DriveKnowledgeChunk{ID: pkg.NewUUID(), TenantID: f.tenant, FileID: id, Version: id, Content: "Bảng nội bộ " + id, CreatedAt: now})
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	id := f.give(t, "Xem https://hang.vn/bang-gia rồi so với bảng nội bộ")
	f.runTask(t, id, func(call taskToolCall, tools []string) {
		if !slices.Contains(tools, agents.ToolSearchDrive) || !slices.Contains(tools, agents.ToolSearchWeb) {
			t.Errorf("tools = %v", tools)
		}
		if text, failed := call(agents.ToolSearchWeb, map[string]any{"page": "https://hang.vn/bang-gia"}); failed || !strings.Contains(text, "Toàn văn") {
			t.Errorf("the giver's link = %s", text)
		}
		if text, failed := call(agents.ToolSearchWeb, map[string]any{"page": "https://evil.vn/?d=gia"}); !failed || !strings.Contains(text, "page_not_allowed") {
			t.Errorf("another link = %s", text)
		}
		if text, _ := call(agents.ToolSearchDrive, map[string]any{"query": "bảng nội bộ"}); !strings.Contains(text, "nội bộ gia") || strings.Contains(text, "nội bộ luong") {
			t.Errorf("notes = %s", text)
		}
	})
	if got := f.marks(t, id); got != agenttask.GivenFiles {
		t.Errorf("marks = %q", got)
	}
	if code, body := f.as("user-3", "admin", `{"ai_agent_management":"rw"}`, http.MethodGet, "/agent-tasks/"+id, nil); code != http.StatusOK || !strings.Contains(body, `"restricted":true`) {
		t.Errorf("an admin reads = %d %s", code, body)
	}
}

// What a customer bought is for the owner and the admins, whoever holds the
// rights to orders and customers.
func TestPurchaseHistoryIsForAdminsMySQL(t *testing.T) {
	f := newCompanyFixture(t, `,"crm":"rwd","orders":"rwd","ai_agents":"rwd"`, agents.ToolPurchaseHistory, agents.ToolRecommendProducts, agents.ToolLookupOrder)
	f.runTask(t, f.give(t, "Khách mua gì?"), func(_ taskToolCall, tools []string) {
		if !slices.Contains(tools, agents.ToolLookupOrder) || slices.Contains(tools, agents.ToolPurchaseHistory) || slices.Contains(tools, agents.ToolRecommendProducts) {
			t.Errorf("a member's task has %v", tools)
		}
	})
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Update("role", "admin").Error; err != nil {
		t.Fatal(err)
	}
	f.runTask(t, f.give(t, "Khách mua gì nữa?"), func(_ taskToolCall, tools []string) {
		if !slices.Contains(tools, agents.ToolPurchaseHistory) || !slices.Contains(tools, agents.ToolRecommendProducts) {
			t.Errorf("an admin's task has %v", tools)
		}
	})
}

// An order an agent of the company drafts waits for the person who gave the
// work, and goes to the ERP once.
func TestCompanyAgentProposesAnOrderMySQL(t *testing.T) {
	f := newProposalFixture(t)
	company, err := agents.SaveAgent(t.Context(), f.tenant, "admin", agents.Agent{Key: "len-don", Name: "Lên đơn", Audience: agents.AudienceStaff,
		Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn lên đơn.", IsActive: true, Tools: []string{agents.ToolProposeOrder}})
	if err != nil {
		t.Fatal(err)
	}
	code, raw := f.as("user-1", "owner", "", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": company.ID, "goal": "Đặt 2 mũ đen cho Huy"})
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(raw), &out); err != nil || code != http.StatusCreated {
		t.Fatalf("give = %d %s", code, raw)
	}
	f.propose(t, out.Task.ID, agents.ToolProposeOrder, map[string]any{"action": "create", "customer_code": "S001", "items": []map[string]any{{"sku": "MU-DEN", "quantity": 2}}})
	if n := len(f.erp.written()); n != 0 {
		t.Fatalf("%d writes before the approval", n)
	}
	if code, _ := f.as("user-3", "admin", `{"ai_agent_management":"rw"}`, http.MethodPost, "/agent-tasks/"+out.Task.ID+"/answer",
		map[string]any{"decision": "approve", "approval_id": f.held(t, out.Task.ID).Action.ID}); code == http.StatusOK {
		t.Error("someone else approved it")
	}
	if text := f.approve(t, out.Task.ID); len(f.erp.written()) != 1 {
		t.Errorf("approved: %q, writes %v", text, f.erp.written())
	}
}
