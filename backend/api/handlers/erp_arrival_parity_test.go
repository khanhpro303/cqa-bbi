package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

const arrivalArgs = `{"mode":"recently_received","category":"túi","days":7}`

type arrivalModel struct{}

func (arrivalModel) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	last := req.Messages[len(req.Messages)-1]
	if strings.Contains(last.Text, "<ket_qua_nhap_kho>") && strings.Contains(last.Text, "Túi A") {
		return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: engine.HumanReviewMarker}}, nil
	}
	if last.Role == ai.RoleTool {
		return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: last.Text}}, nil
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != engine.ToolLookupIncomingStock || !strings.Contains(req.System+last.Text, engine.IncomingStockGuard) {
		return ai.ToolChatResponse{}, fmt.Errorf("missing scoped arrival tool or guidance")
	}
	call := ai.ToolCall{ID: "receipt", Name: engine.ToolLookupIncomingStock, Arguments: json.RawMessage(arrivalArgs)}
	return ai.ToolChatResponse{ToolCalls: []ai.ToolCall{call}, Message: ai.ToolChatMessage{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{call}}}, nil
}

// Exercise the actual native tool loop and Langflow request headers. The model,
// remote flow and Cloudify are doubles. Both paths call the real MCP handler.
func TestRecentArrivalRuntimeParity(t *testing.T) {
	setupWarehouseFixture(t)
	previous := http.DefaultTransport
	mcp := native.MCPClient{Handler: ERPMCPHandler()}
	workers.RegisterArrivalMCP(mcp)
	t.Cleanup(func() { workers.RegisterArrivalMCP(native.MCPClient{}) })
	receiptCalls := 0
	http.DefaultTransport = warehouseFixtureTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch {
		case r.URL.Host == "flow.test":
			var payload struct {
				Input string `json:"input_value"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !strings.Contains(payload.Input, engine.IncomingStockGuard) {
				return nil, fmt.Errorf("missing Langflow guidance: %v", err)
			}
			if strings.Contains(payload.Input, "<ket_qua_nhap_kho>") && strings.Contains(payload.Input, "Túi A") {
				body = `{"outputs":[{"outputs":[{"results":{"message":{"text":"` + engine.HumanReviewMarker + `"}}}]}]}`
				break
			}
			auth := native.Auth{AgentToken: r.Header.Get("X-Langflow-Global-Var-CQA_ERP_AGENT_TOKEN"), PermissionToken: r.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN")}
			result, err := mcp.CallTool(r.Context(), stockFixtureTenant, auth, engine.ToolLookupIncomingStock, json.RawMessage(arrivalArgs))
			if err != nil || result.IsError {
				return nil, fmt.Errorf("flow MCP: %v %s", err, result.Text)
			}
			encoded, _ := json.Marshal(result.Text)
			body = `{"outputs":[{"outputs":[{"results":{"message":{"text":` + string(encoded) + `}}}]}]}`
		case r.URL.Path == "/rest_api/private/nhapkho/search":
			receiptCalls++
			var dates map[string]string
			if err := json.NewDecoder(r.Body).Decode(&dates); err != nil {
				return nil, err
			}
			end, err := time.Parse(time.DateOnly, dates["DEN_NGAY"])
			if err != nil || end.AddDate(0, 0, -6).Format(time.DateOnly) != dates["TU_NGAY"] {
				return nil, fmt.Errorf("wrong receipt window")
			}
			body = `{"code":200,"data":[{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"` + dates["DEN_NGAY"] + `","NHAP_KHO_CHI_TIET":[{"MA_HANG":"TAIDAT-RED-3XL","KHO":"KHOTONG","SO_LUONG":1}]}]}`
		default:
			return previous.RoundTrip(r)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	rt := &native.Runtime{Tools: mcp, Models: func(context.Context, string, string, string) (native.Model, error) {
		return native.Model{Client: arrivalModel{}}, nil
	}}
	agent := agents.Agent{TenantID: stockFixtureTenant, Key: "kho", Runtime: agents.RuntimeNative, Tools: []string{engine.ToolLookupIncomingStock}}
	var expected string
	for _, surface := range []string{"OA", "Personal", "Internbot"} {
		for name, runner := range map[string]engine.FlowRunner{"native": agents.NativeTurn{Runtime: rt, Agent: agent, Tier: "public", Forget: true}, "langflow": engine.NewLangflowClient(&config.Config{})} {
			t.Run(surface+"/"+name, func(t *testing.T) {
				p := engine.GroupPermissionContext{TenantID: stockFixtureTenant, ChannelID: surface, ZaloUserID: "customer", AgentType: "public", AgentKey: agent.Key, AgentTools: agent.Tools, TurnID: surface + name, PersonalZalo: surface != "OA", Simulate: surface == "Internbot", Groups: []engine.GroupPermission{{GroupID: "public-group", Resources: []engine.ResourcePermission{{Resource: "inventory", IsEnabled: true, ProductGroups: []string{"túi"}, Brands: []string{"ls2"}}}}}}
				token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
				if err != nil {
					t.Fatal(err)
				}
				input, prompt := engine.AddERPLookupInstructions("@Bbi Mia và cho c xin ảnh của mấy sản phẩm túi mới về nhé", "", &p, p.Simulate, "")
				res, err := runner.RunFlowWithCustomerUsage(t.Context(), "session", p.ZaloUserID, input, "https://flow.test", "fixture", "flow", "", token, "fixture-public-token", prompt)
				if err != nil || !strings.Contains(res.Text, "Túi A") || !strings.Contains(res.Text, `"days":7`) {
					t.Fatalf("arrival result=%s err=%v", res.Text, err)
				}
				// Both doubles hand over immediately when they see prefetched data.
				// No model-initiated tool call is made in this second turn.
				before := receiptCalls
				const message = "Cho c xin ảnh túi mới về trong 7 ngày qua"
				prepared := workers.WithArrivalLookup(t.Context(), message, input, &p, token, "fixture-public-token")
				if receiptCalls != before+1 || !strings.Contains(prepared, "Túi A") {
					t.Fatal("required read did not precede inference")
				}
				draft, err := runner.RunFlowWithCustomerUsage(t.Context(), "draft", p.ZaloUserID, prepared, "https://flow.test", "fixture", "flow", "", token, "fixture-public-token", prompt)
				if err != nil || draft.Text != engine.HumanReviewMarker || receiptCalls != before+1 {
					t.Fatalf("unexpected handover %q %v calls=%d", draft.Text, err, receiptCalls-before)
				}
				if expected == "" {
					expected = res.Text
				} else if res.Text != expected {
					t.Fatalf("different scoped result: %s vs %s", res.Text, expected)
				}
			})
		}
	}
}
