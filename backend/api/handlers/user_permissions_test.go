package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/crypto/bcrypt"
)

func TestAgentPermissions(t *testing.T) {
	if r, a := agentRunPermission("cqa.sync"); r != "channels" || a != "w" {
		t.Errorf("run sync = %s:%s", r, a)
	}
	if r, a := agentRunPermission("cqa.qc"); r != "jobs" || a != "w" {
		t.Errorf("run qc = %s:%s", r, a)
	}
	if r, a := agentQueryPermission("cqa.sync"); r != "messages" || a != "r" {
		t.Errorf("query sync = %s:%s", r, a)
	}
	if r, a := agentQueryPermission("cqa.classify"); r != "jobs" || a != "r" {
		t.Errorf("query classify = %s:%s", r, a)
	}
}

func TestPermissionsIf(t *testing.T) {
	if permissionsIf(false, `{"jobs":"r"}`) != "" {
		t.Fatal("permissions must be hidden")
	}
	if permissionsIf(true, `{"jobs":"r"}`) != `{"jobs":"r"}` {
		t.Fatal("permissions must be shown")
	}
}

func TestNormalizeMemberPermissionsKeepsServiceQualitySeparate(t *testing.T) {
	for _, tc := range []struct{ input, previous, wantQuality string }{
		{`{"messages":"rw"}`, "", "rw"},
		{`{"messages":"rw"}`, `{"messages":"r","service_quality":""}`, ""},
		{`{"messages":""}`, `{"messages":"r","service_quality":"r"}`, "r"},
		{`{"messages":"rw","service_quality":"r"}`, `{"messages":"rw","service_quality":""}`, "r"},
	} {
		normalized, ok := normalizeMemberPermissions(tc.input, tc.previous)
		var permissions map[string]string
		if !ok || json.Unmarshal([]byte(normalized), &permissions) != nil {
			t.Fatalf("invalid normalized permissions: %q", normalized)
		}
		if grant, present := permissions[models.PermServiceQuality]; !present || grant != tc.wantQuality {
			t.Errorf("input %s, previous %s: service_quality = %q, want %q", tc.input, tc.previous, grant, tc.wantQuality)
		}
	}
}

// An older client that does not send the grant must not take it away, and
// nobody gets it without being given it.
func TestNormalizeMemberPermissionsKeepsCompanyZalo(t *testing.T) {
	for _, tc := range []struct{ input, previous, want string }{
		{`{"messages":"rw"}`, "", ""},
		// A page from before the group does not give it back, or take it away.
		{`{"messages":"rw"}`, `{"messages":"rw","company_zalo":""}`, ""},
		{`{"messages":"r"}`, `{"messages":"rw","company_zalo":"rw"}`, "rw"},
		{`{"messages":"rw","company_zalo":""}`, `{"messages":"rw","company_zalo":"rw"}`, ""},
	} {
		normalized, ok := normalizeMemberPermissions(tc.input, tc.previous)
		var permissions map[string]string
		if !ok || json.Unmarshal([]byte(normalized), &permissions) != nil {
			t.Fatalf("invalid normalized permissions: %q", normalized)
		}
		if grant := permissions[models.PermCompanyZalo]; grant != tc.want {
			t.Errorf("input %s, previous %s: company_zalo = %q, want %q", tc.input, tc.previous, grant, tc.want)
		}
	}
}

// Dropship left Orders: a page from before the split neither gives it nor
// takes it away.
func TestNormalizeMemberPermissionsKeepsDropship(t *testing.T) {
	for _, tc := range []struct{ input, previous, want string }{
		{`{"dropship":"rw"}`, "", "rw"},
		{`{"orders":"rw"}`, "", ""},
		{`{"orders":"rw"}`, `{"orders":"rw","dropship":""}`, ""},
		{`{"orders":""}`, `{"orders":"rw","dropship":"rw"}`, "rw"},
		{`{"orders":"rw","dropship":""}`, `{"orders":"rw","dropship":"rw"}`, ""},
	} {
		normalized, ok := normalizeMemberPermissions(tc.input, tc.previous)
		if !ok {
			t.Fatalf("input %s refused", tc.input)
		}
		if grant := permissionMap(normalized)[models.PermDropship]; grant != tc.want {
			t.Errorf("input %s, previous %s: dropship = %q, want %q", tc.input, tc.previous, grant, tc.want)
		}
	}
}

func TestNormalizeMemberPermissionsKeepsPersonalAssistants(t *testing.T) {
	for _, tc := range []struct{ input, previous, want string }{
		{`{"messages":"rw"}`, `{"messages":"r","personal_assistants":"rw"}`, "rw"},
		{`{"messages":"rw","personal_assistants":""}`, `{"messages":"r","personal_assistants":"rw"}`, ""},
		{`{"messages":"rw","settings":"rw"}`, `{"messages":"r"}`, ""},
	} {
		normalized, ok := normalizeMemberPermissions(tc.input, tc.previous)
		if grant := permissionMap(normalized)[models.PermPersonalAssistants]; !ok || grant != tc.want {
			t.Errorf("input %s, previous %s: personal_assistants = %q (%v), want %q", tc.input, tc.previous, grant, ok, tc.want)
		}
	}
}

// An admin must not be able to set the owner's (or another admin's)
// password: that would let them sign in as the owner.
func TestResetUserPasswordHierarchyMySQL(t *testing.T) {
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

	tenant := pkg.NewUUID()
	now := time.Now()
	db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	users := map[string]string{}
	for _, role := range []string{"owner", "admin", "member"} {
		id := pkg.NewUUID()
		users[role] = id
		db.DB.Create(&models.User{ID: id, Email: role + "-" + id[:8] + "@example.test", PasswordHash: "x", CreatedAt: now, UpdatedAt: now})
		db.DB.Create(&models.UserTenant{UserID: id, TenantID: tenant, Role: role})
	}

	reset := func(callerRole, target string) int {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/", bytes.NewBufferString(`{"password":"Fixture-Pass-123!"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "userId", Value: target}}
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", callerRole)
		c.Set("user_id", users[callerRole])
		ResetUserPassword(c)
		return w.Code
	}

	if code := reset("admin", users["owner"]); code != http.StatusForbidden {
		t.Fatalf("admin resetting owner = %d, want 403", code)
	}
	// A Google account or outside AI app linked with the old password must not
	// outlive it.
	for _, role := range []string{"owner", "member"} {
		db.DB.Create(&models.GoogleIdentity{UserID: users[role], Subject: users[role], Email: role + "@gmail.com"})
		connectOutsideApp(t, users[role])
	}
	if code := reset("admin", users["member"]); code != http.StatusOK {
		t.Fatalf("admin resetting member = %d, want 200", code)
	}
	var linked []string
	if err := db.DB.Model(&models.GoogleIdentity{}).Where("user_id IN ?", []string{users["owner"], users["member"]}).Pluck("user_id", &linked).Error; err != nil {
		t.Fatal(err)
	}
	if len(linked) != 1 || linked[0] != users["owner"] {
		t.Fatalf("Google links after the reset = %v, want only the owner's", linked)
	}
	if outsideApps(t, users["owner"]) != 2 || outsideApps(t, users["member"]) != 0 {
		t.Fatal("the reset must sign the member, and nobody else, out of outside AI apps")
	}
	if code := reset("owner", users["admin"]); code != http.StatusOK {
		t.Fatalf("owner resetting admin = %d, want 200", code)
	}
}

// connectOutsideApp gives the person an MCP token and a sign-in under way.
func connectOutsideApp(t *testing.T, userID string) {
	t.Helper()
	later := time.Now().Add(time.Hour)
	for _, row := range []any{
		&models.OAuthToken{ID: pkg.NewUUID(), ClientID: userID, UserID: userID, AccessTokenHash: userID, Scopes: "[]", ExpiresAt: later},
		&models.OAuthAuthorizationCode{ID: pkg.NewUUID(), Code: userID, ClientID: userID, UserID: userID, Scopes: "[]", ExpiresAt: later},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func outsideApps(t *testing.T, userID string) int64 {
	t.Helper()
	var tokens, codes int64
	err := errors.Join(db.DB.Model(&models.OAuthToken{}).Where("user_id = ?", userID).Count(&tokens).Error,
		db.DB.Model(&models.OAuthAuthorizationCode{}).Where("user_id = ?", userID).Count(&codes).Error)
	if err != nil {
		t.Fatal(err)
	}
	return tokens + codes
}

func TestPasswordChangeEndsOutsideAppsMySQL(t *testing.T) {
	connectAgentsConsoleMySQL(t)
	for name, change := range map[string]gin.HandlerFunc{"settings": ChangePassword, "profile": ChangeProfilePassword} {
		hash, _ := bcrypt.GenerateFromPassword([]byte("Fixture-Pass-1"), bcrypt.MinCost)
		user := models.User{ID: pkg.NewUUID(), PasswordHash: string(hash)}
		user.Email = user.ID + "@example.test"
		if err := db.DB.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		connectOutsideApp(t, user.ID)
		send := func(current string) int {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPut, "/", bytes.NewBufferString(`{"current_password":"`+current+`","new_password":"Fixture-Pass-2"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("user_id", user.ID)
			change(c)
			return w.Code
		}
		if code := send("wrong"); code != http.StatusBadRequest || outsideApps(t, user.ID) != 2 {
			t.Errorf("%s: a refused change = %d must leave the apps alone", name, code)
		}
		if code := send("Fixture-Pass-1"); code != http.StatusOK || outsideApps(t, user.ID) != 0 {
			t.Errorf("%s: change = %d, outside apps left = %d", name, code, outsideApps(t, user.ID))
		}
	}
}

func TestAgentQueryUsesRequestedResourceMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	user := models.User{ID: pkg.NewUUID(), PasswordHash: "fixture"}
	user.Email = user.ID + "@example.test"
	if err := db.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Delete(&user) })
	membership := models.UserTenant{UserID: user.ID, TenantID: tenant, Role: "member", Permissions: `{"messages":"r","jobs":"r"}`}
	if err := db.DB.Create(&membership).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Delete(&membership) })

	router := gin.New()
	router.GET("/:agentName", func(c *gin.Context) {
		c.Set("user_id", user.ID)
		AgentQuery(c)
	})
	for agent, resource := range map[string]string{
		"cqa.sync": "conversations", "cqa.qc": "violations", "cqa.classify": "tags",
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+agent+"?tenant_id="+tenant+"&resource="+resource, nil))
		if w.Code != http.StatusOK {
			t.Errorf("%s resource %s = %d, want 200: %s", agent, resource, w.Code, w.Body)
		}
	}
}
