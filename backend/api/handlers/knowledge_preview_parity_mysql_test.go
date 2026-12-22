package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestKnowledgeChatPreviewUsesOATeamAndKnowledgeScopeMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	runtime := &consoleRuntime{text: "Dạ, em chưa có thông tin xác nhận loại thẻ này ạ."}
	previousRuntime, _ := agents.RuntimeFor(agents.RuntimeNative)
	agents.RegisterRuntime(agents.RuntimeNative, runtime)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, previousRuntime) })

	saveAgent := func(key, prompt string, tags []string) agents.Agent {
		t.Helper()
		a, err := agents.SaveAgent(ctx, tenant, "admin", agents.Agent{
			Key: key, Name: key, Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini",
			Audience: agents.AudienceCustomer, IsActive: true, SystemPrompt: prompt,
			Tools: []string{knowledgeMCPToolName, "lookup_order"}, KnowledgeTags: tags,
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	saveTeam := func(name string, a agents.Agent) agents.Team {
		t.Helper()
		team, err := agents.SaveTeam(ctx, tenant, "admin", agents.TeamInput{
			Name: name, DefaultAgentID: a.ID, Members: []agents.MemberInput{{AgentID: a.ID, Enabled: true}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return team
	}
	defaultAgent := saveAgent("mac-dinh", "Giọng văn chung.", nil)
	const specialistPrompt = "Trả lời ngắn về trải nghiệm tại cửa hàng."
	const specialistTag = "thanh toán"
	specialist := saveAgent("cua-hang", specialistPrompt, []string{specialistTag})
	defaultTeam := saveTeam("Bộ điều phối mặc định", defaultAgent)
	storeTeam := saveTeam("Bộ điều phối cửa hàng", specialist)
	if err := agents.SetDefaultTeam(ctx, tenant, defaultTeam.ID); err != nil {
		t.Fatal(err)
	}
	if err := agents.SetEnabled(ctx, tenant, "admin", true); err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, Name: "OA cửa hàng", ChannelType: "zalo_oa",
		ExternalID: pkg.NewUUID(), IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte{1},
	}
	if err := db.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.DB.Delete(&channel).Error; err != nil {
			t.Error(err)
		}
	})
	if err := agents.SetChannelTeam(ctx, tenant, channel.ID, storeTeam.ID); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_SECRET", knowledgePreviewTestKey)
	t.Setenv("ENCRYPTION_KEY", knowledgePreviewTestKey)
	t.Setenv("DB_PASSWORD", "fixture")
	handler := NewKnowledgeChatPreview(&config.Config{EncryptionKey: knowledgePreviewTestKey})

	// Reusing a client session ID across a different OA scope must not reuse
	// the model's history. Omitted channel selection uses the default team.
	request := map[string]any{
		"question":   "Bên mình thanh toán bằng thẻ Visa được không ạ?",
		"agent_type": "public", "session_id": "84e7d2e2-f973-40ba-8665-74ac77dd45fd",
	}
	w, out := agentsTestRequest(t, handler, http.MethodPost, "", tenant, "member", request)
	if w.Code != http.StatusOK || out["answer"] != runtime.text || len(runtime.inputs) != 1 {
		t.Fatalf("default preview = %d %s, runtime calls = %d", w.Code, w.Body, len(runtime.inputs))
	}
	defaultRun := runtime.inputs[0]
	if defaultRun.Agent.Key != defaultAgent.Key {
		t.Fatalf("default preview chose %s, want %s", defaultRun.Agent.Key, defaultAgent.Key)
	}
	request["channel_id"] = channel.ID
	w, out = agentsTestRequest(t, handler, http.MethodPost, "", tenant, "member", request)
	if w.Code != http.StatusOK || out["answer"] != runtime.text || len(runtime.inputs) != 2 {
		t.Fatalf("OA preview = %d %s, runtime calls = %d", w.Code, w.Body, len(runtime.inputs))
	}
	oaRun := runtime.inputs[1]
	if oaRun.Agent.Key != specialist.Key || oaRun.Tier != agents.TierPublic || defaultRun.SessionID == oaRun.SessionID {
		t.Fatalf("OA preview used unexpected agent, tier or session: agent=%s tier=%s", oaRun.Agent.Key, oaRun.Tier)
	}
	if !strings.Contains(oaRun.SystemPrompt, specialistPrompt) || !strings.Contains(oaRun.SystemPrompt, engine.KnowledgeGroundingPrompt) {
		t.Fatalf("OA preview did not combine the selected agent's prompt with document grounding")
	}
	if !strings.Contains(oaRun.SystemPrompt, engine.TaskPromptText(tenant, engine.PromptZaloFollowUp)) {
		t.Fatal("OA preview on a native agent lacks the shared reply rules")
	}
	scope, err := engine.VerifyPermissionToken(oaRun.PermissionToken, knowledgePreviewTestKey)
	if err != nil {
		t.Fatal(err)
	}
	if !scope.DryRun || scope.TenantID != tenant || scope.ChannelID != channel.ID || scope.AgentType != agents.TierPublic ||
		scope.AgentKey != specialist.Key || !slices.Equal(scope.KnowledgeTags, []string{specialistTag}) ||
		!scope.ToolAllowed(knowledgeMCPToolName) || len(scope.Groups) != 0 || scope.CustomerCode != "" {
		t.Fatalf("OA preview used unexpected knowledge scope: %+v", scope)
	}
	if got := resolveKnowledgePreviewAgent(knowledgePreviewTestKey, tenant, oaRun.AgentToken); got != agents.TierPublic {
		t.Fatalf("OA preview knowledge token tier = %q", got)
	}
	previousKnowledge := knowledge.Default()
	knowledge.SetDefault(knowledge.NewService(nil, nil))
	t.Cleanup(func() { knowledge.SetDefault(previousKnowledge) })
	t.Cleanup(func() {
		for _, m := range []any{&models.KnowledgeChunk{}, &models.KnowledgeDocument{}} {
			if err := db.DB.Where("tenant_id = ?", tenant).Delete(m).Error; err != nil {
				t.Error(err)
			}
		}
	})
	for _, source := range []struct{ title, audience, tag, content string }{
		{"Phương thức công khai", knowledge.AudiencePublic, specialistTag, "Cửa hàng nhận thanh toán qua chuyển khoản."},
		{"Tài liệu ngoài tag", knowledge.AudiencePublic, "khuyến mãi", "Thanh toán sớm nhận quà tặng."},
		{"Tài liệu nội bộ", knowledge.AudienceInternal, specialistTag, "Thanh toán nhân viên áp dụng hạn mức riêng."},
	} {
		doc := models.KnowledgeDocument{
			ID: pkg.NewUUID(), TenantID: tenant, Title: source.title, Audience: source.audience,
			Tags: models.KnowledgeTagList{source.tag}, Status: knowledge.StatusReady, Enabled: true, ChunkCount: 1,
		}
		if err := db.DB.Create(&doc).Error; err != nil {
			t.Fatal(err)
		}
		chunk := models.KnowledgeChunk{ID: pkg.NewUUID(), TenantID: tenant, DocumentID: doc.ID, Content: source.content}
		if err := db.DB.Create(&chunk).Error; err != nil {
			t.Fatal(err)
		}
	}
	const search = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"thanh toán"}}}`
	found := callKnowledgePreviewMCPWithPermission(t, tenant, oaRun.AgentToken, oaRun.PermissionToken, search)
	result, _ := json.Marshal(found)
	if !strings.Contains(string(result), "chuyển khoản") || strings.Contains(string(result), "quà tặng") || strings.Contains(string(result), "hạn mức riêng") {
		t.Fatalf("preview search did not restrict documents by tag and customer audience: %s", result)
	}
	const callOrder = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_order","arguments":{}}}`
	// A saved Langflow MCP server can supply a regular agent token instead of
	// the sandbox's knowledge token. The signed scope must still block ERP.
	const staticToken = "public-fixture-mcp-token"
	if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_agent_erp_token_public", ValuePlain: staticToken}).Error; err != nil {
		t.Fatal(err)
	}
	const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for _, token := range []string{oaRun.AgentToken, staticToken} {
		listed := callKnowledgePreviewMCPWithPermission(t, tenant, token, oaRun.PermissionToken, listTools)
		body, _ := listed["result"].(map[string]any)
		tools, _ := body["tools"].([]any)
		// This agent has no bound guide. MCP must hide playbook and ERP tools.
		if scope.AgentGuideID != "" || len(tools) != 1 || !strings.Contains(string(mustJSON(t, tools)), `"name":"search_knowledge"`) {
			t.Fatalf("document-only tool discovery: %v", listed)
		}
		denied := callKnowledgePreviewMCPWithPermission(t, tenant, token, oaRun.PermissionToken, callOrder)
		if !strings.Contains(string(mustJSON(t, denied)), "tool_not_allowed") {
			t.Fatalf("read-only tool scope allowed ERP: %v", denied)
		}
	}

	w, _ = agentsTestRequest(t, handler, http.MethodPost, "", pkg.NewUUID(), "owner", request)
	if w.Code < http.StatusBadRequest || w.Code >= http.StatusInternalServerError || len(runtime.inputs) != 2 {
		t.Fatalf("cross-tenant OA preview = %d %s, runtime calls = %d", w.Code, w.Body, len(runtime.inputs))
	}
	request["agent_type"] = "private"
	w, _ = agentsTestRequest(t, handler, http.MethodPost, "", tenant, "member", request)
	if w.Code != http.StatusForbidden || len(runtime.inputs) != 2 {
		t.Fatalf("member preview as staff = %d %s, runtime calls = %d", w.Code, w.Body, len(runtime.inputs))
	}
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Personal", ChannelType: "personal_zalo_import", ExternalID: "12889", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte{1}}
	if err := db.DB.Create(&personal).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Delete(&personal) })
	if err := agents.SetChannelTeam(ctx, tenant, personal.ID, storeTeam.ID); err != nil {
		t.Fatal(err)
	}
	request["channel_id"] = personal.ID
	request["agent_type"] = "public"
	w, _ = agentsTestRequest(t, handler, http.MethodPost, "", tenant, "member", request)
	if w.Code != http.StatusOK || len(runtime.inputs) != 3 {
		t.Fatalf("personal preview: %d %s", w.Code, w.Body)
	}
	signed, err := engine.VerifyPermissionToken(runtime.inputs[2].PermissionToken, knowledgePreviewTestKey)
	if err != nil || !signed.PersonalZalo || !signed.DryRun || signed.ChannelID != personal.ID || signed.AgentKey != scope.AgentKey || !slices.Equal(signed.KnowledgeTags, scope.KnowledgeTags) || signed.ToolAllowed("lookup_order") {
		t.Fatalf("personal sandbox scope: %+v, %v", signed, err)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
