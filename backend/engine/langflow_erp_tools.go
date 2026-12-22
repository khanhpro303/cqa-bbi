package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// erpMCPPath is the route of CQA's ERP MCP server (/mcp/erp/:tenantId).
const erpMCPPath = "/mcp/erp/"

// langflowToolTable is the field of an MCP Tools node that holds its saved
// tool table. Langflow treats the table as an allow-list: a tool the server
// lists but the saved table lacks is dropped before the agent sees it.
const langflowToolTable = "tools_metadata"

// applyAgentToolsTweak lets a turn that runs as an agent use every tool the
// ERP MCP server lists for it, as the native runtime does. The signed
// permission token already carries the agent's complete tool list and the
// server lists and serves no others, so the table saved in the flow would
// only hide tools added after it was saved. Clearing it for this request
// makes Langflow pass the server's list through, descriptions included.
//
// Turns without an agent keep the flow's table, and so do the nodes of any
// other MCP server.
func (l *LangflowClient) applyAgentToolsTweak(ctx context.Context, tweaks map[string]interface{}, apiURL, apiKey, flowID, permissionToken string) {
	p := peekPermissionToken(permissionToken)
	if p == nil || !p.RunsAsAgent() {
		return
	}
	for _, node := range l.resolveFlowDiscovery(ctx, apiURL, apiKey, flowID, false).erpToolNodes {
		if node.tenantID == p.TenantID {
			tweaks[node.id] = map[string]interface{}{langflowToolTable: nil}
		}
	}
}

// erpToolNode is an MCP Tools node on the ERP MCP server of a tenant.
type erpToolNode struct{ id, tenantID string }

// findERPToolNodes returns the MCP Tools nodes of a flow definition that
// connect to the ERP MCP server. A node may keep the server's address or
// only its name; a name is looked up in Langflow's server registry. An error
// means a server could not be looked up; the nodes found are still returned.
func (l *LangflowClient) findERPToolNodes(ctx context.Context, apiURL, apiKey string, flowJSON []byte) ([]erpToolNode, error) {
	var flow struct {
		Data struct {
			Nodes []struct {
				ID   string `json:"id"`
				Data struct {
					Node struct {
						Template map[string]json.RawMessage `json:"template"`
					} `json:"node"`
				} `json:"data"`
			} `json:"nodes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(flowJSON, &flow); err != nil {
		return nil, fmt.Errorf("unmarshal flow definition: %w", err)
	}
	var nodes []erpToolNode
	var lookupErr error
	for _, n := range flow.Data.Nodes {
		if _, hasTable := n.Data.Node.Template[langflowToolTable]; !hasTable || n.ID == "" {
			continue
		}
		var field struct {
			Value any `json:"value"`
		}
		if json.Unmarshal(n.Data.Node.Template["mcp_server"], &field) != nil {
			continue
		}
		server := mapValue(field.Value)
		address := stringValue(mapValue(server["config"])["url"])
		if address == "" {
			name := stringValue(server["name"])
			if name == "" {
				name = stringValue(field.Value)
			}
			if name == "" {
				continue
			}
			var err error
			if address, err = l.mcpServerURL(ctx, apiURL, apiKey, name); err != nil {
				lookupErr = err
				continue
			}
		}
		if tenantID := erpMCPTenant(address); tenantID != "" {
			nodes = append(nodes, erpToolNode{id: n.ID, tenantID: tenantID})
		}
	}
	return nodes, lookupErr
}

// mcpServerURL reads the address of an MCP server registered in Langflow.
func (l *LangflowClient) mcpServerURL(ctx context.Context, apiURL, apiKey, name string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, flowModelLookupTimeout)
	defer cancel()
	body, err := requestLangflow(ctx, l.client, http.MethodGet,
		strings.TrimRight(strings.TrimSpace(apiURL), "/")+"/api/v2/mcp/servers/"+url.PathEscape(name), apiKey, "", nil)
	if err != nil {
		return "", fmt.Errorf("read Langflow MCP server %q: %w", name, err)
	}
	var server struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &server); err != nil {
		return "", fmt.Errorf("read Langflow MCP server %q: %w", name, err)
	}
	return server.URL, nil
}

// erpMCPTenant is the tenant of an ERP MCP server address
// (…/mcp/erp/<tenant>), or "" for any other address.
func erpMCPTenant(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	_, tenantID, found := strings.Cut(strings.TrimSuffix(u.Path, "/"), erpMCPPath)
	if !found || strings.Contains(tenantID, "/") {
		return ""
	}
	return tenantID
}
