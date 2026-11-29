package mcp

import "testing"

// Every tenant-scoped tool must map to a permission, except cqa_get_tenant.
func TestEveryTenantToolHasPermission(t *testing.T) {
	for _, tool := range getAllTools() {
		if tool.Name == "cqa_list_tenants" || tool.Name == "cqa_get_tenant" {
			continue
		}
		if _, _, needs := mcpToolPermission(tool.Name); !needs {
			t.Errorf("tool %s has no permission mapping", tool.Name)
		}
	}
	if r, a, _ := mcpToolPermission("cqa_get_messages"); r != "messages" || a != "r" {
		t.Errorf("cqa_get_messages = %s:%s", r, a)
	}
	if r, a, _ := mcpToolPermission("cqa_trigger_job"); r != "jobs" || a != "w" {
		t.Errorf("cqa_trigger_job = %s:%s", r, a)
	}
}
