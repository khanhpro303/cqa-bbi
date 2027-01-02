package mcp

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// An outside AI must never reach data with less permission than the web asks
// for. A new tool either names its grants or is added here on purpose.
func TestEveryToolNamesItsPermission(t *testing.T) {
	noGrant := []string{
		"cqa_list_tenants",       // lists only the workspaces the person may connect
		"cqa_get_tenant",         // the name and two counts
		"cqa_list_internal_work", // casework itself limits the rows to the person's
	}
	resources := []string{models.PermChannels, models.PermMessages, models.PermJobs, models.PermLogs, models.PermCases, models.PermReports, models.PermWorkSuggestions}
	seen := map[string]bool{}
	for _, tool := range tools {
		if seen[tool.name] || tool.title == "" || tool.description == "" || tool.run == nil {
			t.Errorf("%s: duplicate or incomplete", tool.name)
		}
		seen[tool.name] = true
		if (len(tool.needs) == 0) != slices.Contains(noGrant, tool.name) {
			t.Errorf("%s needs %v", tool.name, tool.needs)
		}
		for _, grant := range tool.needs {
			known := false
			for _, resource := range resources {
				known = known || (caller{Role: "member", Permissions: `{"` + resource + `":"r"}`}).can(grant)
			}
			if !known {
				t.Errorf("%s asks for %q, which no read permission gives", tool.name, grant)
			}
		}
	}
}

func TestToolsAreAdvertisedAsReadOnly(t *testing.T) {
	encoded, _ := json.Marshal(handleToolsList())
	var list struct {
		Tools []struct {
			Name        string
			Annotations struct{ ReadOnlyHint, DestructiveHint *bool }
			InputSchema struct {
				Properties map[string]any
				Required   []string
			}
		}
	}
	if err := json.Unmarshal(encoded, &list); err != nil || len(list.Tools) != len(tools) {
		t.Fatalf("%v %s", err, encoded)
	}
	for _, tool := range list.Tools {
		if hint := tool.Annotations; hint.ReadOnlyHint == nil || !*hint.ReadOnlyHint || hint.DestructiveHint == nil || *hint.DestructiveHint {
			t.Errorf("%s: %s", tool.Name, encoded)
		}
		for _, name := range tool.InputSchema.Required {
			if tool.InputSchema.Properties[name] == nil {
				t.Errorf("%s requires %s without describing it", tool.Name, name)
			}
		}
		if slices.Contains(tool.InputSchema.Required, "tenant_id") == (tool.Name == "cqa_list_tenants") {
			t.Errorf("%s: tenant_id", tool.Name)
		}
	}
}

func TestArguments(t *testing.T) {
	var args arguments
	_ = json.Unmarshal([]byte(`{"a": 7, "b": "8", "big": 1e300, "zero": 0, "bad": "x", "yes": "true", "on": true, "since": "2026-01-31"}`), &args)
	for name, want := range map[string]int{"a": 7, "b": 8, "big": 50, "zero": 20, "bad": 20, "missing": 20} {
		if got := args.number(name, 20, 50); got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}
	if !args.flag("yes") || !args.flag("on") || args.flag("a") {
		t.Error("flag")
	}
	if since, err := args.since(); err != nil || !since.Equal(time.Date(2026, 1, 30, 17, 0, 0, 0, time.UTC)) {
		t.Errorf("since is a day in Vietnam: %v %v", since, err)
	}
	if _, err := (arguments{"since": "yesterday"}).since(); err == nil {
		t.Error("an unreadable date must not silently mean everything")
	}
	if _, err := (arguments{"period": "year"}).oneOf("period", "today", "today", "week"); err == nil {
		t.Error("an unknown choice must not silently mean the default")
	}
	if got := containing("50%_!"); got != "%50!%!_!!%" {
		t.Errorf("containing = %q", got)
	}
	if got := clip("đơn hàng", 3); got != "đơn…" || !utf8.ValidString(got) {
		t.Errorf("clip = %q", got)
	}
}

func TestValidRedirectURI(t *testing.T) {
	for uri, want := range map[string]bool{
		"https://claude.ai/api/mcp/auth_callback": true,
		"http://localhost:8080/callback":          true,
		"http://127.0.0.1/callback":               true,
		"http://[::1]:9000/callback":              true,
		"http://claude.ai/api/mcp/auth_callback":  false,
		"http://localhost.evil.com/":              false,
		"https://claude.ai@evil.com/":             false,
		"https://claude.ai/#x":                    false,
		"https:///callback":                       false,
		"https://:443/callback":                   false,
		"javascript:alert(1)":                     false,
		"cursor://callback":                       false,
		"":                                        false,
	} {
		if got := validRedirectURI(uri); got != want {
			t.Errorf("%q = %v", uri, got)
		}
	}
}
