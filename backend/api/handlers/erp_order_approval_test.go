package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

func TestOrderApprovalMCPPermissions(t *testing.T) {
	_, calls := setupWarehouseFixture(t)
	server := ERPMCPHandler()
	request := func(token, agentToken, body string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", agentToken)
		req.Header.Set("X-Permission-Token", token)
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	names := []string{agents.ToolDraftOrderApprove, agents.ToolDraftOrderUnapprove}
	for _, tt := range []struct {
		name, tier, wantError string
		enable, signed, list  bool
		mutate                func(*engine.GroupPermissionContext)
	}{
		{name: "private discovery", tier: "private", list: true, wantError: "forbidden_token"},
		{name: "staff tools allowed", tier: "private", enable: true, signed: true, list: true, wantError: "invalid_arguments"},
		{name: "staff personal Zalo", tier: "private", enable: true, signed: true, list: true, wantError: "invalid_arguments",
			mutate: func(p *engine.GroupPermissionContext) {
				p.PersonalZalo, p.PersonalZaloOrderScope, p.TurnID = true, "test-direct-chat", "test-turn"
			}},
		{name: "no edit permission", tier: "private", signed: true, wantError: "forbidden_scope"},
		{name: "public with edit permission", tier: "public", enable: true, signed: true, wantError: "forbidden_scope"},
		{name: "agent excludes tools", tier: "private", enable: true, signed: true, wantError: "tool_not_allowed",
			mutate: func(p *engine.GroupPermissionContext) { p.AgentTools = []string{"lookup_order"} }},
		{name: "dry run", tier: "private", enable: true, signed: true, wantError: "dry_run",
			mutate: func(p *engine.GroupPermissionContext) { p.DryRun = true }},
		{name: "group", tier: "private", enable: true, signed: true, wantError: "forbidden_scope",
			mutate: func(p *engine.GroupPermissionContext) { p.ZaloGroupID = "group" }},
		{name: "Internbot simulation", tier: "private", enable: true, signed: true, wantError: "forbidden_scope",
			mutate: func(p *engine.GroupPermissionContext) { p.PersonalZalo, p.Simulate = true, true }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token, agentToken := "", "fixture-agent-token"
			if tt.tier == "public" {
				agentToken = "fixture-public-token"
			}
			if tt.signed {
				p := draftPermissions(tt.tier, engine.ResourcePermission{
					Resource: resourceOrderUpdate, IsEnabled: tt.enable, ScopeType: "all",
				})
				p.TenantID, p.AgentKey, p.AgentTools = stockFixtureTenant, "staff-agent", names
				if tt.mutate != nil {
					tt.mutate(p)
				}
				var err error
				token, err = engine.SignPermissionToken(*p, stockFixtureSigningKey)
				if err != nil {
					t.Fatal(err)
				}
			}
			body := request(token, agentToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
			var listed struct {
				Result struct {
					Tools []erpMCPTool
				}
			}
			if err := json.Unmarshal([]byte(body), &listed); err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				visible := slices.ContainsFunc(listed.Result.Tools, func(tool erpMCPTool) bool { return tool.Name == name })
				if visible != tt.list {
					t.Errorf("tool %s listed = %v, want %v", name, visible, tt.list)
				}
				call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":{"order_code":42}}}`
				if got := request(token, agentToken, call); !strings.Contains(got, tt.wantError) || !strings.Contains(got, `"isError":true`) {
					t.Errorf("call %s = %s, want %s", name, got, tt.wantError)
				}
			}
		})
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("permission checks or malformed arguments reached the ERP %d times", got)
	}
}

func TestBuildApprovalDraftKeepsExactOrderAndRevision(t *testing.T) {
	const code = "DHWS009416-1"
	for _, tt := range []struct{ name, kind, before, summary string }{
		{agents.ToolDraftOrderApprove, orderactions.KindApprove, "1", "Xác nhận DUYỆT ĐƠN"},
		{agents.ToolDraftOrderUnapprove, orderactions.KindUnapprove, "2", "Xác nhận HỦY DUYỆT ĐƠN"},
		{agents.ToolDraftOrderApprove, orderactions.KindApprove, "", "Xác nhận DUYỆT ĐƠN"},
	} {
		p := draftPermissions("private", engine.ResourcePermission{Resource: resourceOrderUpdate, IsEnabled: true, ScopeType: "all"})
		row := map[string]any{
			"id": 123, "MA_HOA_DON": code, "MA_KHACH_HANG": []any{91, "KH125"},
			"TEN_KHACH_HANG": "Shop A", "TRANG_THAI": "0",
		}
		if tt.before != "" {
			row["TRANG_THAI_DUYET"] = tt.before
		}
		tool, _ := findOrderTool(tt.name)
		deps := orderDraftDeps{findOrder: func(_ context.Context, requested string) (map[string]any, error) {
			if requested != code {
				t.Fatalf("searched for %q, want full code %q", requested, code)
			}
			return row, nil
		}, checkApprovalHold: func(context.Context, *models.OrderAction) (customerdebt.Hold, error) {
			return customerdebt.Hold{Mode: customerdebt.HoldModeOff, Reason: customerdebt.HoldReasonOff}, nil
		}}
		action, err := buildOrderDraft(t.Context(), p, tool, orderDraftArgs{OrderCode: " dhws009416-1 "}, deps)
		if err != nil {
			t.Fatal(err)
		}
		if action.Kind != tt.kind || action.OrderID != 123 || action.OrderCode != code || action.CustomerCode != "KH125" {
			t.Errorf("draft has wrong identity: %+v", action)
		}
		if !strings.Contains(action.Summary, tt.summary+" "+code) || !orderactions.UsesShortConfirmation(action.Summary) {
			t.Errorf("invalid confirmation: %q", action.Summary)
		}
		var body map[string]string
		if err := json.Unmarshal([]byte(action.Payload), &body); err != nil {
			t.Fatal(err)
		}
		if len(body) != 1 || body[orderactions.ZaloOrderNoteRevisionField] != orderactions.ZaloOrderNoteRevision(row) {
			t.Errorf("draft should contain only the source revision: %s", action.Payload)
		}
		if tt.kind == orderactions.KindApprove {
			row["TRANG_THAI_DUYET"] = "2"
		} else {
			row["TRANG_THAI_DUYET"] = "1"
		}
		if _, err := buildOrderDraft(t.Context(), p, tool, orderDraftArgs{OrderCode: code}, deps); err == nil {
			t.Error("already reached approval state should not create a second draft")
		}
	}
}
