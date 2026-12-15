package workers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestRecentArrivalRequest(t *testing.T) {
	for _, message := range []string{"@Bbi Mia và cho c xin ảnh của mấy sản phẩm túi mới về nhé", "tui moi ve co mau nao", "Hàng vừa về kho có gì?", "Mẫu FF800 mới nhập chưa?", "new arrivals", "Cho xem hình những mẫu vừa mới về"} {
		if !RecentArrivalRequest(message) {
			t.Errorf("missed %q", message)
		}
	}
	for _, message := range []string{"Hàng sắp về khi nào?", "Còn túi nào không?", "Cho gặp nhân viên hỏi túi mới về", "Mũ mới về bị lỗi", "Em mới về nhà", "Đơn hàng mới về bị thiếu", "Xem phiếu nhập kho gần đây"} {
		if RecentArrivalRequest(message) {
			t.Errorf("unexpected read for %q", message)
		}
	}
}

func TestArrivalLookupBeforeHandover(t *testing.T) {
	old := arrivalMCP
	t.Cleanup(func() { arrivalMCP = old })
	calls := 0
	failed := false
	RegisterArrivalMCP(native.MCPClient{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req struct {
			Method string
			Params struct {
				Name      string
				Arguments struct {
					Category, Mode string
					Days           int
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Method != "tools/call" || req.Params.Name != engine.ToolLookupIncomingStock || req.Params.Arguments.Category != "túi" || req.Params.Arguments.Mode != "recently_received" || req.Params.Arguments.Days != 7 || r.Header.Get("X-Permission-Token") != "signed" || r.Header.Get("X-Agent-Token") != "agent" {
			t.Fatalf("wrong MCP call %+v", req)
		}
		if failed {
			http.Error(w, "private details", 500)
			return
		}
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"recently_received\":[{\"sku\":\"BAG1\"}],\"photo_count\":1}"}]}}`)
	})})
	p := engine.GroupPermissionContext{TenantID: "tenant", AgentKey: "stock", AgentTools: []string{engine.ToolLookupIncomingStock}, Groups: []engine.GroupPermission{{Resources: []engine.ResourcePermission{{Resource: "inventory", IsEnabled: true}}}}}
	const message = "Cho c xin ảnh túi mới về 7 ngày qua"
	for _, other := range []engine.GroupPermissionContext{{}, {GroupGuest: true, Groups: p.Groups}, {AgentKey: "orders", Groups: p.Groups}} {
		if got := WithArrivalLookup(t.Context(), message, "input", &other, "signed", "agent"); got != "input" {
			t.Fatal(got)
		}
	}
	if got := WithArrivalLookup(t.Context(), "xin chào", message, &p, "signed", "agent"); got != message || calls != 0 {
		t.Fatalf("prompt example triggered lookup: %s", got)
	}
	got := WithArrivalLookup(t.Context(), message, "input", &p, "signed", "agent")
	if calls != 1 || !strings.Contains(got, "BAG1") || !strings.Contains(got, "photo_count") {
		t.Fatalf("no evidence before handover: %s", got)
	}
	failed = true
	got = WithArrivalLookup(t.Context(), message, "input", &p, "signed", "agent")
	if calls != 2 || !strings.Contains(got, "chưa lấy được") || strings.Contains(got, "private details") {
		t.Fatal(got)
	}
}
