package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
)

// toolTableFlow has one agent, two nodes on the ERP MCP server (one keeps
// the address, one only the registered name), nodes on other MCP servers
// (one with a similar address) and one ERP node without a tool table.
const toolTableFlow = `{"data":{"nodes":[
	{"id":"Agent-1","data":{"node":{"template":{"system_prompt":{"value":""}}}}},
	{"id":"MCPTools-url","data":{"node":{"template":{
		"mcp_server":{"value":{"name":"cqa-erp","config":{"url":"https://cqa.example/mcp/erp/tenant-1"}}},
		"tools_metadata":{"value":[{"name":"lookup_order","tags":["lookup_order"],"status":true}]}}}}},
	{"id":"MCPTools-name","data":{"node":{"template":{
		"mcp_server":{"value":{"name":"cqa erp"}},"tools_metadata":{"value":[]}}}}},
	{"id":"MCPTools-other","data":{"node":{"template":{
		"mcp_server":{"value":{"name":"web","config":{"url":"https://web.example/mcp"}}},
		"tools_metadata":{"value":[{"name":"search","tags":["search"],"status":false}]}}}}},
	{"id":"MCPTools-lookalike","data":{"node":{"template":{
		"mcp_server":{"value":{"name":"vendor","config":{"url":"https://vendor.example/mcp/erp/v1"}}},
		"tools_metadata":{"value":[{"name":"write","tags":["write"],"status":false}]}}}}},
	{"id":"MCPTools-plain","data":{"node":{"template":{
		"mcp_server":{"value":{"name":"cqa-erp","config":{"url":"https://cqa.example/mcp/erp/tenant-1"}}}}}}}
]}}`

func toolTableTweaks(t *testing.T, permissions *GroupPermissionContext, registry http.HandlerFunc) map[string]interface{} {
	t.Helper()
	var payload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v2/mcp/servers/"):
			if r.Header.Get("x-api-key") != "lf-key" {
				t.Errorf("registry lookup without the API key")
			}
			registry(w, r)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, toolTableFlow)
		default:
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			_, _ = io.WriteString(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":"ok"}}}]}]}`)
		}
	}))
	defer server.Close()
	token := ""
	if permissions != nil {
		var err error
		if token, err = SignPermissionToken(*permissions, "tool-table-test-key-0123456789ab"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewLangflowClient(&config.Config{}).RunFlowWithCustomerUsage(context.Background(), "s", "u", "đơn DH1 tới đâu",
		server.URL, "lf-key", "flow-1", "", token, "agent-token", "Bạn là bot."); err != nil {
		t.Fatal(err)
	}
	tweaks, _ := payload["tweaks"].(map[string]interface{})
	return tweaks
}

// clearedToolTables are the nodes whose saved tool table the run clears.
func clearedToolTables(tweaks map[string]interface{}) string {
	var ids []string
	for _, id := range []string{"Agent-1", "MCPTools-url", "MCPTools-name", "MCPTools-other", "MCPTools-lookalike", "MCPTools-plain"} {
		tweak, _ := tweaks[id].(map[string]interface{})
		if value, ok := tweak[langflowToolTable]; ok && value == nil {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ",")
}

func TestAgentTurnReadsToolsFromERPMCPServer(t *testing.T) {
	agent := &GroupPermissionContext{TenantID: "tenant-1", AgentType: "public", AgentKey: "kho",
		AgentTools: []string{"lookup_order", "read_agent_playbook"}}
	found := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/mcp/servers/cqa erp" {
			t.Errorf("registry path = %q", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"url":"http://app:8080/mcp/erp/tenant-1","headers":{}}`)
	}
	missing := func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "down", http.StatusBadGateway) }

	tweaks := toolTableTweaks(t, agent, found)
	if got := clearedToolTables(tweaks); got != "MCPTools-url,MCPTools-name" {
		t.Errorf("cleared tool tables = %q", got)
	}
	if prompt, _ := tweaks["Agent-1"].(map[string]interface{}); prompt["system_prompt"] != "Bạn là bot." {
		t.Errorf("agent node tweak = %v", prompt)
	}
	// A server that cannot be looked up keeps its table; the rest still work.
	if got := clearedToolTables(toolTableTweaks(t, agent, missing)); got != "MCPTools-url" {
		t.Errorf("registry down: cleared tool tables = %q", got)
	}
	// Only a turn that runs as an agent has a signed tool list to rely on.
	documentsOnly := &GroupPermissionContext{TenantID: "tenant-1", AgentType: "public"}
	documentsOnly.RestrictToKnowledge()
	for name, p := range map[string]*GroupPermissionContext{
		"documents only, agents off": documentsOnly, "another tenant": {TenantID: "tenant-2", AgentType: "public", AgentKey: "kho"},
		"AI Engine turn": {TenantID: "tenant-1", AgentType: "public"}, "no token": nil,
	} {
		if got := clearedToolTables(toolTableTweaks(t, p, found)); got != "" {
			t.Errorf("%s: cleared tool tables = %q", name, got)
		}
	}
}

func TestERPToolNodeLookupFailureIsRetriedSoon(t *testing.T) {
	registryUp := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !strings.HasPrefix(r.URL.Path, "/api/v2/mcp/servers/"):
			_, _ = io.WriteString(w, toolTableFlow)
		case registryUp:
			_, _ = io.WriteString(w, `{"url":"http://app:8080/mcp/erp/tenant-1"}`)
		default:
			http.Error(w, "down", http.StatusBadGateway)
		}
	}))
	defer server.Close()
	client := NewLangflowClient(&config.Config{})
	for _, up := range []bool{false, true} {
		registryUp = up
		client.nodeCache = map[string]agentNodeCacheEntry{}
		entry := client.resolveFlowDiscovery(context.Background(), server.URL, "k", "f", false)
		if long := time.Until(entry.expiresAt) > agentNodeCacheNegativeTTL; long != up {
			t.Errorf("registry up %t: discovery cached until %v", up, entry.expiresAt)
		}
		if strings.Join(entry.nodeIDs, ",") != "Agent-1" {
			t.Errorf("registry up %t: agent nodes = %v", up, entry.nodeIDs)
		}
	}
}
