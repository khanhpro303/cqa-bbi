package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestArrivalLookupBeforeHandover(t *testing.T) {
	const handover = engine.HumanReviewMarker + "\nViệc cần làm: kiểm tra hàng"
	const sku = `{"mode":"recently_received","sku":"SP457996"}`
	const category = `{"mode":"recently_received","category":"túi","days":7}`
	const found = `{"recently_received":[{"sku":"SP457996"}],"photo_count":1}`
	const answer = `{"answer":"Dạ có mẫu này ạ."}`
	for _, tc := range []struct {
		name, message, decision, args, result, second, want string
	}{
		{"new category in another language", "show me the new bags", `{"lookup":` + category + `,"photos":true}`, category, found, answer, "Dạ có mẫu này ạ.\n[RECENT_ARRIVAL_IMAGES]"},
		{"sku", "Mã SP457996 đã về chưa?", `{"lookup":` + sku + `,"photos":false}`, sku, found, answer, "Dạ có mẫu này ạ."},
		{"markdown JSON", "SKU?", "```json\n" + `{"lookup":` + sku + `}` + "\n```", sku, found, "```json\n" + answer + "\n```", "Dạ có mẫu này ạ."},
		{"complaint", "Túi mới về sai màu, đổi giúp chị", `{"lookup":null}`, "", "", "", handover},
		{"human", "Cho gặp nhân viên hỏi túi mới về", `{"lookup":null}`, "", "", "", handover},
		{"no inference from text", "Cho chị xin ảnh túi mới về", `{"lookup":null}`, "", "", "", handover},
		{"invalid decision", "ảnh túi", "invalid", "", "", "", handover},
		{"planned does not count", "túi", `{"lookup":{"mode":"planned","sku":"SP457996"}}`, "", "", "", handover},
		{"missing photo", "ảnh túi", `{"lookup":` + category + `,"photos":true}`, category, `{"recently_received":[{"sku":"A"}],"photo_count":0}`, "", handover},
		{"empty", "ảnh túi", `{"lookup":` + category + `}`, category, `{"recently_received":[]}`, "", handover},
		{"upstream failure", "ảnh túi", `{"lookup":` + category + `}`, category, "", "", handover},
		{"answer still needs staff", "ảnh túi", `{"lookup":` + category + `}`, category, found, `{"handover":true}`, handover},
		{"no other control markers", "ảnh túi", `{"lookup":` + category + `}`, category, found, `{"answer":"[RICH_MESSAGE_SENT]"}`, handover},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, asks := 0, 0
			mcp := native.MCPClient{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var req struct {
					Method string
					Params struct {
						Name      string
						Arguments json.RawMessage
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatal(err)
				}
				if req.Method != "tools/call" || req.Params.Name != engine.ToolLookupIncomingStock || string(req.Params.Arguments) != tc.args || r.Header.Get("X-Permission-Token") != "signed" || r.Header.Get("X-Agent-Token") != "agent" {
					t.Fatalf("unexpected MCP call %+v", req)
				}
				if tc.result == "" {
					http.Error(w, "private details", 500)
					return
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":%q}]}}`, tc.result)
			})}
			ask := func(ctx context.Context, prompt, input string) (string, error) {
				asks++
				if asks == 1 {
					if prompt != engine.DefaultToolText(engine.PromptToolArrivalReview, nil) || !strings.Contains(input, tc.message) || strings.Contains(input, "Việc cần làm") {
						t.Fatal(input)
					}
					return tc.decision, nil
				}
				if prompt != engine.DefaultToolText(engine.PromptToolArrivalAnswer, nil) || calls != 1 || !strings.Contains(input, "SP457996") {
					t.Fatal(input)
				}
				return tc.second, nil
			}
			got := reviewArrivalHandover(t.Context(), tc.message, handover, "tenant", native.Auth{PermissionToken: "signed", AgentToken: "agent"}, ask, mcp)
			if got != tc.want || calls > 1 || (calls == 1) != (tc.args != "") || asks > 2 || (asks == 2) != (tc.second != "") {
				t.Fatalf("reply %q, calls %d, AI passes %d", got, calls, asks)
			}
		})
	}
}

func TestArrivalReviewOnlyOnEligibleHandover(t *testing.T) {
	p := engine.GroupPermissionContext{TenantID: "tenant", AgentKey: "stock", AgentTools: []string{engine.ToolLookupIncomingStock}, Groups: []engine.GroupPermission{{Resources: []engine.ResourcePermission{{Resource: "inventory", IsEnabled: true}}}}}
	for _, other := range []engine.GroupPermissionContext{{}, {AgentKey: "orders", Groups: p.Groups}} {
		if got := EnforceArrivalHandover(t.Context(), "túi mới về", engine.HumanReviewMarker, &other, "signed", "agent"); got != engine.HumanReviewMarker {
			t.Fatal(got)
		}
	}
	for _, text := range []string{"Xin chào", "Dạ em gửi ảnh ạ.\n[RECENT_ARRIVAL_IMAGES]", engine.ZaloQuietReply} {
		if got := EnforceArrivalHandover(t.Context(), "túi mới về", text, &p, "signed", "agent"); got != text {
			t.Fatal(got)
		}
	}
}
