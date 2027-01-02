package handlers

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/mcp"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// staffAppChat is the Zalo chats of a fixture whose bot has the app's real
// pages behind it.
type staffAppChat struct {
	*testing.T
	dongNghiepFixture
	call  func(*engine.GroupPermissionContext, string, map[string]any) (map[string]any, bool)
	later func(time.Duration)
}

func newStaffAppChat(t *testing.T, channel string) staffAppChat {
	t.Helper()
	setDongNghiepFixtureEnv(t)
	f := newDongNghiepFixture(t, channel)
	c := staffAppChat{T: t, dongNghiepFixture: f, call: f.internalGroupCalls(t), later: showCustomerEmails(t, f.tenant)}
	useMessagesPage(t, &config.Config{EncryptionKey: dongNghiepFixtureKey}, f.tenant)
	t.Cleanup(func() {
		db.DB.Exec("DELETE s FROM campaign_segments s JOIN campaigns c ON c.id = s.campaign_id WHERE c.tenant_id = ?", f.tenant)
		for _, m := range append(appchat.Tables(), &models.Campaign{}, &models.AgentTaskEvent{}, &models.AgentTask{}) {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	return c
}

func (c staffAppChat) owner() *engine.GroupPermissionContext {
	return c.chat(dongNghiepFixtureManager)
}
func (c staffAppChat) mia() *engine.GroupPermissionContext { return c.chat(dongNghiepFixtureMia) }

func (c staffAppChat) may(permissions string) {
	c.Helper()
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", c.tenant, c.dongNghiepFixture.mia).Update("permissions", permissions).Error; err != nil {
		c.Fatal(err)
	}
}

func (c staffAppChat) must(p *engine.GroupPermissionContext, tool string, args map[string]any) map[string]any {
	c.Helper()
	body, failed := c.call(p, tool, args)
	if failed {
		c.Fatalf("%s %v = %v", tool, args, body)
	}
	return body
}

func (c staffAppChat) refused(p *engine.GroupPermissionContext, tool string, args map[string]any, reason string) {
	c.Helper()
	if body, failed := c.call(p, tool, args); !failed || !strings.Contains(fmt.Sprint(body["message"]), reason) {
		c.Errorf("%s %v = %v, want %q", tool, args, body, reason)
	}
}

func (c staffAppChat) row(id any) (row models.CustomerEmail) {
	c.Helper()
	if err := db.DB.Take(&row, "id = ?", id).Error; err != nil {
		c.Fatal(err)
	}
	return row
}

func appDo(action, id, fields string) map[string]any {
	return map[string]any{"action": action, "id": id, "fields": fields}
}

func appCommit(id any) map[string]any { return map[string]any{"draft_id": id} }

// In their own Zalo chat a staff member uses the pages of the app with the
// rights they have there, as in the in-app chat: they read what would happen,
// and their yes in a later message does it once.
func TestStaffAppChatMySQL(t *testing.T) {
	for _, channel := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channel, func(t *testing.T) {
			c := newStaffAppChat(t, channel)
			group := c.group(t, "Nhóm Huy", "g-huy")
			if err := db.DB.Model(&group).Update("bot_internal", false).Error; err != nil {
				t.Fatal(err)
			}
			name := func() string {
				t.Helper()
				var now models.CRMGroup
				if err := db.DB.Take(&now, "id = ?", group.ID).Error; err != nil {
					t.Fatal(err)
				}
				return now.Name
			}
			rename := func(to string) map[string]any { return appDo("group_edit", group.ID, `{"name":"`+to+`"}`) }

			// Who has them: nobody ticks them, the rights on the pages decide.
			for who, change := range map[string]func(*engine.GroupPermissionContext){
				"no agent":   func(p *engine.GroupPermissionContext) { p.AgentKey, p.AgentTools = "", nil },
				"dry run":    func(p *engine.GroupPermissionContext) { p.DryRun = true },
				"group chat": func(p *engine.GroupPermissionContext) { p.GroupChat = true },
				"stranger":   func(p *engine.GroupPermissionContext) { p.ZaloUserID = "99888" },
				"no message": func(p *engine.GroupPermissionContext) { p.InternalWorkTurnID = "" },
				"a customer": func(p *engine.GroupPermissionContext) { p.AgentType = agents.TierPublic },
			} {
				p := c.owner()
				change(p)
				names, _ := c.call(p, "", nil)
				for _, tool := range agents.StaffAppTools {
					if names[tool] == true {
						t.Errorf("%s: %s is listed", who, tool)
					}
				}
				for tool, args := range map[string]map[string]any{agents.ToolAppFind: {"module": "crm_groups"}, agents.ToolAppDo: rename("X"), agents.ToolAppCommit: {},
					agents.ToolGiveAgentWork: {"agent": "Đồng nghiệp", "title": "x", "goal": "x"}} {
					if body, failed := c.call(p, tool, args); !failed {
						t.Errorf("%s: %s = %v", who, tool, body)
					}
				}
			}
			names, _ := c.call(c.owner(), "", nil)
			for _, tool := range agents.StaffAppTools {
				if names[tool] != true {
					t.Errorf("%s is not listed to the owner", tool)
				}
			}
			c.may(`{"crm":"r"}`)
			if names, _ := c.call(c.mia(), "", nil); names[agents.ToolAppFind] != true || names[agents.ToolAppDo] == true || names[agents.ToolGiveAgentWork] == true || names[agents.ToolAppCommit] == true {
				t.Errorf("a reader of the CRM has %v", names)
			}
			if body, failed := c.call(c.mia(), agents.ToolAppDo, rename("X")); !failed {
				t.Errorf("a reader drafted a change: %v", body)
			}
			if body, failed := c.call(c.mia(), agents.ToolGiveAgentWork, map[string]any{"agent": "Đồng nghiệp", "title": "x", "goal": "x"}); !failed {
				t.Errorf("a reader drafted work: %v", body)
			}
			c.may(`{"crm":"rwd"}`)

			// What is on a page, what can be done here, and what only in the app.
			found := c.must(c.mia(), agents.ToolAppFind, map[string]any{"module": "crm_groups", "query": "Huy"})
			if items, _ := found["items"].([]any); len(items) != 1 || !strings.Contains(fmt.Sprint(items), group.ID) {
				t.Fatalf("found = %v", found)
			}
			if here, app := fmt.Sprint(found["actions"]), fmt.Sprint(found["only_in_app"]); !strings.Contains(here, "group_edit") || strings.Contains(here, "group_remove_members") ||
				!strings.Contains(app, "Đưa nhân viên hoặc khách ra khỏi nhóm") || !strings.Contains(app, appPageDeletes) {
				t.Errorf("actions = %s, only in the app = %s", here, app)
			}

			// Drafted, read back whole, and done by the yes to it alone.
			turn := c.mia()
			id := c.must(turn, agents.ToolAppDo, rename("Nhóm anh Huy"))["draft_id"]
			for _, want := range []string{"⚙️ THAO TÁC CHỜ DUYỆT, CHƯA LÀM", "Mục: Nhóm Huy", "Nhóm Huy → Nhóm anh Huy"} {
				if text := c.row(id).ReadBack; !strings.Contains(text, want) {
					t.Errorf("the person does not read %q:\n%s", want, text)
				}
			}
			for when, p := range map[string]*engine.GroupPermissionContext{"in the same message": turn, "before it was shown": c.mia()} {
				if body := c.must(p, agents.ToolAppCommit, appCommit(id)); body["status"] != "nothing_done" {
					t.Errorf("done %s: %v", when, body)
				}
			}
			c.later(time.Minute)
			if body := c.must(c.owner(), agents.ToolAppCommit, appCommit(id)); body["status"] != "nothing_done" || body["waiting"] != nil {
				t.Errorf("somebody else agreed to it: %v", body)
			}
			note := c.mia()
			note.SecondBrain = &engine.SecondBrainGrant{OnlyNote: true}
			c.refused(note, agents.ToolAppCommit, appCommit(id), "lưu ghi chú")
			if body := c.must(c.mia(), agents.ToolAppCommit, appCommit("")); !strings.Contains(fmt.Sprint(body["waiting"]), fmt.Sprint(id)) {
				t.Errorf("what waits is not told: %v", body)
			}
			if name() != "Nhóm Huy" {
				t.Fatalf("the group is %q before the yes", name())
			}
			for range 2 {
				if body := c.must(c.mia(), agents.ToolAppCommit, appCommit(id)); body["status"] != "done" || fmt.Sprint(body["result"]) == "" {
					t.Fatalf("commit = %v", body)
				}
			}
			if name() != "Nhóm anh Huy" || c.count(t, &models.ActivityLog{}, "user_id = ?", c.dongNghiepFixture.mia) == 0 {
				t.Errorf("the group is %q, and the log must name who did it", name())
			}

			// A newer wish takes the place of the one not agreed to, and says so.
			older := c.must(c.mia(), agents.ToolAppDo, rename("A"))["draft_id"]
			newer := c.must(c.mia(), agents.ToolAppDo, rename("B"))
			if newer["dropped_not_done"] == nil {
				t.Errorf("the dropped draft is not told: %v", newer)
			}
			c.later(time.Minute)
			if body := c.must(c.mia(), agents.ToolAppCommit, appCommit(older)); body["status"] != "nothing_done" {
				t.Errorf("the replaced draft = %v", body)
			}

			// What changed since they read it, and a right taken away, count.
			db.DB.Model(&models.CRMGroup{}).Where("id = ?", group.ID).Update("name", "Nhóm Huy 2")
			if body := c.must(c.mia(), agents.ToolAppCommit, appCommit(newer["draft_id"])); body["status"] != "failed" || !strings.Contains(fmt.Sprint(body["reason"]), "đã thay đổi") || strings.Contains(fmt.Sprint(body["reason"]), "thẻ") {
				t.Errorf("about an older row = %v", body)
			}
			id = c.must(c.mia(), agents.ToolAppDo, rename("C"))["draft_id"]
			c.later(time.Minute)
			c.may(`{"crm":"r"}`)
			if body, _ := c.call(c.mia(), agents.ToolAppCommit, appCommit(id)); body["status"] == "done" || name() != "Nhóm Huy 2" {
				t.Errorf("without the right = %v, the group is %q", body, name())
			}
			c.may(`{"crm":"rwd"}`)
			id = c.must(c.mia(), agents.ToolAppDo, rename("D"))["draft_id"]
			if body := c.must(c.mia(), agents.ToolAppCommit, map[string]any{"draft_id": id, "discard": true}); body["status"] != "discarded" {
				t.Errorf("discard = %v", body)
			}
			c.later(time.Minute)
			if body := c.must(c.mia(), agents.ToolAppCommit, appCommit(id)); body["status"] != "nothing_done" || name() != "Nhóm Huy 2" {
				t.Errorf("a dropped draft = %v", body)
			}

			// Messages to customers have a tool of their own; a slip is refused.
			c.refused(c.owner(), agents.ToolAppDo, appDo("message_send", pkg.NewUUID(), `{"text":"Chào anh"}`), "message_customer")
			if body, failed := c.call(c.mia(), agents.ToolAppDo, appDo("group_edit", pkg.NewUUID(), `{"name":"X"}`)); !failed {
				t.Errorf("a group that is not there = %v", body)
			}
		})
	}
}

// Deleting, and sending to many, are confirmed on a card of the app, whatever
// rights the person has and whatever became of the item since the draft.
func TestStaffAppKeepsDeletesAndBulkInAppMySQL(t *testing.T) {
	c := newStaffAppChat(t, "zalo_oa")
	group := c.group(t, "Nhóm Huy", "g-huy")
	if err := db.DB.Model(&group).Update("bot_internal", false).Error; err != nil {
		t.Fatal(err)
	}
	id := c.must(c.owner(), agents.ToolAppDo, appDo("campaign_create", "", `{"name":"Hàng mới","channel_id":"`+c.channel.ID+`","text":"Mũ mới đã về","group_ids":["`+group.ID+`"],"run_at":"2099-01-02 09:30"}`))["draft_id"]
	c.later(time.Minute)
	if body := c.must(c.owner(), agents.ToolAppCommit, appCommit(id)); body["status"] != "done" {
		t.Fatalf("campaign_create = %v", body)
	}
	var campaign models.Campaign
	if err := db.DB.Take(&campaign, "tenant_id = ?", c.tenant).Error; err != nil || campaign.Status != "draft" {
		t.Fatalf("campaign = %+v, %v", campaign, err)
	}
	c.refused(c.owner(), agents.ToolAppDo, appDo("campaign_delete", campaign.ID, `{}`), appPageDeletes)
	var staff models.ZaloWhitelist
	if err := db.DB.Take(&staff, "tenant_id = ?", c.tenant).Error; err != nil {
		t.Fatal(err)
	}
	c.refused(c.owner(), agents.ToolAppDo, appDo("group_remove_members", group.ID, `{"employee_ids":["`+staff.ID+`"]}`), appPageDeletes)
	c.refused(c.owner(), agents.ToolAppDo, appDo("campaign_send_now", campaign.ID, `{}`), appPageSendsMany)
	c.refused(c.owner(), agents.ToolAppDo, appDo("campaign_status", campaign.ID, `{"status":"active"}`), appPageSendsMany)

	// One that runs meanwhile: an edit would go to all of its groups.
	edit := c.must(c.owner(), agents.ToolAppDo, appDo("campaign_edit", campaign.ID, `{"text":"Mũ mới đã về kho"}`))["draft_id"]
	c.later(time.Minute)
	if err := db.DB.Model(&campaign).Update("status", "active").Error; err != nil {
		t.Fatal(err)
	}
	if body := c.must(c.owner(), agents.ToolAppCommit, appCommit(edit)); body["status"] != "failed" {
		t.Errorf("an edit of a campaign that runs by now = %v", body)
	}
	c.refused(c.owner(), agents.ToolAppDo, appDo("campaign_edit", campaign.ID, `{"text":"Mũ mới đã về kho"}`), appPageSendsMany)
	c.must(c.owner(), agents.ToolAppDo, appDo("campaign_edit", campaign.ID, `{"name":"Hàng mới về"}`)) // its name goes to nobody
	if found := fmt.Sprint(c.must(c.owner(), agents.ToolAppFind, map[string]any{"module": "campaigns"})["only_in_app"]); !strings.Contains(found, "campaign_edit để sửa nội dung, nhóm nhận hoặc lịch của chiến dịch đang chạy") || !strings.Contains(found, "Xóa chiến dịch") {
		t.Errorf("only in the app = %s", found)
	}
	// Setting a group's owners may drop one, who then no longer gets the prices.
	huy, lan := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: c.tenant, Name: "Anh Huy", Status: "approved"}, models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: c.tenant, Name: "Chị Lan", Status: "approved"}
	for _, row := range []any{&huy, &lan, &models.CRMGroupOwner{TenantID: c.tenant, GroupID: group.ID, ZaloCustomerID: huy.ID}} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", c.tenant).Delete(&models.CRMGroupOwner{})
		db.DB.Unscoped().Where("tenant_id = ?", c.tenant).Delete(&models.ZaloCustomer{})
	})
	c.refused(c.owner(), agents.ToolAppDo, appDo("group_owners", group.ID, `{"customer_ids":[]}`), appPageDeletes)
	c.refused(c.owner(), agents.ToolAppDo, appDo("group_owners", group.ID, `{"customer_ids":["`+lan.ID+`"]}`), appPageDeletes)
	// Stopping it is no sending.
	id = c.must(c.owner(), agents.ToolAppDo, appDo("campaign_status", campaign.ID, `{"status":"paused"}`))["draft_id"]
	c.later(time.Minute)
	if body := c.must(c.owner(), agents.ToolAppCommit, appCommit(id)); body["status"] != "done" {
		t.Errorf("pausing = %v", body)
	}
}

// Work given to a company's agent from a Zalo chat starts after the yes, and is
// reported in Hỏi CQA, in a chat of its own.
func TestStaffGivesAgentWorkMySQL(t *testing.T) {
	c := newStaffAppChat(t, "zalo_oa")
	agent, err := agents.SaveAgent(t.Context(), c.tenant, c.manager, agents.Agent{Key: "tra-cuu", Name: "Tra cứu", Audience: agents.AudienceStaff, IsActive: true,
		Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Tra cứu tồn kho.", Tools: []string{"search_products"}})
	if err != nil {
		t.Fatal(err)
	}
	work := map[string]any{"agent": "Tra cứu", "title": "Xem tồn FF901", "goal": "Xem tồn kho của FF901 và báo lại"}
	tasks := func() (rows []models.AgentTask) {
		t.Helper()
		if err := db.DB.Where("tenant_id = ?", c.tenant).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		return rows
	}
	id := c.must(c.owner(), agents.ToolGiveAgentWork, work)["draft_id"]
	for _, want := range []string{"Tra cứu", "Xem tồn FF901", "Xem tồn kho của FF901 và báo lại"} {
		if text := c.row(id).ReadBack; !strings.Contains(text, want) {
			t.Errorf("the person does not read %q:\n%s", want, text)
		}
	}
	c.later(time.Minute)
	if len(tasks()) != 0 {
		t.Fatal("it was given before the yes")
	}
	for range 2 {
		if body := c.must(c.owner(), agents.ToolAppCommit, appCommit(id)); body["status"] != "done" || !strings.Contains(fmt.Sprint(body["result"]), "Hỏi CQA") {
			t.Fatalf("commit = %v", body)
		}
	}
	rows := tasks()
	if len(rows) != 1 || rows[0].AgentID != agent.ID || rows[0].Title != "Xem tồn FF901" {
		t.Fatalf("tasks = %+v", rows)
	}
	if err := db.DB.Model(&rows[0]).Updates(map[string]any{"status": agenttask.Succeeded, "ended_at": time.Now(), "runs": 1, "result": "Còn 3 cái"}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := reportAppChatWork(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var chats []models.AppChat
	var told []models.AppChatMessage
	db.DB.Where("tenant_id = ?", c.tenant).Find(&chats)
	db.DB.Where("tenant_id = ?", c.tenant).Find(&told)
	if len(chats) != 1 || chats[0].UserID != c.manager || len(told) != 1 || told[0].ChatID != chats[0].ID || !strings.Contains(told[0].Text, "Còn 3 cái") {
		t.Errorf("chats = %+v, told = %+v", chats, told)
	}
}

// An action and a message to a customer that wait in one chat are two
// questions: each tool tells of the other, and carries out its own alone.
func TestStaffAppBesideAMessageMySQL(t *testing.T) {
	c := newStaffAppChat(t, "zalo_oa")
	group := c.group(t, "Nhóm Huy", "g-huy")
	anh := messagesPageChat(t, c.tenant, c.channel.ID, "Lê Tuấn Anh")
	turn := c.owner()
	message := c.must(turn, agents.ToolMessageCustomer, map[string]any{"action": "draft", "conversation_id": anh, "text": "Chào anh"})["draft_id"]
	action := c.must(turn, agents.ToolAppDo, appDo("group_edit", group.ID, `{"name":"Nhóm mới"}`))["draft_id"]
	c.later(time.Minute)
	caller, ok, err := staffAppMCPCaller(t.Context(), c.tenant, agents.TierPrivate, c.owner(), agents.ToolAppCommit)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if note := caller.waitingNote(t.Context()); !strings.Contains(note, fmt.Sprint(action)) || strings.Contains(note, fmt.Sprint(message)) || !strings.Contains(note, "tin nhắn chờ gửi") {
		t.Errorf("note of actions = %s", note)
	}
	if note := caller.waitingNote(t.Context()); strings.Contains(note, "việc nội bộ chờ giao") || strings.Contains(note, "tin báo nhóm") {
		t.Errorf("nothing of internal work waits: %s", note)
	}
	now := dongNghiepClock().UTC()
	if err := db.DB.Create(&models.InternalWorkNotice{ID: pkg.NewUUID(), TenantID: c.tenant, ActorUserID: c.manager, SourceChannelID: c.channel.ID, SenderZaloID: dongNghiepFixtureManager,
		DraftTurnID: "m-before", CRMGroupID: group.ID, ChannelID: c.channel.ID, Text: "Nhớ chốt đơn", Status: models.WorkNoticeDraft, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := updateDongNghiepSession(t.Context(), caller.scope, caller.sender, caller.userID, now, func(row *models.DongNghiepSession) error {
		row.Draft, row.ExpiresAt = `{"id":"plan-1","title":"Gọi khách"}`, now.Add(time.Hour)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if note := caller.waitingNote(t.Context()); !strings.Contains(note, "việc nội bộ chờ giao") || !strings.Contains(note, "tin báo nhóm chờ gửi") {
		t.Errorf("internal work waits too: %s", note)
	}
	if note := (customerMessageCaller{caller}).waitingNote(t.Context()); !strings.Contains(note, fmt.Sprint(message)) || strings.Contains(note, fmt.Sprint(action)) {
		t.Errorf("note of messages = %s", note)
	}
	if body := c.must(c.owner(), agents.ToolAppCommit, appCommit(message)); body["status"] != "nothing_done" {
		t.Errorf("the yes to an action sends the message: %v", body)
	}
	if body := c.must(c.owner(), agents.ToolAppCommit, appCommit(action)); body["status"] != "done" {
		t.Errorf("the action = %v", body)
	}
	if row := c.row(message); row.Status != models.WorkNoticeDraft {
		t.Errorf("the message = %s", row.Status)
	}
}

// Every button that deletes, and every one that sends to many customers, stays
// in the app. A new one fails here until somebody says what it is.
func TestDeletesAndBulkStayOutOfZalo(t *testing.T) {
	many := []string{"campaign_send_now", "campaign_status", "campaign_edit", "job_run_reconciliation", "job_reconciliation_on"}
	takesOff := []string{"group_owners"} // some uses of it
	// What a word in a Zalo chat may do: it concerns one customer, group or
	// setting, or sends customers nothing.
	single := []string{"campaign_create", "group_edit", "group_archive", "group_restore", "group_add_members", "customer_invite", "customer_approve", "customer_phone",
		"channel_rename", "channel_on", "channel_auto_reply", "channel_sync", "channel_ai_team", "job_run", "job_run_debt", "job_sepay_on", "job_stop", "job_edit", "complaint_edit",
		"message_send", "message_cancel", "conversation_resolve", "conversation_reanalyse", "transaction_customer", "transaction_not_customer", "document_add_text", "document_add_url",
		"document_edit", "document_on", "document_archive", "document_restore", "document_reindex", "mission_status", "shipment_refresh", "ai_team_default", "zalo_approval",
		"notification_route_on", "my_schedule_on", "recommendations_refresh", "orders_poll", "promotions_sync",
		"work_suggestion_mark", "work_suggestions_refresh"}
	for _, action := range appPageActions {
		kept := action.InApp
		switch {
		case slices.Contains(single, action.Name):
			if kept.Why != "" || (action.Method == http.MethodDelete && action.Name != "message_cancel") {
				t.Errorf("%s: InApp = %q, and it is listed as one a Zalo chat may do", action.Name, kept.Why)
			}
		case slices.Contains(many, action.Name):
			if kept.Why != appPageSendsMany {
				t.Errorf("%s sends to many: say InApp", action.Name)
			}
		case slices.Contains(takesOff, action.Name):
			if kept.Why != appPageDeletes || kept.When == nil {
				t.Errorf("%s may take someone off: say InApp", action.Name)
			}
		case action.Method == http.MethodDelete || strings.HasPrefix(action.Does, "Xóa"):
			if kept.Why != appPageDeletes || kept.When != nil {
				t.Errorf("%s deletes: say InApp, always", action.Name)
			}
		default:
			t.Errorf("%s is new: does it write to many customers? List it here, with InApp if so", action.Name)
		}
		if (kept.When != nil) != (kept.Uses != "") {
			t.Errorf("%s: say which uses stay in the app", action.Name)
		}
	}
}

// The in-app chat also reads the app with the tools of the MCP gateway, which
// the catalog of the agents does not hold. What a staff member has in place of
// each in their Zalo chat is said here; a new one fails until it is.
func TestReadingToolsOnStaffZalo(t *testing.T) {
	const conversations = "only in the app: what customers write stays out of a Zalo chat (docs/admin/dong-nghiep.md)"
	instead := map[string]string{
		"cqa_list_channels": agents.ToolAppFind, "cqa_list_jobs": agents.ToolAppFind, "cqa_list_complaints": agents.ToolAppFind, "cqa_list_conversations": agents.ToolAppFind,
		"cqa_get_stats": agents.ToolAppRead, "cqa_get_ops_report": agents.ToolAppRead,
		"cqa_get_job_results": "only in the app, with the conversations it judges", "cqa_get_notification_logs": "only in the app",
		"cqa_get_messages": conversations, "cqa_search_messages": conversations, "cqa_search_violations": conversations,
	}
	for _, tool := range mcp.AppTools(models.UserTenant{Role: "owner"}, nil) {
		if instead[tool.Name] == "" {
			t.Errorf("%s is not on staff Zalo: say why, or what does it there", tool.Name)
		}
	}
}
