package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type roleFixture struct {
	tenant string
	users  map[string]string // label -> user id
}

func newRoleFixture(t *testing.T) roleFixture {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })

	f := roleFixture{tenant: pkg.NewUUID(), users: map[string]string{}}
	now := time.Now()
	db.DB.Create(&models.Tenant{ID: f.tenant, Name: "t", Slug: "t-" + f.tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	// primary owner is the earliest account
	for i, spec := range []struct{ label, role string }{{"primary", "owner"}, {"coowner", "owner"}, {"admin", "admin"}, {"member", "member"}} {
		id := pkg.NewUUID()
		f.users[spec.label] = id
		created := now.Add(time.Duration(i) * time.Minute)
		db.DB.Create(&models.User{ID: id, Email: spec.label + "-" + id[:8] + "@example.test", PasswordHash: "x", CreatedAt: created, UpdatedAt: created})
		perms := ""
		if spec.role == "member" {
			perms = `{"messages":"r"}`
		}
		db.DB.Create(&models.UserTenant{UserID: id, TenantID: f.tenant, Role: spec.role, Permissions: perms})
	}
	return f
}

func (f roleFixture) call(handler gin.HandlerFunc, caller, callerRole, target, body string) int {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "userId", Value: target}, {Key: "tenantId", Value: f.tenant}}
	c.Set("tenant_id", f.tenant)
	c.Set("tenant_role", callerRole)
	c.Set("user_id", f.users[caller])
	handler(c)
	return w.Code
}

func TestAdminEditsMemberPermissionsOnlyMySQL(t *testing.T) {
	f := newRoleFixture(t)
	perms, _ := json.Marshal(map[string]string{"role": "member", "permissions": `{"messages":"rw","crm":"r"}`})
	if code := f.call(UpdateUserRole, "admin", "admin", f.users["member"], string(perms)); code != http.StatusOK {
		t.Fatalf("admin editing member permissions = %d, want 200", code)
	}
	var ut models.UserTenant
	db.DB.Where("user_id = ? AND tenant_id = ?", f.users["member"], f.tenant).First(&ut)
	var stored map[string]string
	_ = json.Unmarshal([]byte(ut.Permissions), &stored)
	if stored["messages"] != "rw" || stored["crm"] != "r" {
		t.Fatalf("stored permissions = %s", ut.Permissions)
	}
	if code := f.call(UpdateUserRole, "admin", "admin", f.users["member"], `{"role":"admin"}`); code != http.StatusForbidden {
		t.Fatalf("admin promoting member = %d, want 403", code)
	}
	if code := f.call(UpdateUserRole, "admin", "admin", f.users["coowner"], `{"role":"member"}`); code != http.StatusForbidden {
		t.Fatalf("admin demoting owner = %d, want 403", code)
	}
	if code := f.call(UpdateUserRole, "admin", "admin", f.users["member"], `{"role":"member","permissions":"{\"root\":\"rw\"}"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown permission group = %d, want 400", code)
	}
}

func TestPrimaryOwnerProtectedMySQL(t *testing.T) {
	f := newRoleFixture(t)
	if code := f.call(UpdateUserRole, "coowner", "owner", f.users["primary"], `{"role":"member"}`); code != http.StatusForbidden {
		t.Fatalf("co-owner demoting primary owner = %d, want 403", code)
	}
	if code := f.call(ResetUserPassword, "coowner", "owner", f.users["primary"], `{"password":"Fixture-Pass-123!"}`); code != http.StatusForbidden {
		t.Fatalf("co-owner resetting primary owner = %d, want 403", code)
	}
	if code := f.call(RemoveUserFromTenant, "coowner", "owner", f.users["primary"], ``); code != http.StatusForbidden {
		t.Fatalf("co-owner removing primary owner = %d, want 403", code)
	}
	if code := f.call(UpdateUserRole, "primary", "owner", f.users["coowner"], `{"role":"admin"}`); code != http.StatusOK {
		t.Fatalf("primary owner demoting co-owner = %d, want 200", code)
	}
}

func TestSecretGuardsMySQL(t *testing.T) {
	f := newRoleFixture(t)
	upsertSetting(f.tenant, "erp_api_url", "https://erp.example.test", nil)
	upsertSetting(f.tenant, "erp_api_password", "", []byte("cipher"))

	gin.SetMode(gin.TestMode)
	newCtx := func(role string) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/", nil)
		c.Set("tenant_id", f.tenant)
		c.Set("tenant_role", role)
		return c, w
	}
	changed := plainSettingChanged(f.tenant, "erp_api_url", "https://erp.example.test/", "")
	if changed {
		t.Fatal("trailing slash must not count as a change")
	}
	if !plainSettingChanged(f.tenant, "erp_api_url", "https://evil.example.test", "") {
		t.Fatal("a new URL is a change")
	}
	if secretSettingChanged(f.tenant, "erp_api_password", "••••••••") {
		t.Fatal("the mask means keep")
	}
	if !secretSettingChanged(f.tenant, "erp_api_password", "") {
		t.Fatal("clearing a stored secret is a change")
	}
	if secretSettingChanged(f.tenant, "erp_api_token", "") {
		t.Fatal("clearing a missing secret is not a change")
	}
	c, w := newCtx("admin")
	if requireOwnerForSecrets(c, true, "test") || w.Code != http.StatusForbidden {
		t.Fatalf("admin secret change: code %d", w.Code)
	}
	c, _ = newCtx("admin")
	if !requireOwnerForSecrets(c, false, "test") {
		t.Fatal("no change must pass for admin")
	}
	c, _ = newCtx("owner")
	if !requireOwnerForSecrets(c, true, "test") {
		t.Fatal("owner must pass")
	}
}

func TestAdminConnectionPolicySaveMySQL(t *testing.T) {
	f := newRoleFixture(t)
	const url = "https://erp.example.test"
	upsertSetting(f.tenant, "erp_api_url", url, nil)
	upsertSetting(f.tenant, "erp_api_token", "", []byte("fixture"))
	upsertSetting(f.tenant, "astradb_api_endpoint", url, nil)
	for _, tc := range []struct {
		name    string
		handler gin.HandlerFunc
		body    string
		want    int
	}{
		{"keep omitted ERP token", SaveERPSettings, `{"url":"https://erp.example.test","public_active":"false","private_active":"false"}`, http.StatusOK},
		{"reject explicit ERP token clear", SaveERPSettings, `{"url":"https://erp.example.test","token":"","public_active":"false","private_active":"false"}`, http.StatusForbidden},
		{"reject ERP URL clear", SaveERPSettings, `{"url":"","public_active":"false","private_active":"false"}`, http.StatusForbidden},
		{"keep omitted Astra URL", SaveAIEnginesSettings, `{"system_prompt":"fixture"}`, http.StatusOK},
		{"reject Astra URL clear", SaveAIEnginesSettings, `{"astradb_api_endpoint":""}`, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := f.call(tc.handler, "admin", "admin", "", tc.body); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
	if getPlainSetting(f.tenant, "erp_api_url") != url ||
		getPlainSetting(f.tenant, "astradb_api_endpoint") != url ||
		!secretSettingChanged(f.tenant, "erp_api_token", "") {
		t.Fatal("admin policy save altered connection settings")
	}
}

func TestOnlyOwnerCanDelegateSensitiveAIPermissionsMySQL(t *testing.T) {
	f := newRoleFixture(t)
	grant := func(caller, role, target, targetRole, permissions string, want int) {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"role": targetRole, "permissions": permissions})
		if code := f.call(UpdateUserRole, caller, role, f.users[target], string(payload)); code != want {
			t.Fatalf("%s updating %s = %d, want %d", caller, target, code, want)
		}
	}
	memberPermissions := func() string {
		t.Helper()
		var membership models.UserTenant
		if err := db.DB.Where("user_id = ? AND tenant_id = ?", f.users["member"], f.tenant).First(&membership).Error; err != nil {
			t.Fatal(err)
		}
		return membership.Permissions
	}
	grant("admin", "admin", "member", "member", `{"ai_engines":"rw"}`, http.StatusForbidden)
	grant("primary", "owner", "member", "member", `{"messages":"r","ai_engines":"r"}`, http.StatusOK)
	grant("primary", "owner", "admin", "admin", `{"ai_configuration":"rw"}`, http.StatusOK)
	grant("admin", "admin", "member", "member", `{"messages":"rw"}`, http.StatusOK)
	if got := permissionMap(memberPermissions()); got[models.PermAIEngines] != "r" || got[models.PermMessages] != "rw" {
		t.Fatal("ordinary permission edit discarded the existing protected grant")
	}
	grant("admin", "admin", "member", "member", `{"ai_engines":""}`, http.StatusForbidden)
	if code := f.call(ResetUserPassword, "admin", "admin", f.users["member"], `{"password":"Fixture-Pass-123!"}`); code != http.StatusForbidden {
		t.Fatalf("resetting a protected member password returned %d, want 403", code)
	}
	grant("primary", "owner", "member", "member", `{"ai_engines":"w"}`, http.StatusBadRequest)
	grant("primary", "owner", "member", "admin", "", http.StatusOK)
	if hasProtectedPermission(memberPermissions()) {
		t.Fatal("role change retained the old protected grant")
	}
}
