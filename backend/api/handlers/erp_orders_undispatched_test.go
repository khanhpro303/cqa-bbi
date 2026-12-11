package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

func TestERPMCPUndispatchedOrders(t *testing.T) {
	setupWarehouseFixture(t)

	const fixtureRows = `[
		{"id":9,"SO_DON_HANG":"DHWS900009","KHACH_HANG_ID":[1,"S062 - Shop"],"TRANG_THAI":false,"TRANG_THAI_DUYET":"1","THOI_GIAN_TAO":"2026-09-11"},
		{"id":8,"SO_DON_HANG":"DHWS900008","KHACH_HANG_ID":[1,"S062 - Shop"],"TRANG_THAI":false,"TRANG_THAI_DUYET":false},
		{"id":7,"SO_DON_HANG":"DHWS900007","KHACH_HANG_ID":[1,"S062 - Shop"],"TRANG_THAI":"5","TRANG_THAI_DUYET":"1"},
		{"id":6,"SO_DON_HANG":"DHWS900006","KHACH_HANG_ID":[1,"S062 - Shop"],"TRANG_THAI":"2","TRANG_THAI_DUYET":"1"},
		{"id":5,"SO_DON_HANG":"DHWS900005","KHACH_HANG_ID":[1,"S062 - Shop"],"TRANG_THAI":"3","TRANG_THAI_DUYET":"1"},
		{"id":4,"SO_DON_HANG":"DHWS900004","KHACH_HANG_ID":[3,"S999 - Other"],"TRANG_THAI":"4"},
		{"id":3,"SO_DON_HANG":"DHWS900003","KHACH_HANG_ID":[1,"S062 - Shop"],"TRANG_THAI":"1","TRANG_THAI_DUYET":"2","THOI_GIAN_TAO":"2026-09-14"},
		{"id":2,"SO_DON_HANG":"DHWS900002","KHACH_HANG_ID":[2,"LS22 - Store"],"TRANG_THAI":"4","TRANG_THAI_DUYET":"2","THOI_GIAN_TAO":"2026-09-13","NGAY_GIAO_HANG":"2026-12-12"},
		{"id":1,"SO_DON_HANG":"DHWS900001","KHACH_HANG_ID":[1,"S062 - Shop"],"TRANG_THAI":"0","TRANG_THAI_DUYET":"1","THOI_GIAN_TAO":"2026-09-12"}
	]`
	const pending = `"status_filter":"not_dispatched"`
	for _, tc := range []struct {
		name, args, wantError  string
		personal, draft, guest bool
		cloudifyResult         string
		wantCodes, wantOrders  []string
	}{
		{name: "OA", args: pending, cloudifyResult: fixtureRows, wantCodes: []string{"S062", "LS22"}, wantOrders: []string{"DHWS900003", "DHWS900002", "DHWS900001", "DHWS900009"}},
		{name: "personal Zalo", args: pending, personal: true, cloudifyResult: fixtureRows, wantCodes: []string{"S062", "LS22"}, wantOrders: []string{"DHWS900003", "DHWS900002", "DHWS900001", "DHWS900009"}},
		{name: "Internbot draft", args: pending, personal: true, draft: true, cloudifyResult: fixtureRows, wantCodes: []string{"S062", "LS22"}, wantOrders: []string{"DHWS900003", "DHWS900002", "DHWS900001", "DHWS900009"}},
		{name: "explicit account and creation dates", args: pending + `,"customer_code":"ls22","from_date":"2026-09-13","to_date":"2026-09-13"`, personal: true, cloudifyResult: fixtureRows, wantCodes: []string{"LS22"}, wantOrders: []string{"DHWS900002"}},
		{name: "empty result", args: pending, cloudifyResult: "[]", wantCodes: []string{"S062", "LS22"}},
		{name: "unavailable result", args: pending, cloudifyResult: "null", wantCodes: []string{"S062", "LS22"}, wantError: "erp_data_unavailable"},
		{name: "foreign account", args: pending + `,"customer_code":"S999"`, wantError: "forbidden_scope"},
		{name: "unverified group sender", args: pending, guest: true, wantError: "forbidden_scope"},
		{name: "invalid filter", args: `"status_filter":"typo"`, wantError: "invalid_order_status_filter"},
		{name: "conflicting order code", args: pending + `,"search":"DHWS123456"`, wantError: "invalid_order_status_filter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			permissions := engine.GroupPermissionContext{
				TenantID: stockFixtureTenant, AgentType: "public", ZaloUserID: "undispatched-test",
				CustomerCode: "S062", CustomerCodes: []string{"S062 - Shop", "LS22 - Store"},
				AgentKey: "sales", AgentTools: []string{"lookup_order"}, PersonalZalo: tc.personal, GroupGuest: tc.guest,
				Groups: []engine.GroupPermission{{GroupID: "group", Resources: []engine.ResourcePermission{
					{Resource: "orders", IsEnabled: true, ScopeType: "own"},
				}}},
			}
			if tc.draft {
				permissions.TurnID = internbotERPReadPrefix + "test"
			}
			token, err := engine.SignPermissionToken(permissions, stockFixtureSigningKey)
			if err != nil {
				t.Fatal(err)
			}

			calls := 0
			http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
				var body string
				switch req.URL.Path {
				case "/web/session/authenticate":
					body = `{"result":{"uid":1,"session_id":"fixture"}}`
				case "/web/dataset/call_kw/account.ex.don.dat.hang/search_read":
					calls++
					var rpc struct {
						Params struct {
							Args [][]json.RawMessage
						}
					}
					if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
						return nil, err
					}
					wantCodes, _ := json.Marshal(slices.Sorted(slices.Values(tc.wantCodes)))
					wantDomain := `[["KHACH_HANG_ID.MA","in",` + string(wantCodes) + `],"|",["TRANG_THAI","in",["0","1","4"]],["TRANG_THAI_DUYET","=","1"]]`
					gotDomain, _ := json.Marshal(rpc.Params.Args)
					if string(gotDomain) != "["+wantDomain+"]" {
						t.Errorf("expected scoped, date-unbounded status lookup %s, got %s", wantDomain, gotDomain)
					}
					body = `{"result":` + tc.cloudifyResult + `}`
				default:
					return nil, fmt.Errorf("unexpected upstream order request: %s %s", req.Method, req.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})

			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_order","arguments":{` + tc.args + `}}}`
			req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Agent-Token", "fixture-public-token")
			req.Header.Set("X-Permission-Token", token)
			rec := httptest.NewRecorder()
			ERPMCPHandler().ServeHTTP(rec, req)

			var response struct {
				Result struct {
					IsError bool
					Content []struct{ Text string }
				}
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK || len(response.Result.Content) != 1 {
				t.Fatalf("unexpected MCP response: HTTP %d %s (%v)", rec.Code, rec.Body, err)
			}
			var result struct {
				Error            string
				Count            int
				StatusFilter     string `json:"status_filter"`
				FollowupQuestion string `json:"followup_question"`
				Orders           []struct {
					ID          string `json:"order_id"`
					Status      string `json:"status_name"`
					Approval    string `json:"approval_status_name"`
					Appointment string `json:"scheduled_delivery_date"`
				}
			}
			if err := json.Unmarshal([]byte(response.Result.Content[0].Text), &result); err != nil {
				t.Fatal(err)
			}
			if wantCalls := len(tc.wantCodes) > 0; (calls == 1) != wantCalls || calls > 1 {
				t.Fatalf("unexpected number of Cloudify order reads: %d", calls)
			}
			if tc.wantError != "" {
				if !response.Result.IsError || result.Error != tc.wantError {
					t.Fatalf("wanted %s, got %s", tc.wantError, rec.Body)
				}
				return
			}
			var gotOrders []string
			for _, row := range result.Orders {
				gotOrders = append(gotOrders, row.ID)
				if row.ID == "DHWS900001" && (row.Approval != "Chưa duyệt" || row.Status != "Chưa thực hiện") {
					t.Errorf("missing confirmed pending approval: %+v", row)
				}
				if row.ID == "DHWS900009" && row.Approval != "Chưa duyệt" {
					t.Errorf("missing confirmed pending approval with unknown fulfillment status: %+v", row)
				}
				if row.ID == "DHWS900002" && (row.Status != "Chờ giao" || row.Appointment != "12/12/2026") {
					t.Errorf("missing waiting delivery status or appointment: %+v", row)
				}
			}
			if response.Result.IsError || !slices.Equal(gotOrders, tc.wantOrders) || result.Count != len(tc.wantOrders) ||
				result.StatusFilter != orderStatusFilterNotDispatched || result.FollowupQuestion != "" || result.Orders == nil {
				t.Fatalf("unexpected undispatched orders: %s", rec.Body)
			}
		})
	}
}

func TestSearchUndispatchedOrdersContinuesPastFullPage(t *testing.T) {
	client, _ := setupWarehouseFixture(t)
	row := func(id int) map[string]any {
		return map[string]any{
			"id": id, "SO_DON_HANG": fmt.Sprintf("DHWS%06d", id),
			"KHACH_HANG_ID": []any{1, "S062 - Shop"}, "TRANG_THAI": "4",
		}
	}
	firstPage := make([]map[string]any, 0, 200)
	for id := 201; id >= 2; id-- {
		firstPage = append(firstPage, row(id))
	}
	pages := 0
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		var result any
		switch req.URL.Path {
		case "/web/session/authenticate":
			result = map[string]any{"uid": 1, "session_id": "fixture"}
		case "/web/dataset/call_kw/account.ex.don.dat.hang/search_read":
			pages++
			var rpc struct {
				Params struct {
					Args   [][]json.RawMessage
					Kwargs map[string]any
				}
			}
			if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
				return nil, err
			}
			if rpc.Params.Kwargs["limit"] != float64(200) || rpc.Params.Kwargs["order"] != "id desc" {
				return nil, fmt.Errorf("unexpected pagination arguments: %v", rpc.Params.Kwargs)
			}
			switch pages {
			case 1:
				result = firstPage
			case 2:
				domain := rpc.Params.Args[0]
				var cursor []any
				if len(domain) == 0 || json.Unmarshal(domain[len(domain)-1], &cursor) != nil ||
					!slices.Equal(cursor, []any{"id", "<", float64(2)}) {
					return nil, fmt.Errorf("expected the second page to continue before ID 2, got %v", cursor)
				}
				result = []map[string]any{row(1)}
			default:
				return nil, fmt.Errorf("unexpected extra page")
			}
		default:
			return nil, fmt.Errorf("unexpected upstream request: %s", req.URL.Path)
		}
		body, err := json.Marshal(map[string]any{"result": result})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})
	got, err := searchUndispatchedOrders(t.Context(), client, []string{"S062"}, orderLookupRange{})
	if err != nil || pages != 2 || len(got) != 201 || got[200]["order_id"] != "DHWS000001" {
		t.Fatalf("expected all 201 orders from two pages, got %d orders / %d pages (%v)", len(got), pages, err)
	}
}
