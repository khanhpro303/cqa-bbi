package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestZaloHandoverOrderSearch(t *testing.T) {
	aliases := []string{"LS22 - LS2 Store Trần Khát Chân", "S062 - G Sports"}
	for _, tc := range []struct {
		name, message, want string
		target              zaloHandoverOrderTarget
	}{
		{"exact order", "Đơn ĐH123 nhờ đổi lịch nhận hàng.", "ĐH123", zaloHandoverOrderTarget{ExistingOrder: true}},
		{"unique exact order repeated", "ĐH123 trùng mã đh123, dời lịch cho em", "ĐH123", zaloHandoverOrderTarget{ExistingOrder: true}},
		{"multiple order references", "ĐH123 và ĐH124 cần chỉnh", "", zaloHandoverOrderTarget{ExistingOrder: true, OrderCode: "ĐH123"}},
		{"unrelated request", "Đặt thêm cho em mẫu AA500", "", zaloHandoverOrderTarget{}},
		{"new order already sent with branch", "Em mới đẩy đơn mới về TKC. Quà của FF900 là mũ OF606, nhờ kho gửi riêng.", "đơn hàng", zaloHandoverOrderTarget{
			ExistingOrder: true, Today: true, Evidence: "mới đẩy đơn", CustomerCode: "LS22", CustomerEvidence: "TKC", Product: "FF900",
		}},
		{"recent period", "Em cần tách hóa đơn của đơn 3 ngày gần đây", "đơn hàng 3 ngày gần đây", zaloHandoverOrderTarget{
			ExistingOrder: true, RecentDays: 3, Evidence: "3 ngày gần đây",
		}},
		{"explicit yesterday", "Em ơi đơn hôm qua của tkc e soạn gửi trước cho c nhé", "đơn hàng", zaloHandoverOrderTarget{
			ExistingOrder: true, FromDate: "2026-12-08", ToDate: "2026-12-08", DateEvidence: "hôm qua",
			CustomerCode: "LS22", CustomerEvidence: "tkc",
		}},
		{"explicit date missing evidence", "Em ơi đơn hôm qua của tkc e soạn gửi trước cho c nhé", "", zaloHandoverOrderTarget{
			ExistingOrder: true, FromDate: "2026-12-08", ToDate: "2026-12-08", DateEvidence: "ngày trước",
			CustomerCode: "LS22", CustomerEvidence: "tkc",
		}},
		{"explicit invalid range", "Em ơi đơn hôm qua của tkc e soạn gửi trước cho c nhé", "", zaloHandoverOrderTarget{
			ExistingOrder: true, FromDate: "2026-12-09", ToDate: "2026-12-08", DateEvidence: "hôm qua",
			CustomerCode: "LS22", CustomerEvidence: "tkc",
		}},
		{"unverified branch", "Đơn vừa tạo về S063", "", zaloHandoverOrderTarget{
			ExistingOrder: true, Today: true, Evidence: "vừa tạo", CustomerCode: "S063", CustomerEvidence: "S063",
		}},
		{"fabricated branch evidence", "Đơn vừa tạo", "", zaloHandoverOrderTarget{
			ExistingOrder: true, Today: true, Evidence: "vừa tạo", CustomerCode: "LS22", CustomerEvidence: "TKC",
		}},
		{"unauthorized account alongside order code", "Đơn ĐH123 của chi nhánh khác", "", zaloHandoverOrderTarget{ExistingOrder: true, OrderCode: "ĐH123", CustomerUnresolved: true}},
		{"sku is not an order code", "Nhờ tách riêng phụ kiện AA-DH123", "", zaloHandoverOrderTarget{ExistingOrder: true, OrderCode: "DH123"}},
		{"code not in customer message", "Nhờ tách món khỏi đơn tháng trước", "", zaloHandoverOrderTarget{ExistingOrder: true, OrderCode: "ĐH123"}},
		{"unsupported evidence for date", "Nhờ dời giao đơn cũ một hôm", "", zaloHandoverOrderTarget{ExistingOrder: true, Today: true, Evidence: "mới tạo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := zaloHandoverOrderSearch(tc.target, tc.message, aliases); got != tc.want {
				t.Fatalf("search = %q, want %q", got, tc.want)
			}
		})
	}
	query := zaloHandoverOrderQuery(zaloHandoverOrderTarget{
		ExistingOrder: true, FromDate: "2026-12-08", ToDate: "2026-12-08", DateEvidence: "hôm qua",
		CustomerCode: "LS22", CustomerEvidence: "tkc",
	}, "Em ơi đơn hôm qua của tkc e soạn gửi trước cho c nhé", aliases)
	if query["search"] != "đơn hàng" || query["from_date"] != "2026-12-08" ||
		query["to_date"] != "2026-12-08" || query["customer_code"] != "LS22" {
		t.Fatalf("unexpected structured S062 lookup: %#v", query)
	}
}

func TestZaloHandoverOrderSummary(t *testing.T) {
	rows := []zaloHandoverOrderRow{
		{Code: "ĐH101", Customer: "S062", Lines: []map[string]any{{"TEN_HANG": "Mũ FF900 đen"}}},
		{Code: "ĐH102", Customer: "LS22", Lines: []map[string]any{{"TEN_HANG": "Mũ FF900 xanh"}}},
		{Code: "ĐH103", Customer: "LS22", Lines: []map[string]any{{"TEN_HANG": "Mũ FF9000 đen"}}},
	}
	target := zaloHandoverOrderTarget{CustomerCode: "LS22", Product: "FF900"}
	result := zaloHandoverOrderResult{Status: "success", Source: "cloudify_live", Scope: "own", Resource: "orders", Count: len(rows), Orders: rows}
	render := func(result zaloHandoverOrderResult, target zaloHandoverOrderTarget, search string) string {
		body, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		return summarizeZaloHandoverOrder(http.StatusOK, body, target, search)
	}
	if got := render(result, target, "đơn hàng"); got != "Tra ERP: tìm thấy một đơn phù hợp ĐH102." {
		t.Fatalf("scoped matched evidence = %q", got)
	}
	if got := render(result, zaloHandoverOrderTarget{}, "ĐH103"); got != "Tra ERP: đã xác định đơn ĐH103." {
		t.Fatalf("exact match = %q", got)
	}
	if got := render(result, zaloHandoverOrderTarget{}, "đơn hàng"); got != zaloHandoverOrderAmbiguous {
		t.Fatalf("multiple orders = %q", got)
	}
	noMatch := target
	noMatch.Product = "OF606"
	if got := render(result, noMatch, "đơn hàng"); got != zaloHandoverOrderNoMatch {
		t.Fatalf("no product match = %q", got)
	}
	result.Count++
	if got := render(result, target, "đơn hàng"); got != zaloHandoverOrderAmbiguous {
		t.Fatalf("truncated candidate set = %q", got)
	}
	result.Source = "mock"
	if got := render(result, target, "đơn hàng"); got != zaloHandoverOrderLookupFailed {
		t.Fatalf("mock data accepted: %q", got)
	}
	if got := summarizeZaloHandoverOrder(http.StatusForbidden, []byte(`{"message":"sensitive ERP error"}`), target, "đơn hàng"); got != zaloHandoverOrderLookupFailed || strings.Contains(got, "sensitive") {
		t.Fatalf("unexpected ERP error evidence: %q", got)
	}
}

func TestZaloHandoverOrderERPReadsAreScopedAndInternal(t *testing.T) {
	_, unexpectedBackendCalls := setupWarehouseFixture(t)
	redisClient := redis.NewClient(&redis.Options{Addr: "fixture"})
	redisClient.AddHook(&catalogReplayRedis{values: make(map[string]string)})
	oldRedis := db.RedisClient
	db.RedisClient = redisClient
	t.Cleanup(func() {
		db.RedisClient = oldRedis
		_ = redisClient.Close()
	})

	var erpReads int
	var slowERP, erpCanceled bool
	explicitWindow := false
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/web/session/authenticate":
			body = `{"result":{"uid":1,"session_id":"fixture"}}`
		case "/rest_api/private/saorders/search":
			erpReads++
			if slowERP {
				select {
				case <-req.Context().Done():
					erpCanceled = true
					return nil, req.Context().Err()
				case <-time.After(time.Second):
					return nil, fmt.Errorf("ERP request did not inherit lookup cancellation")
				}
			}
			var query map[string]string
			if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
				return nil, err
			}
			wantFrom, wantTo := orderCreationRange(time.Now(), 0)
			if explicitWindow {
				wantFrom, wantTo = "08/12/2026", "08/12/2026"
			}
			if query["TU_NGAY"] != wantFrom || query["DEN_NGAY"] != wantTo {
				return nil, fmt.Errorf("unexpected ERP date window: %v", query)
			}
			if explicitWindow {
				body = `{"data":[{"SO_DON_HANG":"DHWS900062","MA_KHACH_HANG":[622,"LS22 - LS2 Store Trần Khát Chân"],"THOI_GIAN_TAO":"2026-12-08 13:08:44"},
					{"SO_DON_HANG":"DHWS900063","MA_KHACH_HANG":[623,"S062 - G Sports"],"THOI_GIAN_TAO":"2026-12-08 14:00:00"},
					{"SO_DON_HANG":"DHWS900064","MA_KHACH_HANG":[624,"TEST999 - Other"],"THOI_GIAN_TAO":"2026-12-08 15:00:00"}]}`
			} else {
				body = `{"data":[{"SO_DON_HANG":"DHWS900001","MA_KHACH_HANG":[123,"TEST001 - Own"],"GHI_CHU":"private note"},
					{"SO_DON_HANG":"DHWS900003","MA_KHACH_HANG":[456,"TEST999 - Other"],"TRANG_THAI":"5"}]}`
			}
		default:
			return nil, fmt.Errorf("unexpected upstream path %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	permissions := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: "public", ChannelID: "channel", ZaloUserID: "customer",
		CustomerCode: "TEST001", AgentKey: "sales", AgentTools: []string{"lookup_order"},
		Groups: []engine.GroupPermission{{GroupID: "grp-1", Resources: []engine.ResourcePermission{
			{Resource: "orders", IsEnabled: true, ScopeType: "own"},
		}}},
	}
	sign := func(permissions engine.GroupPermissionContext) string {
		t.Helper()
		token, err := engine.SignPermissionToken(permissions, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	classify := func(_ context.Context, _, _ string, _ []string) (zaloHandoverOrderTarget, bool) {
		return zaloHandoverOrderTarget{ExistingOrder: true, Today: true, Evidence: "vừa tạo"}, true
	}
	message := "Đơn vừa tạo cần gửi riêng một món."
	withoutTool := permissions
	withoutTool.AgentTools = []string{"search_knowledge"}
	if got := lookupZaloHandoverOrder(t.Context(), stockFixtureTenant, "fixture-public-token", sign(withoutTool), message, classify); got != "" {
		t.Fatalf("agent without lookup permission got %q", got)
	}
	if erpReads != 0 {
		t.Fatalf("unauthorized handover attempted %d ERP reads", erpReads)
	}
	if got := lookupZaloHandoverOrder(t.Context(), stockFixtureTenant, "fixture-public-token", sign(permissions), message, classify); got != "Tra ERP: tìm thấy một đơn phù hợp DHWS900001." {
		t.Fatalf("unexpected scoped evidence: %q", got)
	}
	if engine.TakeAwaitingFollowup(t.Context(), engine.BuildSessionKey(permissions.ChannelID, permissions.ZaloUserID, permissions.ZaloGroupID)) {
		t.Fatal("an internal ERP read silently put the customer chat into an order follow-up")
	}
	if erpReads != 1 || unexpectedBackendCalls.Load() != 0 {
		t.Fatalf("unexpected upstream counts: %d ERP reads, %d other", erpReads, unexpectedBackendCalls.Load())
	}

	explicitWindow = true
	s062 := permissions
	s062.CustomerCode = "S062 - G Sports kí gửi"
	s062.CustomerCodes = []string{
		"S062 - G Sports kí gửi",
		"LS22 - LS2 Store Trần Khát Chân",
	}
	caseMessage := "Em ơi đơn hôm qua của tkc e soạn gửi trước cho c nhé"
	caseSentAt := time.Date(2026, 12, 9, 8, 1, 40, 0, time.FixedZone("ICT", 7*60*60))
	caseClassifier := func(_ context.Context, _ string, gotText string, aliases []string) (zaloHandoverOrderTarget, bool) {
		if gotText != caseMessage || !slices.Contains(aliases, "LS22 - LS2 Store Trần Khát Chân") {
			t.Fatalf("classifier lost S062 context: text=%q aliases=%v", gotText, aliases)
		}
		return zaloHandoverOrderTarget{
			ExistingOrder:    true,
			FromDate:         "2026-12-08",
			ToDate:           "2026-12-08",
			DateEvidence:     "hôm qua",
			CustomerCode:     "LS22",
			CustomerEvidence: "tkc",
		}, true
	}
	outcome := handleZaloHandoverOrderAction(t.Context(), stockFixtureTenant, "fixture-public-token",
		sign(s062), caseMessage, caseSentAt, caseClassifier)
	if outcome.Handled || outcome.Reply != "" || outcome.StaffEvidence != "Tra ERP: tìm thấy một đơn phù hợp DHWS900062." {
		t.Fatalf("S062 yesterday handoff lookup = %+v", outcome)
	}
	if erpReads != 2 || unexpectedBackendCalls.Load() != 0 {
		t.Fatalf("S062 lookup made unexpected upstream calls: orders=%d other=%d", erpReads, unexpectedBackendCalls.Load())
	}
	if engine.TakeAwaitingFollowup(t.Context(), engine.BuildSessionKey(s062.ChannelID, s062.ZaloUserID, s062.ZaloGroupID)) {
		t.Fatal("S062 internal lookup sent or queued a customer follow-up")
	}

	explicitWindow = false
	slowERP = true
	lookupCtx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if got := lookupZaloHandoverOrder(lookupCtx, stockFixtureTenant, "fixture-public-token", sign(permissions), message, classify); got != zaloHandoverOrderLookupFailed || !erpCanceled {
		t.Fatalf("slow ERP fallback = %q, cancellation reached ERP = %t", got, erpCanceled)
	}
}
