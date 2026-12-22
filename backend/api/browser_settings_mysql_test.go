package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestBrowserSettingsAPI(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("requires dedicated MySQL fixture")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	old := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = old; sql, _ := database.DB(); sql.Close() })
	if err := database.AutoMigrate(&models.AppSetting{}, &models.AIAgent{}, &models.BrowserTask{}, &models.BrowserTaskLog{}); err != nil {
		t.Fatal(err)
	}
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Errorf("unexpected runner call %s", r.URL.Path)
		}
		w.Write([]byte(`{"capacity":2,"parked_capacity":4,"origins":["https://portal.example.org","https://sso.example.org"]}`))
	}))
	defer runner.Close()
	client, err := playwright.NewClient(runner.URL, "test-only-browser-configuration-token")
	if err != nil {
		t.Fatal(err)
	}
	tenant := uuid.NewString()
	policies := &browseragent.Policies{DB: database}
	api := gin.New()
	role := "owner"
	group := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", role)
		c.Set("tenant_permissions", `{"ai_agent_management":"rw"}`)
		c.Set("user_id", "tester")
	})
	handlers.BrowserTaskAPI{Store: browseragent.Store{DB: database}, Policies: policies, Client: client, Config: &config.Config{LangflowAPIURL: "https://lf.example.org", LangflowFlowID: "chat"}}.Register(group)
	send := func(method, path string, payload any, status int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, "/tenants/"+tenant+"/browser-tasks"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s status %d expected %d body %s", method, path, w.Code, status, w.Body)
		}
		var out map[string]any
		if w.Body.Len() > 0 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Body.String())
		}
		return out
	}
	send("POST", "", gin.H{}, 409) // no task while AI Agents is off
	if err := agentswitch.Set(database, tenant, true); err != nil {
		t.Fatal(err)
	}
	role = "admin"
	send("GET", "/settings", nil, 403)
	role = "owner"
	if got := send("GET", "/settings", nil, 200); got["enabled"] != false {
		t.Fatal(got)
	}
	entry := "https://portal.example.org/reports?tab=all#/today"
	page := "https://sso.example.org/login?mode=staff"
	site := browseragent.Site{EntryURL: entry, Actions: map[string][]string{page: {"browser_click"}}}
	policy := browseragent.Policy{Enabled: true, MaxTokens: 20000, MaxSeconds: 120, Sites: []browseragent.Site{site}}
	policy.Sites[0].EntryURL = "https://outside.example.org/"
	send("PUT", "/settings", policy, 400)
	policy.Sites[0].EntryURL = entry
	saved := send("PUT", "/settings", policy, 200)
	send("PUT", "/settings", policy, 409)
	for _, runtime := range []string{"native", "langflow"} {
		agent := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: runtime, Name: runtime, Runtime: runtime, Tools: "[]", KnowledgeTags: "[]", Options: "{}", IsActive: true}
		if err := database.Create(&agent).Error; err != nil {
			t.Fatal(err)
		}
		path := "/agents/" + agent.ID
		create := gin.H{"agent_id": agent.ID, "entry_url": entry, "goal": strings.Repeat("ế", 4000)}
		send("POST", "", create, 400)
		grant := send("GET", path, nil, 200)
		if grant["enabled"] != false {
			t.Fatal(grant)
		}
		grant["enabled"] = true
		grant["entries"] = []string{entry}
		grant["tools"] = []string{"browser_click"}
		if runtime == "langflow" {
			grant["flow_id"] = "dedicated"
			send("PUT", path, grant, 400)
			for key, value := range map[string]string{"ai_engine_langflow_url": "https://lf.example.org", "ai_engine_langflow_token": "test-key"} {
				if err := database.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
					t.Fatal(err)
				}
			}
			grant["flow_id"] = "CHAT"
			send("PUT", path, grant, 400)
			grant["flow_id"] = "dedicated"
		}
		saved = send("PUT", path, grant, 200)
		if got := send("GET", path, nil, 200); got["enabled"] != true || got["version"] != saved["version"] {
			t.Fatal(got)
		}
		settings, err := policies.Current(t.Context(), tenant)
		task := models.BrowserTask{TenantID: tenant, AgentID: agent.ID, Runtime: runtime, EntryURL: entry}
		if err != nil || !settings.AllowsAction(task, page, "browser_click") || settings.AllowsAction(task, page+"&extra=1", "browser_click") || settings.AllowsAction(task, page, "browser_type") {
			t.Fatal("agent and page policy mismatch", err)
		}
		created := send("POST", "", create, 202)
		id := created["id"].(string)
		defer database.Where("id = ?", id).Delete(&models.BrowserTask{})
		if err := database.Model(&models.BrowserTask{}).Where("id = ?", id).Update("status", "needs_review").Error; err != nil {
			t.Fatal(err)
		}
		review := gin.H{"decision": "acknowledge", "note": "inspected"}
		if runtime == "native" {
			if err := database.Model(&agent).Update("kind", "sales").Error; err != nil {
				t.Fatal(err)
			}
			role = "admin"
			if list := send("GET", "", nil, 200); len(list["agents"].([]any)) != 0 || len(list["tasks"].([]any)) != 0 {
				t.Fatal(list)
			}
			send("GET", path, nil, 404)
			send("PUT", path, grant, 404)
			send("POST", path+"/test", gin.H{"entry_url": entry}, 404)
			send("POST", "", create, 400)
			send("GET", "/"+id, nil, 404)
			send("GET", "/"+id+"/logs", nil, 404)
			send("POST", "/"+id+"/approval", gin.H{"approval_id": uuid.NewString(), "decision": "approve"}, 404)
			send("POST", "/"+id+"/review", review, 404)
			role = "owner"
		}
		send("POST", "/"+id+"/review", review, 204)
		send("POST", "/"+id+"/review", review, 409)
	}
	if list := send("GET", "", nil, 200); len(list["agents"].([]any)) != 2 || len(list["tasks"].([]any)) != 2 {
		t.Fatal(list)
	}
	policy.Enabled = false
	policy.Version = saved["version"].(string)
	send("PUT", "/settings", policy, 200)
	if list := send("GET", "", nil, 200); len(list["agents"].([]any)) != 0 {
		t.Fatal(list)
	}
	tenant = uuid.NewString()
	if other := send("GET", "/settings", nil, 200); other["enabled"] != false {
		t.Fatal(other)
	}
}
