package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Zalo OA and personal Zalo (Chatbot and Internbot) are delivery routes over
// one AI core. These tests pin the places where personal Zalo used to behave
// differently from the OA only because of the channel.

// An Internbot draft is answered by the agent the channel's coordinator
// picks, as a Chatbot reply and an OA turn are.
func TestInternbotDraftRoutesThroughCoordinator(t *testing.T) {
	ai := personalZaloAI{cfg: &config.Config{EncryptionKey: stockFixtureSigningKey, ChatbotSessionTimeout: 30}}
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", SenderID: "456", ThreadID: "789",
		ThreadType: personalZaloThreadGroup, Text: "nhóm mình còn nợ bao nhiêu?"}
	team := agents.Team{ID: "team", DefaultAgentID: "a1", Members: []agents.Agent{
		{ID: "a1", Key: "kho", Name: "Bot kho", Audience: agents.AudienceCustomer, IsActive: true},
		{ID: "a2", Key: "cong-no", Name: "Bot công nợ", Audience: agents.AudienceCustomer, IsActive: true},
	}}
	sel, _ := team.Pick(agents.AudienceCustomer)
	start := agents.Plan{Mode: agents.ModeAgent, Selection: sel}
	savedDB, savedRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = nil, nil
	t.Cleanup(func() { db.DB, db.RedisClient = savedDB, savedRedis })
	calls := 0
	previous := agentRouterAsk
	agentRouterAsk = func(*config.Config, string) agents.AskFunc {
		return func(context.Context, string, string) (string, error) {
			calls++
			return `{"agent":"cong-no"}`, nil
		}
	}
	t.Cleanup(func() { agentRouterAsk = previous })

	channel := models.Channel{ID: "channel", TenantID: "tenant", Metadata: `{"session_timeout_minutes":12}`}
	if plan := ai.routeDraftAgent(t.Context(), channel, req, agents.TierPrivate, start); plan.Selection.Agent.Key != "cong-no" || calls != 1 {
		t.Fatalf("draft plan = %+v after %d coordinator calls", plan.Selection, calls)
	}
	single := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: team.Members[0]}}
	if plan := ai.routeDraftAgent(t.Context(), channel, req, agents.TierPrivate, single); plan.Selection.Agent.Key != "kho" || calls != 1 {
		t.Fatalf("a single agent was routed: %+v", plan.Selection)
	}
}

// A native agent records complaints in process on personal Zalo, as on the
// OA; only a Langflow flow needs the tenant's own flow and key.
func TestPersonalZaloNativeAgentGetsComplaintGrant(t *testing.T) {
	savedDB := db.DB
	db.DB = nil
	t.Cleanup(func() { db.DB = savedDB })
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100", SenderID: "456",
		ThreadID: "456", ThreadType: personalZaloThreadUser, MessageID: "m1", Text: "Mũ bị nứt"}
	identity := personalZaloERPIdentity{AgentType: agents.TierPublic, ID: "customer", Customer: models.ZaloCustomer{ID: "customer", CustomerCode: "KH01"}}
	flow := engine.LangflowConfig{PublicFlowIDSource: "env", APIKeySource: "env"}

	langflow := personalZaloDirectGrant{flow: flow, flowID: "flow-from-env"}
	if err := langflow.allowComplaints(t.Context(), stockFixtureSigningKey, req, identity, personalZaloComplaintTarget{}, false); err != nil ||
		langflow.permission != "" || langflow.complaintGuide != "" {
		t.Fatalf("a shared Langflow flow got the complaint grant: %+v err=%v", langflow, err)
	}

	native := personalZaloDirectGrant{flow: flow, flowID: agents.RuntimeNative}
	if err := native.allowComplaints(t.Context(), stockFixtureSigningKey, req, identity, personalZaloComplaintTarget{}, false); err != nil {
		t.Fatal(err)
	}
	p, err := engine.VerifyPermissionToken(native.permission, stockFixtureSigningKey)
	if err != nil || !p.Complaints || p.ComplaintTurnID != personalZaloComplaintTurnID(req) || native.complaintGuide == "" {
		t.Fatalf("native agent complaint grant = %+v err=%v guide=%q", p, err, native.complaintGuide)
	}
}

// A personal Zalo group linked to a CRM group files a Chatbot complaint
// under the group and its mã KH, as the OA does for a CRM group's members
// and as the Internbot simulation already did.
func TestPersonalZaloChatbotFilesCRMGroupComplaintUnderGroupMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	testRedis(t)
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })
	orig := recordComplaint
	var recorded []customercases.Report
	recordComplaint = func(_ context.Context, r customercases.Report) (customercases.Outcome, error) {
		recorded = append(recorded, r)
		return customercases.Outcome{Action: customercases.ActionCreated, StaffNotified: true}, nil
	}
	t.Cleanup(func() { recordComplaint = orig })

	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "true", CreatedAt: now, UpdatedAt: now})
	if err := db.DB.Create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "100", Name: "Zalo", IsActive: true,
		PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("x"),
		Metadata: `{"complaint_cases":true,"personal_zalo_group_reply_enabled":true}`, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, ZaloGroupID: "123",
		Name: "CRM dealer", CustomerCode: "KH01"}
	if err := db.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	// The bot answers only in groups staff approved on this account.
	if err := db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: channel, AccountExternalID: "100", ThreadType: "group",
		ThreadID: group.ZaloGroupID, DisplayName: group.Name, Status: "approved", Present: true, FirstSeenAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("channel_id = ?", channel).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.AppSetting{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel, AccountExternalID: "100", SenderID: "456",
		ThreadID: group.ZaloGroupID, ThreadType: personalZaloThreadGroup, MessageID: "m1", Text: "Mũ giao bị nứt"}
	// The access the turn arrived with, as the chatbot handler binds it.
	var latest models.Channel
	if err := db.DB.Take(&latest, "id = ?", channel).Error; err != nil {
		t.Fatal(err)
	}
	arrival, err := engine.ResolveZaloGroupAccess(t.Context(), latest, group.ZaloGroupID, req.SenderID)
	if err != nil || !arrival.Allowed {
		t.Fatalf("arrival access: %+v %v", arrival, err)
	}
	bindPersonalGroupHistory(&req, &arrival)
	identity := personalZaloERPIdentity{AgentType: agents.TierPublic, ID: "crm-group:" + group.ID, CRMGroupID: group.ID}
	if p, err := resolvePersonalZaloIdentityPermissions(t.Context(), req, identity); err != nil || !slices.Equal(p.CustomerCodes, []string{"KH01"}) {
		t.Fatalf("ERP grant under the arrival scope: %+v err=%v", p, err)
	}
	grant := personalZaloDirectGrant{flow: engine.LangflowConfig{}, flowID: agents.RuntimeNative}
	if err := grant.allowComplaints(t.Context(), stockFixtureSigningKey, req, identity, personalZaloComplaintTarget{}, false); err != nil {
		t.Fatal(err)
	}
	p, err := engine.VerifyPermissionToken(grant.permission, stockFixtureSigningKey)
	if err != nil || p.Simulate || p.ComplaintCRMGroupID != group.ID || p.ComplaintCustomerCode != "KH01" {
		t.Fatalf("Chatbot grant was not pinned to the CRM group: %+v err=%v", p, err)
	}
	out, _ := json.Marshal(handleComplaintTool(context.Background(), tenant, "public", grant.permission, map[string]json.RawMessage{
		"type": json.RawMessage(`"product_defect"`), "title": json.RawMessage(`"Mũ nứt"`), "detail": json.RawMessage(`"Mũ giao bị nứt"`)}))
	if !strings.Contains(string(out), `\"status\":\"success\"`) || len(recorded) != 1 {
		t.Fatalf("complaint_record: %s (records %d)", out, len(recorded))
	}
	r := recorded[0]
	if r.SubjectType != "group" || r.SubjectID != group.ZaloGroupID || r.CustomerCode != "KH01" || !r.MatchCustomerOnly {
		t.Fatalf("Chatbot complaint scope = %+v", r)
	}
	// The group's case is the group's own: same answer as in a 1:1 chat.
	if !strings.Contains(string(out), `\"action\":\"created\"`) || !strings.Contains(string(out), `\"case\"`) {
		t.Fatalf("a group reply must get the group's case: %s", out)
	}

	// Staff who call the bot in the group get the same pinned grant, without
	// an ERP grant to carry a code, plus the staff guide.
	staff := personalZaloDirectGrant{flow: engine.LangflowConfig{}, flowID: agents.RuntimeNative}
	if err := staff.allowComplaints(t.Context(), stockFixtureSigningKey, req, identity, personalZaloComplaintTarget{}, true); err != nil {
		t.Fatal(err)
	}
	p, err = engine.VerifyPermissionToken(staff.permission, stockFixtureSigningKey)
	if err != nil || p.CustomerCode != "" || p.ComplaintCRMGroupID != group.ID || p.ComplaintCustomerCode != "KH01" ||
		!strings.Contains(staff.complaintGuide, engine.TaskPromptText(tenant, engine.PromptPZStaffGroup)) {
		t.Fatalf("staff grant was not pinned to the CRM group: %+v err=%v guide=%q", p, err, staff.complaintGuide)
	}
	// KH02 becomes the primary (KH01 stays on) after the turn arrived but
	// before its grant is signed: the grant keeps the arrival primary, so the
	// complaint files nothing under the new one.
	codes := []models.CRMGroupCustomerCode{
		{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, CustomerCode: "KH02", IsPrimary: true, CreatedAt: now, UpdatedAt: now},
		{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, CustomerCode: "KH01", CreatedAt: now, UpdatedAt: now},
	}
	if err := db.DB.Create(&codes).Error; err != nil {
		t.Fatal(err)
	}
	// The turn's ERP grant and side effects keep the arrival scope too: under
	// the new codes they are refused, not re-scoped.
	if _, err := resolvePersonalZaloIdentityPermissions(t.Context(), req, identity); !errors.Is(err, errPersonalZaloGroupScopeChanged) {
		t.Fatalf("ERP grant read under codes set after the turn arrived: %v", err)
	}
	if allowed, err := personalZaloGroupAccessForSideEffect(t.Context(), latest, req); err != nil || allowed {
		t.Fatalf("side effect under codes set after the turn arrived: allowed=%v err=%v", allowed, err)
	}
	late := personalZaloDirectGrant{flow: engine.LangflowConfig{}, flowID: agents.RuntimeNative}
	if err := late.allowComplaints(t.Context(), stockFixtureSigningKey, req, identity, personalZaloComplaintTarget{}, false); err != nil {
		t.Fatal(err)
	}
	if p, err = engine.VerifyPermissionToken(late.permission, stockFixtureSigningKey); err != nil || p.ComplaintCustomerCode != "KH01" {
		t.Fatalf("a grant signed after the primary changed took the new primary: %+v err=%v", p, err)
	}
	out, _ = json.Marshal(handleComplaintTool(context.Background(), tenant, "public", late.permission, map[string]json.RawMessage{
		"type": json.RawMessage(`"product_defect"`), "title": json.RawMessage(`"Mũ nứt"`), "detail": json.RawMessage(`"Mũ giao bị nứt"`)}))
	if strings.Contains(string(out), `\"status\":\"success\"`) || len(recorded) != 1 {
		t.Fatalf("a turn filed under a primary set after it arrived: %s (records %d)", out, len(recorded))
	}
	if err := db.DB.Where("group_id = ?", group.ID).Delete(&models.CRMGroupCustomerCode{}).Error; err != nil {
		t.Fatal(err)
	}
	// The group is relinked to another customer before the tool runs: the
	// stale turn files nothing under the new code.
	if err := db.DB.Model(&group).Update("customer_code", "KH02").Error; err != nil {
		t.Fatal(err)
	}
	out, _ = json.Marshal(handleComplaintTool(context.Background(), tenant, "public", staff.permission, map[string]json.RawMessage{
		"type": json.RawMessage(`"product_defect"`), "title": json.RawMessage(`"Mũ nứt"`), "detail": json.RawMessage(`"Mũ giao bị nứt"`)}))
	if strings.Contains(string(out), `\"status\":\"success\"`) || len(recorded) != 1 {
		t.Fatalf("relinked group filed a stale staff turn: %s (records %d)", out, len(recorded))
	}
}

// A customer in a sales negotiation answers the bot's offer without the
// opening keyword, as on the OA; anyone else still needs the keyword.
func TestPersonalZaloSalesNegotiationOpensWithoutKeyword(t *testing.T) {
	testRedis(t)
	cfg := &config.Config{ChatbotSessionTimeout: 7, ChatbotSessionWelcomeMessage: "xin chào"}
	session, err := parsePersonalZaloSessionConfig(models.Channel{Metadata: `{"session_keyword":"chào bot"}`}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	req := personalZaloChatbotRequest{TenantID: pkg.NewUUID(), ChannelID: pkg.NewUUID(), AccountExternalID: "123",
		ThreadID: "456", ThreadType: personalZaloThreadUser, SenderID: "456", Text: "1tr6 được không em"}
	t.Cleanup(func() { _ = db.RedisClient.Del(context.Background(), personalZaloSessionKey(req)).Err() })
	if closed, err := planPersonalZaloTurn(t.Context(), session, req, false); err != nil || closed.RunFlow {
		t.Fatalf("closed session answered without the keyword: %+v err=%v", closed, err)
	}
	opened, err := planPersonalZaloTurnFor(t.Context(), session, req, false, func() bool { return true })
	if err != nil || !opened.RunFlow || opened.Reply != "" || opened.SessionID == "" {
		t.Fatalf("negotiating customer turn = %+v err=%v", opened, err)
	}
}
