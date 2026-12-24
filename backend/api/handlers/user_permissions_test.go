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
	// A Google account linked with the old password must not outlive it.
	for _, role := range []string{"owner", "member"} {
		db.DB.Create(&models.GoogleIdentity{UserID: users[role], Subject: users[role], Email: role + "@gmail.com"})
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
	if code := reset("owner", users["admin"]); code != http.StatusOK {
		t.Fatalf("owner resetting admin = %d, want 200", code)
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
