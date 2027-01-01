package workers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// With agents on, a group turn on the OA is answered by the team's customer
// agent: its flow, the team voice plus its prompt, and a token that names it
// and its tools. A team without a customer agent leaves the chat to people.
func TestZaloWebhookAnswersWithAgent(t *testing.T) {
	const (
		key      = "0123456789abcdef0123456789abcdef"
		question = "Bull ơi, giày LS2 Zoe Man size 44 còn hàng không?"
		answer   = "Dạ mẫu này còn hàng ạ."
	)
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "fixture@tcp(127.0.0.1:3306)/fixture",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB, previousRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = database, nil
	t.Cleanup(func() {
		db.DB, db.RedisClient = previousDB, previousRedis
		_ = pool.Close()
	})

	creds, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"oa"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	group := models.CRMGroup{ID: "crm", TenantID: "tenant", ChannelID: "channel", ZaloGroupID: "group", CustomerCode: "S084"}
	channel := models.Channel{ID: group.ChannelID, TenantID: group.TenantID, ChannelType: "zalo_oa", IsActive: true,
		AutoReplyEnabled: true, CredentialsEncrypted: creds,
		Metadata: `{"session_keyword":"Chào Bull","group_staff_call_only":true,"group_bot_names":"Bull"}`}
	team := models.AITeam{ID: "team", TenantID: group.TenantID, Name: "Mặc định", PersonaPrompt: "Xưng em, gọi anh/chị.",
		DefaultAgentID: "agent-kho", IsDefault: true, IsActive: true}
	var stock, staff models.AIAgent
	agents.Agent{Key: "kho", Name: "Bot kho", Audience: agents.AudienceCustomer, LangflowFlowID: "agent-flow",
		SystemPrompt: "Bạn là bot kho.", Tools: []string{"inventory_by_sku", "search_products"}, IsActive: true}.ApplyTo(&stock)
	stock.ID, stock.TenantID = "agent-kho", group.TenantID
	agents.Agent{Key: "noi-bo", Name: "Nội bộ", Audience: agents.AudienceStaff, SystemPrompt: "Nội bộ.",
		Tools: []string{"lookup_debt"}, IsActive: true}.ApplyTo(&staff)
	staff.ID, staff.TenantID = "agent-noi-bo", group.TenantID
	members := []models.AIAgent{stock, staff}
	agentsEnabled := true
	var staffReadErr error

	err = database.Callback().Query().After("gorm:query").Register("test:agents", func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *[]models.Channel:
			*row = []models.Channel{channel}
		case *models.Channel:
			*row = channel
		case *models.CRMGroup:
			*row = group
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{group}
		case *models.ZaloWhitelist:
			*row = models.ZaloWhitelist{ID: "whitelist", Name: "Fixture Staff"}
		case *[]models.ZaloWhitelist:
			if staffReadErr != nil {
				_ = tx.AddError(staffReadErr)
				return
			}
			*row = []models.ZaloWhitelist{{ID: "whitelist", Name: "Fixture Staff"}}
		case *[]string:
			if tx.Statement.Table == "zalo_whitelist" {
				*row = []string{"whitelist"}
			}
		case *models.ZaloCustomer:
			_ = tx.AddError(gorm.ErrRecordNotFound)
		case *int64:
			if tx.Statement.Table == "crm_group_employees" {
				*row = 1
				tx.RowsAffected = 1
			}
		case *[]models.ERPEndpoint:
			*row = []models.ERPEndpoint{{Resource: "inventory", IsEnabled: true, ScopeType: "own"}, {Resource: "products", IsEnabled: true, ScopeType: "own"}}
		case *[]models.AppSetting:
			*row = []models.AppSetting{{SettingKey: agentswitch.SettingKey, ValuePlain: fmt.Sprint(agentsEnabled)}, {SettingKey: "ai_agent_erp_token_public", ValuePlain: "fixture-public-token"}}
		case *models.AppSetting:
			for _, v := range tx.Statement.Vars {
				if v == agentswitch.SettingKey {
					row.ValuePlain = fmt.Sprint(agentsEnabled)
				}
			}
		case *models.AITeam:
			*row = team
		case *[]models.AITeamMember:
			links := make([]models.AITeamMember, 0, len(members))
			for i, m := range members {
				links = append(links, models.AITeamMember{TeamID: team.ID, AgentID: m.ID, TenantID: team.TenantID, Position: i, Enabled: true})
			}
			*row = links
		case *[]models.AIAgent:
			*row = members
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	usageDone := make(chan string, 1)
	err = database.Callback().Create().After("gorm:create").Register("test:agents-usage", func(tx *gorm.DB) {
		if usage, ok := tx.Statement.Dest.(*models.AIUsageLog); ok {
			usageDone <- usage.AgentKey
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	var replies []string
	flowCalls := 0
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host + req.URL.Path {
		case "langflow.test/api/v1/flows/agent-flow":
			// The flow was saved before the guide tool existed.
			body = `{"data":{"nodes":[
				{"id":"Agent-1","data":{"node":{"template":{"system_prompt":{"value":""}}}}},
				{"id":"MCPTools-1","data":{"node":{"template":{
					"mcp_server":{"value":{"name":"cqa-erp","config":{"url":"https://cqa.test/mcp/erp/tenant"}}},
					"tools_metadata":{"value":[{"name":"search_products","tags":["search_products"],"status":true}]}}}}}]}}`
		case "langflow.test/api/v1/run/agent-flow":
			flowCalls++
			var input struct {
				Text   string         `json:"input_value"`
				Tweaks map[string]any `json:"tweaks"`
			}
			if err := json.NewDecoder(req.Body).Decode(&input); err != nil || !strings.HasPrefix(input.Text, question) {
				t.Errorf("agent turn payload: text %q, decode error %v", input.Text, err)
			}
			prompts := 0
			for _, value := range input.Tweaks {
				tweak, _ := value.(map[string]any)
				if prompt, ok := tweak["system_prompt"].(string); ok {
					prompts++
					// The agent reads its stock rules on demand: the prompt lists the topic only.
					if !strings.Contains(prompt, "Xưng em, gọi anh/chị.\n\nBạn là bot kho.") || !strings.Contains(prompt, "- san-pham:") ||
						strings.Contains(prompt, "QUY TẮC TRA GIÁ, MÃ SKU VÀ TỒN KHO") {
						t.Errorf("agent prompt = %q", prompt)
					}
					if strings.Count(prompt, "## Khi lượt chat chưa thể tra cứu khuyến mãi B2B") != 1 {
						t.Error("OA specialist did not receive B2B fallback guidance")
					}
				}
			}
			if prompts == 0 {
				t.Errorf("no system prompt tweak in %v", input.Tweaks)
			}
			mcpNode, _ := input.Tweaks["MCPTools-1"].(map[string]any)
			if table, cleared := mcpNode["tools_metadata"]; !cleared || table != nil {
				t.Errorf("the flow's saved tool table still hides the agent's tools: %v", input.Tweaks)
			}
			permissions, err := engine.VerifyPermissionToken(req.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"), key)
			if err != nil || permissions.AgentType != "public" || permissions.AgentKey != "kho" ||
				strings.Join(permissions.AgentTools, ",") != "inventory_by_sku,search_products,"+agents.ToolReadAgentPlaybook ||
				permissions.AgentGuideID != "agent-kho" ||
				!permissions.ToolAllowed("inventory_by_sku") || permissions.ToolAllowed("lookup_debt") {
				t.Errorf("agent turn permissions = %+v, %v", permissions, err)
			}
			body = fmt.Sprintf(`{"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, "Dạ **mẫu này** còn hàng ạ.") // Zalo draws no Markdown
		case "openapi.zalo.me/v3.0/oa/group/message", "openapi.zalo.me/v3.0/oa/message/cs":
			var reply struct {
				Message struct{ Text string }
			}
			if err := json.NewDecoder(req.Body).Decode(&reply); err != nil {
				return nil, err
			}
			replies = append(replies, reply.Message.Text)
			body = `{"error":0}`
		default:
			return nil, fmt.Errorf("unexpected fixture request: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	cfg := &config.Config{EncryptionKey: key, LangflowAPIURL: "https://langflow.test",
		LangflowPublicFlowID: "public", ChatbotSessionWelcomeMessage: "Xin chào."}
	handle := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	message := question
	direct := false
	var attached []ZaloWebhookAttachment
	send := func() error {
		payload := ZaloWebhookPayload{EventName: "user_send_group_text", OAID: "oa", SignatureVerified: true}
		if payload.Message.Attachments = attached; attached != nil {
			payload.Message.MsgID = "with-file"
		}
		payload.Sender.ID, payload.Recipient.ID, payload.Message.Text = "sender", group.ZaloGroupID, message
		if direct {
			payload.EventName, payload.Recipient.ID = "user_send_text", "oa"
		}
		task, err := NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		return handle(context.Background(), task)
	}

	if err := send(); err != nil || flowCalls != 1 || len(replies) != 1 || replies[0] != answer {
		t.Fatalf("agent turn: replies %v, flow calls %d, error %v", replies, flowCalls, err)
	}
	select {
	case agentKey := <-usageDone:
		if agentKey != "kho" {
			t.Errorf("usage logged for agent %q, want kho", agentKey)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("chatbot usage write did not finish")
	}

	// The same agent on the native runtime: its own model answers through
	// the runtime with the same prompt and agent token; Langflow is not
	// called.
	var nativeStock models.AIAgent
	agents.Agent{Key: "kho", Name: "Bot kho", Audience: agents.AudienceCustomer, Runtime: agents.RuntimeNative,
		Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là bot kho.",
		Tools: []string{"inventory_by_sku", "search_products"}, IsActive: true}.ApplyTo(&nativeStock)
	nativeStock.ID, nativeStock.TenantID = "agent-kho", group.TenantID
	members = []models.AIAgent{nativeStock, staff}
	runtime := &recordingRuntime{text: "Dạ mẫu này còn 2 đôi ạ."}
	recorded, asked := "", ""
	runtime.onRun = func(ctx context.Context) {
		meta := engine.AgentRunMeta(ctx, runtime.inputs[len(runtime.inputs)-1].PermissionToken, agentsession.Meta{})
		recorded, asked = meta.Setup, cmp.Or(asked, meta.Ask)
	}
	agents.RegisterRuntime(agents.RuntimeNative, runtime)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, nil) })
	replies, flowCalls = nil, 0
	if err := send(); err != nil || flowCalls != 0 || len(replies) != 1 || replies[0] != runtime.text {
		t.Fatalf("native turn: replies %v, flow calls %d, error %v", replies, flowCalls, err)
	}
	if len(runtime.inputs) != 1 {
		t.Fatalf("runtime runs = %d", len(runtime.inputs))
	}
	// A file sent with the message is told of in the prompt, not in the words
	// the turn is routed and recorded by.
	const fileBlock = "<file_da_gui>\n- File \"don-hang.zip\", gửi kèm tin đang trả lời:"
	if strings.Contains(runtime.inputs[0].SystemPrompt, "<file_da_gui>") {
		t.Error("a turn without files is told of some")
	}
	var sent ZaloWebhookAttachment
	sent.Type, sent.Payload.URL, sent.Payload.Name = "file", "https://file.zdn.vn/x", "don-hang.zip"
	attached, replies = []ZaloWebhookAttachment{sent}, nil
	if err := send(); err != nil || len(replies) != 1 || len(runtime.inputs) != 2 {
		t.Fatalf("turn with a file: replies %v, %d runs, error %v", replies, len(runtime.inputs), err)
	}
	if withFile := runtime.inputs[1]; !strings.Contains(withFile.SystemPrompt, fileBlock) || strings.Contains(withFile.Input, "don-hang.zip") {
		t.Errorf("turn with a file: input %q, prompt %q", withFile.Input, withFile.SystemPrompt)
	}
	select {
	case <-usageDone:
	case <-time.After(3 * time.Second):
		t.Fatal("usage write of the turn with a file did not finish")
	}
	attached, runtime.inputs = nil, runtime.inputs[:1]

	in := runtime.inputs[0]
	if in.Agent.Key != "kho" || in.Tier != agents.TierPublic || !strings.HasPrefix(in.Input, question) ||
		!strings.HasPrefix(in.SystemPrompt, "CÁCH LÀM VIỆC") || !strings.Contains(in.SystemPrompt, "Xưng em, gọi anh/chị.\n\nBạn là bot kho.") {
		t.Errorf("native run input = %+v", in)
	}
	if asked != question {
		t.Errorf("the run is listed by %q, want the sender's words", asked)
	}
	// The recorded setup is what this very turn was given.
	var setup agents.Setup
	if err := json.Unmarshal([]byte(recorded), &setup); err != nil || setup.Tier != agents.TierPublic || setup.TeamID != team.ID || !setup.AllowQuiet ||
		setup.Agent.ID != "agent-kho" || setup.Agent.Model != "gpt-5-mini" ||
		!slices.Equal(setup.SignedTools, []string{"inventory_by_sku", "search_products", agents.ToolReadAgentPlaybook}) {
		t.Errorf("recorded setup = %+v, %v", setup, err)
	}
	if !strings.HasPrefix(in.SystemPrompt, setup.Prompt) || setup.Prompt == "" || len(setup.Rules) == 0 {
		t.Errorf("the recorded prompt is not the turn's: %q", setup.Prompt)
	}
	for _, rule := range setup.Rules {
		if !strings.HasPrefix(rule.Key, "guide:") && !strings.Contains(in.SystemPrompt, strings.TrimSpace(rule.Text)) {
			t.Errorf("recorded rule %s was not in the prompt", rule.Key)
		}
	}
	if strings.Contains(recorded, question) {
		t.Error("the setup holds the message")
	}
	// The stock agent lists its stock guide and reads it on demand; see the
	// debt agent below.
	if !strings.Contains(in.SystemPrompt, "- san-pham:") || strings.Contains(in.SystemPrompt, "QUY TẮC TRẢ LỜI TỒN KHO CHO KHÁCH HÀNG") {
		t.Errorf("stock agent prompt does not list its guide or still inlines it: %q", in.SystemPrompt)
	}
	permissions, err := engine.VerifyPermissionToken(in.PermissionToken, key)
	if err != nil || permissions.AgentKey != "kho" || !permissions.ToolAllowed("inventory_by_sku") || permissions.ToolAllowed("lookup_debt") {
		t.Errorf("native turn permissions = %+v, %v", permissions, err)
	}
	select {
	case <-usageDone:
	case <-time.After(3 * time.Second):
		t.Fatal("native turn usage write did not finish")
	}

	// Two customer agents: the coordinator reads the message with both
	// listed and moves the turn to the debt agent, whose prompt and tools
	// answer it and whose key the usage log carries.
	var debt models.AIAgent
	agents.Agent{Key: "cong-no", Name: "Bot công nợ", Description: "Công nợ, hạn thanh toán", Audience: agents.AudienceCustomer,
		Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là bot công nợ.",
		Tools: []string{"lookup_debt"}, IsActive: true}.ApplyTo(&debt)
	debt.ID, debt.TenantID = "agent-cong-no", group.TenantID
	members = []models.AIAgent{nativeStock, debt, staff}
	var routerPrompt, routerInput string
	previousAsk := agentRouterAsk
	agentRouterAsk = func(*config.Config, string) agents.AskFunc {
		return func(_ context.Context, systemPrompt, input string) (string, error) {
			routerPrompt, routerInput = systemPrompt, input
			return "```json\n{\"agent\": \"cong-no\", \"reason\": \"hỏi công nợ\"}\n```", nil
		}
	}
	t.Cleanup(func() { agentRouterAsk = previousAsk })
	replies, flowCalls = nil, 0
	if err := send(); err != nil || flowCalls != 0 || len(replies) != 1 || len(runtime.inputs) != 2 {
		t.Fatalf("routed turn: replies %v, flow calls %d, runs %d, error %v", replies, flowCalls, len(runtime.inputs), err)
	}
	if !strings.Contains(routerPrompt, "- kho | Bot kho (mặc định)") || !strings.Contains(routerPrompt, "- cong-no | Bot công nợ | Công nợ, hạn thanh toán") ||
		strings.Contains(routerPrompt, "noi-bo") || !strings.Contains(routerPrompt, "đang trả lời cuộc chat này: chưa có") ||
		!strings.Contains(routerInput, "Tin mới: "+question) {
		t.Errorf("coordinator prompt %q, input %q", routerPrompt, routerInput)
	}
	if in := runtime.inputs[1]; in.Agent.Key != "cong-no" || !strings.Contains(in.SystemPrompt, "Xưng em, gọi anh/chị.\n\nBạn là bot công nợ.") ||
		!strings.Contains(in.SystemPrompt, "- cong-no:") || strings.Contains(in.SystemPrompt, "- san-pham:") {
		t.Errorf("routed run input = %+v", in)
	} else if strings.Contains(in.SystemPrompt, "QUY TẮC TRẢ LỜI KHI THIẾU DỮ LIỆU") || strings.Contains(in.SystemPrompt, "TỒN KHO CHO KHÁCH HÀNG") ||
		strings.Contains(in.SystemPrompt, "[KB_IMAGE:") || strings.Contains(in.SystemPrompt, "TƯ VẤN TÍNH NĂNG SẢN PHẨM") {
		// The debt agent has no product or document tools: no rules about them.
		t.Errorf("debt agent prompt carries rules for tools it lacks: %q", in.SystemPrompt)
	} else if permissions, err := engine.VerifyPermissionToken(in.PermissionToken, key); err != nil || permissions.AgentKey != "cong-no" ||
		!permissions.ToolAllowed("lookup_debt") || permissions.ToolAllowed("inventory_by_sku") {
		t.Errorf("routed turn permissions = %+v, %v", permissions, err)
	}
	select {
	case agentKey := <-usageDone:
		if agentKey != "cong-no" {
			t.Errorf("routed usage logged for agent %q, want cong-no", agentKey)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("routed turn usage write did not finish")
	}

	// Only a staff agent left: customers in the group get no bot reply.
	members = []models.AIAgent{staff}
	team.DefaultAgentID = staff.ID
	replies, flowCalls = nil, 0
	if err := send(); err != nil || flowCalls != 0 || len(replies) != 0 || len(runtime.inputs) != 2 {
		t.Fatalf("silent turn: replies %v, flow calls %d, error %v", replies, flowCalls, err)
	}

	// AI Agents off: no agent runs and nothing is sent, whatever the channel
	// and its team are set to.
	members = []models.AIAgent{nativeStock}
	team.DefaultAgentID = nativeStock.ID
	agentsEnabled = false
	if err := send(); err != nil || flowCalls != 0 || len(replies) != 0 || len(runtime.inputs) != 2 {
		t.Fatalf("turn while AI Agents is off: replies %v, flow calls %d, runs %d, error %v", replies, flowCalls, len(runtime.inputs), err)
	}
	agentsEnabled = true

	// Staff records that cannot be read make a 1:1 turn try again: nobody is
	// answered as a stranger on a guess.
	t.Run("staff records unread in a private chat", func(t *testing.T) {
		direct, staffReadErr, replies = true, errors.New("fixture: connection lost"), nil
		t.Cleanup(func() { direct, staffReadErr = false, nil })
		runs := len(runtime.inputs)
		if err := send(); !errors.Is(err, staffReadErr) || len(replies) != 0 || len(runtime.inputs) != runs {
			t.Fatalf("replies %v, runs %d, error %v", replies, len(runtime.inputs)-runs, err)
		}
	})

	t.Run("turned off while a private chat is answered", func(t *testing.T) {
		addr := os.Getenv("TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		client := redis.NewClient(&redis.Options{Addr: addr})
		sessionKey := engine.BuildSessionKey(group.ChannelID, "sender", "")
		if err := client.Set(t.Context(), sessionKey, "open-session", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		everyone := nativeStock
		everyone.Audience = agents.AudienceAll
		db.RedisClient, members, direct = client, []models.AIAgent{everyone}, true
		t.Cleanup(func() {
			client.Del(context.Background(), sessionKey)
			_ = client.Close()
			db.RedisClient, members, direct = nil, []models.AIAgent{nativeStock}, false
			runtime.onRun, agentsEnabled = nil, true
		})
		for _, off := range []bool{false, true} {
			runtime.onRun = func(context.Context) { agentsEnabled = !off }
			replies = nil
			runs := len(runtime.inputs)
			var want []string
			if !off {
				want = []string{runtime.text}
			}
			if err := send(); err != nil || len(runtime.inputs) != runs+1 || !slices.Equal(replies, want) {
				t.Fatalf("turned off meanwhile = %t: replies %v, runs %d, error %v", off, replies, len(runtime.inputs)-runs, err)
			}
			if !off {
				select {
				case <-usageDone:
				case <-time.After(3 * time.Second):
					t.Fatal("private turn usage write did not finish")
				}
			}
		}
	})

	t.Run("stored variant line choice", func(t *testing.T) {
		addr := os.Getenv("TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		ctx := t.Context()
		client := redis.NewClient(&redis.Options{Addr: addr})
		if err := client.Ping(ctx).Err(); err != nil {
			t.Fatal(err)
		}
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = nil; _ = client.Close() })
		workKey := engine.BuildSessionKey(group.ChannelID, "sender", group.ZaloGroupID)
		message = "[@oa] " + question
		if err := send(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-usageDone:
		case <-time.After(3 * time.Second):
			t.Fatal("initial fixture turn did not finish")
		}
		message = "[@oa] 1"
		options := engine.BuildProductVariantLineChoices([]string{"LS2 FF901", "LS2 FF901 Carbon"}, "price", "đen bóng", "L", "")
		engine.StorePendingOptions(ctx, workKey, options, 30)
		previousRuns := len(runtime.inputs)
		if err := send(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-usageDone:
		case <-time.After(3 * time.Second):
			t.Fatal("variant selection usage write did not finish")
		}
		if len(runtime.inputs) != previousRuns+1 {
			t.Fatal("expected the selected variant to continue through the agent")
		}
		if input := runtime.inputs[previousRuns].Input; !strings.Contains(input, `Tiếp tục tra cứu theo lựa chọn dòng đã lưu (dữ liệu): web_name="LS2 FF901", intent="price", màu="đen bóng", size="L"`) || strings.Contains(input, `web_name="LS2 FF901 Carbon"`) {
			t.Fatal("the agent lost the exact selected variant")
		}
		runtime.onRun = func(ctx context.Context) {
			engine.RecordPromptDelivery(ctx, workKey, "Anh/chị chọn kỳ công nợ giúp em.", nil)
		}
		message = "[@oa] Cho mình xem công nợ"
		replies = nil
		if err := send(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-usageDone:
		case <-time.After(3 * time.Second):
			t.Fatal("ERP picker usage write did not finish")
		}
		if len(replies) != 0 || !engine.TakeAwaitingFollowup(ctx, workKey) {
			t.Fatalf("ERP picker receipt did not suppress model prose or mark follow-up: %v", replies)
		}
	})
}

type recordingRuntime struct {
	text   string
	inputs []agents.RunInput
	onRun  func(context.Context)
}

func (r *recordingRuntime) Run(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
	r.inputs = append(r.inputs, in)
	if r.onRun != nil {
		r.onRun(ctx)
	}
	return agents.RunResult{Text: r.text, Usage: agents.Usage{Provider: "openai", Model: "gpt-5-mini", InputTokens: 10, OutputTokens: 2, HasUsage: true}}, nil
}

func TestAgentTurnFlow(t *testing.T) {
	lf := engine.LangflowConfig{FlowID: "staff", PublicFlowID: "public", FlowIDSource: engine.LangflowSourceTenant, PublicFlowIDSource: engine.LangflowSourceTenant}
	agentPlan := func(flow string) agents.Plan {
		return agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agents.Agent{Key: "a", LangflowFlowID: flow}}}
	}
	for _, tc := range []struct {
		plan       agents.Plan
		tier, want string
	}{
		{agentPlan(""), agents.TierPrivate, "staff"},
		{agentPlan(""), agents.TierPublic, "public"},
		{agentPlan("debt"), agents.TierPublic, "debt"},
		{agentPlan("debt"), agents.TierPrivate, "debt"},
		{agentPlan("STAFF "), agents.TierPublic, "public"},
		{agentPlan("staff"), agents.TierPrivate, "staff"},
	} {
		if got, _ := AgentTurnFlow(tc.plan, lf, tc.tier); got != tc.want {
			t.Errorf("%s %+v: flow %s, want %s", tc.tier, tc.plan.Selection.Agent, got, tc.want)
		}
	}
	lf.PublicFlowID = ""
	if got, _ := AgentTurnFlow(agentPlan(""), lf, agents.TierPublic); got != "" {
		t.Errorf("public specialist used the missing public flow's staff fallback %q", got)
	}
	lf.FlowID, lf.PublicFlowID = "37593e48-052f-4be3-abcc-94a21465b3aa", "{37593E48-052F-4BE3-ABCC-94A21465B3AA}"
	if got, _ := AgentTurnFlow(agentPlan(lf.PublicFlowID), lf, agents.TierPublic); got != "" {
		t.Errorf("public specialist used the staff flow by its equivalent UUID %q", got)
	}
}
