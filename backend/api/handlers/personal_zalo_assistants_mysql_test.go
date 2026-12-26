package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

// personalZaloStaffChat links user-1 (the workspace owner) and user-2 to a
// personal Zalo channel, and returns a message each of them would send.
func personalZaloStaffChat(t *testing.T, f chatFixture) (models.Channel, func(sender string) personalZaloChatbotRequest) {
	t.Helper()
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, Name: "Zalo", ChannelType: "personal_zalo_import", ExternalID: "99222",
		IsActive: true, Metadata: `{"casual_full_agent_turns":5}`, CredentialsEncrypted: []byte("fixture")}
	rows := []any{&channel}
	for zalo, user := range map[string]string{"99111": "user-1", "99112": "user-2"} {
		rows = append(rows, &models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: channel.ID, UserID: user, ZaloUserID: zalo, Name: user, Status: "active", UpdatedAt: time.Now().Add(-24 * time.Hour)})
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	f.confirm(t, channel.ID, "99111", "user-1")
	f.confirm(t, channel.ID, "99112", "user-2")
	return channel, func(sender string) personalZaloChatbotRequest {
		return personalZaloChatbotRequest{SchemaVersion: personalZaloDirectProtocol, TenantID: f.tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender, RequestID: pkg.NewUUID(), MessageID: pkg.NewUUID(), Text: "ok em", SentAt: time.Now()}
	}
}

// A staff member runs their assistants from their 1:1 chat on personal Zalo,
// answered as Chatbot or as Internbot; for everyone else the turn is signed
// and prompted as before assistants existed.
func TestPersonalZaloAssistantsMySQL(t *testing.T) {
	f := newChatFixture(t)
	_, message := personalZaloStaffChat(t, f)
	f.ok(t, "user-2", "m0", agents.ToolSaveMyAssistant, map[string]any{"name": "Số liệu", "instructions": "x"})
	flow := engine.LangflowConfig{APIURL: "https://langflow.test", APIKey: "k", FlowID: "private", PublicFlowID: "public",
		APIKeySource: engine.LangflowSourceTenant, FlowIDSource: engine.LangflowSourceTenant, PublicFlowIDSource: engine.LangflowSourceTenant}
	staff := personalZaloERPIdentity{ID: "staff-2", AgentType: agents.TierPrivate, StaffUserID: "user-2"}
	prepare := func(req personalZaloChatbotRequest, identity personalZaloERPIdentity, draft bool) (personalZaloDirectGrant, *engine.GroupPermissionContext) {
		t.Helper()
		grant, err := preparePersonalZaloDirectGrant(t.Context(), f.cfg, req, identity, flow, "s", nil, agentstest.Plan("Hỗ trợ nhân viên."), draft)
		if err != nil {
			t.Fatal(err)
		}
		p, err := engine.VerifyPermissionToken(grant.permission, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		return grant, p
	}

	req := message("99112")
	for _, draft := range []bool{false, true} {
		grant, p := prepare(req, staff, draft)
		if p.Assistants == nil || p.Assistants.UserID != "user-2" || p.Assistants.TurnID == "" || !strings.Contains(grant.assistants, "- Số liệu") {
			t.Fatalf("draft %v: grant = %+v, prompt %q", draft, p.Assistants, grant.assistants)
		}
		if retry, _ := prepare(req, staff, draft); retry.assistants != grant.assistants || personalZaloAssistants(t.Context(), req, staff).TurnID != p.Assistants.TurnID {
			t.Errorf("draft %v: the message processed again is another turn", draft)
		}
		// The token serves the tools it lists, also once the turn may record
		// (Chatbot) or simulate (Internbot) a complaint.
		grant.simulate = draft
		if err := grant.allowComplaints(t.Context(), stockFixtureSigningKey, req, staff, personalZaloComplaintTarget{}, false); err != nil {
			t.Fatal(err)
		}
		if p, err := engine.VerifyPermissionToken(grant.permission, stockFixtureSigningKey); err != nil || p.Simulate != draft || p.ComplaintStaffID == "" ||
			handleAssistantTool(t.Context(), f.tenant, agents.TierPrivate, p, agents.ToolMyAssistants, nil)["isError"] != false {
			t.Errorf("draft %v: with complaints on, the turn %+v cannot run the assistants (%v)", draft, p, err)
		}
		if out := handleAssistantTool(t.Context(), f.tenant, agents.TierPrivate, p, agents.ToolMyAssistants, nil); out["isError"] != false {
			t.Errorf("draft %v: my_assistants = %v", draft, out)
		}
	}
	if personalZaloAssistants(t.Context(), message("99112"), staff).TurnID == personalZaloAssistants(t.Context(), req, staff).TurnID {
		t.Error("two messages are one turn")
	}

	group := req
	group.ThreadType, group.ThreadID = personalZaloThreadGroup, "5001"
	for name, c := range map[string]struct {
		req      personalZaloChatbotRequest
		identity personalZaloERPIdentity
	}{
		"in a group":               {group, staff},
		"a customer":               {req, personalZaloERPIdentity{ID: "c1", AgentType: agents.TierPublic}},
		"an unlinked sender":       {message("99999"), staff},
		"a thread of someone else": {func() personalZaloChatbotRequest { r := req; r.ThreadID = "99111"; return r }(), staff},
	} {
		if grant, p := prepare(c.req, c.identity, false); p.Assistants != nil || grant.assistants != "" || slices.ContainsFunc(p.AgentTools, agents.IsAssistantTool) {
			t.Errorf("%s: grant = %+v, prompt %q, tools %v", name, p.Assistants, grant.assistants, p.AgentTools)
		}
	}

	// Without the right, or with the company's agents off, nothing differs
	// but what the grant adds.
	withGrant, withPermission := prepare(req, staff, false)
	f.member(t, "user-2", managerGrant)
	without, plain := prepare(req, staff, false)
	if plain.Assistants != nil || without.assistants != "" {
		t.Fatalf("granted without the right: %+v", plain.Assistants)
	}
	if want := withPermission.AgentTools[:len(withPermission.AgentTools)-len(agents.AssistantTools)]; !slices.Equal(plain.AgentTools, want) {
		t.Errorf("other tools = %v, want %v", plain.AgentTools, want)
	}
	if without.prompt != withGrant.prompt || without.replyGuide != withGrant.replyGuide || without.staffMemory != withGrant.staffMemory || without.flowID != withGrant.flowID {
		t.Error("the grant changed the rest of the turn")
	}
	f.member(t, "user-2", personalGrant)
	if err := agents.SetEnabled(t.Context(), f.tenant, "user-1", false); err != nil {
		t.Fatal(err)
	}
	for _, sender := range []string{"99111", "99112"} {
		if grant := personalZaloAssistants(t.Context(), message(sender), staff); grant != nil {
			t.Errorf("%s granted while the agents are off", sender)
		}
	}
}

// The 1:1 classifier knows the sender's assistants and what they ask, so
// "ok em" can reach them; for a colleague without the right it reads what it
// always did.
func TestPersonalZaloAssistantsInClassifierMySQL(t *testing.T) {
	f := newChatFixture(t)
	channel, message := personalZaloStaffChat(t, f)
	f.ok(t, "user-2", "m0", agents.ToolSaveMyAssistant, map[string]any{"name": "Thư ký", "instructions": "x"})
	var asked []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprint(body.Messages[0].Content))
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "openai/classifier",
			"choices": []any{map[string]any{"message": map[string]any{"content": `{"label":"CASUAL"}`}}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 3}})
	}))
	t.Cleanup(provider.Close)
	for key, value := range map[string]string{ai.ProviderAPIKeySettingKey("openrouter"): "key", ai.ProviderBaseURLSettingKey("openrouter"): provider.URL + "/v1",
		engine.AITaskModelSettingPrefix + engine.PromptIntentClassifier: `{"provider":"openrouter","model":"openai/classifier"}`} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	staff := personalZaloERPIdentity{ID: "staff-2", AgentType: agents.TierPrivate, StaffUserID: "user-2"}
	check := func() string {
		t.Helper()
		asked = nil
		if got := personalZaloDirectSmallTalk(t.Context(), channel, personalZaloSessionConfig{}, message("99112"), staff, personalZaloSenderRule(t.Context(), message("99112"), staff)); got.Label != "CASUAL" || len(asked) != 1 {
			t.Fatalf("small talk = %+v after %d calls", got, len(asked))
		}
		return asked[0]
	}
	with := check()
	// So does the check for a complaint nobody recorded, after the reply.
	workers.PersonalZaloComplaintNeedsHandover(t.Context(), f.tenant, "giao Thư ký soạn thư xin lỗi", personalZaloSenderRule(t.Context(), message("99112"), staff))
	if asked[len(asked)-1] != with {
		t.Errorf("the complaint check reads %q", asked[len(asked)-1])
	}
	f.member(t, "user-2", managerGrant)
	without := check()
	rule, ok := strings.CutPrefix(with, without)
	if !ok || !strings.Contains(rule, engine.TaskPromptText(f.tenant, engine.PromptMyAssistantsIntent)) || !strings.Contains(rule, "- Thư ký") {
		t.Errorf("the classifier reads %q beside its prompt", rule)
	}
}

// A reply waits its turn at the gateway: one that tells of the assistants goes
// out only while the account is still the person who confirmed it. Chatbot and
// Internbot replies to staff pass the same check.
func TestPersonalZaloAssistantsReplyRecheckMySQL(t *testing.T) {
	f := newChatFixture(t)
	channel, message := personalZaloStaffChat(t, f)
	req := message("99112")
	const reply = "Trợ lý Số liệu báo: 12 đơn."
	send := func(grant *engine.AssistantsGrant) int {
		t.Helper()
		written := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(written)
		writePersonalZaloDirectReply(c, f.cfg.EncryptionKey, req, gin.H{"reply": reply}, personalZaloERPIdentity{}, personalZaloDirectGrant{assistantsGrant: grant})
		var out struct {
			Token string `json:"delivery_token"`
		}
		if err := json.Unmarshal(written.Body.Bytes(), &out); err != nil || out.Token == "" {
			t.Fatalf("reply = %s, %v", written.Body, err)
		}
		check := req
		check.DeliveryToken, check.DeliveryPart, check.DeliveryDigest = out.Token, "text", personalZaloIdentityDigest(reply)
		checked := httptest.NewRecorder()
		c, _ = gin.CreateTestContext(checked)
		checkPersonalZaloDelivery(c, t.Context(), f.cfg.EncryptionKey, channel, check, nil)
		return c.Writer.Status()
	}
	grant := personalZaloAssistants(t.Context(), req, personalZaloERPIdentity{ID: "staff-2", AgentType: agents.TierPrivate})
	if grant == nil || grant.ChatID == "" {
		t.Fatalf("grant = %+v", grant)
	}
	if code := send(grant); code != http.StatusOK {
		t.Errorf("reply to the person themselves = %d", code)
	}
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("channel_id = ? AND zalo_user_id = ?", channel.ID, "99112").Update("user_id", "user-1").Error; err != nil {
		t.Fatal(err)
	}
	if code := send(grant); code != http.StatusNoContent {
		t.Errorf("after the account was linked to someone else = %d", code)
	}
	if code := send(nil); code != http.StatusOK {
		t.Errorf("a reply without assistants = %d", code)
	}
}
