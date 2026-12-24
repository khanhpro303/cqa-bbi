package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestHasPermission(t *testing.T) {
	cases := []struct {
		name, role, perms, resource, action string
		want                                bool
	}{
		{"owner passes", "owner", "", "settings", "w", true},
		{"admin passes", "admin", "", "settings", "d", true},
		{"member granted", "member", `{"messages":"rw"}`, "messages", "w", true},
		{"member read only", "member", `{"messages":"r"}`, "messages", "w", false},
		{"member missing resource", "member", `{"messages":"rw"}`, "settings", "r", false},
		{"member no perms", "member", "", "messages", "r", false},
		{"member bad json", "member", "{", "messages", "r", false},
		{"unknown role", "", `{"messages":"rw"}`, "messages", "r", false},
	}
	for _, tc := range cases {
		if got := HasPermission(tc.role, tc.perms, tc.resource, tc.action); got != tc.want {
			t.Errorf("%s: HasPermission = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func runAny(role, perms string, pairs ...string) int {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x", func(c *gin.Context) {
		c.Set("tenant_role", role)
		c.Set("tenant_permissions", perms)
		c.Next()
	}, RequireAnyPermission(pairs...), func(c *gin.Context) { c.Status(http.StatusOK) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	return w.Code
}

func TestRequireAnyPermission(t *testing.T) {
	if code := runAny("member", `{"channels":"r"}`, "settings:r", "channels:r"); code != http.StatusOK {
		t.Fatalf("second pair should pass, got %d", code)
	}
	if code := runAny("member", `{"messages":"rw"}`, "settings:r", "channels:r"); code != http.StatusForbidden {
		t.Fatalf("no matching pair should be 403, got %d", code)
	}
	if code := runAny("member", "", "settings:r"); code != http.StatusForbidden {
		t.Fatalf("member without permissions should be 403, got %d", code)
	}
	if code := runAny("admin", "", "settings:r"); code != http.StatusOK {
		t.Fatalf("admin should pass, got %d", code)
	}
}

func TestRequireAnyPermissionRejectsBadPair(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for malformed pair")
		}
	}()
	RequireAnyPermission("settings")
}

func TestProtectedAIPermissions(t *testing.T) {
	for _, resource := range []string{"ai_engines", "ai_configuration", "ai_agent_management", "sales_agent_management", "personal_assistants"} {
		for _, tc := range []struct {
			role, grant string
			read, write bool
		}{
			{"owner", "", true, true},
			{"admin", "", false, false},
			{"admin", "r", true, false},
			{"admin", "rw", true, true},
			{"member", "rw", true, true},
			{"member", "w", false, false},
			{"viewer", "rw", false, false},
		} {
			perms := `{"` + resource + `":"` + tc.grant + `","settings":"rw","ai_agents":"rw"}`
			if read, write := HasPermission(tc.role, perms, resource, "r"), HasPermission(tc.role, perms, resource, "w"); read != tc.read || write != tc.write {
				t.Errorf("%s %s=%q: read=%t write=%t, want %t/%t", tc.role, resource, tc.grant, read, write, tc.read, tc.write)
			}
		}
	}
}
