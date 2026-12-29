package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

const arrivalArgs = `{"mode":"recently_received","category":"túi","days":7}`

type arrivalModel struct{}

func (arrivalModel) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	last := req.Messages[len(req.Messages)-1]
	if strings.Contains(last.Text, "7 ngày qua") {
		return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: engine.HumanReviewMarker}}, nil
	}
	if last.Role == ai.RoleTool {
		return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: last.Text}}, nil
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != engine.ToolLookupIncomingStock || !strings.Contains(req.System+last.Text, engine.IncomingStockGuide(nil)) {
		return ai.ToolChatResponse{}, fmt.Errorf("missing scoped arrival tool or guidance")
	}
	call := ai.ToolCall{ID: "receipt", Name: engine.ToolLookupIncomingStock, Arguments: json.RawMessage(arrivalArgs)}
	return ai.ToolChatResponse{ToolCalls: []ai.ToolCall{call}, Message: ai.ToolChatMessage{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{call}}}, nil
}

// Exercise the actual native tool loop and Langflow request headers. The model,
// remote flow and Cloudify are doubles. Both paths call the real MCP handler.
func TestRecentArrivalRuntimeParity(t *testing.T) {
	setupWarehouseFixture(t)
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		cache := redis.NewClient(&redis.Options{Addr: addr})
		if err := cache.Ping(t.Context()).Err(); err != nil {
			t.Fatal(err)
		}
		old := db.RedisClient
		db.RedisClient = cache
		t.Cleanup(func() { db.RedisClient = old; _ = cache.Close() })
	}
	if err := db.DB.Callback().Query().After("fixture:warehouse").Register("fixture:arrival-intent", func(q *gorm.DB) {
		if rows, ok := q.Statement.Dest.(*[]models.AppSetting); ok && containsFixtureVar(q.Statement.Vars, "ai_provider") {
			*rows = append(*rows, models.AppSetting{SettingKey: "ai_provider", ValuePlain: "openai"}, models.AppSetting{SettingKey: "ai_api_key", ValuePlain: "fixture-key"}, models.AppSetting{SettingKey: "ai_base_url", ValuePlain: "https://intent.test"})
		}
	}); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	mcp := native.MCPClient{Handler: ERPMCPHandler()}
	workers.RegisterArrivalMCP(mcp)
	t.Cleanup(func() { workers.RegisterArrivalMCP(native.MCPClient{}) })
	receiptCalls, reviewCalls := 0, 0
	askForPhotos := true
	http.DefaultTransport = warehouseFixtureTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch {
		case r.URL.Host == "intent.test":
			reviewCalls++
			data, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			output := fmt.Sprintf(`{"lookup":%s,"photos":%t}`, arrivalArgs, askForPhotos)
			if strings.Contains(string(data), "ket_qua_nhap_kho") {
				if !strings.Contains(string(data), "Túi A") {
					return nil, fmt.Errorf("missing evidence")
				}
				output = `{"answer":"Dạ có Túi A ạ."}`
			} else if !strings.Contains(string(data), "7 ngày qua") || !strings.Contains(string(data), "lookup_incoming_stock") {
				return nil, fmt.Errorf("missing handover classification input")
			}
			encoded, _ := json.Marshal(output)
			body = `{"output_text":` + string(encoded) + "}"
		case r.URL.Host == "flow.test":
			var payload struct {
				Input string `json:"input_value"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !strings.Contains(payload.Input, engine.IncomingStockGuide(nil)) {
				return nil, fmt.Errorf("missing Langflow guidance: %v", err)
			}
			if strings.Contains(payload.Input, "7 ngày qua") {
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
				// Simulate a model that hands over without calling any tool. A
				// fresh signed attempt must be checked before accepting its draft.
				for _, photos := range []bool{true, false} {
					askForPhotos = photos
					before, reviews := receiptCalls, reviewCalls
					p.TurnID = uuid.NewString()
					p.UnansweredLookupID = uuid.NewString()
					if p.PersonalZalo {
						if p.Simulate {
							p.TurnID = internbotERPReadPrefix + p.TurnID
						}
					} else {
						p.ArrivalAttemptID = uuid.NewString()
					}
					token, err = engine.SignPermissionToken(p, stockFixtureSigningKey)
					if err != nil {
						t.Fatal(err)
					}
					message := "Túi nào mới về trong 7 ngày qua?"
					if photos {
						message = "Cho c xin ảnh túi mới về trong 7 ngày qua"
					}
					var reply string
					if p.PersonalZalo {
						grant := personalZaloDirectGrant{flowID: "flow", flowScope: "draft", flow: engine.LangflowConfig{APIURL: "https://flow.test", APIKey: "fixture"}, permission: token, agentToken: "fixture-public-token", erpPermissions: &p, turnID: p.TurnID, skipStockPick: true}
						reply, _, err = grant.run(t.Context(), runner, models.Channel{}, personalZaloChatbotRequest{Text: message, TenantID: p.TenantID})
					} else {
						input, prompt := engine.AddERPLookupInstructions(message, "", &p, false, "")
						draft, runErr := runner.RunFlowWithCustomerUsage(t.Context(), "draft", p.ZaloUserID, input, "https://flow.test", "fixture", "flow", "", token, "fixture-public-token", prompt)
						if runErr != nil || draft.Text != engine.HumanReviewMarker {
							t.Fatalf("expected immediate model handover %q %v", draft.Text, runErr)
						}
						reply = workers.EnforceArrivalHandover(t.Context(), message, draft.Text, &p, token, "fixture-public-token")
					}
					want, wantReviews := "Dạ có Túi A ạ.", 2
					if photos {
						want, wantReviews = engine.HumanReviewMarker, 1
					}
					if err != nil || reply != want || receiptCalls != before+1 || reviewCalls != reviews+wantReviews {
						t.Fatalf("photos=%v reply=%q err=%v receipts=%d reviews=%d", photos, reply, err, receiptCalls-before, reviewCalls-reviews)
					}
					if db.RedisClient != nil {
						if !engine.HasUnansweredLookup(t.Context(), &p) || !engine.HasRecentArrivalLookup(t.Context(), &p) || workers.ArrivalAnswered(t.Context(), &p, reply) == photos {
							t.Fatal("wrong evidence after recovery")
						}
						for _, detail := range []string{"", "\nNhu cầu hàng hóa: kiểm tra ảnh", "\nViệc cần làm: Nhu cầu hàng hóa: kiểm tra ảnh"} {
							got := workers.EnforceArrivalHandover(t.Context(), message, engine.HumanReviewMarker+detail, &p, token, "fixture-public-token")
							if got != engine.HumanReviewMarker {
								t.Fatalf("missing photo must allow ordinary handover, got %q", got)
							}
						}
						if receiptCalls != before+1 || reviewCalls != reviews+wantReviews {
							t.Fatal("repeated a signed lookup")
						}
					}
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
