package handlers

import (
	"bytes"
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
	if code := reset("admin", users["member"]); code != http.StatusOK {
		t.Fatalf("admin resetting member = %d, want 200", code)
	}
	if code := reset("owner", users["admin"]); code != http.StatusOK {
		t.Fatalf("owner resetting admin = %d, want 200", code)
	}
}
