package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPersonalZaloProductLookupPromptUsesVerifiedLangflowGrant(t *testing.T) {
	const (
		encryptionKey = "0123456789abcdef0123456789abcdef"
		tenantID      = "product-prompt-tenant"
		channelID     = "product-prompt-channel"
		customerCode  = "PRODUCT001"
		crmGroupID    = "product-prompt-group"
		basePrompt    = "AI ENGINE PRODUCT BASE"
		agentPrompt   = "AGENT PRODUCT BASE"
		productRule   = "QUY TẮC TRA GIÁ, MÃ SKU VÀ TỒN KHO"
		customRule    = "Xác nhận màu khách yêu cầu khi chọn biến thể."
		customRuleID  = "product-color-confirmation"
		draftRule     = "INTERNBOT SOẠN BẢN NHÁP TRA SẢN PHẨM"
		toolsRule     = "CÔNG CỤ TRA SẢN PHẨM ĐƯỢC CẤP"
		taiDatAsk     = "@Bbi - Châu dạ mái che có kèm theo ốc vặn không ạ\n@Bbi - Châu dạ với cho em xin giá của phụ kiện ạ"
		taiDatPick    = "Dạ LS2 MX436 Evo ạ"
		taiDatClarify = "Dạ, mình hỏi mái che của LS2 MX436 hay LS2 MX436 Evo ạ? Em kiểm tra cả giá mái che và ốc vặn đi kèm theo đúng mẫu giúp mình."
		// Synthetic tool evidence for the replay, not actual ERP pricing or pack contents.
		taiDatPrice = "Dạ, mái che LS2 MX436 Evo giá 240.000đ."
		taiDatPack  = "Bộ mái che có kèm ốc vặn ạ."
	)

	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previousDB
		_ = pool.Close()
	})

	resourcesEnabled := true
	customRuleJSON, err := json.Marshal(engine.TaskPromptRule{TaskKey: engine.PromptProductLookup, Title: "Xác nhận màu", Value: customRule})
	if err != nil {
		t.Fatal(err)
	}
	ruleSettingPrefix := "ai-task-rule:" + engine.PromptProductLookup + ":"
	rulePattern := strings.ReplaceAll(ruleSettingPrefix, "_", "!_") + "%"
	if err := database.Callback().Query().After("gorm:query").Register("test:personal-zalo-product-prompt", func(query *gorm.DB) {
		switch row := query.Statement.Dest.(type) {
		case *[]models.AppSetting:
			if slices.Contains(query.Statement.Vars, any(tenantID)) && slices.Contains(query.Statement.Vars, any(rulePattern)) {
				*row = []models.AppSetting{{ID: customRuleID, SettingKey: ruleSettingPrefix + customRuleID, ValuePlain: string(customRuleJSON)}}
			}
		case *models.ZaloCustomer:
			*row = models.ZaloCustomer{
				ID: "product-prompt-customer", TenantID: tenantID, Status: "approved", CustomerCode: customerCode,
			}
		case *[]string:
			*row = []string{customerCode}
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{{ID: crmGroupID, TenantID: tenantID, Name: "Nhóm tra sản phẩm"}}
		case *models.CRMGroup:
			*row = models.CRMGroup{
				ID: crmGroupID, TenantID: tenantID, Name: "Nhóm tra sản phẩm", CustomerCode: customerCode,
				ChannelID: channelID, ZaloGroupID: "product-supervisor-group",
			}
		case *[]models.CRMGroupCustomerCode:
			*row = []models.CRMGroupCustomerCode{{
				TenantID: tenantID, GroupID: crmGroupID, CustomerCode: customerCode, IsPrimary: true,
			}}
		case *[]models.ERPEndpoint:
			if resourcesEnabled {
				*row = []models.ERPEndpoint{
					{TenantID: tenantID, GroupID: crmGroupID, Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true},
					{TenantID: tenantID, GroupID: crmGroupID, Resource: "inventory", IsEnabled: true, ScopeType: "own", AllBrands: true},
				}
			} else {
				*row = []models.ERPEndpoint{{
					TenantID: tenantID, GroupID: crmGroupID, Resource: "debt", IsEnabled: true, ScopeType: "own",
				}}
			}
		case *[]models.CachedProduct:
			*row = nil
		}
	}); err != nil {
		t.Fatal(err)
	}

	type capturedRequest struct {
		prompt     string
		permission engine.GroupPermissionContext
	}
	var captured capturedRequest
	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-product","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		if request.URL.Path != "/api/v1/run/product-public" || request.Header.Get("X-API-Key") != "product-flow-key" {
			t.Errorf("unexpected Langflow request: %s key=%q", request.URL.Path, request.Header.Get("X-API-Key"))
		}
		var payload struct {
			Input  string         `json:"input_value"`
			Tweaks map[string]any `json:"tweaks"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode Langflow request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		agent, _ := payload.Tweaks["Agent-product"].(map[string]any)
		captured.prompt, _ = agent["system_prompt"].(string)
		permission, err := engine.VerifyPermissionToken(
			request.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"), encryptionKey,
		)
		if err != nil {
			t.Errorf("verify Langflow ERP permission: %v", err)
		} else {
			captured.permission = *permission
		}
		reply := "Dạ, em sẽ tra đúng dòng, màu/size, giá và tồn khả dụng ạ."
		switch payload.Input {
		case taiDatAsk:
			reply = taiDatClarify
		case taiDatPick:
			reply = taiDatPrice + " " + taiDatPack
		}
		_, _ = fmt.Fprintf(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, reply)
	}))
	t.Cleanup(flow.Close)

	settings := map[string]models.AppSetting{
		"ai_engine_langflow_url":            {ValuePlain: flow.URL},
		"ai_engine_langflow_token":          {ValuePlain: "product-flow-key"},
		"ai_engine_langflow_flow_id":        {ValuePlain: "product-private"},
		"ai_engine_langflow_public_flow_id": {ValuePlain: "product-public"},
		"ai_engine_system_prompt":           {ValuePlain: basePrompt},
		"ai_agent_erp_token_public":         {ValuePlain: "product-public-token"},
		"erp_integration_active":            {ValuePlain: "true"},
	}
	cfg := &config.Config{EncryptionKey: encryptionKey}
	productTools := []string{"search_products", "search_product_variants", "inventory_by_line", "inventory_by_sku"}

	tests := []struct {
		name          string
		draft         bool
		tools         []string
		resources     bool
		wantRule      bool
		wantDraftRule bool
		wantOrderRule bool
		// onDemand: the agent reads its rules with read_agent_playbook, so
		// the prompt lists the guides and inlines none of them.
		onDemand bool
	}{
		{name: "chatbot agent on", tools: productTools, resources: true, wantRule: true, wantOrderRule: true},
		{name: "chatbot agent without product tools", tools: []string{"lookup_order"}, resources: true, wantOrderRule: true},
		{name: "chatbot product tools without product resources", tools: productTools, wantOrderRule: true},
		{name: "internbot agent on", draft: true, tools: productTools, resources: true, wantRule: true, wantDraftRule: true, wantOrderRule: true},
		{name: "internbot agent without product tools", draft: true, tools: []string{"lookup_debt"}, resources: true},
		{name: "internbot product tools without product resources", draft: true, tools: productTools, wantOrderRule: true},
		{name: "chatbot agent reading guides on demand", onDemand: true, tools: productTools, resources: true},
		{name: "internbot agent reading guides on demand", draft: true, onDemand: true, tools: productTools, resources: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resourcesEnabled = test.resources
			captured = capturedRequest{}
			agent := agents.Agent{
				ID: "product-lookup-agent", Key: "product-lookup", Audience: agents.AudienceCustomer,
				SystemPrompt: agentPrompt, Tools: append([]string(nil), test.tools...), IsActive: true,
				Options: agents.Options{InlineGuides: !test.onDemand},
			}
			plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent, Candidates: []agents.Agent{agent}}}

			req := personalZaloChatbotRequest{
				TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10001",
				ThreadType: personalZaloThreadUser, ThreadID: "20002", SenderID: "20002",
				Text: "Tra giúp giá, mã SKU và tồn màu đen size XL của dòng mũ này.",
			}
			identity := personalZaloERPIdentity{
				ID: "product-prompt-customer", AgentType: "public",
				Customer: models.ZaloCustomer{ID: "product-prompt-customer", TenantID: tenantID, Status: "approved", CustomerCode: customerCode},
			}
			if test.draft {
				req.ThreadType = personalZaloThreadGroup
				req.ThreadID = "product-supervisor-group"
				identity.CRMGroupID = crmGroupID
				req.groupAccess = &engine.ZaloGroupAccess{CRMGroupID: crmGroupID, CustomerCodes: []string{customerCode}, Allowed: true}
			}

			result, err := newPersonalZaloAI(cfg).generate(context.Background(), context.Background(), models.Channel{ID: channelID}, req, settings,
				personalZaloAIOptions{scope: "product-prompt-session", identity: identity, plan: plan, draft: test.draft})
			if err != nil {
				t.Fatalf("generate product lookup reply: %v", err)
			}
			if result.reply == "" || captured.prompt == "" {
				t.Fatalf("actual Langflow generation was not captured: reply=%q prompt=%q", result.reply, captured.prompt)
			}
			if got := strings.Count(captured.prompt, "## Khi lượt chat chưa thể tra cứu khuyến mãi B2B"); got != 1 {
				t.Errorf("B2B fallback prompt count = %d, want 1", got)
			}
			if got := strings.Contains(captured.prompt, "https://dealers.bbi.vn/"); got != test.wantOrderRule {
				t.Errorf("shared dealer order rule present = %t, want %t", got, test.wantOrderRule)
			}
			if !strings.Contains(captured.prompt, agentPrompt) || strings.Contains(captured.prompt, basePrompt) {
				t.Errorf("the turn must run on the agent's prompt, not on AI Engine's:\n%s", captured.prompt)
			}
			if captured.permission.AgentKey != "product-lookup" {
				t.Errorf("signed agent key = %q", captured.permission.AgentKey)
			}
			wantTools := test.tools
			if test.onDemand {
				wantTools = append(slices.Clone(test.tools), agents.ToolReadAgentPlaybook)
				if captured.permission.AgentGuideID != "product-lookup-agent" || !strings.Contains(captured.prompt, "- san-pham:") ||
					!strings.Contains(captured.prompt, agents.ToolReadAgentPlaybook) {
					t.Errorf("on-demand agent lacks its guide grant or index: guide=%q\n%s", captured.permission.AgentGuideID, captured.prompt)
				}
			}
			if !equalStringSets(captured.permission.AgentTools, wantTools) {
				t.Errorf("signed tools = %v, want %v", captured.permission.AgentTools, wantTools)
			}
			for _, resource := range []string{"products", "inventory"} {
				allowed, scope, _ := captured.permission.IsResourceAllowed(resource)
				if test.resources && (!allowed || scope != "own") {
					t.Errorf("%s permission = %t/%q, want true/own", resource, allowed, scope)
				}
				if !test.resources && allowed {
					t.Errorf("%s permission unexpectedly granted with scope %q", resource, scope)
				}
			}

			for _, marker := range []string{productRule, toolsRule, customRule} {
				if got := strings.Count(captured.prompt, marker); test.wantRule && got != 1 {
					t.Errorf("prompt marker %q count = %d, want 1:\n%s", marker, got, captured.prompt)
				} else if !test.wantRule && got != 0 {
					t.Errorf("prompt must not contain %q without both tool and resource scope:\n%s", marker, captured.prompt)
				}
			}
			if got := strings.Count(captured.prompt, draftRule); test.wantDraftRule && got != 1 {
				t.Errorf("Internbot draft marker count = %d, want 1:\n%s", got, captured.prompt)
			} else if !test.wantDraftRule && got != 0 {
				t.Errorf("prompt unexpectedly contains Internbot product draft rule:\n%s", captured.prompt)
			}
			if test.wantRule {
				for _, required := range []string{"search_products", "search_product_variants", "inventory_by_line", "inventory_by_sku", "exact_web_name=true", "include_stock=true", "[RICH_MESSAGE_SENT]"} {
					if !strings.Contains(captured.prompt, required) {
						t.Errorf("product lookup prompt omitted %q:\n%s", required, captured.prompt)
					}
				}
			}
		})
	}

	t.Run("the run records the setup of a live turn only", func(t *testing.T) {
		resourcesEnabled = true
		runtime := &setupRuntime{}
		previous, had := agents.RuntimeFor(agents.RuntimeNative)
		agents.RegisterRuntime(agents.RuntimeNative, runtime)
		t.Cleanup(func() {
			if !had {
				previous = nil
			}
			agents.RegisterRuntime(agents.RuntimeNative, previous)
		})
		agent := agents.Agent{ID: "product-lookup-agent", TenantID: tenantID, Key: "product-lookup", Audience: agents.AudienceCustomer, IsActive: true,
			Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: agentPrompt, Tools: slices.Clone(productTools)}
		plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent, Candidates: []agents.Agent{agent}}}
		req := personalZaloChatbotRequest{TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10001",
			ThreadType: personalZaloThreadUser, ThreadID: "20002", SenderID: "20002", Text: "Mũ đen XL còn không?"}
		identity := personalZaloERPIdentity{ID: "product-prompt-customer", AgentType: "public",
			Customer: models.ZaloCustomer{ID: "product-prompt-customer", TenantID: tenantID, Status: "approved", CustomerCode: customerCode}}
		for _, draft := range []bool{false, true} {
			runtime.setup = ""
			if _, err := newPersonalZaloAI(cfg).generate(t.Context(), t.Context(), models.Channel{ID: channelID}, req, settings,
				personalZaloAIOptions{scope: "setup-session", identity: identity, plan: plan, draft: draft}); err != nil {
				t.Fatal(err)
			}
			if draft {
				if runtime.setup != "" {
					t.Error("an Internbot draft recorded a setup")
				}
				continue
			}
			var setup agents.Setup
			if err := json.Unmarshal([]byte(runtime.setup), &setup); err != nil || !setup.PersonalZalo || setup.AllowQuiet || setup.Tier != agents.TierPublic ||
				setup.Agent.ID != agent.ID || !equalStringSets(setup.SignedTools, append(slices.Clone(productTools), agents.ToolReadAgentPlaybook)) {
				t.Errorf("setup = %+v, %v", setup, err)
			}
			if !strings.Contains(runtime.prompt, setup.Prompt) || len(setup.Rules) == 0 {
				t.Errorf("the recorded prompt is not the turn's: %q", setup.Prompt)
			}
			for _, rule := range setup.Rules {
				if !strings.HasPrefix(rule.Key, "guide:") && !strings.Contains(runtime.prompt, strings.TrimSpace(rule.Text)) {
					t.Errorf("recorded rule %s was not in the prompt", rule.Key)
				}
			}
		}
	})

	t.Run("Tài Đạt keeps the accessory price and included screws", func(t *testing.T) {
		resourcesEnabled = true
		request := personalZaloChatbotRequest{TenantID: tenantID, ChannelID: channelID, AccountExternalID: "10001",
			ThreadType: personalZaloThreadGroup, ThreadID: "product-supervisor-group", SenderID: "20002", Text: taiDatAsk}
		request.groupAccess = &engine.ZaloGroupAccess{CRMGroupID: crmGroupID, CustomerCodes: []string{customerCode}, Allowed: true}
		channel := models.Channel{ID: channelID}
		identity := personalZaloERPIdentity{ID: "product-prompt-customer", AgentType: "public", CRMGroupID: crmGroupID,
			Customer: models.ZaloCustomer{ID: "product-prompt-customer", TenantID: tenantID, CustomerCode: customerCode}}
		ai := newPersonalZaloAI(cfg)
		options := personalZaloAIOptions{scope: "tai-dat-accessory", identity: identity, plan: agentstest.Plan(basePrompt), draft: true}
		previous := []string{"13:30 Nhân viên: Mình đang hỏi mái che dòng LS2 MX436 phải không ạ?"}
		options.conversation = internbotConversation(tenantID, engine.PromptPZInternbotRecent, previous)
		result, err := ai.generate(t.Context(), t.Context(), channel, request, settings, options)
		if err != nil || result.reply != taiDatClarify {
			t.Fatalf("clarifying both questions: got %q, err=%v", result.reply, err)
		}
		// Customer turns follow the OA's document evidence rules.
		if got := strings.Count(captured.prompt, "TRẢ LỜI DỰA TRÊN TÀI LIỆU"); got != 1 {
			t.Errorf("knowledge grounding rule count = %d, want 1", got)
		}
		for _, want := range []string{previous[0], "tra giá mái che, không báo giá mũ", "Khi khách xác nhận, tiếp tục tất cả phần còn chờ", "Sơ đồ có linh kiện"} {
			if !strings.Contains(captured.prompt, want) {
				t.Errorf("clarification prompt lost %q", want)
			}
		}

		request.Text = taiDatPick
		options.conversation = internbotConversation(tenantID, engine.PromptPZInternbotRecent, append(previous,
			"13:32 Khách: "+strings.Join(strings.Fields(taiDatAsk), " "), "13:33 Nhân viên: "+result.reply))
		result, err = ai.generate(t.Context(), t.Context(), channel, request, settings, options)
		if err != nil || !strings.Contains(result.reply, taiDatPrice) || !strings.Contains(result.reply, taiDatPack) {
			t.Fatalf("reply after the customer picked the model: got %q, err=%v", result.reply, err)
		}
		for _, want := range []string{strings.Join(strings.Fields(taiDatAsk), " "), taiDatClarify} {
			if !strings.Contains(captured.prompt, want) {
				t.Errorf("follow-up prompt lost %q", want)
			}
		}
	})
}

// setupRuntime keeps the prompt of a run and the setup it would record.
type setupRuntime struct{ prompt, setup string }

func (r *setupRuntime) Run(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
	r.prompt = in.SystemPrompt
	r.setup = engine.AgentRunMeta(ctx, in.PermissionToken, agentsession.Meta{}).Setup
	return agents.RunResult{Text: "Dạ còn ạ."}, nil
}

func equalStringSets(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	remaining := make(map[string]int, len(left))
	for _, value := range left {
		remaining[value]++
	}
	for _, value := range right {
		remaining[value]--
		if remaining[value] < 0 {
			return false
		}
	}
	return true
}
