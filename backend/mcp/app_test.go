package mcp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The in-app chat asks for no grant of its own, so a tool it offers must name
// the grants of its data itself.
func TestAppToolsSayWhatTheyNeed(t *testing.T) {
	for _, tool := range tools {
		if _, left := notInApp[tool.name]; !left && len(tool.needs) == 0 {
			t.Errorf("%s: say what it needs, or leave it out in notInApp", tool.name)
		}
	}
	for name := range notInApp {
		if _, ok := findTool(name); !ok || IsAppTool(name) {
			t.Errorf("%s is no longer a tool, or is offered", name)
		}
	}
	if none := AppTools(models.UserTenant{Role: "member"}, nil); len(none) != 0 {
		t.Errorf("a member with no grants is offered %d tools", len(none))
	}
	if all := AppTools(models.UserTenant{Role: "owner"}, nil); len(all) != len(tools)-len(notInApp) {
		t.Errorf("the owner is offered %d of %d tools", len(all), len(tools)-len(notInApp))
	}
	for _, spec := range AppTools(models.UserTenant{Role: "owner"}, nil) {
		encoded, _ := json.Marshal(spec.Parameters)
		if strings.Contains(string(encoded), "tenant_id") {
			t.Errorf("%s lets the model name a company", spec.Name)
		}
	}
}

func TestCallAppToolMySQL(t *testing.T) {
	h := newHarness(t)
	other := h.newTenant()
	h.save(&models.Channel{ID: "app-" + h.tenant[:30], TenantID: h.tenant, Name: "Kênh của mình", ChannelType: "zalo_oa", ExternalID: h.tenant, CredentialsEncrypted: []byte("x"), Metadata: "{}"},
		&models.Channel{ID: "app-" + other[:30], TenantID: other, Name: "Kênh công ty khác", ChannelType: "zalo_oa", ExternalID: other, CredentialsEncrypted: []byte("x"), Metadata: "{}"})
	reader := h.newUser("member", `{"channels":"r"}`, h.tenant, other)
	names := func(role, permissions string) (out []string) {
		for _, spec := range AppTools(models.UserTenant{Role: role, Permissions: permissions}, nil) {
			out = append(out, spec.Name)
		}
		return out
	}
	if got := names("member", `{"channels":"r"}`); !slices.Equal(got, []string{"cqa_list_channels"}) {
		t.Errorf("tools = %v", got)
	}
	// No "Cài đặt" grant, which outside AIs need, and the company is the one
	// that is open whatever the arguments say.
	text, failed := CallAppTool(t.Context(), h.tenant, reader.ID, "cqa_list_channels", json.RawMessage(`{"tenant_id":"`+other+`"}`))
	if failed || !strings.Contains(text, "Kênh của mình") || strings.Contains(text, "Kênh công ty khác") {
		t.Errorf("channels = %t %s", failed, text)
	}
	for name, c := range map[string]struct{ tenant, tool, args string }{
		"no grant for it":      {h.tenant, "cqa_list_jobs", `{}`},
		"not offered here":     {h.tenant, "cqa_list_tenants", `{}`},
		"not a member":         {h.newTenant(), "cqa_list_channels", `{}`},
		"unreadable arguments": {h.tenant, "cqa_list_channels", `[`},
	} {
		if text, failed := CallAppTool(t.Context(), c.tenant, reader.ID, c.tool, json.RawMessage(c.args)); !failed || strings.Contains(text, "Kênh") {
			t.Errorf("%s: %t %s", name, failed, text)
		}
	}
	// The outside door still asks for its own grant.
	tool, _ := findTool("cqa_list_channels")
	if _, err := runTool(t.Context(), tool, caller{UserID: reader.ID, TenantID: h.tenant}, nil); err == nil || !strings.Contains(err.Error(), externalAccess) {
		t.Errorf("an outside AI without the grant: %v", err)
	}
}

// The gateway keeps its own copy of these words, for people who ask about
// several companies at once. It says what the in-app chat says by default.
func TestAppToolsReadLikeTheGateway(t *testing.T) {
	for _, tool := range tools {
		if _, left := notInApp[tool.name]; left {
			continue
		}
		if words := engine.DefaultToolText(engine.ToolTextKey(tool.name), nil); words != tool.title+". "+tool.description {
			t.Errorf("%s: the in-app chat reads %q", tool.name, words)
		}
	}
}
