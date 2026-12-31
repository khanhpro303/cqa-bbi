package agentmemory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Run with a MySQL 8 database, for example:
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./agentmemory
func connectTestMySQL(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(); err != nil {
			t.Fatal(err)
		}
	}
}

// memoryFixture is a tenant with an admin (Lan, app user and Zalo staff), a
// member (Nam, Zalo staff with an app user) and a CRM group Nam looks after.
type memoryFixture struct {
	tenantID, adminUser, adminStaff, memberUser, memberStaff, groupID string
}

func seedMemoryFixture(t *testing.T) memoryFixture {
	t.Helper()
	connectTestMySQL(t)
	now := time.Now()
	f := memoryFixture{tenantID: uuid.NewString(), adminUser: uuid.NewString(), adminStaff: uuid.NewString(),
		memberUser: uuid.NewString(), memberStaff: uuid.NewString(), groupID: uuid.NewString()}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&models.Tenant{ID: f.tenantID, Name: "Memory", Slug: "mem-" + f.tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error)
	// Lan is an admin the owner granted AI configuration (company memories
	// change every agent); Nam is a member without CRM read.
	for _, u := range []struct{ id, name, role, perms string }{
		{f.adminUser, "Lan", "admin", `{"ai_configuration":"rw"}`}, {f.memberUser, "Nam", "member", `{"messages":"r"}`},
	} {
		must(db.DB.Create(&models.User{ID: u.id, Email: u.id + "@example.com", PasswordHash: "x", Name: u.name, CreatedAt: now, UpdatedAt: now}).Error)
		must(db.DB.Create(&models.UserTenant{UserID: u.id, TenantID: f.tenantID, Role: u.role, Permissions: u.perms}).Error)
	}
	channelID := uuid.NewString()
	must(db.DB.Create(&models.Channel{ID: channelID, TenantID: f.tenantID, ChannelType: "zalo_oa", Name: "OA",
		CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}).Error)
	for _, s := range []struct{ id, user, name string }{{f.adminStaff, f.adminUser, "Lan"}, {f.memberStaff, f.memberUser, "Nam"}} {
		must(db.DB.Create(&models.ZaloWhitelist{ID: s.id, TenantID: f.tenantID, ChannelID: channelID, UserID: s.user, ZaloUserID: "z-" + s.id[:8], Name: s.name,
			Status: "active", CreatedAt: now, UpdatedAt: now}).Error)
	}
	must(db.DB.Create(&models.CRMGroup{ID: f.groupID, TenantID: f.tenantID, Name: "Shop Thuần", ChannelID: channelID, CustomerCode: "S084", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.CRMGroupEmployee{GroupID: f.groupID, ZaloWhitelistID: f.memberStaff}).Error)
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", f.tenantID).Delete(&models.AgentMemory{})
		db.DB.Where("tenant_id = ?", f.tenantID).Delete(&models.AgentGuardDecision{})
		db.DB.Where("group_id = ?", f.groupID).Delete(&models.CRMGroupEmployee{})
		db.DB.Unscoped().Where("id = ?", f.groupID).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", f.tenantID).Delete(&models.ZaloWhitelist{})
		db.DB.Where("id = ?", channelID).Delete(&models.Channel{})
		db.DB.Where("tenant_id = ?", f.tenantID).Delete(&models.UserTenant{})
		db.DB.Where("id IN ?", []string{f.adminUser, f.memberUser}).Delete(&models.User{})
		db.DB.Where("id = ?", f.tenantID).Delete(&models.Tenant{})
	})
	return f
}

func (f memoryFixture) turn(staffID, userID string) *engine.GroupPermissionContext {
	return &engine.GroupPermissionContext{TenantID: f.tenantID, AgentType: "private", StaffID: staffID, StaffUserID: userID}
}

func (f memoryFixture) viewer(t *testing.T, staffID, userID string) Viewer {
	t.Helper()
	v, ok, err := ViewerForTurn(context.Background(), f.turn(staffID, userID))
	if err != nil || !ok {
		t.Fatalf("no viewer for a staff turn: %v", err)
	}
	return v
}

// A member's memory is theirs alone; only a manager teaches the company.
func TestRememberScopesAndVisibility(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	nam, lan := f.viewer(t, f.memberStaff, f.memberUser), f.viewer(t, f.adminStaff, f.adminUser)
	if nam.Manager || !lan.Manager || nam.Name != "Nam" {
		t.Fatalf("viewers: nam=%+v lan=%+v", nam, lan)
	}
	saved, err := Remember(ctx, nam, Note{Content: "Chị Thuần không thích bị nhắc nợ lúc 09:00 sáng", CustomerCodes: []string{"s084"},
		Topics: []string{"cong-no", "khong-co-chu-de-nay"}, GuardsActions: true, SourceText: "Em ơi nhớ giúp anh..."})
	if err != nil {
		t.Fatal(err)
	}
	m := saved.Memory
	if m.Scope != models.AgentMemoryPersonal || m.OwnerUserID != f.memberUser || m.OwnerStaffID != f.memberStaff ||
		m.Origin != models.AgentMemoryOriginAI || strings.Join(m.CustomerCodes, ",") != "S084" || strings.Join(m.Topics, ",") != "cong-no" ||
		strings.Join(saved.IgnoredTopics, ",") != "khong-co-chu-de-nay" {
		t.Fatalf("saved = %+v (ignored %v)", m, saved.IgnoredTopics)
	}
	if _, err := Remember(ctx, nam, Note{Content: "Toàn công ty không nhắc nợ ngày Chủ nhật", Scope: models.AgentMemoryCompany}); !errors.Is(err, ErrCompanyScope) {
		t.Fatalf("member taught the company: %v", err)
	}
	company, err := Remember(ctx, lan, Note{Content: "Không gửi tin nhắc nợ vào Chủ nhật", Scope: models.AgentMemoryCompany, GuardsActions: true})
	if err != nil {
		t.Fatal(err)
	}
	// Remembering the same thing again writes nothing.
	again, err := Remember(ctx, nam, Note{Content: "  chị thuần không thích bị nhắc nợ lúc 09:00 sáng ", CustomerCodes: []string{"S084"}})
	if err != nil || !again.Existing || again.Memory.ID != m.ID {
		t.Fatalf("duplicate = %+v, %v", again, err)
	}
	namSees, _ := Visible(ctx, nam)
	lanSees, _ := Visible(ctx, lan)
	if len(namSees) != 2 {
		t.Errorf("Nam sees %d memories, want his own and the company's", len(namSees))
	}
	if len(lanSees) != 1 || lanSees[0].ID != company.Memory.ID {
		t.Errorf("Lan sees %+v, want only the company memory (Nam's is personal)", lanSees)
	}
	// Lan cannot read Nam's memory through a tool, and Nam cannot drop the
	// company's.
	if _, err := Forget(ctx, nam, company.Memory.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("member forgot a company memory: %v", err)
	}
	if _, err := Remember(ctx, lan, Note{Content: "x", Replaces: []string{m.ID}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("replace of another person's memory: %v", err)
	}
}

// A newer memory replaces an older one, which leaves every context.
func TestRememberReplacesAndForget(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	nam := f.viewer(t, f.memberStaff, f.memberUser)
	old, err := Remember(ctx, nam, Note{Content: "Chị Thuần chỉ nhận nhắc nợ sau 10h", CustomerCodes: []string{"S084"}})
	if err != nil {
		t.Fatal(err)
	}
	newer, err := Remember(ctx, nam, Note{Content: "Chị Thuần nhận nhắc nợ sau 14h", CustomerCodes: []string{"S084"}, Replaces: []string{ShortID(old.Memory.ID)}})
	if err != nil || len(newer.Replaced) != 1 {
		t.Fatalf("replace = %+v, %v", newer, err)
	}
	var row models.AgentMemory
	db.DB.Where("id = ?", old.Memory.ID).Take(&row)
	if row.Status != models.AgentMemoryArchived || row.ReplacedBy != newer.Memory.ID {
		t.Errorf("old memory = %+v", row)
	}
	if _, err := Forget(ctx, nam, ShortID(newer.Memory.ID)); err != nil {
		t.Fatal(err)
	}
	if list, _ := Visible(ctx, nam); len(list) != 0 {
		t.Errorf("visible after forget = %+v", list)
	}
}

// Each memory goes where the AI works with it: general ones in the prompt,
// customer ones with any tool call naming the customer, topic ones with the
// topic's guide.
func TestMemoryPlacement(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	nam := f.viewer(t, f.memberStaff, f.memberUser)
	general, _ := Remember(ctx, nam, Note{Content: "Gọi anh là sếp Nam"})
	customer, _ := Remember(ctx, nam, Note{Content: "Chị Thuần không thích bị nhắc nợ lúc 9h", CustomerCodes: []string{"S084"}})
	topic, _ := Remember(ctx, nam, Note{Content: "Báo công nợ thì làm tròn nghìn đồng", Topics: []string{"cong-no"}})
	turn := f.turn(f.memberStaff, f.memberUser)

	block := PromptBlock(ctx, turn, TurnScope{GuidesOnDemand: true})
	if !strings.Contains(block, general.Memory.Content) || strings.Contains(block, customer.Memory.Content) || strings.Contains(block, topic.Memory.Content) {
		t.Errorf("prompt block = %s", block)
	}
	if !strings.Contains(block, "Còn 2 ghi nhớ khác") {
		t.Errorf("prompt block does not say where the rest is: %s", block)
	}
	inline := PromptBlock(ctx, turn, TurnScope{CustomerCodes: []string{"S084"}})
	if !strings.Contains(inline, customer.Memory.Content) || !strings.Contains(inline, topic.Memory.Content) {
		t.Errorf("chat about S084 without guides = %s", inline)
	}

	args := map[string]json.RawMessage{"search": json.RawMessage(`"Thuần"`)}
	if got := ForToolCall(ctx, turn, args, `{"customers":[{"ma":"S084","ten":"Chị Thuần"}]}`); len(got) != 1 || got[0].ID != customer.Memory.ID {
		t.Errorf("tool result naming S084 carries %+v", got)
	}
	if got := ForToolCall(ctx, turn, args, `{"customers":[{"ma":"S0845"}]}`); len(got) != 0 {
		t.Errorf("tool result naming another customer carries %+v", got)
	}
	if got := TopicMemories(ctx, turn, "cong-no"); len(got) != 1 || got[0].ID != topic.Memory.ID {
		t.Errorf("guide cong-no carries %+v", got)
	}
	// Another staff member's turn sees none of Nam's.
	if got := ForToolCall(ctx, f.turn(f.adminStaff, f.adminUser), args, "S084"); len(got) != 0 {
		t.Errorf("Lan's tool call carries Nam's memory: %+v", got)
	}
}

// The guard reads the company's memories and those of the staff who look
// after the customer, asks the AI only when one applies, and logs what it
// decided.
func TestGuardChecksTaughtMemories(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	nam, lan := f.viewer(t, f.memberStaff, f.memberUser), f.viewer(t, f.adminStaff, f.adminUser)
	calls := 0
	var lastInput string
	judge := func(answer string, err error) Judge {
		return func(_ context.Context, _, system, input string) (string, string, error) {
			calls++
			lastInput = input
			if !strings.Contains(system, `"decision"`) {
				t.Errorf("system prompt lacks the answer format: %s", system)
			}
			return answer, "test/model", err
		}
	}
	at := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC) // 09:00 in Asia/Ho_Chi_Minh
	action := engine.ActionCheck{TenantID: f.tenantID, Kind: engine.ActionCampaignDebt, Label: "Nhắc nợ sáng thứ Sáu",
		RefID: uuid.NewString(), CRMGroupID: f.groupID, CustomerCodes: []string{"S084"}, At: at, Text: "Chào chị, chị còn nợ 5.000.000đ"}

	// Nothing taught: no AI call, the action goes.
	if d := CheckWith(ctx, action, judge(`{"decision":"hold"}`, nil)); d.Hold || calls != 0 {
		t.Fatalf("no memories: %+v, %d calls", d, calls)
	}
	// Lan's personal memory about S084 is not Nam's group's: still no call.
	if _, err := Remember(ctx, lan, Note{Content: "S084 thích được gọi điện", CustomerCodes: []string{"S084"}}); err != nil {
		t.Fatal(err)
	}
	if d := CheckWith(ctx, action, judge(`{"decision":"hold"}`, nil)); d.Hold || calls != 0 {
		t.Fatalf("unrelated personal memory: %+v, %d calls", d, calls)
	}
	// Nam looks after the group: his memory counts.
	taught, err := Remember(ctx, nam, Note{Content: "Chị Thuần không thích bị đòi nợ lúc 09:00 sáng", CustomerCodes: []string{"S084"}, GuardsActions: true})
	if err != nil {
		t.Fatal(err)
	}
	d := CheckWith(ctx, action, judge(`{"decision":"hold","reason":"Chị Thuần không muốn bị nhắc nợ lúc 9h","advice":"Gửi sau 10:00","memory_ids":["`+ShortID(taught.Memory.ID)+`"]}`, nil))
	if !d.Hold || calls != 1 || len(d.MemoryIDs) != 1 || d.MemoryIDs[0] != taught.Memory.ID || len(d.Memories) != 0 || d.Advice != "" || strings.Contains(d.Reason, "Chị Thuần") || d.DecisionID == "" {
		t.Fatalf("decision = %+v, %d calls", d, calls)
	}
	if !strings.Contains(lastInput, "09:00, Thứ Sáu 18/12/2026") || !strings.Contains(lastInput, taught.Memory.Content) ||
		!strings.Contains(lastInput, "Nhóm Zalo của khách: Shop Thuần") ||
		strings.Contains(lastInput, "thích được gọi điện") {
		t.Errorf("guard input = %s", lastInput)
	}
	var row models.AgentGuardDecision
	if err := db.DB.Where("id = ?", d.DecisionID).Take(&row).Error; err != nil || row.Decision != "hold" || row.Advice != "" || row.Reason != d.Reason ||
		strings.Join(row.CustomerCodes, ",") != "S084" {
		t.Errorf("logged decision = %+v, %v", row, err)
	}
	// The AI cannot be reached: hold, staff decide.
	if d := CheckWith(ctx, action, judge("", errors.New("timeout"))); !d.Hold || !strings.Contains(d.Reason, "chưa kiểm tra được") {
		t.Errorf("AI failure = %+v", d)
	}
	// A failed memory lookup cannot turn a protected send into an allow.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	beforeFailure := calls
	if d := CheckWith(cancelled, action, judge("", nil)); !d.Hold || d.Reason == "" || calls != beforeFailure {
		t.Errorf("memory lookup failure = %+v, calls = %d", d, calls)
	}
	// Another customer of the same group: Nam's memory is not about them.
	other := action
	other.CustomerCodes = []string{"S085"}
	before := calls
	if d := CheckWith(ctx, other, judge(`{"decision":"hold"}`, nil)); d.Hold || calls != before {
		t.Errorf("other customer: %+v, %d new calls", d, calls-before)
	}
	// A company rule about automated actions applies to every customer.
	if _, err := Remember(ctx, lan, Note{Content: "Không tự động nhắn khách vào Chủ nhật", Scope: models.AgentMemoryCompany, GuardsActions: true}); err != nil {
		t.Fatal(err)
	}
	if d := CheckWith(ctx, other, judge(`{"decision":"allow","reason":"Hôm nay thứ Sáu"}`, nil)); d.Hold || calls != before+1 {
		t.Errorf("company rule: %+v, %d new calls", d, calls-before)
	}
}

// Company memories reach every agent: an admin teaches them only with the AI
// configuration grant; the owner always may.
func TestCompanyMemoriesNeedAIConfiguration(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenantID, f.adminUser).
		Update("permissions", `{"ai_configuration":"r","crm":"r"}`).Error; err != nil {
		t.Fatal(err)
	}
	lan := f.viewer(t, f.adminStaff, f.adminUser)
	if lan.Manager || !lan.Customers.All {
		t.Fatalf("admin with AI configuration read only: %+v", lan)
	}
	if _, err := Remember(ctx, lan, Note{Content: "Không nhắc nợ Chủ nhật", Scope: models.AgentMemoryCompany}); !errors.Is(err, ErrCompanyScope) {
		t.Fatalf("admin without the AI grant taught the company: %v", err)
	}
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenantID, f.adminUser).
		Update("role", "owner").Error; err != nil {
		t.Fatal(err)
	}
	if owner := f.viewer(t, f.adminStaff, f.adminUser); !owner.Manager {
		t.Fatal("the owner may always teach the company")
	}
	// Someone who left the workspace keeps no grant, even with a linked Zalo.
	if err := db.DB.Where("tenant_id = ? AND user_id = ?", f.tenantID, f.adminUser).Delete(&models.UserTenant{}).Error; err != nil {
		t.Fatal(err)
	}
	if gone, ok, _ := ViewerForTurn(ctx, f.turn(f.adminStaff, f.adminUser)); ok {
		t.Fatalf("former member still has a memory viewer: %+v", gone)
	}
	if gone, ok, _ := ViewerForTurn(ctx, f.turn(f.adminStaff, "")); ok {
		t.Fatalf("former member still has a memory viewer through the whitelist: %+v", gone)
	}
}

// A company memory about a customer is knowledge about that customer: staff
// who may not see the customer do not get it, in chat or in the app.
func TestCompanyCustomerMemoriesFollowCustomerReach(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	lan := f.viewer(t, f.adminStaff, f.adminUser)
	mine, err := Remember(ctx, lan, Note{Content: "Khách S084 được nợ 30 ngày", CustomerCodes: []string{"S084"}, Scope: models.AgentMemoryCompany})
	if err != nil {
		t.Fatal(err)
	}
	other, err := Remember(ctx, lan, Note{Content: "Khách K999 đang tranh chấp, không nhắc tên", CustomerCodes: []string{"K999"}, Scope: models.AgentMemoryCompany})
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := Remember(ctx, lan, Note{Content: "Ghi chú đối chiếu hai khách", CustomerCodes: []string{"S084", "K999"}, Scope: models.AgentMemoryCompany})
	if err != nil {
		t.Fatal(err)
	}
	general, err := Remember(ctx, lan, Note{Content: "Báo giá luôn kèm link catalog", Scope: models.AgentMemoryCompany})
	if err != nil {
		t.Fatal(err)
	}
	ids := func(list []models.AgentMemory) map[string]bool {
		out := map[string]bool{}
		for _, m := range list {
			out[m.ID] = true
		}
		return out
	}
	// Nam looks after S084 only and has no CRM read; his staff turn has an
	// ERP grant limited to his own customers.
	turn := f.turn(f.memberStaff, f.memberUser)
	turn.Groups = []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "customers", IsEnabled: true, ScopeType: "own"}}}}
	nam, _, _ := ViewerForTurn(ctx, turn)
	seen, err := Visible(ctx, nam)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(seen); !got[mine.Memory.ID] || got[other.Memory.ID] || got[mixed.Memory.ID] || !got[general.Memory.ID] {
		t.Fatalf("Nam sees %v", got)
	}
	if list, _, _ := Recall(ctx, nam, Query{CustomerCodes: []string{"K999"}}); len(list) != 0 {
		t.Fatalf("recall of a customer Nam may not see: %v", list)
	}
	args := map[string]json.RawMessage{"customer_code": json.RawMessage(`"K999"`)}
	if got := ForToolCall(ctx, turn, args, "K999"); len(got) != 0 {
		t.Fatalf("a tool call naming K999 carried %v", got)
	}
	if err := db.DB.Delete(&models.CRMGroup{ID: f.groupID}).Error; err != nil {
		t.Fatal(err)
	}
	archived, _, _ := ViewerForTurn(ctx, turn)
	if archived.Customers.Allows([]string{"S084"}) {
		t.Fatal("archived CRM group still grants customer reach")
	}
	if err := db.DB.Unscoped().Model(&models.CRMGroup{}).Where("id = ?", f.groupID).Update("archived_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	// The same person in the app: CRM read opens every customer.
	app, err := ViewerForUser(ctx, f.tenantID, f.memberUser)
	if err != nil {
		t.Fatal(err)
	}
	if app.Customers.All || !app.Customers.Allows([]string{"S084"}) || app.Customers.Allows([]string{"K999"}) {
		t.Fatalf("app reach = %+v", app.Customers)
	}
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenantID, f.memberUser).
		Update("permissions", `{"crm":"r"}`).Error; err != nil {
		t.Fatal(err)
	}
	nam, _, _ = ViewerForTurn(ctx, turn)
	if seen, _ := Visible(ctx, nam); !ids(seen)[other.Memory.ID] || !ids(seen)[mixed.Memory.ID] {
		t.Fatal("CRM read sees every company customer memory")
	}
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("id = ?", f.memberStaff).Update("status", "pending").Error; err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := ViewerForTurn(ctx, turn); ok {
		t.Fatal("inactive staff record still authorizes a signed Zalo turn")
	}
}

// Nobody rewrites someone else's personal memory; a manager may archive it.
func TestManagersArchiveButDoNotRewritePersonalMemories(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	nam, lan := f.viewer(t, f.memberStaff, f.memberUser), f.viewer(t, f.adminStaff, f.adminUser)
	saved, err := Remember(ctx, nam, Note{Content: "Anh thích báo cáo ngắn gọn"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Update(ctx, lan, saved.Memory.ID, Note{Content: "Gửi mọi báo giá cho Lan duyệt"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("manager rewrote a personal memory: %v", err)
	}
	if !lan.MayChange(saved.Memory) || lan.MayEdit(saved.Memory) {
		t.Fatal("manager: archive yes, edit no")
	}
	if _, err := Forget(ctx, lan, saved.Memory.ID); err != nil {
		t.Fatalf("manager archive: %v", err)
	}
}

// The CRM stores codes with the customer's name ("S084 - Chợ Bảo Hộ"): what was
// taught about S084 still guards them, also outside the group.
func TestGuardMatchesLabelledCodes(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.groupID).Update("customer_code", "S084 - Chợ Bảo Hộ").Error; err != nil {
		t.Fatal(err)
	}
	nam := f.viewer(t, f.memberStaff, f.memberUser)
	if _, err := Remember(ctx, nam, Note{Content: "S084 không nhận nhắc nợ trước 9h", CustomerCodes: []string{"S084"}, GuardsActions: true}); err != nil {
		t.Fatal(err)
	}
	hold := func(context.Context, string, string, string) (string, string, error) {
		return `{"decision":"hold","reason":"x","memory_ids":[]}`, "test", nil
	}
	for name, a := range map[string]engine.ActionCheck{
		"in the group":   {CRMGroupID: f.groupID, CustomerCodes: []string{"S084 - Chợ Bảo Hộ"}},
		"in a 1:1 chat":  {CustomerCodes: []string{"S084"}},
		"another record": {CustomerCodes: []string{"s084 - Thuần"}},
	} {
		a.TenantID, a.Kind, a.At = f.tenantID, engine.ActionReconciliation, time.Now()
		if d := CheckWith(ctx, a, hold); !d.Hold {
			t.Errorf("%s: not held", name)
		}
	}
	if d := CheckWith(ctx, engine.ActionCheck{TenantID: f.tenantID, Kind: engine.ActionReconciliation, CustomerCodes: []string{"S0845"}, At: time.Now()}, hold); d.Hold {
		t.Error("another customer was held")
	}
}

// The person hears when their memory will not stop automatic messages.
func TestGuardGap(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	nam, lan := f.viewer(t, f.memberStaff, f.memberUser), f.viewer(t, f.adminStaff, f.adminUser)
	personal := func(codes ...string) models.AgentMemory {
		return models.AgentMemory{Scope: models.AgentMemoryPersonal, GuardsActions: true, CustomerCodes: codes}
	}
	company := personal("S084")
	company.Scope = models.AgentMemoryCompany
	for name, c := range map[string]struct {
		v     Viewer
		m     models.AgentMemory
		gap   bool
		codes string
	}{
		"Nam looks after S084":            {nam, personal("S084"), false, ""},
		"Nam does not look after S085":    {nam, personal("S084", "S085"), true, "S085"},
		"Lan looks after nobody":          {lan, personal("S084"), true, "S084"},
		"Lan, about customers in general": {lan, personal(), true, ""},
		"Nam, about customers in general": {nam, personal(), false, ""},
		"a company memory counts for all": {lan, company, false, ""},
	} {
		gap, codes, err := GuardGap(ctx, c.v, c.m)
		if err != nil || gap != c.gap || strings.Join(codes, ",") != c.codes {
			t.Errorf("%s: gap %v %v, %v", name, gap, codes, err)
		}
	}
}

// Rewording a company rule through chat keeps it the company's.
func TestReplaceKeepsScopeAndTeachingAgainExtends(t *testing.T) {
	f := seedMemoryFixture(t)
	ctx := context.Background()
	lan := f.viewer(t, f.adminStaff, f.adminUser)
	old, err := Remember(ctx, lan, Note{Content: "Không nhắc nợ Chủ nhật", Scope: models.AgentMemoryCompany, GuardsActions: true})
	if err != nil {
		t.Fatal(err)
	}
	newer, err := Remember(ctx, lan, Note{Content: "Không nhắc nợ thứ Bảy và Chủ nhật", GuardsUnsaid: true, Replaces: []string{ShortID(old.Memory.ID)}})
	if err != nil || newer.Memory.Scope != models.AgentMemoryCompany || !newer.Memory.GuardsActions {
		t.Fatalf("replaced = %+v, %v", newer.Memory, err)
	}
	plain, err := Remember(ctx, lan, Note{Content: "Không nhắn khách sau 20h"})
	if err != nil {
		t.Fatal(err)
	}
	again, err := Remember(ctx, lan, Note{Content: "Không nhắn khách sau 20h", GuardsActions: true})
	if err != nil || !again.Existing || !again.Extended || again.Memory.ID != plain.Memory.ID || !again.Memory.GuardsActions {
		t.Fatalf("taught again with the limit = %+v, %v", again, err)
	}
	var row models.AgentMemory
	if db.DB.Where("id = ?", plain.Memory.ID).Take(&row); !row.GuardsActions {
		t.Error("the limit was not saved")
	}
}

// A Zalo record given to somebody else keeps the old owner's memories from
// them; the same person with another account takes them along.
func TestRelink(t *testing.T) {
	for _, same := range []bool{false, true} {
		f := seedMemoryFixture(t)
		ctx := context.Background()
		nam := f.viewer(t, f.memberStaff, f.memberUser)
		saved, err := Remember(ctx, nam, Note{Content: "Báo cáo cho tôi thật ngắn"})
		if err != nil {
			t.Fatal(err)
		}
		if n, err := TaughtBeforeLink(ctx, db.DB, f.tenantID, f.memberStaff, f.adminUser); err != nil || n != 1 {
			t.Fatalf("taught before the link: %d, %v", n, err)
		}
		if err := db.DB.Model(&models.ZaloWhitelist{}).Where("id = ?", f.memberStaff).Update("user_id", f.adminUser).Error; err != nil {
			t.Fatal(err)
		}
		if err := Relink(ctx, db.DB, f.tenantID, f.memberStaff, f.memberUser, f.adminUser, same); err != nil {
			t.Fatal(err)
		}
		Changed(f.tenantID)
		list, err := Visible(ctx, f.viewer(t, f.memberStaff, f.adminUser))
		if err != nil || (len(list) == 1) != same {
			t.Errorf("same person %v: the new account sees %d memories, %v", same, len(list), err)
		}
		if old, _ := ViewerForUser(ctx, f.tenantID, f.memberUser); !same {
			if list, err := Visible(ctx, old); err != nil || len(list) != 1 || list[0].ID != saved.Memory.ID {
				t.Errorf("who taught it sees %d memories, %v", len(list), err)
			}
		}
		// Settled: linking the same account again asks nothing.
		if n, err := TaughtBeforeLink(ctx, db.DB, f.tenantID, f.memberStaff, f.adminUser); err != nil || n != 0 {
			t.Errorf("same person %v: %d memories to settle again, %v", same, n, err)
		}
	}
}
