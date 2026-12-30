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
	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf/kitesurftest"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/browseragent/steel/steeltest"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestBrowserKitesurfAPIMySQL(t *testing.T) {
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
	if err := database.AutoMigrate(&models.AppSetting{}, &models.AIAgent{}, &models.BrowserTask{}, &models.BrowserLogin{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	health := `{"capacity":2,"parked_capacity":4,"task_origins":true,"remote_browsers":true,"remote_only":true}`
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(health)) }))
	defer runner.Close()
	client, err := playwright.NewClient(runner.URL, "test-only-browser-configuration-token")
	if err != nil {
		t.Fatal(err)
	}
	cloud, vendor := kitesurftest.New(t), steeltest.New(t)
	policies := &browseragent.Policies{DB: database}
	cfg := &config.Config{EncryptionKey: "0123456789abcdef0123456789abcdef"}
	browsers := &browseragent.Browsers{Runner: client, Policies: policies, Kitesurf: cloud.Client,
		Logins: browseragent.Logins{DB: database, Steel: vendor.Client, EncryptionKey: cfg.EncryptionKey}}

	tenant, role, perms := uuid.NewString(), "owner", ""
	api := gin.New()
	group := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", role)
		c.Set("tenant_permissions", perms)
		c.Set("user_id", "tester")
	})
	handlers.BrowserTaskAPI{Store: browseragent.Store{DB: database}, Policies: policies, Client: client, Browsers: browsers, Config: cfg}.Register(group)
	key := kitesurftest.Key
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
		if strings.Contains(w.Body.String(), key.APIToken) || strings.Contains(w.Body.String(), key.AccountID) {
			t.Fatal("the API must never return the key")
		}
		var out map[string]any
		if w.Body.Len() > 0 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Body.String())
		}
		return out
	}
	state := func(vendorName string, steelKey, kitesurfKey bool) map[string]any {
		t.Helper()
		got := send("GET", "/settings", nil, 200)
		if got["vendor"] != vendorName || got["steel"].(map[string]any)["has_key"] != steelKey || got["kitesurf"].(map[string]any)["has_key"] != kitesurfKey {
			t.Fatalf("%+v", got)
		}
		return got
	}

	const save = "/settings/kitesurf"
	oldRunner, newRunner := health, `{"remote_auth":true,`+health[1:]
	health = newRunner
	good := gin.H{"account_id": " " + strings.ToUpper(key.AccountID), "api_token": key.APIToken + "\n"}
	for _, bad := range []gin.H{
		{}, {"account_id": key.AccountID}, {"api_token": key.APIToken}, {"account_id": "../x", "api_token": key.APIToken},
		{"account_id": key.AccountID, "api_token": "a b"}, {"account_id": key.AccountID, "api_token": key.APIToken, "clear_key": true},
		{"account_id": key.AccountID, "api_token": "wrong"},
	} {
		send("PUT", save, bad, 400)
	}
	cloud.Refuse(http.StatusTooManyRequests, "Browser time limit exceeded for today")
	send("PUT", save, good, 429)
	cloud.Refuse(http.StatusBadGateway, "")
	send("PUT", save, good, 502)
	state("", false, false)

	// Only the owner may change a key, and only for the own company.
	role, perms = "admin", `{"ai_engines":"rw"}`
	send("PUT", save, good, 403)
	send("PUT", save, gin.H{"clear_key": true}, 403)
	role, perms = "owner", ""
	// The tasks of this company may run in the runner's own Chromium now. With a
	// key that the runner can't send, all of them would end.
	health = oldRunner
	if refused := send("PUT", save, good, 400); !strings.Contains(refused["message"].(string), "browser-mcp-runner") {
		t.Fatal(refused)
	}
	health = newRunner
	if saved := send("PUT", save, good, 200); saved["has_key"] != true || saved["vendor"] != "kitesurf" {
		t.Fatal(saved)
	}
	owner := tenant
	tenant = uuid.NewString()
	state("", false, false)
	tenant = owner
	state("kitesurf", false, true)

	health = oldRunner
	policy := gin.H{"enabled": true, "max_tokens": 20000, "max_seconds": 120, "sites": []gin.H{{"entry_url": "https://erp.example.org/orders"}}}
	if refused := send("PUT", "/settings", policy, 400); !strings.Contains(refused["message"].(string), "browser-mcp-runner") {
		t.Fatal("a runner that can't send the key must be updated first", refused)
	}
	health = newRunner
	policy["version"] = send("PUT", "/settings", policy, 200)["version"]

	// With both keys Steel stays the default until somebody chooses.
	send("PUT", "/settings/steel", gin.H{"api_key": steeltest.Key}, 200)
	state("steel", true, true)
	policy["vendor"] = "other"
	send("PUT", "/settings", policy, 400)
	policy["vendor"] = "kitesurf"
	// Whoever edits AI Engines may choose between the owner's vendors.
	role, perms = "admin", `{"ai_engines":"rw"}`
	policy["version"] = send("PUT", "/settings", policy, 200)["version"]
	role, perms = "owner", ""
	state("kitesurf", true, true)
	// A page that was loaded before the choice existed does not undo it.
	delete(policy, "vendor")
	send("PUT", "/settings", policy, 200)
	state("kitesurf", true, true)

	if cleared := send("PUT", save, gin.H{"clear_key": true}, 200); cleared["has_key"] != false || cleared["vendor"] != "steel" {
		t.Fatal(cleared)
	}
	state("steel", true, false)
	var logged int64
	if err := database.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, "browser.kitesurf_key_updated").Count(&logged).Error; err != nil || logged != 2 {
		t.Fatal(logged, err)
	}
}
