package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Who may see the bots of a personal Zalo group, link one, and change the bot
// in charge.
func TestCRMGroupBotPermissionsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	tenant, user := pkg.NewUUID(), pkg.NewUUID()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.UserTenant{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id = ?", user).Delete(&models.User{})
	})
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "Group bots", Slug: tenant, Settings: "{}"},
		&models.User{ID: user, Email: user + "@example.test", PasswordHash: "fixture", Name: "Group bots"},
		&models.UserTenant{UserID: user, TenantID: tenant, Role: "member", Permissions: "{}"},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	middleware.SetJWTSecret("test-group-bots-signing-key")
	token, err := middleware.GenerateAccessToken(user, user+"@example.test", false)
	if err != nil {
		t.Fatal(err)
	}
	router := SetupRouter(&config.Config{RateLimitPerIP: 500})
	const change = `{"channel_id":"bot-b","from_channel_id":"bot-a"}`
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/crm/groups/personal-zalo-unlinked", ""},
		{http.MethodGet, "/crm/groups/personal-zalo-bots", ""},
		{http.MethodGet, "/crm/groups/none/bot-change?channel_id=bot-b&from_channel_id=bot-a", ""},
		{http.MethodPut, "/crm/groups/none/bot", change},
	}
	const no, ok, missing = http.StatusForbidden, http.StatusOK, http.StatusNotFound
	for _, who := range []struct {
		role, permissions string
		want              [4]int
	}{
		{"member", `{"channels":"rw","jobs":"rw"}`, [4]int{no, no, no, no}},
		{"member", `{"crm":"r"}`, [4]int{no, ok, no, no}},
		{"member", `{"crm":"rw"}`, [4]int{no, ok, missing, missing}},
		{"admin", `{}`, [4]int{ok, ok, missing, missing}},
		{"owner", `{}`, [4]int{ok, ok, missing, missing}},
	} {
		if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", tenant, user).
			Updates(map[string]any{"role": who.role, "permissions": who.permissions}).Error; err != nil {
			t.Fatal(err)
		}
		for i, route := range routes {
			request := httptest.NewRequest(route.method, "/api/v1/tenants/"+tenant+route.path, strings.NewReader(route.body))
			request.Header.Set("Authorization", "Bearer "+token)
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != who.want[i] {
				t.Errorf("%s %s: %s %s = %d, want %d: %s", who.role, who.permissions, route.method, route.path, response.Code, who.want[i], response.Body)
			}
		}
	}
}
