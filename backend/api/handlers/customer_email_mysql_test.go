package handlers

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// customerMailbox stands for the company's email route.
type customerMailbox struct {
	ready, fail error
	sent        []agenttask.Mail
}

func (m *customerMailbox) Ready(context.Context, string) error { return m.ready }
func (m *customerMailbox) Sender(context.Context, string) (string, error) {
	return "BBI <cskh@bbi.example>", nil
}
func (m *customerMailbox) Send(_ context.Context, _ string, mail agenttask.Mail) error {
	m.sent = append(m.sent, mail)
	return m.fail
}

func TestCustomerEmailAddresses(t *testing.T) {
	for raw, want := range map[string][]string{
		"":                                     nil,
		"false":                                nil,
		"chưa có":                              nil,
		"a@b":                                  nil,
		"huy@shop.vn":                          {"huy@shop.vn"},
		" huy@shop.vn ; HUY@shop.vn,lan@x.com": {"huy@shop.vn", "lan@x.com"},
		"Huy <huy@shop.vn>\nBcc: x@evil.test":  {"huy@shop.vn", "x@evil.test"},
		"huy@shop.vn/0901234567":               {"huy@shop.vn"},
	} {
		if got := customerEmailAddresses(raw); !slices.Equal(got, want) {
			t.Errorf("%q = %v, want %v", raw, got, want)
		}
	}
}

// In their own Zalo chat a staff member reads the email back first; their yes
// in a later message sends it once. The same on every kind of Zalo channel.
func TestCustomerEmailChatMySQL(t *testing.T) {
	for _, channel := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channel, func(t *testing.T) {
			setDongNghiepFixtureEnv(t)
			f := newDongNghiepFixture(t, channel)
			call := f.internalGroupCalls(t)
			later := moveDongNghiepClock(t)
			box := &customerMailbox{}
			SetAgentTasks(agenttask.Toolbox{Mailer: box}, nil)
			t.Cleanup(func() {
				SetAgentTasks(agenttask.Toolbox{}, nil)
				db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.CustomerEmail{})
				db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.CachedCustomer{})
			})
			for i, c := range []models.CachedCustomer{{MA: "S001 - Huy", HO_VA_TEN: "Huy", EMAIL: "huy@shop.vn"}, {MA: "S002 - Lan", HO_VA_TEN: "Lan"}, {MA: "S003 - An", HO_VA_TEN: "An", EMAIL: "an@shop.vn"}} {
				c.ID, c.TenantID, c.ERP_ID = pkg.NewUUID(), f.tenant, int64(i+1)
				if err := db.DB.Create(&c).Error; err != nil {
					t.Fatal(err)
				}
			}
			// chat is a new message of the owner to an agent the tool is ticked on.
			chat := func(sender string) *engine.GroupPermissionContext {
				p := f.chat(sender)
				p.AgentTools = append(p.AgentTools, agents.ToolEmailCustomer)
				p.Groups = []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "customers", IsEnabled: true, ScopeType: "all"}}}}
				return p
			}
			owner := func() *engine.GroupPermissionContext { return chat(dongNghiepFixtureManager) }
			draft := func(code, subject string) map[string]any {
				return map[string]any{"action": "draft", "customer_code": code, "subject": subject, "body": "Kính gửi anh Huy,\nLịch nghỉ <b>Tết</b>."}
			}
			send := func(id string) map[string]any { return map[string]any{"action": "send", "email_id": id} }

			// Who has it.
			if names, _ := call(owner(), "", nil); names[agents.ToolEmailCustomer] != true {
				t.Fatalf("not listed to the owner: %v", names)
			}
			for name, change := range map[string]func(*engine.GroupPermissionContext){
				"not ticked":        func(p *engine.GroupPermissionContext) { p.AgentTools = f.agent.Tools },
				"no agent":          func(p *engine.GroupPermissionContext) { p.AgentKey, p.AgentTools = "", nil },
				"dry run":           func(p *engine.GroupPermissionContext) { p.DryRun = true },
				"simulation":        func(p *engine.GroupPermissionContext) { p.Simulate = true },
				"group chat":        func(p *engine.GroupPermissionContext) { p.GroupChat = true },
				"stranger":          func(p *engine.GroupPermissionContext) { p.ZaloUserID = "99888" },
				"no message":        func(p *engine.GroupPermissionContext) { p.InternalWorkTurnID = "" },
				"no customer grant": func(p *engine.GroupPermissionContext) { p.Groups = nil },
				"member without crm": func(p *engine.GroupPermissionContext) {
					*p = *chat(dongNghiepFixtureMia)
				},
			} {
				p := owner()
				change(p)
				if body, refused := call(p, agents.ToolEmailCustomer, draft("S001", "Nghỉ Tết")); !refused {
					t.Errorf("%s: %v", name, body)
				}
				if names, _ := call(p, "", nil); names[agents.ToolEmailCustomer] == true {
					t.Errorf("%s: listed", name)
				}
			}
			mia := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.mia)
			if err := mia.Update("permissions", `{"crm":"rw"}`).Error; err != nil {
				t.Fatal(err)
			}
			if names, _ := call(chat(dongNghiepFixtureMia), "", nil); names[agents.ToolEmailCustomer] != true {
				t.Error("not listed to a member who edits customers")
			}

			// What is refused, with its reason.
			refused := func(p *engine.GroupPermissionContext, args map[string]any, reason string) {
				t.Helper()
				if body, failed := call(p, agents.ToolEmailCustomer, args); !failed || !strings.Contains(body["message"].(string), reason) {
					t.Errorf("%v = %v, want %q", args, body, reason)
				}
			}
			refused(owner(), draft("S002", "Nghỉ Tết"), "chưa có email hợp lệ")
			refused(owner(), draft("S404", "Nghỉ Tết"), "không tìm thấy")
			refused(owner(), draft("S001", ""), "cần subject")
			refused(owner(), draft("S001", strings.Repeat("a", 201)), "200")
			long := draft("S001", "Nghỉ Tết")
			long["body"] = strings.Repeat("ấ", maxCustomerEmailReadBack)
			refused(owner(), long, "không đọc lại trọn")
			own := owner()
			own.Groups[0].Resources[0].ScopeType = "assigned"
			refused(own, draft("S001", "Nghỉ Tết"), "trong phạm vi")
			box.ready = agenttask.ErrNoEmailRoute
			refused(owner(), draft("S001", "Nghỉ Tết"), "Cài đặt › Thông báo")
			box.ready = nil

			// A draft, read back, changed, and agreed to.
			ask := owner()
			body, failed := call(ask, agents.ToolEmailCustomer, draft("S001", "Nghỉ\nTết"))
			if failed || body["to"] != "huy@shop.vn" || body["subject"] != "Nghỉ Tết" || body["from"] != "BBI <cskh@bbi.example>" ||
				!strings.HasPrefix(body["body"].(string), "Kính gửi anh Huy,") || !strings.Contains(body["body"].(string), "Trân trọng,\nQuản lý fixture\n") {
				t.Fatalf("draft = %v", body)
			}
			id := body["email_id"].(string)
			if body, _ := call(ask, agents.ToolEmailCustomer, send(id)); body["status"] != "nothing_sent" {
				t.Errorf("sent in the message it was drafted on: %v", body)
			}
			if body, _ := call(owner(), agents.ToolEmailCustomer, send(id)); body["status"] != "nothing_sent" {
				t.Errorf("sent before the person could read it: %v", body)
			}
			later(time.Minute)
			body, _ = call(owner(), agents.ToolEmailCustomer, draft("S001", "Lịch nghỉ Tết"))
			again := body["email_id"].(string)
			later(time.Minute)
			if body, _ := call(owner(), agents.ToolEmailCustomer, send(id)); body["status"] != "nothing_sent" || len(body["waiting"].([]any)) != 1 {
				t.Errorf("a replaced draft: %v", body)
			}
			if body, failed := call(chat(dongNghiepFixtureMia), agents.ToolEmailCustomer, send(again)); failed || body["status"] != "nothing_sent" || body["waiting"] != nil {
				t.Errorf("someone else's draft: %v", body)
			}
			if len(box.sent) != 0 {
				t.Fatalf("sent without a yes: %v", box.sent)
			}
			yes := owner()
			for range 2 { // the same yes, processed twice
				if body, failed := call(yes, agents.ToolEmailCustomer, send(again)); failed || body["status"] != models.WorkNoticeSent {
					t.Fatalf("send = %v", body)
				}
			}
			if body, _ := call(yes, agents.ToolEmailCustomer, draft("S001", "Lịch nghỉ Tết")); body["status"] != models.WorkNoticeSent {
				t.Errorf("drafted again by the message that sent it: %v", body)
			}
			if body, _ := call(yes, agents.ToolEmailCustomer, draft("S001", "Báo giá")); body["status"] != models.WorkNoticeDraft || body["recent_email_to_this_customer"] == nil {
				t.Errorf("another email asked for in the same message: %v", body)
			}
			if len(box.sent) != 1 || !slices.Equal(box.sent[0].To, []string{"huy@shop.vn"}) || box.sent[0].Subject != "Lịch nghỉ Tết" || !strings.Contains(box.sent[0].HTML, "&lt;b&gt;Tết") {
				t.Fatalf("sent = %+v", box.sent)
			}
			if f.count(t, &models.ActivityLog{}, "action = 'customer_email.sent' AND resource_id = 'S001' AND user_id = ?", f.manager) != 1 {
				t.Error("no activity log")
			}

			// The next one tells that this customer was just written to, and an
			// address that changed meanwhile sends nothing.
			body, _ = call(owner(), agents.ToolEmailCustomer, draft("S001", "Khuyến mãi"))
			if body["recent_email_to_this_customer"] == nil {
				t.Errorf("draft = %v", body)
			}
			later(time.Minute)
			address := func(to string) {
				if err := db.DB.Model(&models.CachedCustomer{}).Where("tenant_id = ? AND ma = ?", f.tenant, "S001 - Huy").Update("email", to).Error; err != nil {
					t.Fatal(err)
				}
			}
			address("moi@shop.vn")
			refused(owner(), send(body["email_id"].(string)), "vừa đổi")
			address("huy@shop.vn")

			// A draft for another customer drops it, and says so.
			body, _ = call(owner(), agents.ToolEmailCustomer, draft("S003", "Chào An"))
			if dropped, _ := body["dropped_not_sent"].([]any); len(dropped) != 1 {
				t.Errorf("draft = %v", body)
			}
			later(31 * time.Minute)
			if body, _ := call(owner(), agents.ToolEmailCustomer, send(body["email_id"].(string))); body["status"] != "nothing_sent" || !strings.Contains(body["next"].(string), "quá hạn") {
				t.Errorf("expired: %v", body)
			}

			// What the server answers: refused is not sent, a cut line is unknown,
			// and neither is sent again by the same draft.
			for want, fail := range map[string]error{models.WorkNoticeFailed: errors.New("SMTP recipient was rejected (code 550)"), models.WorkNoticeUnconfirmed: notifications.ErrEmailUnconfirmed} {
				body, _ := call(owner(), agents.ToolEmailCustomer, draft("S003", "Chào An "+want))
				later(time.Minute)
				before := len(box.sent)
				box.fail = fail
				for range 2 {
					if got, failed := call(owner(), agents.ToolEmailCustomer, send(body["email_id"].(string))); failed || got["status"] != want || got["reason"] == nil {
						t.Errorf("%v: %v", fail, got)
					}
				}
				if len(box.sent) != before+1 {
					t.Errorf("%s: tried %d times", want, len(box.sent)-before)
				}
				box.fail = nil
			}

			// Losing the right between the draft and the yes.
			body, _ = call(chat(dongNghiepFixtureMia), agents.ToolEmailCustomer, draft("S001", "Của Mia"))
			later(time.Minute)
			if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.mia).Update("permissions", `{"crm":"r"}`).Error; err != nil {
				t.Fatal(err)
			}
			before := len(box.sent)
			refused(chat(dongNghiepFixtureMia), send(body["email_id"].(string)), "CRM: sửa")
			if len(box.sent) != before {
				t.Error("sent for someone who lost the right")
			}
		})
	}
}

// In given work the email waits on the page, for a personal assistant and for
// a company agent alike, and only where the tool is ticked.
func TestCustomerEmailTaskMySQL(t *testing.T) {
	f := newProposalFixture(t)
	box := &customerMailbox{}
	SetAgentTasks(agenttask.Toolbox{Mailer: box, Proposer: AssistantProposals(f.cfg)}, nil)
	if err := db.DB.Model(&models.CachedCustomer{}).Where("tenant_id = ? AND ma = ?", f.tenant, "S001 - Huy").Update("email", "huy@shop.vn").Error; err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"customer_code": "S001", "subject": "Nghỉ Tết", "body": "Kính gửi anh Huy,\nLịch nghỉ Tết."}
	f.runOnce(t, f.give(t), func(call taskToolCall, listed []string) {
		if text, failed := call(agents.ToolEmailCustomer, args); !failed || slices.Contains(listed, agents.ToolEmailCustomer) {
			t.Errorf("an assistant without the tool: %s, %v", text, listed)
		}
	})

	assistant := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Viết mail", map[string]any{"tools": []string{agents.ToolEmailCustomer}}), http.StatusOK)["id"].(string)
	company, err := agents.SaveAgent(t.Context(), f.tenant, "admin", agents.Agent{Key: "viet-mail", Name: "Viết mail", Audience: "staff",
		Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn viết mail.", IsActive: true, Tools: []string{agents.ToolEmailCustomer, agents.ToolProposeCustomerMessage}})
	if err != nil {
		// The personal tools cannot be saved on a company agent at all.
		company, err = agents.SaveAgent(t.Context(), f.tenant, "admin", agents.Agent{Key: "viet-mail", Name: "Viết mail", Audience: "staff",
			Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn viết mail.", IsActive: true, Tools: []string{agents.ToolEmailCustomer}})
	}
	if err != nil {
		t.Fatal(err)
	}
	for name, agent := range map[string]string{"assistant": assistant, "company agent": company.ID} {
		t.Run(name, func(t *testing.T) {
			f.agent, box.sent = agent, nil
			give := func() string {
				t.Helper()
				if err := db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).UpdateColumn("status", agenttask.Cancelled).Error; err != nil {
					t.Fatal(err)
				}
				code, raw := f.as("user-1", "owner", "", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": agent, "goal": "Gửi mail"})
				if code != http.StatusCreated {
					t.Fatalf("give = %d %s", code, raw)
				}
				var task models.AgentTask
				if err := db.DB.Where("tenant_id = ? AND status = ?", f.tenant, agenttask.Queued).Take(&task).Error; err != nil {
					t.Fatal(err)
				}
				return task.ID
			}
			id := give()
			f.propose(t, id, agents.ToolEmailCustomer, args)
			q := f.held(t, id)
			for _, want := range []string{"Từ: BBI <cskh@bbi.example>", "Tới: huy@shop.vn", "Tiêu đề: Nghỉ Tết", "Lịch nghỉ Tết.", "Trân trọng,\nNgười giao"} {
				if !strings.Contains(q.Text, want) {
					t.Errorf("the approver does not read %q: %s", want, q.Text)
				}
			}
			if len(box.sent) != 0 {
				t.Fatal("sent before the approval")
			}
			if text := f.approve(t, id); !strings.Contains(text, "Đã gửi mail cho S001 - Huy tới huy@shop.vn") || len(box.sent) != 1 {
				t.Errorf("approved: %q, %d sent", text, len(box.sent))
			}

			for want, fail := range map[string]error{"mail chưa được gửi": errors.New("SMTP authentication failed (code 535)"), "chưa rõ mail": notifications.ErrEmailUnconfirmed} {
				id := give()
				f.propose(t, id, agents.ToolEmailCustomer, args)
				box.fail = fail
				if text := f.approve(t, id); !strings.Contains(text, want) {
					t.Errorf("%v: %q", fail, text)
				}
				box.fail = nil
			}

			if text, failed := f.try(t, give(), agents.ToolEmailCustomer, map[string]any{"customer_code": "S002 - An", "subject": "x", "body": "y"}); !failed || !strings.Contains(text, "chưa có email") {
				t.Errorf("no address: %s", text)
			}
		})
	}
}
