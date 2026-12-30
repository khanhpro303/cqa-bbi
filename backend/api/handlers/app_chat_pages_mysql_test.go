package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/reconciliationjob"
)

// appPagesFixture is a workspace with something on its pages, and the app's
// real routes behind the chat.
type appPagesFixture struct {
	*appChatFixture
	channel, group, customer, job, complaint, document, mission string
}

func newAppPagesFixture(t *testing.T) *appPagesFixture {
	t.Helper()
	f := &appPagesFixture{appChatFixture: newAppChatFixture(t), channel: pkg.NewUUID(), group: pkg.NewUUID(), customer: pkg.NewUUID(),
		job: pkg.NewUUID(), complaint: pkg.NewUUID(), document: pkg.NewUUID(), mission: pkg.NewUUID()}
	middleware.SetJWTSecret(stockFixtureSigningKey)
	f.cfg.RateLimitPerIP = 5000
	f.api.WithPages(AppRoutes(f.cfg))
	for _, row := range []any{
		&models.Channel{ID: f.channel, TenantID: f.tenant, Name: "OA Sỉ", ChannelType: "zalo_oa", CredentialsEncrypted: []byte("ma-bi-mat"), Metadata: `{"oa_secret_key":"khoa-bi-mat"}`, IsActive: true},
		&models.CRMGroup{ID: f.group, TenantID: f.tenant, Name: "Nhóm Huy", ChannelID: f.channel, CustomerCode: "S001_1 - Huy", ZaloGroupID: "g1"},
		&models.ZaloCustomer{ID: f.customer, TenantID: f.tenant, Name: "Anh Huy", PhoneNumber: "0901000111", Status: "pending", VerifyToken: "ma-xac-thuc"},
		&models.Job{ID: f.job, TenantID: f.tenant, JobType: "qc_analysis", Name: "Chấm điểm CSKH", InputChannelIDs: "[]", Outputs: "[]", RulesConfig: "{}", ScheduleType: "manual"},
		&models.CustomerCase{ID: f.complaint, TenantID: f.tenant, CaseKind: "complaint", Title: "Mũ bị xước", Detail: "Khách báo mũ xước", CustomerName: "Huy", Images: "[]", Type: "product_defect"},
		&models.KnowledgeDocument{ID: f.document, TenantID: f.tenant, Title: "Chính sách bảo hành", Source: "text", Audience: "public", Enabled: true, Status: knowledge.StatusReady},
		&models.SalesMission{ID: f.mission, TenantID: f.tenant, Title: "Lô FF901", CustomerCode: "S001_1 - Huy", SKU: "FF901-M", Quantity: 10, OpeningPrice: 900, FloorPrice: 765432, Status: "paused"},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Exec("DELETE s FROM campaign_segments s JOIN campaigns c ON c.id = s.campaign_id WHERE c.tenant_id = ?", f.tenant)
		for _, m := range []any{&models.Campaign{}, &models.CRMGroupCustomerCode{}, &models.ZaloCustomerCode{}, &models.ZaloCustomer{}, &models.CustomerCaseEvent{},
			&models.CustomerCase{}, &models.KnowledgeChunk{}, &models.KnowledgeDocument{}, &models.SalesMissionEvent{}, &models.SalesMission{}} {
			if db.DB.Migrator().HasColumn(m, "tenant_id") {
				db.DB.Unscoped().Where("tenant_id = ?", f.tenant).Delete(m)
			}
		}
		db.DB.Unscoped().Where("tenant_id = ?", f.tenant).Delete(&models.CRMGroup{})
	})
	return f
}

// find asks app_find through a turn.
func (m *appChatMember) find(args gin.H) (map[string]any, string) {
	m.Helper()
	var got string
	m.ask(gin.H{"text": "Tìm giúp"}, toolOnce(&got, agents.ToolAppFind, args))
	var out map[string]any
	_ = json.Unmarshal([]byte(got), &out)
	return out, got
}

// prepare asks app_do through a turn; card is nil when it was refused.
func (m *appChatMember) prepare(action, id string, fields any) (card map[string]any, got string) {
	m.Helper()
	data, _ := json.Marshal(fields)
	_, _, cards := m.ask(gin.H{"text": "Làm giúp"}, toolOnce(&got, agents.ToolAppDo, gin.H{"action": action, "id": id, "fields": string(data)}))
	if len(cards) == 0 {
		return nil, got
	}
	return cards[len(cards)-1], got
}

func (m *appChatMember) confirm(card map[string]any) (status, result string) {
	m.Helper()
	out := m.must(http.MethodPost, "/actions/"+card["id"].(string)+"/confirm", nil, http.StatusOK)
	if inner, ok := out["action"].(map[string]any); ok {
		out = inner
	}
	return fmt.Sprint(out["status"]), fmt.Sprint(out["result"])
}

func cardField(card map[string]any, key string) string {
	fields, _ := card["card"].(map[string]any)["fields"].([]any)
	for _, field := range fields {
		if f := field.(map[string]any); f["key"] == key {
			return f["value"].(string)
		}
	}
	return ""
}

// Every page opens for the owner, gives what its rows are called, and keeps
// back what only the server may know.
func TestAppChatFindsOnEveryPageMySQL(t *testing.T) {
	f := newAppPagesFixture(t)
	owner := f.member(t, "Mai", "owner", `{}`)
	seeded := map[string]string{"channels": f.channel, "crm_groups": f.group, "customers": f.customer, "jobs": f.job, "complaints": f.complaint, "documents": f.document, "sales_missions": f.mission}
	for _, module := range appPageModules {
		out, raw := owner.find(gin.H{"module": module.Name})
		if out["module"] != module.Name || out["error"] != nil {
			t.Errorf("%s: %s", module.Name, raw)
			continue
		}
		for _, secret := range []string{"bi-mat", "ma-xac-thuc", "765432", "floor_price", "oa_secret_key"} {
			if strings.Contains(raw, secret) {
				t.Errorf("%s gives the model %q: %s", module.Name, secret, raw)
			}
		}
		id := seeded[module.Name]
		if id == "" {
			continue
		}
		items := out["items"].([]any)
		at := slices.IndexFunc(items, func(v any) bool { return v.(map[string]any)["id"] == id })
		if at < 0 {
			t.Errorf("%s: %s is not found: %s", module.Name, id, raw)
			continue
		}
		title := strings.ReplaceAll(cmpOr(module.Title, "name"), ".", "_")
		if items[at].(map[string]any)[title] == nil {
			t.Errorf("%s: the row has no %s: %v", module.Name, title, items[at])
		}
		if one, raw := owner.find(gin.H{"module": module.Name, "id": id}); one["total"] != float64(1) || len(one["items"].([]any)) != 1 {
			t.Errorf("%s by ID: %s", module.Name, raw)
		}
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// A button is pressed as the member: with their rights when it runs, with the
// page's own checks, and in the activity log under their name.
func TestAppChatPressesButtonsMySQL(t *testing.T) {
	f := newAppPagesFixture(t)
	lan := f.member(t, "Lan", "member", `{"crm":"rw","channels":"r","knowledge":"rw"}`)
	viewer := f.member(t, "Minh", "member", `{"crm":"r"}`)

	// What a member may not do is not offered, and is refused when tried.
	if names := appChatToolList(viewer.must(http.MethodGet, "", nil, http.StatusOK)); slices.Contains(names, agents.ToolAppDo) || !slices.Contains(names, agents.ToolAppFind) {
		t.Errorf("a member who only reads the CRM is offered %v", names)
	}
	if out, raw := viewer.find(gin.H{"module": "crm_groups"}); len(out["actions"].([]any)) != 0 || len(out["items"].([]any)) != 1 {
		t.Errorf("a reader finds %s", raw)
	}
	if card, got := viewer.prepare("group_edit", f.group, gin.H{"name": "X"}); card != nil {
		t.Errorf("a reader prepared a change: %s", got)
	}
	if card, got := lan.prepare("job_delete", f.job, gin.H{}); card != nil {
		t.Errorf("a member without jobs prepared deleting one: %s", got)
	}

	// A campaign is made as a draft once the card is confirmed.
	campaigns := func() (rows []models.Campaign) {
		db.DB.Where("tenant_id = ?", f.tenant).Find(&rows)
		return rows
	}
	card, got := lan.prepare("campaign_create", "", gin.H{"name": "Hàng mới", "channel_id": f.channel, "text": "Mũ mới đã về", "group_ids": []string{f.group}, "run_at": "2099-01-02 09:30"})
	if card == nil {
		t.Fatalf("campaign_create: %s", got)
	}
	if cardField(card, "group_ids") != "Nhóm Huy" || cardField(card, "channel_id") != "OA Sỉ" || cardField(card, "run_at") != "09:30 02/01/2099" || len(campaigns()) != 0 {
		t.Errorf("card = %v, campaigns = %d", card, len(campaigns()))
	}
	if status, result := lan.confirm(card); status != "done" {
		t.Fatalf("campaign_create = %s %s", status, result)
	}
	rows := campaigns()
	if len(rows) != 1 || rows[0].Name != "Hàng mới" || rows[0].Status != "draft" {
		t.Fatalf("campaigns = %+v", rows)
	}
	var segments []models.CampaignSegment
	db.DB.Where("campaign_id = ?", rows[0].ID).Find(&segments)
	if len(segments) != 1 || segments[0].RunAt == nil || segments[0].RunAt.UTC().Format("2006-01-02 15:04") != "2099-01-02 02:30" {
		t.Errorf("segments = %+v", segments)
	}

	// Editing one field keeps the rest of the form.
	card, got = lan.prepare("campaign_edit", rows[0].ID, gin.H{"name": "Hàng mới về"})
	if card == nil || cardField(card, "name") != "Hàng mới → Hàng mới về" {
		t.Fatalf("campaign_edit: %v %s", card, got)
	}
	if status, result := lan.confirm(card); status != "done" {
		t.Fatalf("campaign_edit = %s %s", status, result)
	}
	edited := campaigns()[0]
	db.DB.Where("campaign_id = ?", edited.ID).Find(&segments)
	if edited.Name != "Hàng mới về" || edited.ChannelID != f.channel || len(segments) != 1 || segments[0].GroupID != f.group {
		t.Errorf("after the edit = %+v %+v", edited, segments)
	}

	// The activity log names the member and what the page did.
	var logged int64
	db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND user_id = ?", f.tenant, lan.id).Count(&logged)
	if logged == 0 {
		t.Error("nothing is in the activity log under the member's name")
	}

	// A card says what would happen; once that is no longer so, it does nothing.
	card, _ = lan.prepare("group_edit", f.group, gin.H{"name": "Nhóm anh Huy"})
	db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.group).Update("name", "Nhóm Huy 2")
	if status, result := lan.confirm(card); status != "failed" || !strings.Contains(result, "đã thay đổi") {
		t.Errorf("a card about an older row = %s %s", status, result)
	}
	name := func() string {
		var group models.CRMGroup
		db.DB.Where("id = ?", f.group).Take(&group)
		return group.Name
	}
	if name() != "Nhóm Huy 2" {
		t.Errorf("the group is now %q", name())
	}

	// A newer card takes the older one back.
	older, _ := lan.prepare("group_edit", f.group, gin.H{"name": "A"})
	newer, _ := lan.prepare("group_edit", f.group, gin.H{"name": "B"})
	if code, body := lan.do(http.MethodPost, "/actions/"+older["id"].(string)+"/confirm", nil); code == http.StatusOK && name() != "Nhóm Huy 2" {
		t.Errorf("the older card still ran: %d %v", code, body)
	}

	// Rights taken away before the press count.
	db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, lan.id).Update("permissions", `{"crm":"r"}`)
	if code, body := lan.do(http.MethodPost, "/actions/"+newer["id"].(string)+"/confirm", nil); code != http.StatusForbidden && !strings.Contains(fmt.Sprint(body), "quyền") {
		t.Errorf("a press without the right = %d %v", code, body)
	}
	if name() != "Nhóm Huy 2" {
		t.Errorf("the group was changed without the right: %q", name())
	}
}

// Work updates in a group are for an owner or admin to switch, and only on an
// internal group.
func TestAppChatSwitchesGroupWorkUpdatesMySQL(t *testing.T) {
	f := newAppPagesFixture(t)
	lan := f.member(t, "Lan", "member", `{"crm":"rw"}`)
	if card, got := lan.prepare("group_edit", f.group, gin.H{"internal": true, "work_updates": true}); card != nil || !strings.Contains(got, "Chỉ chủ đơn vị") {
		t.Errorf("a member prepared work updates: %v %s", card, got)
	}
	boss := f.member(t, "Mai", "admin", `{}`)
	if card, got := boss.prepare("group_edit", f.group, gin.H{"work_updates": true}); card != nil || !strings.Contains(got, "Chỉ nhóm nội bộ") {
		t.Errorf("work updates of a customer group: %v %s", card, got)
	}
	for _, link := range []any{&models.CRMGroupCustomer{}, &models.CRMGroupCustomerCode{}} {
		db.DB.Where("group_id = ?", f.group).Delete(link)
	}
	db.DB.Model(&models.CRMGroup{}).Where("id = ?", f.group).Updates(map[string]any{"bot_internal": true, "customer_code": ""})
	for _, on := range []bool{true, false} {
		card, got := boss.prepare("group_edit", f.group, gin.H{"work_updates": on})
		if card == nil {
			t.Fatalf("work_updates %v: %s", on, got)
		}
		status, result := boss.confirm(card)
		var group models.CRMGroup
		db.DB.Where("id = ?", f.group).Take(&group)
		if status != "done" || group.BotWorkUpdates != on || !group.BotInternal {
			t.Errorf("work_updates %v = %s %s, group %+v", on, status, result, group)
		}
	}
}

// Wrong fields and things of another workspace never make a card.
func TestAppChatRefusesWrongFieldsMySQL(t *testing.T) {
	f := newAppPagesFixture(t)
	owner := f.member(t, "Mai", "owner", `{}`)
	other := pkg.NewUUID()
	foreign := models.CRMGroup{ID: pkg.NewUUID(), TenantID: other, Name: "Nhóm công ty khác", ChannelID: f.channel}
	if err := db.DB.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Unscoped().Delete(&foreign) })
	for _, test := range []struct {
		action, id string
		fields     gin.H
		want       string
	}{
		{"group_edit", foreign.ID, gin.H{"name": "X"}, "not_found"},
		{"group_edit", "", gin.H{"name": "X"}, "invalid_arguments"},
		{"group_edit", f.group, gin.H{}, "invalid_fields"},
		{"group_edit", f.group, gin.H{"tenant_id": other}, "invalid_fields"},
		{"channel_on", f.channel, gin.H{"on": "true"}, "invalid_fields"},
		{"campaign_create", "", gin.H{"name": "A", "channel_id": f.channel, "text": "B", "group_ids": []string{foreign.ID}, "run_at": "2099-01-02 09:30"}, "not_found"},
		{"campaign_create", "", gin.H{"name": "A", "channel_id": f.channel, "text": "B", "group_ids": []string{f.group}, "run_at": "2001-01-02 09:30"}, "not_possible"},
		{"job_run_debt", f.job, gin.H{}, "not_possible"},
		{"job_run", f.job, gin.H{"mode": "conditional", "from": "2026-12-02"}, "not_possible"},
		{"job_edit", f.job, gin.H{"schedule_type": "cron", "schedule_cron": "khi nào rảnh"}, "invalid_fields"},
		{"users_invite", "", gin.H{}, "tool_not_allowed"},
	} {
		if card, got := owner.prepare(test.action, test.id, test.fields); card != nil || !strings.Contains(got, test.want) {
			t.Errorf("%s %v = %v %s, want %s", test.action, test.fields, card, got, test.want)
		}
	}
	if _, raw := owner.find(gin.H{"module": "crm_groups"}); strings.Contains(raw, "công ty khác") {
		t.Errorf("another workspace's group is found: %s", raw)
	}
}

// The other pages, one button each, through to the database.
func TestAppChatPressesButtonsOfOtherPagesMySQL(t *testing.T) {
	f := newAppPagesFixture(t)
	owner := f.member(t, "Mai", "owner", `{}`)
	for _, test := range []struct {
		action, id string
		fields     gin.H
		table      string
		column     string
		want       string
	}{
		{"channel_rename", f.channel, gin.H{"name": "OA Bán sỉ"}, "channels", "name", "OA Bán sỉ"},
		{"channel_on", f.channel, gin.H{"on": false}, "channels", "is_active", "0"},
		{"job_edit", f.job, gin.H{"schedule_type": "cron", "schedule_cron": "0 8 * * 1"}, "jobs", "schedule_cron", "0 8 * * 1"},
		{"complaint_edit", f.complaint, gin.H{"status": "resolved", "resolution": "Đã đổi mũ"}, "customer_cases", "status", "resolved"},
		{"document_edit", f.document, gin.H{"audience": "internal"}, "knowledge_documents", "audience", "internal"},
		{"document_on", f.document, gin.H{"on": false}, "knowledge_documents", "enabled", "0"},
		{"mission_status", f.mission, gin.H{"status": "cancelled"}, "sales_missions", "status", "cancelled"},
		{"customer_approve", f.customer, gin.H{"customer_codes": []string{"S001_1 - Huy"}}, "zalo_customers", "customer_code", "S001_1 - Huy"},
		{"group_edit", f.group, gin.H{"customer_codes": []string{"S001_2 - Lan"}}, "crm_groups", "customer_code", "S001_2 - Lan"},
		{"document_archive", f.document, gin.H{}, "knowledge_documents", "status", "archived"},
	} {
		card, got := owner.prepare(test.action, test.id, test.fields)
		if card == nil {
			t.Errorf("%s: no card: %s", test.action, got)
			continue
		}
		status, result := owner.confirm(card)
		var value string
		if err := db.DB.Table(test.table).Where("id = ?", test.id).Select(test.column).Row().Scan(&value); err != nil || status != "done" || value != test.want {
			t.Errorf("%s = %s %s; %s.%s = %q, %v, want %q", test.action, status, result, test.table, test.column, value, err, test.want)
		}
	}
}

// A card says what the page would show, and what is sent leaves nothing of
// what was there before.
func TestAppChatCardsSayWhatHappensMySQL(t *testing.T) {
	f := newAppPagesFixture(t)
	owner := f.member(t, "Mai", "owner", `{}`)
	runner := f.member(t, "Lan", "member", `{"jobs":"rw"}`)
	if card, got := owner.prepare("document_add_text", "", gin.H{"title": "Ghi chú", "content": "Chỉ nội bộ"}); card == nil || cardField(card, "audience") != "public" {
		t.Errorf("who a new document is for is not said: %v %s", card, got)
	}
	if card, got := owner.prepare("group_remove_members", f.group, gin.H{"customer_ids": []string{f.customer}}); card == nil || cardField(card, "crm_only") != "off" {
		t.Errorf("leaving the Zalo group is not said: %v %s", card, got)
	}

	// A complaint given to another person does not keep the account of the first.
	db.DB.Model(&models.CustomerCase{}).Where("id = ?", f.complaint).Updates(map[string]any{"assignee_name": "Lan", "assignee_id": runner.id})
	card, got := owner.prepare("complaint_edit", f.complaint, gin.H{"assignee_name": "Minh"})
	if card == nil || cardField(card, "assignee_name") != "Lan → Minh" {
		t.Fatalf("complaint_edit: %v %s", card, got)
	}
	status, result := owner.confirm(card)
	var after models.CustomerCase
	db.DB.Where("id = ?", f.complaint).Take(&after)
	if status != "done" || after.AssigneeName != "Minh" || after.AssigneeID != "" {
		t.Errorf("complaint = %s %s, %q %q", status, result, after.AssigneeName, after.AssigneeID)
	}

	// The owners a new list replaces are on the card, and watched.
	if err := db.DB.Create(&models.CRMGroupOwner{GroupID: f.group, ZaloCustomerID: f.customer, TenantID: f.tenant}).Error; err != nil {
		t.Fatal(err)
	}
	card, got = owner.prepare("group_owners", f.group, gin.H{"customer_ids": []string{}})
	if card == nil || cardField(card, "current_owners") != "Anh Huy" {
		t.Fatalf("group_owners: %v %s", card, got)
	}
	db.DB.Where("group_id = ?", f.group).Delete(&models.CRMGroupOwner{})
	if status, result := owner.confirm(card); status != "failed" || !strings.Contains(result, "đã thay đổi") {
		t.Errorf("owners changed meanwhile: %s %s", status, result)
	}

	// Whom a code belongs to is said only to who may see customers.
	job := models.Job{ID: pkg.NewUUID(), TenantID: f.tenant, JobType: reconciliationjob.JobType, Name: "Đối soát", InputChannelIDs: "[]", Outputs: "[]", RulesConfig: "{}", ScheduleType: "manual"}
	if err := db.DB.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	run := gin.H{"mode": "check", "codes": []string{"S001_1 - Huy"}}
	if card, got := owner.prepare("job_run_reconciliation", job.ID, run); card == nil || !strings.Contains(cardField(card, "codes"), "(Huy)") {
		t.Errorf("the owner's card: %v %s", card, got)
	}
	if card, got := runner.prepare("job_run_reconciliation", job.ID, run); card != nil && strings.Contains(cardField(card, "codes"), "(") {
		t.Errorf("a member without the CRM reads whose code it is: %v %s", card, got)
	}
	if card, got := owner.prepare("job_run_reconciliation", job.ID, gin.H{"mode": "now", "codes": []string{}}); card != nil {
		t.Errorf("an empty list would send to all: %v %s", card, got)
	}
	if card, _ := owner.prepare("job_run_reconciliation", job.ID, gin.H{"mode": "now"}); card == nil || cardField(card, "codes") != "all" {
		t.Errorf("sending to all is not said: %v", card)
	}
}

// A member who asks for an order they cannot place is told why and where.
func TestAppChatTellsWhyOrdersAreClosedMySQL(t *testing.T) {
	f := newAppPagesFixture(t)
	why := func(member *appChatMember) (out []string) {
		blocked, _ := member.must(http.MethodGet, "", nil, http.StatusOK)["orders_blocked"].([]any)
		for _, one := range blocked {
			out = append(out, one.(map[string]any)["why"].(string))
		}
		return out
	}
	owner, clerk := f.member(t, "Mai", "owner", `{}`), f.member(t, "Lan", "member", `{"orders":"r","crm":"r"}`)
	if got := why(clerk); !slices.Equal(got, []string{"no_right", "no_right", "no_right"}) {
		t.Errorf("a reader = %v", got)
	}
	if got := why(owner); !slices.Equal(got, []string{"not_open", "not_open", "not_open"}) {
		t.Errorf("before the company opens writing = %v", got)
	}
	for _, resource := range []string{resourceOrderCreate, resourceOrderUpdate, resourceOrderCancel} {
		f.scope(t, resource, "all")
	}
	tools := appChatToolList(owner.must(http.MethodGet, "", nil, http.StatusOK))
	if got := why(owner); len(got) != 0 || !slices.Contains(tools, "draft_order_create") || !slices.Contains(tools, "draft_order_update") || !slices.Contains(tools, "draft_order_cancel") {
		t.Errorf("once open = %v, tools %v", got, tools)
	}
	seller := f.member(t, "Hoa", "member", `{"orders":"rw","crm":"r"}`)
	if got := why(seller); !slices.Contains(got, "not_staff") {
		t.Errorf("a seller who is not linked = %v", got)
	}
	seller.ask(gin.H{"text": "Lên đơn"}, toolOnce(new(string), agents.ToolAppFind, gin.H{"module": "crm_groups"}))
	if !strings.Contains(f.seen[0].System, "THAO TÁC ĐƠN HÀNG ĐANG KHÓA") {
		t.Error("the model is not told why orders are closed")
	}
}
