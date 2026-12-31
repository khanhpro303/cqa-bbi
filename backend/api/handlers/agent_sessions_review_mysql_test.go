package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentreview"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A review reads the picked runs as the viewer may read them, with what
// their agent was given, and leaves everything as it was.
func TestAgentSessionReviewMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	if err := database.AutoMigrate(&models.ActivityLog{}, &models.AITeam{}, &models.AITeamMember{}); err != nil {
		t.Fatal(err)
	}
	tenant, other := uuid.NewString(), uuid.NewString()
	agent := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "kho", Name: "Trợ lý kho", Runtime: "native", SystemPrompt: "Vai trò kho hàng.",
		Tools: `["inventory_by_sku"]`, KnowledgeTags: "[]", Options: `{"playbooks":{"tra-ton":{"description":"Tra tồn","content":"Tra theo mã trước."}}}`}
	seller := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "sale", Name: "Sale", Kind: agents.KindSales, Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	at := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Hour)
	run := func(tenantID, agentID, status string, updated time.Time) string {
		id := strings.ReplaceAll(uuid.NewString(), "-", "")
		row := models.AgentSession{ID: id, TenantID: tenantID, Source: agentsession.SourceChat, AgentID: agentID, Status: status,
			Title: "Còn hàng không", Brief: "Mã FF901 còn size L không?", Answer: "Em chưa tra được.", StartedAt: at, UpdatedAt: updated}
		if err := database.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return "run:" + id
	}
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"},
		&models.Tenant{ID: other, Name: "O", Slug: "o-" + other, Settings: "{}"}, &agent, &seller,
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// The team that answers when a channel has none of its own.
	team := models.AITeam{ID: uuid.NewString(), TenantID: tenant, Name: "Đội kho", PersonaPrompt: "Xưng em, gọi quý khách.", Options: "{}", IsActive: true, IsDefault: true}
	for _, row := range []any{&team, &models.AITeamMember{TeamID: team.ID, AgentID: agent.ID, TenantID: tenant, Enabled: true}} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ended := run(tenant, agent.ID, agentsession.StatusSucceeded, at)
	working := run(tenant, agent.ID, agentsession.StatusRunning, time.Now().UTC())
	sold := run(tenant, seller.ID, agentsession.StatusSucceeded, at)
	foreign := run(other, "", agentsession.StatusSucceeded, at)

	for _, rule := range []engine.TaskPromptRule{
		{Title: "Ký tên", Value: "Ký tên Mia cuối tin."},
		{Title: "Báo tồn", Value: "Báo tồn theo size.", Tools: []string{"inventory_by_sku"}},
	} {
		rule.Group = agents.SectionPersonalZalo
		if _, _, err := engine.SaveTaskPromptRule(context.Background(), tenant, "", rule); err != nil {
			t.Fatal(err)
		}
	}

	calls, input := 0, ""
	api := NewAgentSessionsAPI()
	api.Ask = func(_ context.Context, tenantID, _, in string) (string, error) {
		if tenantID != tenant {
			t.Errorf("asked the AI of tenant %s", tenantID)
		}
		calls, input = calls+1, in
		return `{"summary":"Agent không tra tồn.","findings":[{"cause":"rule_not_followed","title":"Không gọi công cụ","detail":"d","fix":"f","runs":["P1"]}]}`, nil
	}
	const (
		path     = "/t/agent-sessions/review"
		reviewer = `{"ai_agent_management":"rw","ai_engines":"r"}`
	)
	// A router of its own per call: the route allows a few reviews a minute.
	post := func(permissions, body string) *httptest.ResponseRecorder {
		return sessionCall(agentSessionsRouter(api, tenant, permissions), http.MethodPost, path, body)
	}
	body := func(ids ...string) string { return `{"ids":["` + strings.Join(ids, `","`) + `"]}` }
	tooMany := make([]string, agentreview.MaxRuns+1)
	for i := range tooMany {
		tooMany[i] = "run:x"
	}
	for name, tc := range map[string]struct {
		body string
		code int
	}{
		"nothing picked":       {`{"ids":[]}`, http.StatusBadRequest},
		"too many":             {body(tooMany...), http.StatusBadRequest},
		"still at work":        {body(ended, working), http.StatusConflict},
		"another tenant's run": {body(ended, foreign), http.StatusNotFound},
		"a Sales agent's run":  {body(sold), http.StatusNotFound},
		"a run that never was": {body("run:" + uuid.NewString()), http.StatusNotFound},
		"an id of no provider": {body("nope"), http.StatusNotFound},
	} {
		if res := post(reviewer, tc.body); res.Code != tc.code {
			t.Errorf("%s = %d %s", name, res.Code, res.Body.String())
		}
	}
	for _, permissions := range []string{`{"ai_agent_management":"r","ai_engines":"r"}`, `{"ai_agent_management":"rw"}`} {
		if res := post(permissions, body(ended)); res.Code != http.StatusForbidden {
			t.Errorf("review with %s = %d", permissions, res.Code)
		}
	}
	if calls != 0 {
		t.Fatalf("a refused review asked the AI %d times", calls)
	}

	var before, after models.AIAgent
	database.First(&before, "id = ?", agent.ID)
	res := post(reviewer, body(ended, ended))
	if res.Code != http.StatusOK || calls != 1 || !strings.Contains(res.Body.String(), `"runs":["`+ended+`"]`) {
		t.Fatalf("review = %d %s, calls %d", res.Code, res.Body.String(), calls)
	}
	// The team's persona, the agent's own prompt, guide and tools, the rules
	// every bot follows, and a personal Zalo rule and guide marked as such.
	for _, want := range []string{"Xưng em, gọi quý khách.", "Vai trò kho hàng.", "Tra theo mã trước.", "inventory_by_sku", "FF901", "lookup_order", "XỬ LÝ TIN NỐI TIẾP TRÊN ZALO",
		`"when":"Chỉ trên Zalo cá nhân.","text":"Ký tên\nKý tên Mia cuối tin."`,
		`"title":"Báo tồn","source":"guide","when":"Chỉ trên Zalo cá nhân. Agent tự đọc`, "Báo tồn theo size."} {
		if !strings.Contains(input, want) {
			t.Errorf("the AI was not told %q", want)
		}
	}
	if strings.Contains(input, `"P2"`) {
		t.Error("a run picked twice was read twice")
	}
	database.First(&after, "id = ?", agent.ID)
	var logged int64
	database.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, "agent_sessions.review").Count(&logged)
	if before.Options != after.Options || before.Tools != after.Tools || !before.UpdatedAt.Equal(after.UpdatedAt) || logged != 1 {
		t.Errorf("the review changed the agent or was not logged (%d)", logged)
	}

	busy := agentSessionsRouter(api, tenant, reviewer)
	last := 0
	for range 7 {
		last = sessionCall(busy, http.MethodPost, path, body(ended)).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("the seventh review in a minute = %d", last)
	}

	api.Ask = nil
	if res := post(reviewer, body(ended)); res.Code != http.StatusConflict {
		t.Errorf("no AI = %d", res.Code)
	}
}
