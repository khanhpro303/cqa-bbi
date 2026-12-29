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
	"github.com/vietbui/chat-quality-agent/browseragent/steel"
	"github.com/vietbui/chat-quality-agent/browseragent/steel/steeltest"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestBrowserSteelAPIMySQL(t *testing.T) {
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
	if err := database.AutoMigrate(&models.AppSetting{}, &models.AIAgent{}, &models.BrowserTask{}, &models.BrowserTaskLog{}, &models.BrowserLogin{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"capacity":2,"parked_capacity":4,"task_origins":true,"remote_browsers":true,"remote_only":true}`))
	}))
	defer runner.Close()
	client, err := playwright.NewClient(runner.URL, "test-only-browser-configuration-token")
	if err != nil {
		t.Fatal(err)
	}
	vendor := steeltest.New(t)
	policies := &browseragent.Policies{DB: database}
	cfg := &config.Config{EncryptionKey: "0123456789abcdef0123456789abcdef"}
	browsers := &browseragent.Browsers{Runner: client, Policies: policies, Logins: browseragent.Logins{DB: database, Steel: vendor.Client, EncryptionKey: cfg.EncryptionKey}}

	tenant, role, perms := uuid.NewString(), "owner", ""
	api := gin.New()
	group := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", role)
		c.Set("tenant_permissions", perms)
		c.Set("user_id", "tester")
	})
	handlers.BrowserTaskAPI{Store: browseragent.Store{DB: database}, Policies: policies, Client: client, Browsers: browsers, Config: cfg}.Register(group)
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
		if strings.Contains(w.Body.String(), steeltest.Key) {
			t.Fatal("the API must never return the key")
		}
		var out map[string]any
		if w.Body.Len() > 0 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Body.String())
		}
		return out
	}
	if err := agentswitch.Set(database, tenant, true); err != nil {
		t.Fatal(err)
	}

	entry := "https://erp.example.org/orders"
	policy := gin.H{"enabled": true, "max_tokens": 20000, "max_seconds": 120, "sites": []gin.H{{"entry_url": entry}}}
	send("PUT", "/settings", policy, 400) // this runner has no Chromium
	send("PUT", "/settings/steel", gin.H{"api_key": "wrong"}, 400)
	send("PUT", "/settings/steel", gin.H{}, 400)
	send("PUT", "/settings/steel", gin.H{"api_key": " " + steeltest.Key + " "}, 200)
	saved := send("PUT", "/settings", policy, 200)
	if state := saved["steel"].(map[string]any); state["has_key"] != true || state["required"] != true {
		t.Fatal(state)
	}

	send("POST", "/settings/logins", gin.H{"name": "ERP", "login_url": "http://erp.example.org/login"}, 400)
	login := send("POST", "/settings/logins", gin.H{"name": "ERP", "login_url": "https://erp.example.org/login"}, 201)
	same := send("POST", "/settings/logins", gin.H{"name": "ERP phụ", "login_url": "https://id.example.org/", "site_url": "https://erp.example.org/"}, 201)
	path := "/settings/logins/" + login["id"].(string)
	if login["state"] != "needed" || login["site"] != "https://erp.example.org" {
		t.Fatal(login)
	}

	agent := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "ops", Name: "Ops", Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}", IsActive: true}
	if err := database.Create(&agent).Error; err != nil {
		t.Fatal(err)
	}
	grant := send("GET", "/agents/"+agent.ID, nil, 200)
	if len(grant["login_options"].([]any)) != 2 {
		t.Fatal(grant)
	}
	grant["enabled"], grant["entries"] = true, []string{entry}
	grant["logins"] = []any{login["id"], same["id"]}
	send("PUT", "/agents/"+agent.ID, grant, 400) // two sign-ins for one website
	grant["logins"] = []any{login["id"], uuid.NewString()}
	if grant = send("PUT", "/agents/"+agent.ID, grant, 200); len(grant["logins"].([]any)) != 1 {
		t.Fatal(grant)
	}

	task := gin.H{"agent_id": agent.ID, "entry_url": entry, "goal": "Đếm đơn hôm nay"}
	if refused := send("POST", "", task, 400); refused["error"] != "browser_login_required" {
		t.Fatal(refused)
	}
	if view := send("POST", path+"/session", nil, 200); !strings.HasPrefix(view["view_url"].(string), "https://") {
		t.Fatal(view)
	}
	if done := send("POST", path+"/finish", nil, 200); done["state"] != "saving" {
		t.Fatal(done)
	}
	send("POST", path+"/finish", nil, 409)
	vendor.SetProfile(vendor.Browsers()[0].ProfileID, steel.ProfileReady)
	if list := send("GET", "/settings/logins", nil, 200)["logins"].([]any); list[0].(map[string]any)["state"] != "ready" {
		t.Fatal(list)
	}
	send("POST", "", task, 202)

	// Only people who manage AI Engines may open or change a sign-in. Whoever
	// manages agents sees its name and website, to choose it for an agent.
	role, perms = "admin", `{"ai_agent_management":"rw"}`
	for _, call := range [][2]string{{"GET", "/settings/logins"}, {"PUT", "/settings/steel"}, {"POST", path + "/session"}, {"DELETE", path}} {
		send(call[0], call[1], gin.H{"clear_key": true}, 403)
	}
	send("GET", "/agents/"+agent.ID, nil, 200)
	perms = `{"ai_agent_management":"rw","ai_engines":"r"}`
	send("GET", "/settings/logins", nil, 200)
	send("POST", path+"/session", nil, 403)
	// An admin manages sign-ins, but the key belongs to the owner.
	perms = `{"ai_engines":"rw"}`
	send("GET", "/settings/logins", nil, 200)
	send("PUT", "/settings/steel", gin.H{"api_key": steeltest.Key}, 403)
	role, perms = "owner", ""

	owner := tenant
	tenant = uuid.NewString()
	send("DELETE", path, nil, 404)
	send("PUT", "/settings/steel", gin.H{"api_key": steeltest.Key}, 200)
	send("POST", path+"/session", nil, 404)
	tenant = owner
	send("DELETE", path, nil, 204)
	if vendor.Profile(vendor.Browsers()[0].ProfileID) != "" {
		t.Fatal("deleting a sign-in must delete its cookies at Steel")
	}
	send("PUT", "/settings/steel", gin.H{"clear_key": true}, 200)
	if state := send("GET", "/settings", nil, 200)["steel"].(map[string]any); state["has_key"] != false {
		t.Fatal(state)
	}
}
