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
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A verified 1:1 personal Zalo turn takes the answering agent's prompt and
// flow, never the AI Engine prompts.
func TestPersonalZaloDirectGrantUsesAgent(t *testing.T) {
	ctx := context.Background()
	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", SenderID: "456", ThreadType: personalZaloThreadUser}
	settings := map[string]models.AppSetting{
		"ai_engine_system_prompt":          {ValuePlain: "Prompt khách."},
		"ai_engine_system_prompt_internal": {ValuePlain: "Prompt nội bộ."},
	}
	flow := engine.LangflowConfig{
		APIURL: "https://langflow.test", APIKey: "k", FlowID: "private", PublicFlowID: "public",
		APIKeySource: engine.LangflowSourceTenant, FlowIDSource: engine.LangflowSourceTenant, PublicFlowIDSource: engine.LangflowSourceTenant,
	}
	customer := personalZaloERPIdentity{ID: "c1", AgentType: "public"}
	staff := personalZaloERPIdentity{ID: "s1", AgentType: "private"}

	grant, err := preparePersonalZaloDirectGrant(ctx, cfg, req, staff, flow, "s", settings, agentstest.Plan("Hỗ trợ nhân viên."), false)
	if err != nil || grant.prompt != "Hỗ trợ nhân viên." || grant.flowID != "private" {
		t.Fatalf("staff grant = %+v %v", grant, err)
	}
	// Without an agent there is nothing to say and no tool to call.
	grant, err = preparePersonalZaloDirectGrant(ctx, cfg, req, customer, flow, "s", settings, agents.Plan{Mode: agents.ModeSilent}, false)
	if err != nil || grant.prompt != "" || grant.permission != "" || grant.showImages || grant.productAdvice {
		t.Fatalf("grant without an agent = %+v %v", grant, err)
	}

	plan := func(flowID string) agents.Plan {
		return agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{
			Team: agents.Team{PersonaPrompt: "Xưng em."},
			Agent: agents.Agent{Key: "cong-no", Audience: agents.AudienceCustomer, SystemPrompt: "Tra công nợ.", LangflowFlowID: flowID,
				Tools: []string{"search_knowledge"}, KnowledgeTags: []string{"công nợ"}},
		}}
	}
	grant, err = preparePersonalZaloDirectGrant(ctx, cfg, req, customer, flow, "s", settings, plan("debt-flow"), false)
	if err != nil || !strings.HasPrefix(grant.prompt, "CÁCH LÀM VIỆC") || !strings.HasSuffix(grant.prompt, "Xưng em.\n\nTra công nợ.") || grant.flowID != "debt-flow" ||
		grant.permission == "" || grant.agentToken == "" || grant.advicePermissions != nil || grant.turnID != "" {
		t.Fatalf("agent grant = %+v %v", grant, err)
	}
	permission, err := engine.VerifyPermissionToken(grant.permission, stockFixtureSigningKey)
	if err != nil || permission.AgentKey != "cong-no" || len(permission.KnowledgeTags) != 1 || permission.KnowledgeTags[0] != "công nợ" ||
		len(permission.Groups) != 0 || permission.CustomerCode != "" {
		t.Fatalf("specialist-only permission = %+v %v", permission, err)
	}
	// Rules follow the agent's tools: documents yes, products no.
	if !grant.showImages || grant.productAdvice {
		t.Errorf("debt agent rules: images %t, product advice %t", grant.showImages, grant.productAdvice)
	}
	noDocs := plan("debt-flow")
	noDocs.Selection.Agent.Tools = []string{"lookup_debt"}
	if g, err := preparePersonalZaloDirectGrant(ctx, cfg, req, customer, flow, "s", settings, noDocs, false); err != nil || g.showImages || g.productAdvice {
		t.Errorf("agent without documents: images %t, product advice %t, %v", g.showImages, g.productAdvice, err)
	}
	stock := plan("debt-flow")
	stock.Selection.Agent.Tools = []string{"search_products"}
	// On demand, the product advice rules are a guide, not a prompt block.
	if g, err := preparePersonalZaloDirectGrant(ctx, cfg, req, customer, flow, "s", settings, stock, false); err != nil || g.productAdvice || !g.guidesOnDemand {
		t.Errorf("on-demand product agent: product advice %t, guides on demand %t, %v", g.productAdvice, g.guidesOnDemand, err)
	}
	stock.Selection.Agent.Options.InlineGuides = true
	if g, err := preparePersonalZaloDirectGrant(ctx, cfg, req, customer, flow, "s", settings, stock, false); err != nil || !g.productAdvice || g.guidesOnDemand {
		t.Errorf("inline product agent: product advice %t, %v", g.productAdvice, err)
	}
	grant, err = preparePersonalZaloDirectGrant(ctx, cfg, req, customer, flow, "s", settings, plan(""), false)
	if err != nil || grant.flowID != "public" {
		t.Fatalf("agent without its own flow must use the tier flow: %+v %v", grant, err)
	}
	// A customer turn never runs on the staff flow, whoever configured it.
	grant, err = preparePersonalZaloDirectGrant(ctx, cfg, req, customer, flow, "s", settings, plan("private"), false)
	if err != nil || grant.flowID != "" {
		t.Fatalf("customer agent on the staff flow = %+v %v", grant, err)
	}
}

func TestPersonalZaloAgentScopeForGroupAndGuestDraft(t *testing.T) {
	// Exercise guest prompts with their defaults, independent of other tests' DB fixtures.
	previousDB := db.DB
	db.DB = nil
	t.Cleanup(func() { db.DB = previousDB })

	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadGroup,
		ThreadID: "group-1", SenderID: "sender-1",
	}
	plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agents.Agent{
		ID: "agent", Key: "bao-hanh", Tools: []string{"search_knowledge", "complaint_record"}, KnowledgeTags: []string{"bảo hành"},
	}}}

	signed, permissionToken, agentToken, err := personalZaloAgentScope(cfg, req, "public", plan, true)
	if err != nil || permissionToken == "" || agentToken == "" {
		t.Fatalf("group/draft scope = %q %q %v", permissionToken, agentToken, err)
	}
	permission, err := engine.VerifyPermissionToken(permissionToken, stockFixtureSigningKey)
	if err != nil || permission.AgentKey != "bao-hanh" || !permission.DryRun || !permission.PersonalZalo ||
		len(permission.Groups) != 0 || permission.CustomerCode != "" || len(permission.KnowledgeTags) != 1 ||
		permission.AgentGuideID != "" || !slices.Equal(permission.AgentTools, []string{"search_knowledge"}) {
		t.Fatalf("group/draft permission = %+v %v", permission, err)
	}
	// The prompt follows the grant as signed.
	if !slices.Equal(signed.AgentTools, permission.AgentTools) || signed.AgentGuideID != "" || !signed.GroupChat {
		t.Fatalf("returned scope = %+v, signed %+v", signed, permission)
	}
	directReq := req
	directReq.ThreadType = personalZaloThreadUser
	_, directToken, _, err := personalZaloAgentScope(cfg, directReq, "public", plan, true)
	if err != nil {
		t.Fatal(err)
	}
	directPermission, err := engine.VerifyPermissionToken(directToken, stockFixtureSigningKey)
	if err != nil || directPermission.AgentGuideID != "" || !slices.Equal(directPermission.AgentTools, []string{"search_knowledge"}) {
		t.Fatalf("direct guest draft permission = %+v %v", directPermission, err)
	}
	_, silentToken, _, err := personalZaloAgentScope(cfg, req, "public", agents.Plan{Mode: agents.ModeSilent}, true)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := engine.VerifyPermissionToken(silentToken, stockFixtureSigningKey); err != nil || p.ToolAllowed("search_knowledge") {
		t.Fatalf("scope without an agent = %+v %v", p, err)
	}
	if _, _, _, err := personalZaloAgentScope(&config.Config{}, req, "public", plan, true); err == nil {
		t.Fatal("specialist scope must fail closed without a signing key")
	}

	var sentPermission, sentAgentToken, sentPrompt string
	flowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-fixture","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		var input struct {
			Tweaks map[string]any `json:"tweaks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Errorf("decode draft request: %v", err)
		}
		sentPermission, _ = input.Tweaks["permission_token"].(string)
		sentAgentToken = r.Header.Get("X-Langflow-Global-Var-CQA_ERP_AGENT_TOKEN")
		if agent, ok := input.Tweaks["Agent-fixture"].(map[string]any); ok {
			sentPrompt, _ = agent["system_prompt"].(string)
		}
		_, _ = fmt.Fprint(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":"draft ok"}}}]}]}`)
	}))
	t.Cleanup(flowServer.Close)
	flow := engine.LangflowConfig{
		APIURL: flowServer.URL, APIKey: "tenant-key", FlowID: "private", PublicFlowID: "public",
		APIKeySource: engine.LangflowSourceTenant, PublicFlowIDSource: engine.LangflowSourceTenant,
	}
	client := engine.NewLangflowClient(cfg)
	result, err := engine.RunPersonalZaloGuest(context.Background(), client, flow, cfg.EncryptionKey,
		req.TenantID, "group-draft", "soạn câu trả lời", permissionToken, "Viết ngắn gọn.", "", "", false, true, plan.GuestTurn(&signed, false).Rules)
	if err != nil || result.Text != "draft ok" || sentPermission != permissionToken ||
		resolveKnowledgePreviewAgent(cfg.EncryptionKey, req.TenantID, sentAgentToken) != "public" {
		t.Fatalf("draft specialist scope was not propagated: result=%+v permission=%q token=%q err=%v",
			result, sentPermission, sentAgentToken, err)
	}
	if !strings.Contains(sentPrompt, engine.KnowledgeImageMarker) ||
		strings.Count(sentPrompt, "## Khi lượt chat chưa thể tra cứu khuyến mãi B2B") != 1 ||
		!strings.Contains(sentPrompt, "xác minh hoặc liên kết mã đại lý") ||
		strings.Contains(sentPrompt, "TƯ VẤN TÍNH NĂNG SẢN PHẨM") {
		t.Fatalf("documents-only draft prompt = %q", sentPrompt)
	}
}

// On personal Zalo the coordinator reads the message addressed to the bot
// and picks among the team's agents; a turn with no text keeps the agent.
func TestRoutePersonalZaloAgent(t *testing.T) {
	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", SenderID: "456", ThreadType: personalZaloThreadUser, Text: "còn nợ bao nhiêu?"}
	team := agents.Team{ID: "team", DefaultAgentID: "a1", Members: []agents.Agent{
		{ID: "a1", Key: "kho", Name: "Bot kho", Audience: agents.AudienceCustomer, IsActive: true},
		{ID: "a2", Key: "cong-no", Name: "Bot công nợ", Audience: agents.AudienceCustomer, IsActive: true},
	}}
	sel, _ := team.Pick(agents.AudienceCustomer)
	start := agents.Plan{Mode: agents.ModeAgent, Selection: sel}
	// No database or Redis: the default coordinator prompt, nothing kept.
	savedDB, savedRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = nil, nil
	t.Cleanup(func() { db.DB, db.RedisClient = savedDB, savedRedis })
	var inputs []string
	previous := agentRouterAsk
	agentRouterAsk = func(*config.Config, string) agents.AskFunc {
		return func(_ context.Context, _, input string) (string, error) {
			inputs = append(inputs, input)
			return `{"agent":"cong-no"}`, nil
		}
	}
	t.Cleanup(func() { agentRouterAsk = previous })

	if plan := routePersonalZaloAgent(context.Background(), cfg, req, agents.TierPrivate, start, 30); plan.Selection.Agent.Key != "cong-no" ||
		len(inputs) != 1 || inputs[0] != agents.RouterInput(req.Text) {
		t.Fatalf("routed plan = %+v inputs %q", plan.Selection, inputs)
	}
	req.Text = "  "
	if plan := routePersonalZaloAgent(context.Background(), cfg, req, agents.TierPrivate, start, 30); plan.Selection.Agent.Key != "kho" || len(inputs) != 1 {
		t.Fatalf("image-only turn was routed: %+v", plan.Selection)
	}
	req.Text = "còn nợ bao nhiêu?"
	silent := agents.Plan{Mode: agents.ModeSilent, Selection: sel}
	if plan := routePersonalZaloAgent(context.Background(), cfg, req, agents.TierPrivate, silent, 30); plan.Mode != agents.ModeSilent || len(inputs) != 1 {
		t.Fatalf("a turn without an agent was routed: %+v", plan)
	}
}
