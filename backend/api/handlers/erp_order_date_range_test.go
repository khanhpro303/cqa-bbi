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

func TestERPMCPOrderDateRange(t *testing.T) {
	setupWarehouseFixture(t)
	permissions := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: "public", ZaloUserID: "gsports",
		CustomerCode: "S062", CustomerCodes: []string{"S062 - G Sports", "LS22 - LS2 Store Trần Khát Chân"},
		AgentKey: "tro-ly-khach-hang", AgentTools: []string{"lookup_order"}, PersonalZalo: true,
		Groups: []engine.GroupPermission{{GroupID: "group", Resources: []engine.ResourcePermission{
			{Resource: "orders", IsEnabled: true, ScopeType: "own"},
		}}},
	}
	token, err := engine.SignPermissionToken(permissions, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, arguments string
		from, to        string
		wantError       string
		wantOrders      []string
	}{
		{"single day and named shop", `{"from_date":"2026-12-08","to_date":"2026-12-08","customer_code":"LS22"}`,
			"08/12/2026", "08/12/2026", "", []string{"DHWS900008"}},
		{"inclusive range", `{"from_date":"2026-12-07","to_date":"2026-12-08","customer_code":"LS22"}`,
			"07/12/2026", "08/12/2026", "", []string{"DHWS900008", "DHWS900007"}},
		{"all verified shops", `{"from_date":"2026-12-08","to_date":"2026-12-08"}`,
			"08/12/2026", "08/12/2026", "", []string{"DHWS900008", "DHWS900018"}},
		{"foreign code", `{"from_date":"2026-12-08","to_date":"2026-12-08","customer_code":"S999"}`,
			"", "", "forbidden_scope", nil},
		{"half range", `{"from_date":"2026-12-08"}`, "", "", "invalid_order_date_range", nil},
		{"invalid day", `{"from_date":"2026-02-30","to_date":"2026-03-01"}`, "", "", "invalid_order_date_range", nil},
		{"reversed range", `{"from_date":"2026-12-09","to_date":"2026-12-08"}`, "", "", "invalid_order_date_range", nil},
		{"over 31 days", `{"from_date":"2026-11-01","to_date":"2026-12-02"}`, "", "", "invalid_order_date_range", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstreamCalls := 0
			appointmentCalls := 0
			http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
				var body string
				switch req.URL.Path {
				case "/web/session/authenticate":
					body = `{"result":{"uid":1,"session_id":"fixture"}}`
				case "/rest_api/private/saorders/search":
					upstreamCalls++
					var query map[string]string
					if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
						return nil, err
					}
					if req.Method != http.MethodPost || len(query) != 2 || query["TU_NGAY"] != tc.from || query["DEN_NGAY"] != tc.to {
						t.Errorf("unexpected ERP order read: %s %v", req.Method, query)
					}
					body = `{"data":[
						{"SO_DON_HANG":"DHWS900007","MA_KHACH_HANG":"LS22","THOI_GIAN_TAO":"2026-12-06T18:23:00Z"},
						{"SO_DON_HANG":"DHWS900008","MA_KHACH_HANG":"LS22","THOI_GIAN_TAO":"2026-12-08 08:23:00","NGAY_LAP":"09/12/2026"},
						{"SO_DON_HANG":"DHWS900009","MA_KHACH_HANG":"LS22","THOI_GIAN_TAO":"2026-12-09 08:23:00"},
						{"SO_DON_HANG":"DHWS900018","MA_KHACH_HANG":"S062","THOI_GIAN_TAO":"2026-12-08 07:12:00"},
						{"SO_DON_HANG":"DHWS900019","MA_KHACH_HANG":"S999","THOI_GIAN_TAO":"2026-12-08 08:23:00"}
					]}`
				case "/web/dataset/call_kw/account.ex.don.dat.hang/search_read":
					appointmentCalls++
					body = `{"result":[{"SO_DON_HANG":"DHWS900008","KHACH_HANG_ID":[622,"LS22 - LS2 Store Trần Khát Chân"],"NGAY_GIAO_HANG":"2026-12-09"}]}`
				default:
					return nil, fmt.Errorf("unexpected upstream request: %s %s", req.Method, req.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})

			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_order","arguments":%s}}`, tc.arguments)
			req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Agent-Token", "fixture-public-token")
			req.Header.Set("X-Permission-Token", token)
			rec := httptest.NewRecorder()
			ERPMCPHandler().ServeHTTP(rec, req)

			var response struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct{ Text string }
				}
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK || len(response.Result.Content) != 1 {
				t.Fatalf("unexpected MCP response: HTTP %d %s (%v)", rec.Code, rec.Body, err)
			}
			var result struct {
				Error            string
				From, To         string
				Count            int
				FollowupQuestion string `json:"followup_question"`
				Orders           []struct {
					ID                    string `json:"order_id"`
					ScheduledDeliveryDate string `json:"scheduled_delivery_date"`
				}
			}
			if err := json.Unmarshal([]byte(response.Result.Content[0].Text), &result); err != nil {
				t.Fatal(err)
			}
			if tc.wantError != "" {
				if !response.Result.IsError || result.Error != tc.wantError || upstreamCalls != 0 || appointmentCalls != 0 {
					t.Fatalf("wanted %s before any ERP lookup, got %s after %d calls", tc.wantError, rec.Body, upstreamCalls)
				}
				return
			}
			if tc.from == tc.to {
				if appointmentCalls != 1 || len(result.Orders) == 0 || result.Orders[0].ScheduledDeliveryDate != "09/12/2026" {
					t.Fatalf("single-day lookup lost the delivery appointment: %s", rec.Body)
				}
			} else if appointmentCalls != 0 {
				t.Fatalf("multi-day lookup made %d appointment calls", appointmentCalls)
			}
			var gotIDs []string
			for _, row := range result.Orders {
				gotIDs = append(gotIDs, row.ID)
			}
			if response.Result.IsError || upstreamCalls != 1 || result.From != tc.from || result.To != tc.to ||
				result.Count != len(tc.wantOrders) || !slices.Equal(gotIDs, tc.wantOrders) || result.FollowupQuestion != "" {
				t.Fatalf("wanted orders %v in %s–%s, got %s after %d calls", tc.wantOrders, tc.from, tc.to, rec.Body, upstreamCalls)
			}
		})
	}
}
