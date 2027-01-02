package handlers

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

type answerModel struct {
	requests []ai.ToolChatRequest
	// asked is what the last run is listed by on the sessions page.
	asked string
}

func (m *answerModel) ChatWithTools(ctx context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	m.requests = append(m.requests, req)
	m.asked, _ = agentsession.AskFrom(ctx)
	return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: "Dạ em kiểm tra giúp anh/chị ạ.", InputTokens: 100, OutputTokens: 9}}, nil
}

// installNativeRuntime installs the native runtime with the in-process ERP
// MCP server and model as the agent's model.
func installNativeRuntime(t *testing.T, model ai.ToolCaller) {
	t.Helper()
	previous, had := agents.RuntimeFor(agents.RuntimeNative)
	agents.RegisterRuntime(agents.RuntimeNative, &native.Runtime{
		Tools: native.MCPClient{Handler: ERPMCPHandler()},
		Models: func(context.Context, string, string, string) (native.Model, error) {
			return native.Model{Client: model, Provider: "openai", Model: "gpt-5-mini"}, nil
		},
	})
	t.Cleanup(func() {
		if had {
			agents.RegisterRuntime(agents.RuntimeNative, previous)
		} else {
			agents.RegisterRuntime(agents.RuntimeNative, nil)
		}
	})
}

func nativePlan(tools ...string) agents.Plan {
	return agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{
		Team: agents.Team{PersonaPrompt: "Xưng em."},
		Agent: agents.Agent{
			TenantID: "tenant", Key: "kho", Audience: agents.AudienceCustomer, IsActive: true,
			Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini",
			SystemPrompt: "Trả lời về hàng hoá.", Tools: tools,
		},
	}}
}

// A native agent answers a personal Zalo group with its own model, even
// with no Langflow configured: it reads the gateway's recent messages from
// the prompt, and the group's tokens give it only the documents it may
// read, never its ERP tools (a group chat has no ERP grant).
func TestPersonalZaloNativeAgentAnswersGroup(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	savedDB, savedRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = nil, nil
	t.Cleanup(func() { db.DB, db.RedisClient = savedDB, savedRedis })
	model := &answerModel{}
	installNativeRuntime(t, model)

	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	bot := newPersonalZaloAI(cfg)
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadGroup, ThreadID: "group-1",
		SenderID: "sender-1", MessageID: "m1", Text: "Mũ DOGO còn không em?",
	}
	plan := nativePlan("search_knowledge", "inventory_by_sku", "lookup_debt")
	result, err := bot.generate(context.Background(), context.Background(), models.Channel{ID: "channel", TenantID: "tenant"}, req,
		map[string]models.AppSetting{}, personalZaloAIOptions{
			scope: "pz-scope", plan: plan, canHandover: true,
			conversation: "<tin_gan_day>\n10:01 Nhân viên: Shop vừa nhập DOGO\n</tin_gan_day>",
		})
	if err != nil || result.reply != "Dạ em kiểm tra giúp anh/chị ạ." {
		t.Fatalf("result = %+v %v", result, err)
	}
	if len(model.requests) != 1 {
		t.Fatalf("model calls = %d", len(model.requests))
	}
	sent := model.requests[0]
	var names []string
	for _, tool := range sent.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "search_knowledge" {
		t.Fatalf("group tools = %v, want documents only", names)
	}
	if !strings.Contains(sent.System, "Trả lời về hàng hoá.") || !strings.Contains(sent.System, "Shop vừa nhập DOGO") {
		t.Fatalf("system prompt lacks the agent prompt or recent messages: %q", sent.System)
	}
	last := sent.Messages[len(sent.Messages)-1]
	if last.Role != ai.RoleUser || !strings.Contains(last.Text, req.Text) {
		t.Fatalf("user message = %+v", last)
	}
	if model.asked != req.Text {
		t.Fatalf("the run is listed by %q, want the sender's words", model.asked)
	}

	// An agent without documents gets no tool at all in the group.
	model.requests = nil
	if _, err := bot.generate(context.Background(), context.Background(), models.Channel{ID: "channel", TenantID: "tenant"}, req,
		map[string]models.AppSetting{}, personalZaloAIOptions{scope: "pz-scope", plan: nativePlan("lookup_debt")}); err != nil {
		t.Fatal(err)
	}
	if len(model.requests) != 1 || len(model.requests[0].Tools) != 0 {
		t.Fatalf("debt agent in a group was offered %+v", model.requests[0].Tools)
	}
}

// A verified 1:1 turn answered by a native agent needs no Langflow flow:
// the grant is built for the native runtime with the agent's scope.
func TestPersonalZaloDirectGrantForNativeAgent(t *testing.T) {
	model := &answerModel{}
	installNativeRuntime(t, model)
	ctx := context.Background()
	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", SenderID: "456", ThreadID: "456", ThreadType: personalZaloThreadUser}
	customer := personalZaloERPIdentity{ID: "c1", AgentType: "public"}
	settings := map[string]models.AppSetting{"ai_engine_system_prompt": {ValuePlain: "Prompt khách."}}

	grant, err := preparePersonalZaloDirectGrant(ctx, cfg, req, customer, engine.LangflowConfig{}, "s", settings, nativePlan("search_knowledge"), false)
	if err != nil || grant.flowID != agents.RuntimeNative || grant.agentToken == "" || grant.permission == "" ||
		!strings.HasSuffix(grant.prompt, "Xưng em.\n\nTrả lời về hàng hoá.") || !grant.showImages {
		t.Fatalf("native grant = %+v %v", grant, err)
	}
	permission, err := engine.VerifyPermissionToken(grant.permission, stockFixtureSigningKey)
	if err != nil || permission.AgentKey != "kho" || !permission.PersonalZalo || len(permission.AgentTools) != 2 || !permission.ToolAllowed(agents.ToolReadAgentPlaybook) {
		t.Fatalf("native permission = %+v %v", permission, err)
	}
	// The same turn on Langflow without a flow still has nothing to run.
	langflow, err := preparePersonalZaloDirectGrant(ctx, cfg, req, customer, engine.LangflowConfig{}, "s", settings, agentstest.Plan("Tư vấn."), false)
	if err != nil || langflow.flowID != "" {
		t.Fatalf("Langflow grant without a flow = %+v %v", langflow, err)
	}
	// The runner follows the agent's runtime; an Internbot draft is not
	// kept in the session transcript.
	ai := newPersonalZaloAI(cfg)
	runner, ok := ai.runner(req, customer, nativePlan(), true, nil).(agents.NativeTurn)
	if !ok || !runner.Forget || runner.Tier != agents.TierPublic || runner.Agent.Key != "kho" {
		t.Fatalf("native runner = %+v", runner)
	}
	staff := personalZaloERPIdentity{ID: "s1", AgentType: "private"}
	if runner, _ := ai.runner(req, staff, nativePlan(), false, nil).(agents.NativeTurn); runner.Tier != agents.TierPrivate || runner.Forget {
		t.Fatalf("staff native runner = %+v", runner)
	}
	if _, ok := ai.runner(req, customer, agentstest.Plan("Tư vấn."), false, nil).(*engine.LangflowClient); !ok {
		t.Fatal("an agent on Langflow must run on Langflow")
	}
}

// When every agent that may draft runs native, the Internbot panel does not
// ask for Langflow flows; a team with a Langflow agent still does.
func TestInternbotCapabilitiesNativeAgentsNeedNoFlow(t *testing.T) {
	withoutTenantPrompts(t)
	installNativeRuntime(t, &answerModel{})
	docs := nativePlan("search_knowledge", "search_products").Selection.Agent
	docs.Name = "Tư vấn"
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), engine.LangflowConfig{}, internbotAgentPlan(docs), true)
	if got.Guest.Status != internbotReady || got.Verified.Status != internbotReady || len(got.Verified.Tools) == 0 {
		t.Fatalf("native team = guest %+v verified %+v", got.Guest, got.Verified)
	}
	lf := docs
	lf.Key, lf.Runtime = "lf", agents.RuntimeLangflow
	got = internbotCapabilitiesFor("tenant", internbotTestSettings(true), engine.LangflowConfig{}, internbotAgentPlan(docs, lf), true)
	if got.Guest.Status != internbotKnowledgeNotSet || got.Verified.Status != internbotFlowNotSet {
		t.Fatalf("mixed team = guest %+v verified %+v", got.Guest, got.Verified)
	}
}
