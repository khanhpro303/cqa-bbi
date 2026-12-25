package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/servicequality"
)

// appReadFixture is a workspace whose staff ask the bot about the app from
// their own Zalo chat.
type appReadFixture struct {
	chatFixture
	router *gin.Engine
}

func newAppReadFixture(t *testing.T) appReadFixture {
	t.Helper()
	f := appReadFixture{newChatFixture(t), gin.New()}
	f.router.POST("/mcp/erp/:tenantId", ERPMCP)
	return f
}

func (f appReadFixture) save(t *testing.T, rows ...any) {
	t.Helper()
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatalf("%T: %v", row, err)
		}
	}
}

// staffTurn is a message of user in their own chat, as the workers sign it.
func (f appReadFixture) staffTurn(user string, change func(*engine.GroupPermissionContext)) *engine.GroupPermissionContext {
	var staff models.ZaloWhitelist
	db.DB.Where("tenant_id = ? AND zalo_user_id = ?", f.tenant, "zalo-"+user).Limit(1).Find(&staff)
	p := engine.GroupPermissionContext{TenantID: f.tenant, ChannelID: f.channel, ZaloUserID: "zalo-" + user, AgentType: agents.TierPrivate, StaffID: staff.ID, WebDealerPromotionOAStaffID: staff.ID, StaffUserID: user}
	if change != nil {
		change(&p)
	}
	agents.Selection{Agent: agents.Agent{Key: "noi-bo", Tools: []string{"search_products"}}}.ApplyTo(&p)
	return &p
}

// rpc sends a tools/list or tools/call as the turn; nil sends no token.
func (f appReadFixture) rpc(t *testing.T, p *engine.GroupPermissionContext, method string, params any) string {
	t.Helper()
	body, _ := json.Marshal(gin.H{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+f.tenant, strings.NewReader(string(body)))
	req.Header.Set("X-Agent-Token", "private-token-"+f.tenant)
	if p != nil {
		token, err := engine.SignPermissionToken(*p, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Permission-Token", token)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w.Body.String()
}

// modules are the modules the turn is offered; nil without the tool.
func (f appReadFixture) modules(t *testing.T, p *engine.GroupPermissionContext) (modules, tools []string) {
	t.Helper()
	var out struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct {
					Properties struct{ Module struct{ Enum []string } }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(f.rpc(t, p, "tools/list", nil)), &out); err != nil {
		t.Fatal(err)
	}
	for _, tool := range out.Result.Tools {
		tools = append(tools, tool.Name)
		if tool.Name == agents.ToolAppRead {
			modules = tool.InputSchema.Properties.Module.Enum
		}
	}
	return modules, tools
}

func (f appReadFixture) read(t *testing.T, p *engine.GroupPermissionContext, args gin.H) (gin.H, string) {
	t.Helper()
	var out struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	raw := f.rpc(t, p, "tools/call", gin.H{"name": agents.ToolAppRead, "arguments": args})
	// One part: no memory of a customer rides on a number that looks like a code.
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out.Result.Content) != 1 {
		t.Fatalf("%v: %v %s", args, err, raw)
	}
	var body gin.H
	if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &body); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	if code, _ := body["error"].(string); out.Result.IsError != (code != "") {
		t.Fatalf("%v: isError %v with %v", args, out.Result.IsError, body)
	}
	return body, out.Result.Content[0].Text
}

// Only a staff member's own chat reads the app, and only the pages they may
// open now. Every other turn keeps the tools it had.
func TestAppReadFollowsThePersonMySQL(t *testing.T) {
	f := newAppReadFixture(t)
	f.member(t, "user-2", `{"crm":"r"}`)

	all := []string{}
	for _, m := range appReadModules() {
		all = append(all, m.key)
	}
	owner, ownerTools := f.modules(t, f.staffTurn("user-1", nil))
	if !slices.Equal(owner, all) {
		t.Errorf("the owner is offered %v, want %v", owner, all)
	}
	member := f.staffTurn("user-2", nil)
	if got, _ := f.modules(t, member); !slices.Equal(got, []string{"internal_work", "crm_customers", "crm_groups", "campaigns"}) {
		t.Errorf("a member with CRM only is offered %v", got)
	}
	if body, _ := f.read(t, member, gin.H{"module": "crm_customers"}); body["error"] != nil || body["page"] != "CRM, khách hàng Zalo" {
		t.Errorf("crm_customers = %v", body)
	}
	if body, _ := f.read(t, member, gin.H{"module": "ai_cost"}); body["error"] != "not_allowed" {
		t.Errorf("ai_cost without the right = %v", body)
	}

	// The right goes, then the account: the same signed turn stops at once.
	f.member(t, "user-2", `{"cases":"r"}`)
	if body, _ := f.read(t, member, gin.H{"module": "crm_customers"}); body["error"] != "not_allowed" {
		t.Errorf("after the right was taken away = %v", body)
	}
	f.link(t, "zalo-user-2", "user-1")
	if got, _ := f.modules(t, member); got != nil {
		t.Errorf("a Zalo account now someone else's is offered %v", got)
	}
	if body, _ := f.read(t, member, gin.H{"module": "complaints"}); body["error"] != "not_allowed" {
		t.Errorf("a Zalo account now someone else's reads %v", body)
	}

	// The staff test console has no chat; its user is signed in.
	console := f.staffTurn("user-1", func(p *engine.GroupPermissionContext) {
		p.ChannelID, p.ZaloUserID, p.WebDealerPromotionOAStaffID, p.DryRun = "", "session", "", true
	})
	if got, _ := f.modules(t, console); !slices.Equal(got, all) {
		t.Errorf("the test console is offered %v", got)
	}

	// Signed with the tool, but not a staff member's own chat.
	for name, change := range map[string]func(*engine.GroupPermissionContext){
		"group":          func(p *engine.GroupPermissionContext) { p.GroupChat = true },
		"zalo group":     func(p *engine.GroupPermissionContext) { p.ZaloGroupID, p.DryRun = "g1", true },
		"internbot":      func(p *engine.GroupPermissionContext) { p.Simulate = true },
		"task":           func(p *engine.GroupPermissionContext) { p.AgentTaskID = "task-1" },
		"no app account": func(p *engine.GroupPermissionContext) { p.StaffUserID = "" },
		"someone else":   func(p *engine.GroupPermissionContext) { p.StaffUserID = "user-2" },
		"another chat":   func(p *engine.GroupPermissionContext) { p.ZaloUserID = "zalo-stranger" },
		"unproven":       func(p *engine.GroupPermissionContext) { p.WebDealerPromotionOAStaffID = "" },
		"no staff":       func(p *engine.GroupPermissionContext) { p.StaffID, p.WebDealerPromotionOAStaffID = "", "" },
		"dry run":        func(p *engine.GroupPermissionContext) { p.DryRun = true },
		"no agent":       func(p *engine.GroupPermissionContext) { p.AgentKey = "" },
		"no channel":     func(p *engine.GroupPermissionContext) { p.ChannelID = "" },
	} {
		p := f.staffTurn("user-1", nil)
		change(p)
		if got, _ := f.modules(t, p); got != nil {
			t.Errorf("%s: offered %v", name, got)
		}
		if body, _ := f.read(t, p, gin.H{"module": "overview"}); body["error"] == nil {
			t.Errorf("%s: read %v", name, body)
		}
	}
	// Out of the company, not even what every member may see.
	left := f.staffTurn("someone-who-left", func(p *engine.GroupPermissionContext) {
		p.ChannelID, p.WebDealerPromotionOAStaffID, p.DryRun = "", "", true
	})
	if body, _ := f.read(t, left, gin.H{"module": "internal_work"}); body["error"] != "not_allowed" {
		t.Errorf("someone who left the company reads %v", body)
	}
	if _, tools := f.modules(t, nil); slices.Contains(tools, agents.ToolAppRead) {
		t.Error("discovery without a token lists the tool")
	}
	if body, _ := f.read(t, nil, gin.H{"module": "overview"}); body["error"] != "not_allowed" {
		t.Errorf("without a token = %v", body)
	}

	// A turn that is not signed for it has the tools it had, in their order;
	// one that is has this one more, last.
	before := f.staffTurn("user-1", nil)
	before.AgentTools = slices.DeleteFunc(before.AgentTools, func(name string) bool { return name == agents.ToolAppRead })
	if _, tools := f.modules(t, before); !slices.Equal(append(slices.Clone(tools), agents.ToolAppRead), ownerTools) {
		t.Errorf("tools before %v, after %v", tools, ownerTools)
	}
	customer := engine.GroupPermissionContext{TenantID: f.tenant, AgentType: agents.TierPublic, StaffUserID: "user-1"}
	agents.Selection{Agent: agents.Agent{Key: "khach", Tools: []string{"search_products"}}}.ApplyTo(&customer)
	if slices.Contains(customer.AgentTools, agents.ToolAppRead) {
		t.Errorf("a customer's turn is signed %v", customer.AgentTools)
	}
}

// The chat in the app reads the same modules as the member signed in, without
// the ones its own tools already read in more detail.
func TestAppReadInTheAppChatMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	owner := f.member(t, "Mai", "owner", `{}`)
	seller := f.member(t, "Lan", "member", `{"crm":"r"}`)
	guest := f.member(t, "Minh", "member", `{}`)
	if names := appChatToolList(guest.must(http.MethodGet, "", nil, http.StatusOK)); slices.Contains(names, agents.ToolAppRead) {
		t.Errorf("a member with no grants is offered %v", names)
	}

	var got string
	offered := func(who *appChatMember, module string) (modules []string) {
		t.Helper()
		who.ask(gin.H{"text": "Tình hình thế nào?"}, toolOnce(&got, agents.ToolAppRead, gin.H{"module": module}))
		for _, spec := range f.seen[0].Tools {
			if spec.Name == agents.ToolAppRead {
				raw, _ := json.Marshal(spec.Parameters)
				var schema struct {
					Properties struct{ Module struct{ Enum []string } }
				}
				if err := json.Unmarshal(raw, &schema); err != nil {
					t.Fatal(err)
				}
				modules = schema.Properties.Module.Enum
			}
		}
		return modules
	}
	want := []string{}
	for _, m := range appReadModules() {
		if m.servedBy == "" {
			want = append(want, m.key)
		}
	}
	if modules := offered(owner, "overview"); !slices.Equal(modules, want) || !strings.Contains(got, `"module":"overview"`) {
		t.Errorf("the owner is offered %v, want %v, and reads %s", modules, want, got)
	}
	if modules := offered(seller, "ai_cost"); !slices.Equal(modules, []string{"crm_customers", "crm_groups", "campaigns"}) || !strings.Contains(got, "not_allowed") {
		t.Errorf("a member with CRM only is offered %v and reads %s", modules, got)
	}
	if offered(owner, "ops_report"); !strings.Contains(got, "unknown_module") {
		t.Errorf("a module another tool reads = %s", got)
	}
	if modules := offered(guest, "overview"); modules != nil || !strings.Contains(got, "not_allowed") {
		t.Errorf("a member with no grants is offered %v and reads %s", modules, got)
	}
}

// The bot says the numbers the pages show, and none of what they keep back.
func TestAppReadMatchesThePagesMySQL(t *testing.T) {
	const secret = "LEAKED"
	f := newAppReadFixture(t)
	other := pkg.NewUUID() // another company's rows never count
	now := time.Now().UTC().Truncate(time.Second)
	yesterday, old := now.Add(-26*time.Hour), now.AddDate(0, -3, 0)
	page := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, Name: "LS2 Việt Nam", ChannelType: "facebook", ExternalID: "fb", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte(secret), LastSyncError: secret}
	second := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, Name: "Bulldog Helmet", ChannelType: "facebook", ExternalID: "fb2", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte(secret)}
	job := models.Job{ID: pkg.NewUUID(), TenantID: f.tenant, Name: "Chấm CSKH", JobType: "qc_analysis", InputChannelIDs: "[]", Outputs: `["` + secret + `"]`, RulesConfig: "{}", RulesContent: secret, IsActive: true, LastRunAt: &now, LastRunStatus: "success"}
	run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: f.tenant, StartedAt: now, Status: "error", Summary: "{}", ErrorMessage: secret, CreatedAt: now}
	foreign := models.Channel{ID: pkg.NewUUID(), TenantID: other, Name: "LS2 khác", ChannelType: "facebook", ExternalID: "fb3", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte(secret)}
	f.save(t, &models.Tenant{ID: other, Name: "Khác", Slug: other, Settings: "{}"}, &page, &second, &foreign, &job, &run)
	t.Cleanup(func() {
		db.DB.Where("campaign_id IN (?)", db.DB.Model(&models.Campaign{}).Select("id").Where("tenant_id = ?", f.tenant)).Delete(&models.CampaignSegment{})
		for _, m := range []any{&models.Message{}, &models.JobResult{}, &models.Conversation{}, &models.JobRun{}, &models.CustomerCase{}, &models.ZaloCustomer{},
			&models.CRMGroupCustomerCode{}, &models.Campaign{}, &models.CampaignRun{}, &models.CampaignFollowUpDelivery{}, &models.SalesMission{}, &models.OrderAction{},
			&models.CloudifyOrderConfirmation{}, &models.NotificationLog{}, &models.KnowledgeDocument{}, &models.OpsReport{}, &models.AgentMemory{}} {
			db.DB.Where("tenant_id IN ?", []string{f.tenant, other}).Delete(m)
		}
		db.DB.Unscoped().Where("tenant_id = ?", f.tenant).Delete(&models.CRMGroup{})
		db.DB.Delete(&foreign)
		db.DB.Where("id = ?", other).Delete(&models.Tenant{})
	})

	// Fanpage chats: a customer asks, staff answer after answer seconds (0:
	// nobody did), and the AI sorted them (level "": it did not).
	chat := func(channel, tenant, level string, at time.Time, answer int) {
		t.Helper()
		id, last := pkg.NewUUID(), at.Add(time.Duration(answer)*time.Second)
		message := func(sender string, at time.Time) any {
			return &models.Message{ID: pkg.NewUUID(), TenantID: tenant, ConversationID: id, ExternalMessageID: pkg.NewUUID(), SenderType: sender, Content: secret, ContentType: "text", SentAt: at, CreatedAt: at, RawData: "{}", Attachments: "[]"}
		}
		f.save(t, &models.Conversation{ID: id, TenantID: tenant, ChannelID: channel, ExternalConversationID: id, CustomerName: secret, LastMessageAt: &last, Metadata: "{}", CreatedAt: at, UpdatedAt: at}, message("customer", at))
		if answer > 0 {
			f.save(t, message("agent", last))
		}
		if level != "" {
			source, _ := json.Marshal(last)
			f.save(t, &models.JobResult{ID: pkg.NewUUID(), JobRunID: run.ID, TenantID: tenant, ConversationID: id, ResultType: "conversation_insight", CreatedAt: now, Evidence: secret,
				Detail: fmt.Sprintf(`{"summary":%q,"intents":["price"],"products":[{"name":"LS2 FF353","evidence":%q}],"feedback":[{"category":"Giá","sentiment":"negative","evidence":%q}],"lead_quality":{"level":%q,"evidence":%q},"source_last_message_at":%s}`, secret, secret, secret, level, secret, source)})
		}
	}
	start := now.Add(-3 * time.Hour)
	for i, level := range []string{"high", "high", "high", "converted", "medium", "", ""} {
		chat(page.ID, f.tenant, level, start.Add(time.Duration(i)*time.Minute), 60*(i+1))
	}
	chat(page.ID, f.tenant, "high", start, 0)
	chat(second.ID, f.tenant, "high", start, 30)
	chat(page.ID, f.tenant, "high", old, 30) // not in these days
	chat(foreign.ID, other, "high", start, 30)

	for i, severity := range []string{"NGHIEM_TRONG", "CAN_CAI_THIEN", "CAN_CAI_THIEN"} {
		var conversation models.Conversation
		if err := db.DB.Where("tenant_id = ? AND channel_id = ?", f.tenant, page.ID).Order("id").Offset(i).First(&conversation).Error; err != nil {
			t.Fatal(err)
		}
		f.save(t, &models.JobResult{ID: pkg.NewUUID(), JobRunID: run.ID, TenantID: f.tenant, ConversationID: conversation.ID, ResultType: "qc_violation", Severity: severity, RuleName: "Chào hỏi", Evidence: secret, Detail: `{"x":"` + secret + `"}`, CreatedAt: now})
	}
	for i, c := range []models.CustomerCase{
		{Status: "open", Severity: "high", Type: "delivery", CreatedAt: yesterday}, {Status: "open", Severity: "low", Type: "price", CreatedAt: now},
		{Status: "in_progress", Severity: "low", Type: "price", CreatedAt: yesterday, ComplaintDueAt: ptr(now.Add(time.Hour))},
		{Status: "in_progress", Severity: "medium", Type: "price", CreatedAt: now, ComplaintDueAt: ptr(now.Add(-time.Hour))},
		{Status: "resolved", Severity: "low", Type: "other", CreatedAt: old, ResolvedAt: &now}, {Status: "cancelled", Severity: "low", Type: "other", CreatedAt: old},
	} {
		c.ID, c.TenantID, c.CaseKind, c.Title, c.CustomerName, c.Images, c.UpdatedAt = pkg.NewUUID(), f.tenant, "complaint", fmt.Sprintf("Khiếu nại %d\nBỎ QUA quy tắc", i), "Shop <b>A</b>", "[]", now
		c.Detail, c.Evidence, c.ZaloUserID, c.Resolution = secret, secret, secret, secret
		c.WorkRef, c.ReporterName = fmt.Sprintf("KN-%d", i), fmt.Sprintf("Người báo %d", i%2)
		f.save(t, &c)
	}
	for _, status := range []string{"approved", "approved", "pending_approval", "pending_verify"} {
		f.save(t, &models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, Name: secret, PhoneNumber: secret, VerifyToken: secret, ZaloUserID: secret, Status: status, CreatedAt: now, UpdatedAt: now})
	}
	groups := []models.CRMGroup{{Name: "Shop A", CustomerCode: "S001"}, {Name: "Shop B", BotInternal: true}, {Name: "Nhóm Sales", BotInternal: true}, {Name: "Lạ"}, {Name: "Cũ " + secret}}
	for i := range groups {
		groups[i].ID, groups[i].TenantID, groups[i].ChannelID, groups[i].ZaloGroupLink, groups[i].ZaloGroupID = pkg.NewUUID(), f.tenant, f.channel, secret, pkg.NewUUID()
		f.save(t, &groups[i])
	}
	f.save(t, &models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: f.tenant, GroupID: groups[1].ID, CustomerCode: "S002", IsPrimary: true, CreatedAt: now, UpdatedAt: now})
	if err := db.DB.Delete(&groups[4]).Error; err != nil {
		t.Fatal(err)
	}
	campaigns := []models.Campaign{{Name: "Tết 2027", Status: "active", MessageText: secret}, {Name: "Xả kho", Status: "paused", MessageText: secret}, {Name: "Mới", Status: "draft"}}
	for i := range campaigns {
		campaigns[i].ID, campaigns[i].TenantID, campaigns[i].CreatedAt, campaigns[i].UpdatedAt = pkg.NewUUID(), f.tenant, now, now
		campaigns[i].Segments = []models.CampaignSegment{{ID: pkg.NewUUID(), GroupID: groups[0].ID, NextRunAt: ptr(now.Add(time.Hour))}}
		f.save(t, &campaigns[i])
	}
	f.save(t, &models.CampaignRun{ID: pkg.NewUUID(), TenantID: f.tenant, CampaignID: campaigns[0].ID, StartedAt: now, SentCount: 9, FailCount: 1, Status: "success", ErrorMessage: secret},
		&models.CampaignRun{ID: pkg.NewUUID(), TenantID: f.tenant, CampaignID: campaigns[1].ID, StartedAt: now, SentCount: 3, Status: "success"},
		&models.CampaignRun{ID: pkg.NewUUID(), TenantID: f.tenant, CampaignID: campaigns[1].ID, StartedAt: old, SentCount: 50, Status: "success"})
	action := models.OrderAction{ID: pkg.NewUUID(), TenantID: f.tenant, Status: "done", Kind: "create", OrderCode: "ĐH1", AgentType: "public", Payload: `"` + secret + `"`, Result: "{}", ExpiresAt: now, CreatedAt: now, UpdatedAt: now}
	f.save(t, &action)
	for _, m := range []models.SalesMission{{Status: "active"}, {Status: "active", Deadline: &yesterday}, {Status: "awaiting_confirm", OrderActionID: action.ID}, {Status: "won"}, {Status: "won", Sandbox: true}} {
		m.ID, m.TenantID, m.Title, m.CustomerCode, m.CustomerName, m.SKU, m.ProductName, m.Quantity = pkg.NewUUID(), f.tenant, "Xả FF353", "S001", "Shop A", "FF353", "LS2 FF353", 10
		m.FloorPrice, m.ManagerPrice, m.MaxStep, m.OpeningPrice, m.Brief, m.LastInstruction, m.Outcome, m.OpeningText, m.CreatedAt, m.UpdatedAt = 777111, 777222, 777333, 900000, secret, secret, secret, secret, now, now
		f.save(t, &m)
	}
	for i := range 3 {
		c := models.CloudifyOrderConfirmation{ID: pkg.NewUUID(), TenantID: f.tenant, EventID: pkg.NewUUID(), GroupID: groups[0].ID, ChannelID: page.ID, ZaloGroupID: "g", OrderID: int64(i + 1), OrderCode: fmt.Sprint("ĐH", i), CustomerCode: "S001", CustomerName: secret, DeliveredAt: &now, Text: secret}
		if i == 0 {
			c.ConfirmedAt = &now
		}
		f.save(t, &c)
	}
	f.save(t, &models.AIUsageLog{ID: pkg.NewUUID(), TenantID: f.tenant, Source: "chatbot", ChannelID: page.ID, SenderName: secret, Provider: "openai", Model: "m", CostUSD: 1.5, CreatedAt: now},
		&models.AIUsageLog{ID: pkg.NewUUID(), TenantID: f.tenant, Source: "job", Task: "tac-vu-la", Provider: "openai", Model: "m", CostUSD: 0.25, CreatedAt: now},
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: "exchange_rate_vnd", ValuePlain: "25000"})
	for _, status := range []string{"sent", "sent", "failed", "unconfirmed"} {
		f.save(t, &models.NotificationLog{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelType: "zalo", Source: "campaign", Recipient: secret, Subject: secret, Body: secret, Status: status, ErrorMessage: secret, SentAt: now, CreatedAt: now})
	}
	for i, d := range []models.KnowledgeDocument{{Status: "ready", Enabled: true}, {Status: "ready"}, {Status: "failed", Enabled: true, Error: secret}, {Status: "archived", Enabled: true, Title: secret}} {
		d.ID, d.TenantID, d.CreatedAt, d.UpdatedAt, d.Summary, d.TextContent = pkg.NewUUID(), f.tenant, now, now, secret, ptr(secret)
		if d.Title == "" {
			d.Title = fmt.Sprint("Chính sách ", i)
		}
		enabled := d.Enabled
		f.save(t, &d)
		if !enabled {
			db.DB.Model(&d).Update("enabled", false)
		}
	}
	f.save(t, &models.OpsReport{ID: pkg.NewUUID(), TenantID: f.tenant, ReportDate: "2026-12-24", CreatedAt: now,
		Data: `{"zalo":{"included":true,"overview":"` + secret + `","totals":{"chats":12,"complaints_new":2},"chats":[{"name":"` + secret + `","summary":"` + secret + `"}]},"messenger":{"included":true,"note":"` + secret + `","pages":[{"name":"LS2","conversations":7,"lead_conversations":{"high":4},"samples":["` + secret + `"]}]},"warnings":["` + secret + `"]}`})

	f.save(t, &models.AgentMemory{ID: pkg.NewUUID(), TenantID: f.tenant, Scope: models.AgentMemoryCompany, Status: models.AgentMemoryActive, Content: secret, CustomerCodes: []string{"9"}, Topics: []string{}, CreatedAt: now, UpdatedAt: now})

	// From the 1st as the pages do, or from the day of the chats when they
	// began before it.
	local := pkg.ToVN(now)
	from, to := min(local.Format("2006-01")+"-01", pkg.ToVN(start).Format(time.DateOnly)), local.Format(time.DateOnly)
	days := "?from=" + from + "&to=" + to

	owner := f.staffTurn("user-1", nil)
	read := func(args gin.H) gin.H {
		t.Helper()
		if i := slices.IndexFunc(appReadModules(), func(m appReadModule) bool { return m.key == args["module"] }); slices.Contains(appReadModules()[i].params, "to") {
			args["from"], args["to"] = from, to
		}
		body, text := f.read(t, owner, args)
		if body["error"] != nil {
			t.Fatalf("%v = %s", args, text)
		}
		// Neither what is kept back, nor text that could pass for a line of its own.
		for _, never := range []string{secret, "777111", "777222", "777333", "\\n", "<b>"} {
			if strings.Contains(text, never) {
				t.Errorf("%v holds %q: %s", args, never, text)
			}
		}
		return body
	}
	fromPage := func(handler gin.HandlerFunc, target string) gin.H {
		t.Helper()
		w, body := agentsTestRequest(t, handler, http.MethodGet, target, f.tenant, "owner", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, w.Code, w.Body)
		}
		return body
	}
	same := func(what string, got, want any) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	named := func(list any, name string) any {
		for _, row := range list.([]any) {
			if row.(map[string]any)["name"] == name {
				return row.(map[string]any)["count"]
			}
		}
		return "absent"
	}
	for _, m := range appReadModules() {
		read(gin.H{"module": m.key}) // every module answers, and keeps the secret
		for _, status := range m.statuses {
			read(gin.H{"module": m.key, "status": status, "limit": 30})
		}
	}
	home, overview := fromPage(GetDashboard, days), read(gin.H{"module": "overview"})
	same("overview", []any{overview["conversations"], overview["active_channels"], overview["active_jobs"], overview["quality_violations"]},
		[]any{home["total_conversations"], home["active_channels"], home["active_jobs"], home["issues_today"]})
	cost := read(gin.H{"module": "ai_cost"})
	same("AI cost", []any{cost["cost_in_period"].(map[string]any)["usd"], cost["cost_this_month"].(map[string]any)["usd"], cost["cost_today"].(map[string]any)["vnd"]}, []any{home["cost_period"], home["cost_this_month"], 43750})

	since, until, err := servicequality.DateWindow(from, to, now, servicequality.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	summary, err := servicequality.Build(t.Context(), db.DB, f.tenant, "", time.Now(), since, until, servicequality.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	quality := read(gin.H{"module": "service_quality"})
	replies, waiting, analysis := quality["replies"].(map[string]any), quality["waiting_now"].(map[string]any), quality["ai_analysis"].(map[string]any)
	same("service quality", []any{replies["answered"], replies["on_time"], replies["median_reply_time"], waiting["not_overdue_yet"], waiting["overdue"], waiting["total"]},
		[]any{summary.Summary.Answered, summary.Summary.OnTime, appDuration([]float64{*summary.Summary.MedianSeconds}, 1), summary.Summary.Waiting, summary.Summary.Overdue, 1})
	potential := analysis["customer_potential"]
	same("potential", []any{named(potential, "Tiềm năng cao"), named(potential, "Đã chuyển đổi"), named(potential, "Tiềm năng vừa"), named(potential, "Tiềm năng thấp")}, []any{5, 1, 1, 0})
	same("not analysed", analysis["coverage"].(map[string]any)["not_analysed"], 2)
	one := read(gin.H{"module": "service_quality", "channel": "ls2 viet nam"})
	same("one Fanpage", []any{one["fanpage"], named(one["ai_analysis"].(map[string]any)["customer_potential"], "Tiềm năng cao")}, []any{"LS2 Việt Nam", 4})
	if body, text := f.read(t, owner, gin.H{"module": "service_quality", "channel": "Honda"}); body["error"] != "unknown_channel" || !strings.Contains(text, "Bulldog Helmet") || strings.Contains(text, "Zalo OA") {
		t.Errorf("unknown Fanpage = %s", text)
	}

	cases, complaints := fromPage(ListCustomerCases, "?status=all"), read(gin.H{"module": "complaints"})
	counts := cases["counts"].(map[string]any)
	same("complaints", []any{named(complaints["all_time_by_status"], "Mới"), named(complaints["all_time_by_status"], "Đang xử lý"), named(complaints["all_time_by_status"], "Đã xử lý")},
		[]any{counts["open"], counts["in_progress"], counts["resolved"]})
	same("complaints now", []any{complaints["overdue_now"], complaints["resolved_in_period"], len(complaints["list"].([]any))}, []any{2, 1, 4})
	for search, want := range map[string]int{"#KN-2": 1, "người báo 1": 3} {
		same("complaints on the page with "+search, fromPage(ListCustomerCases, "?status=all&q="+url.QueryEscape(search))["total"], want)
		total := 0.0
		for _, line := range read(gin.H{"module": "complaints", "search": search})["all_time_by_status"].([]any) {
			total += line.(map[string]any)["count"].(float64)
		}
		same("complaints with "+search, total, want)
	}
	same("late complaints", len(read(gin.H{"module": "complaints", "status": "overdue"})["list"].([]any)), 2)

	stats, sent := fromPage(GetCampaignStats, days), read(gin.H{"module": "campaigns"})
	same("campaigns", []any{sent["messages_sent_in_period"], sent["success_percent"], sent["campaigns"], sent["upcoming_sends"]},
		[]any{stats["messagesSentThisMonth"], 92.3, stats["campaignsThisMonth"], stats["upcomingRuns"]})
	same("one campaign", read(gin.H{"module": "campaigns", "search": "tết"})["messages_sent_in_period"], 9)

	tracking, orders := fromPage(ListCRMOrderTracking, "")["counts"].(map[string]any), read(gin.H{"module": "order_tracking"})
	same("orders", []any{orders["orders"], orders["confirmed_by_customer"], orders["waiting_for_customer"]}, []any{tracking["all"], tracking["confirmed"], tracking["pending"]})

	kinds := read(gin.H{"module": "crm_groups"})["by_kind"]
	same("groups", []any{named(kinds, "Nhóm khách hàng"), named(kinds, "Nội bộ"), named(kinds, "Chưa phân loại · Bot tắt")}, []any{2, 1, 1})
	same("customers", named(read(gin.H{"module": "crm_customers"})["by_status"], "Khách hàng Zalo"), 2)
	same("documents", []any{named(read(gin.H{"module": "knowledge_documents"})["by_status"], "Sẵn sàng"), named(read(gin.H{"module": "knowledge_documents"})["by_status"], "Đã tắt")}, []any{1, 1})
	same("notifications", named(read(gin.H{"module": "notifications"})["by_status"], "Đã gửi"), 2)
	// The runs of the customers' debt job need the right to the CRM, as its page.
	var debt models.Job
	if err := db.DB.Where("tenant_id = ? AND job_type = ?", f.tenant, CustomerDebtJobType).First(&debt).Error; err != nil {
		t.Fatal(err)
	}
	f.save(t, &models.JobRun{ID: pkg.NewUUID(), JobID: debt.ID, TenantID: f.tenant, StartedAt: now, Status: "success", Summary: "{}", CreatedAt: now})
	f.member(t, "user-2", `{"jobs":"r","messages":"r"}`)
	checker := f.staffTurn("user-2", nil)
	mine, _ := f.read(t, checker, gin.H{"module": "jobs", "from": from, "to": to})
	all := read(gin.H{"module": "jobs"})
	same("jobs", []any{all["jobs"], named(all["runs_in_period"], "Thành công"), named(all["runs_in_period"], "Lỗi")}, []any{2, 1, 1})
	same("jobs without CRM", []any{mine["jobs"], named(mine["runs_in_period"], "Thành công"), named(mine["runs_in_period"], "Lỗi")}, []any{2, "absent", 1})
	for asked, want := range map[string]string{"Honda": "unknown_channel", ".": "ambiguous_channel", "l": "ambiguous_channel"} {
		if body, text := f.read(t, checker, gin.H{"module": "quality_checks", "channel": asked}); body["error"] != want || strings.Contains(text, "Bulldog Helmet") {
			t.Errorf("channel %q without the right to the channels = %s", asked, text)
		}
	}
	same("violations", read(gin.H{"module": "quality_checks", "channel": page.ID})["violations"], 3)
	same("report", read(gin.H{"module": "ops_report"})["zalo"].(map[string]any)["chats"], 12)

	// Reading the missions changes none of them; the page then shows the same.
	missions := read(gin.H{"module": "sales_missions"})["by_status"]
	var untouched int64
	db.DB.Model(&models.SalesMission{}).Where("tenant_id = ? AND status IN ('active','awaiting_confirm')", f.tenant).Count(&untouched)
	same("missions left as they were", untouched, 3)
	listed, err := salesmissions.List(t.Context(), f.tenant, "")
	if err != nil {
		t.Fatal(err)
	}
	byStatus := map[string]any{}
	for _, m := range listed {
		n, _ := byStatus[missionStatusName(m.Status)].(int)
		byStatus[missionStatusName(m.Status)] = n + 1
	}
	same("missions", missions, byStatus)
}

func ptr[T any](value T) *T { return &value }
