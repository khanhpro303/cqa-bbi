package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type sePayFixtureFlow func(context.Context, string, string, string, string, string, string, string, string, string, string) (engine.LangflowResult, error)

func (f sePayFixtureFlow) RunFlowWithCustomerUsage(ctx context.Context, sessionID, sender, input, url, apiKey, flowID, customer, permission, token, prompt string) (engine.LangflowResult, error) {
	return f(ctx, sessionID, sender, input, url, apiKey, flowID, customer, permission, token, prompt)
}

type sePayLangflowTransport func(*http.Request) (*http.Response, error)

func (f sePayLangflowTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestSePayLangflowMCPOnlyLiveStaffCanLookupAndPreparePNG(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	tenant, cfg, _ := setupSePayMySQL(t)
	key := cfg.EncryptionKey
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("JWT_SECRET", "fixture-testing-only-long-jwt-secret")
	t.Setenv("DB_PASSWORD", "test-integration-fixture")
	t.Setenv("INTERNAL_IMPORT_SECRET", "test-integration-fixture")
	ctx := t.Context()
	redisClient := redis.NewClient(&redis.Options{Addr: addr})
	previousRedis, previousTransport := db.RedisClient, http.DefaultTransport
	db.RedisClient = redisClient
	t.Cleanup(func() {
		db.RedisClient, http.DefaultTransport = previousRedis, previousTransport
		_ = redisClient.Close()
	})
	if err := redisClient.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	staffID := pkg.NewUUID()
	agent := agents.Agent{
		ID: pkg.NewUUID(), TenantID: tenant, Key: "sepay-staff", Name: "SePay staff",
		Runtime: agents.RuntimeLangflow, Audience: agents.AudienceStaff, IsActive: true, Options: agents.Options{SePayLookup: true},
	}
	var agentModel models.AIAgent
	agent.ApplyTo(&agentModel)
	agentModel.ID, agentModel.TenantID, agentModel.IsActive = agent.ID, tenant, true
	credentials, err := pkg.Encrypt([]byte(tenant+"\x00"+`{"access_token":"fixture-mcp-token"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&models.User{ID: staffID, Email: staffID + "@example.invalid"},
		&models.UserTenant{TenantID: tenant, UserID: staffID},
		&agentModel,
		&models.SePayMCPConnection{TenantID: tenant, Revision: pkg.NewUUID(), Credentials: credentials, ExpiresAt: time.Now().Add(time.Hour), Active: true},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.ZaloWhitelist{}, &models.Channel{}, &models.AIAgent{}, &models.SePayMCPConnection{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", staffID).Delete(&models.User{})
	})
	upstreamCalls := 0
	http.DefaultTransport = sePayLangflowTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		if req.URL.Host != "my.sepay.vn" || req.Header.Get("Authorization") != "Bearer fixture-mcp-token" {
			return nil, fmt.Errorf("unexpected upstream MCP request")
		}
		var rpc struct {
			Method string `json:"method"`
			ID     int    `json:"id"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
			return nil, err
		}
		status := http.StatusOK
		var result string
		switch rpc.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-06-18"}`
		case "notifications/initialized":
			status = http.StatusAccepted
		case "tools/call":
			upstreamCalls++
			if rpc.Params.Name != "get_cashflow_report" {
				return nil, fmt.Errorf("unexpected SePay tool %s", rpc.Params.Name)
			}
			result = `{"structuredContent":{"report":{"basis":"all_in","period":"day","from_date":"2026-12-01","to_date":"2026-12-02",
				"total_in":200000,"timeline":[{"period":"2026-12-01","in":150000},{"period":"2026-12-02","in":50000}]}}}`
		default:
			return nil, fmt.Errorf("unexpected MCP method %s", rpc.Method)
		}
		body := ""
		if result != "" {
			body = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, rpc.ID, result)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	flow := engine.LangflowConfig{APIURL: "https://flow.example.invalid", APIKey: "fixture",
		APIURLSource: engine.LangflowSourceTenant, APIKeySource: engine.LangflowSourceTenant}
	mcp := ERPMCPHandler()
	mcpCall := func(routeTenant, permission, token, method, params string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+routeTenant, strings.NewReader(
			fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", token)
		req.Header.Set("X-Permission-Token", permission)
		out := httptest.NewRecorder()
		mcp.ServeHTTP(out, req)
		return out.Body.String()
	}

	for _, tc := range []struct {
		channelType string
		personal    bool
	}{
		{"zalo_oa", false},
		{"personal_zalo_import", true},
	} {
		t.Run(tc.channelType, func(t *testing.T) {
			const sender = "10001"
			channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: tc.channelType, ExternalID: pkg.NewUUID(),
				IsActive: true, AutoReplyEnabled: !tc.personal, PersonalZaloAutoReplyEnabled: tc.personal, Metadata: "{}",
				CredentialsEncrypted: []byte("fixture")}
			staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloUserID: sender, UserID: staffID, Status: "active"}
			for _, row := range []any{&channel, &staff} {
				if err := db.DB.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			permission := engine.GroupPermissionContext{TenantID: tenant, AgentType: agents.TierPrivate, AgentKey: agent.Key, ChannelID: channel.ID,
				ZaloUserID: sender, VerifiedZaloOAInbox: !tc.personal, InternalWorkTurnID: "live-message", PersonalZalo: tc.personal}
			runInput := agents.RunInput{Agent: agent, Tier: agents.TierPrivate, FlowID: "fixture-flow", SessionID: "session", SenderID: sender,
				Input: "Gửi báo cáo tổng hợp SePay", SystemPrompt: "Trợ lý nhân viên."}
			if tc.personal {
				permission.PersonalZaloSessionID = runInput.SessionID
				runInput.SenderID = runInput.SessionID
			}
			for _, attempt := range []struct {
				name    string
				mutate  func(*engine.GroupPermissionContext)
				wantPNG bool
			}{
				{name: "live staff", wantPNG: true},
				{name: "group", mutate: func(p *engine.GroupPermissionContext) { p.GroupChat = true }},
				{name: "preview", mutate: func(p *engine.GroupPermissionContext) { p.DryRun = true }},
				{name: "internbot", mutate: func(p *engine.GroupPermissionContext) { p.Simulate = true }},
				{name: "customer", mutate: func(p *engine.GroupPermissionContext) { p.AgentType = agents.TierPublic }},
			} {
				t.Run(attempt.name, func(t *testing.T) {
					current := permission
					if attempt.mutate != nil {
						attempt.mutate(&current)
					}
					in := runInput
					var err error
					in.PermissionToken, err = engine.SignPermissionToken(current, key)
					if err != nil {
						t.Fatal(err)
					}
					var activePermission, activeToken string
					const render = `{"name":"sepay_render_report_png","arguments":{}}`
					const lookup = `{"name":"sepay_get_cashflow_report","arguments":{"period":"day","from_date":"2026-12-01","to_date":"2026-12-02"}}`
					mcpToken, err := engine.SignKnowledgePreviewToken(key, tenant, current.AgentType)
					if err != nil {
						t.Fatal(err)
					}
					runner := sePayFixtureFlow(func(_ context.Context, _, _, _, _, _, _, _, signed, token, prompt string) (engine.LangflowResult, error) {
						if (strings.Contains(prompt, agents.SePayReportTool)) != attempt.wantPNG {
							t.Fatalf("unexpected SePay prompt")
						}
						activePermission, activeToken = signed, token
						if token == "" {
							token = mcpToken
						}
						listed := mcpCall(tenant, signed, token, "tools/list", "{}")
						if strings.Contains(listed, agents.SePayCashflowTool) != attempt.wantPNG || strings.Contains(listed, agents.SePayReportTool) != attempt.wantPNG {
							t.Fatalf("wrong SePay discovery: %s", listed)
						}
						if !strings.Contains(mcpCall(tenant, signed, token, "tools/call", render), `"isError":true`) {
							t.Fatal("report render accepted before a same-turn read")
						}
						response := mcpCall(tenant, signed, token, "tools/call", lookup)
						if strings.Contains(response, `"isError":false`) != attempt.wantPNG {
							t.Fatalf("unexpected SePay lookup: %s", response)
						}
						if attempt.wantPNG {
							if strings.Contains(mcpCall(tenant, in.PermissionToken, token, "tools/list", "{}"), agents.SePayCashflowTool) {
								t.Fatal("an ordinary permission token exposed SePay outside this flow turn")
							}
							if !strings.Contains(mcpCall(tenant, signed, token, "tools/call", render), `"isError":false`) {
								t.Fatal("could not mark the current report for delivery")
							}
							if !strings.Contains(mcpCall(tenant, signed, token, "tools/call", `{"name":"internal_work_commit","arguments":{}}`), "sepay_read_only") {
								t.Fatal("write after SePay read was not blocked")
							}
						}
						return engine.LangflowResult{Text: "Tổng kỳ này là 200.000 đồng."}, nil
					})
					before := upstreamCalls
					out, err := agents.RunZaloSePayLangflow(ctx, runner, flow, in, key)
					if err != nil || (len(out.SePayReportPNG) > 0) != attempt.wantPNG || (upstreamCalls > before) != attempt.wantPNG {
						t.Fatalf("SePay result error %v, PNG bytes %d, MCP calls %d", err, len(out.SePayReportPNG), upstreamCalls-before)
					}
					if attempt.wantPNG {
						if _, err := png.Decode(bytes.NewReader(out.SePayReportPNG)); err != nil {
							t.Fatal(err)
						}
						if !strings.Contains(mcpCall(tenant, activePermission, activeToken, "tools/call", lookup), `"isError":true`) {
							t.Fatal("the finished Langflow turn still allows MCP lookup")
						}
					}
				})
			}
		})
	}
}
