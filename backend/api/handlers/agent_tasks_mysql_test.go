package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/artifactview"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A task run reaches the ERP MCP server with a credential tied to its
// signed grant: it sees the task tools and its task-safe tools only, a
// grant that opens a chat-only tool is refused, and the credential dies
// with the task.
func TestAgentTaskRunThroughERPMCPMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	ctx := context.Background()
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTask{}, &models.ActivityLog{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	// Each run works for the person who gave the task: they are the owner.
	if err := db.DB.FirstOrCreate(&models.User{ID: "user-1", Email: "user-1@example.com", PasswordHash: "x", Name: "Người giao"}, "id = ?", "user-1").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.UserTenant{UserID: "user-1", TenantID: tenant, Role: "owner"}).Error; err != nil {
		t.Fatal(err)
	}
	agent, err := agents.SaveAgent(ctx, tenant, "admin", agents.Agent{Key: "ke-toan", Name: "Kế toán", Audience: "staff",
		Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là trợ lý.", IsActive: true, Tools: []string{"search_knowledge", agents.ToolLookupDebt}})
	if err != nil {
		t.Fatal(err)
	}
	// create_file is not ticked: every task run may still deliver an artifact.
	if !agent.CanRunTasks() {
		t.Fatalf("agent cannot run tasks: %+v", agent)
	}

	mcp := ERPMCPHandler()
	rpc := func(token, permission, method, tool string, args map[string]any) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{"name": tool, "arguments": args}})
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp/erp/"+tenant, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Permission-Token", permission)
		req.Header.Set("X-Agent-Token", token)
		res := httptest.NewRecorder()
		mcp.ServeHTTP(res, req)
		return res.Body.String()
	}
	names := func(body string) []string {
		var out struct {
			Result struct{ Tools []struct{ Name string } }
		}
		_ = json.Unmarshal([]byte(body), &out)
		var list []string
		for _, tool := range out.Result.Tools {
			list = append(list, tool.Name)
		}
		return list
	}

	var credential, permission string
	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, old) })
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
		credential, permission = in.AgentToken, in.PermissionToken
		if in.AgentToken != agentTaskERPCredential(in.PermissionToken) || in.Tier != agents.TierPrivate {
			t.Fatal("the run did not get a credential tied to its grant")
		}
		scope, err := engine.VerifyPermissionToken(in.PermissionToken, cfg.EncryptionKey)
		if err != nil || scope.AgentTaskID == "" || scope.ZaloUserID != "" || scope.ChannelID != "" {
			t.Fatalf("task scope = %+v, %v", scope, err)
		}
		listed := names(rpc(in.AgentToken, in.PermissionToken, "tools/list", "", nil))
		for _, want := range []string{agents.ToolFinishTask, agents.ToolAskAssigner, agents.ToolCreateFile} {
			if !slices.Contains(listed, want) {
				t.Errorf("task tools %v lack %s", listed, want)
			}
		}
		for _, never := range []string{agents.ToolLookupDebt, agents.ToolDelegateTask, agents.ToolSendEmail, "order_cart_update"} {
			if slices.Contains(listed, never) {
				t.Errorf("task tools %v include %s", listed, never)
			}
		}
		if body := rpc(in.AgentToken, in.PermissionToken, "tools/call", agents.ToolLookupDebt, map[string]any{}); !strings.Contains(body, `"isError":true`) {
			t.Errorf("a chat-only tool ran on a task: %s", body)
		}
		// A grant that opens a chat-only tool is not a task grant.
		forged := *scope
		forged.AgentTools = append(forged.AgentTools, agents.ToolLookupDebt)
		forgedToken, _ := engine.SignPermissionToken(forged, cfg.EncryptionKey)
		if got := names(rpc(agentTaskERPCredential(forgedToken), forgedToken, "tools/list", "", nil)); len(got) != 0 {
			t.Errorf("forged grant listed %v", got)
		}
		// The credential of another grant does not open this one.
		other := *scope
		other.TurnID += "-other"
		otherToken, _ := engine.SignPermissionToken(other, cfg.EncryptionKey)
		if got := names(rpc(agentTaskERPCredential(otherToken), in.PermissionToken, "tools/list", "", nil)); len(got) != 0 {
			t.Errorf("mismatched credential listed %v", got)
		}
		file := rpc(in.AgentToken, in.PermissionToken, "tools/call", agents.ToolCreateFile,
			map[string]any{"name": "doi-soat", "format": "csv", "columns": []string{"KH", "Nợ"}, "rows": [][]any{{"A", 1}}})
		if strings.Contains(file, `"isError":true`) {
			t.Fatalf("create_file: %s", file)
		}
		// The result names the artifact the app opens: a path under the tenant API.
		if !strings.Contains(file, `\"artifact\"`) || !strings.Contains(file, `\"href\":\"/agent-tasks/`+scope.AgentTaskID+`/files/`) {
			t.Errorf("create_file names no artifact: %s", file)
		}
		done := rpc(in.AgentToken, in.PermissionToken, "tools/call", agents.ToolFinishTask, map[string]any{"result": "Đã lập file đối soát"})
		if strings.Contains(done, `"isError":true`) {
			t.Fatalf("finish_task: %s", done)
		}
		return agents.RunResult{Text: "xong"}, nil
	}))

	assign := map[string]any{"agent_id": agent.ID, "goal": "Lập file đối soát công nợ tháng 11"}
	if w, out := agentsTestRequest(t, AgentTasksAPI{}.create, http.MethodPost, "", tenant, "owner", assign); w.Code != http.StatusConflict || out["error"] != "ai_agents_off" {
		t.Fatalf("create while AI Agents is off = %d %v", w.Code, out)
	}
	if err := agentswitch.Set(db.DB, tenant, true); err != nil {
		t.Fatal(err)
	}
	w, out := agentsTestRequest(t, AgentTasksAPI{}.create, http.MethodPost, "", tenant, "owner", assign)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d %v", w.Code, out)
	}
	id := out["task"].(map[string]any)["id"].(string)
	store := AgentTaskStore()
	if err := (agenttask.Runner{Store: store, Exec: AgentTaskExec(cfg)}).Run(ctx, tenant, id); err != nil {
		t.Fatal(err)
	}
	task, err := store.Get(ctx, tenant, id)
	if err != nil || task.Status != agenttask.Succeeded || task.Result != "Đã lập file đối soát" {
		t.Fatalf("task = %s %q %v", task.Status, task.Result, err)
	}
	files, _ := store.Files(ctx, tenant, id)
	if len(files) != 1 {
		t.Fatalf("files = %d", len(files))
	}
	// The artifact panel reads a preview of the file; the download stays whole.
	gin.SetMode(gin.TestMode)
	fileRoutes := gin.New()
	fileRoutes.GET("/agent-tasks/:taskId/files/:fileId", func(c *gin.Context) { c.Set("tenant_id", tenant); AgentTasksAPI{}.file(c) })
	preview := httptest.NewRecorder()
	fileRoutes.ServeHTTP(preview, httptest.NewRequest(http.MethodGet, agenttask.FileHref(id, files[0].ID)+"?view=1", nil))
	var view artifactview.View
	if err := json.Unmarshal(preview.Body.Bytes(), &view); err != nil || preview.Code != http.StatusOK || view.Kind != artifactview.KindTable ||
		len(view.Tables) != 1 || strings.Join(view.Tables[0].Columns, ",") != "KH,Nợ" || strings.Join(view.Tables[0].Rows[0], ",") != "A,1" {
		t.Fatalf("preview = %d %s", preview.Code, preview.Body)
	}
	download := httptest.NewRecorder()
	fileRoutes.ServeHTTP(download, httptest.NewRequest(http.MethodGet, agenttask.FileHref(id, files[0].ID), nil))
	if download.Code != http.StatusOK || !strings.HasPrefix(download.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download = %d %v", download.Code, download.Header())
	}
	if got := names(rpc(credential, permission, "tools/list", "", nil)); len(got) != 0 {
		t.Fatalf("the credential outlived its task: %v", got)
	}

	// An action waiting for a person is not approved while AI Agents is off.
	if err := agentswitch.Set(db.DB, tenant, false); err != nil {
		t.Fatal(err)
	}
	if w, out := agentsTestRequest(t, func(c *gin.Context) {
		c.Params = gin.Params{{Key: "taskId", Value: id}}
		AgentTasksAPI{}.answer(c)
	}, http.MethodPost, "", tenant, "owner", map[string]any{"decision": "approve", "approval_id": "any"}); w.Code != http.StatusConflict || out["error"] != "ai_agents_off" {
		t.Fatalf("approve while AI Agents is off = %d %v", w.Code, out)
	}
	if err := agentswitch.Set(db.DB, tenant, true); err != nil {
		t.Fatal(err)
	}

	// Only agents that can run tasks are offered and accepted.
	seller, err := agents.SaveAgent(ctx, tenant, "admin", agents.Agent{Key: "khach", Name: "CSKH", Audience: agents.AudienceCustomer,
		Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là trợ lý.", IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := agentsTestRequest(t, AgentTasksAPI{}.create, http.MethodPost, "", tenant, "owner",
		map[string]any{"agent_id": seller.ID, "goal": "x"}); w.Code != http.StatusBadRequest {
		t.Fatalf("customer agent took a task: %d", w.Code)
	}
	_, list := agentsTestRequest(t, AgentTasksAPI{}.agents, http.MethodGet, "", tenant, "owner", nil)
	offered, _ := json.Marshal(list["agents"])
	if !strings.Contains(string(offered), agent.ID) || strings.Contains(string(offered), seller.ID) {
		t.Fatalf("offered agents = %s", offered)
	}
}
