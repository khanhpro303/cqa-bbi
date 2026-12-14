package native

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
)

type sePayReportTransport struct{ calls int }

func (m *sePayReportTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var payload struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if req.URL.Host != "my.sepay.vn" || req.URL.Path != "/mcp" || req.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(req.Body).Decode(&payload) != nil {
		return nil, fmt.Errorf("unexpected SePay test request")
	}
	status := http.StatusOK
	result := ""
	switch {
	case payload.Method == "initialize":
		result = `{"protocolVersion":"2025-06-18"}`
	case payload.Method == "notifications/initialized":
		status = http.StatusAccepted
	case payload.Method == "tools/call" && payload.Params.Name == "get_cashflow_report":
		m.calls++
		result = `{"structuredContent":{"report":{"basis":"with_code","period":"month","from_date":"2026-09-01","to_date":"2026-10-31",
			"total_in":182500000,"count_in":412,"includes_gateway":true,"timeline":[{"period":"2026-09","in":95000000},{"period":"2026-10","in":87500000}]}}}`
	default:
		return nil, fmt.Errorf("unexpected SePay method %q", payload.Method)
	}
	body := ""
	if result != "" {
		body = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, payload.ID, result)
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type sePayReportFixtureTokens struct{ connected bool }

func (s sePayReportFixtureTokens) Status(context.Context, string) (sepay.Status, error) {
	return sepay.Status{Connected: s.connected}, nil
}

func (sePayReportFixtureTokens) AccessToken(context.Context, string) (string, error) {
	return "fixture", nil
}

func TestNativeSePayReportUsesOnlySameTurnCashflow(t *testing.T) {
	transport := &sePayReportTransport{}
	originalTransport := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	lookup := call("lookup", sePayCashflowReport,
		`{"basis":"with_code","period":"month","from_date":"2026-09-01","to_date":"2026-10-31","group_by":"none","gateway":"include"}`)
	render := call("render", sePayRenderReport, `{}`)
	for _, tc := range []struct {
		name                                     string
		connected, staff, group, lookup, wantPNG bool
	}{
		{name: "verified connected staff", connected: true, staff: true, lookup: true, wantPNG: true},
		{name: "same-turn report required", connected: true, staff: true},
		{name: "revoked staff", connected: true, lookup: true},
		{name: "group", connected: true, staff: true, group: true, lookup: true},
		{name: "disconnected", staff: true, lookup: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initialCalls := transport.calls
			var replies []ai.ToolChatResponse
			if tc.lookup {
				replies = append(replies, reply("", 3, lookup))
			}
			replies = append(replies, reply("", 3, render), reply("Báo cáo đã tra cứu.", 5))
			model := &scriptedModel{replies: replies}
			runtime := newRuntime(model, &fakeTools{listed: catalog})
			runtime.sepay = sepay.Client{Tokens: sePayReportFixtureTokens{connected: tc.connected}}
			runtime.sepayKey = "report-signing-fixture"
			runtime.sepayStaff = func(context.Context, engine.GroupPermissionContext) bool { return tc.staff }
			agent := debtAgent()
			agent.Audience = agents.AudienceStaff
			agent.Options.SePayLookup = true
			token, err := engine.SignPermissionToken(engine.GroupPermissionContext{
				TenantID: agent.TenantID, AgentKey: agent.Key, AgentType: agents.TierPrivate, ChannelID: "channel", ZaloUserID: "staff",
				VerifiedZaloOAInbox: true, InternalWorkTurnID: "message", GroupChat: tc.group,
			}, runtime.sepayKey)
			if err != nil {
				t.Fatal(err)
			}
			result, err := runtime.Run(t.Context(), agents.RunInput{
				Agent: agent, Tier: agents.TierPrivate, SenderID: "staff", PermissionToken: token, AgentToken: "erp",
				Input: "Gửi báo cáo tổng hợp doanh thu tháng 9 và 10.",
			})
			if err != nil {
				t.Fatal(err)
			}
			var offered bool
			for _, tool := range model.requests[0].Tools {
				offered = offered || tool.Name == sePayRenderReport
			}
			if offered != (tc.connected && tc.staff && !tc.group) {
				t.Fatalf("report tool offered = %v", offered)
			}
			if (transport.calls > initialCalls) != tc.wantPNG || (len(result.SePayReportPNG) != 0) != tc.wantPNG {
				t.Fatalf("MCP reads = %d, PNG bytes = %d", transport.calls-initialCalls, len(result.SePayReportPNG))
			}
			if tc.wantPNG {
				if _, err := png.Decode(bytes.NewReader(result.SePayReportPNG)); err != nil || len(result.SePayReportPNG) > 512<<10 {
					t.Fatalf("invalid report image (%d bytes): %v", len(result.SePayReportPNG), err)
				}
			}
		})
	}
}
