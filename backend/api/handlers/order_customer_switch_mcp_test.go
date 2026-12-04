package handlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestPrivateOrderCustomerSwitchThroughMCP(t *testing.T) {
	address := os.Getenv("TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("TEST_REDIS_ADDR not configured")
	}
	setupWarehouseFixture(t)
	oldRedis := db.RedisClient
	redisClient := redis.NewClient(&redis.Options{Addr: address})
	db.RedisClient = redisClient
	t.Cleanup(func() { db.RedisClient = oldRedis; _ = redisClient.Close() })
	if err := redisClient.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	credentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"fixture-oa"}`), stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Callback().Query().After("gorm:query").Register("order-switch:customer", func(q *gorm.DB) {
		if row, ok := q.Statement.Dest.(*models.Channel); ok && containsFixtureVar(q.Statement.Vars, "order-switch-fixture") {
			*row = models.Channel{ID: "order-switch-fixture", TenantID: stockFixtureTenant, CredentialsEncrypted: credentials}
			return
		}
		codes, ok := q.Statement.Dest.(*[]string)
		if !ok || q.Statement.Table != "cached_customers" {
			return
		}
		for key, code := range map[string]string{"%QA001%": "QA001", "%QA002%": "QA002", "%5%": "QA005"} {
			if containsFixtureVar(q.Statement.Vars, key) {
				*codes = []string{code}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	var erpQueries int
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "openapi.zalo.me" && req.URL.Path == "/v3.0/oa/message/cs" {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"error":0}`))}, nil
		}
		if req.URL.Host != "warehouse-mcp.test" {
			return nil, fmt.Errorf("blocked unexpected host: %s", req.URL.Host)
		}
		body := `{"result":{"uid":1,"session_id":"fixture"}}`
		switch req.URL.Path {
		case "/web/session/authenticate":
		case "/rest_api/private/saorders/search":
			erpQueries++
			body = `{"data":[{"SO_DON_HANG":"DHWS990001","MA_KHACH_HANG":[1,"QA001 - A"],"TRANG_THAI":"5"},{"SO_DON_HANG":"DHWS990002","MA_KHACH_HANG":[2,"QA002 - B"],"TRANG_THAI":"4"},{"SO_DON_HANG":"DHWS990005","MA_KHACH_HANG":[5,"QA005 - Date token"],"TRANG_THAI":"5"}]}`
		default:
			return nil, fmt.Errorf("blocked unexpected path: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, personal := range []bool{false, true} {
		for _, agent := range []bool{false, true} {
			t.Run(fmt.Sprintf("personal=%v/agent=%v", personal, agent), func(t *testing.T) {
				permission := engine.GroupPermissionContext{
					TenantID: stockFixtureTenant, AgentType: "private", PersonalZalo: personal,
					ChannelID: "order-switch-fixture", ZaloUserID: uuid.NewString(),
					TurnID: uuid.NewString(), PersonalZaloSessionID: uuid.NewString(),
					Groups: []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "all"}}}},
				}
				if agent {
					permission.AgentKey, permission.AgentTools = "orders", []string{"lookup_order"}
				}
				signed, err := engine.SignPermissionToken(permission, stockFixtureSigningKey)
				if err != nil {
					t.Fatal(err)
				}
				call := func(term string) string {
					t.Helper()
					body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_order","arguments":{"search":%q}}}`, term)
					request := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
					request.Header.Set("Content-Type", "application/json")
					request.Header.Set("X-Permission-Token", signed)
					request.Header.Set("X-Agent-Token", "fixture-agent-token")
					recorder := httptest.NewRecorder()
					router.ServeHTTP(recorder, request)
					if recorder.Code != http.StatusOK {
						t.Fatalf("MCP %d: %s", recorder.Code, recorder.Body)
					}
					return recorder.Body.String()
				}
				expectPicker := func(term string) {
					t.Helper()
					before := erpQueries
					if body := call(term); erpQueries != before || !strings.Contains(body, "is_orders_prompt") {
						t.Fatalf("expected picker without reading ledger: %s", body)
					}
				}
				expectPicker("QA001")
				got := call("QA002 5 ngày gần đây")
				if !strings.Contains(got, "DHWS990002") || strings.Contains(got, "DHWS990001") || strings.Contains(got, "DHWS990005") {
					t.Fatalf("changing from A to B returned the wrong customer: %s", got)
				}
				expectPicker("5 ngày gần đây")
				expectPicker("đơn hàng 5 ngày gần đây")
				expectPicker("QA001")
				expectPicker("QA002")
				got = call("đơn hàng 3 ngay")
				if !strings.Contains(got, "DHWS990002") || strings.Contains(got, "DHWS990001") {
					t.Fatalf("B selection did not persist: %s", got)
				}
				expectPicker("tất cả")
				got = call("7 ngày")
				if !strings.Contains(got, "DHWS990001") || !strings.Contains(got, "DHWS990002") {
					t.Fatalf("explicit all-customer selection was lost: %s", got)
				}
			})
		}
	}
}
