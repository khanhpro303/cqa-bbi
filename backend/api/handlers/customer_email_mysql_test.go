package handlers

import (
	"context"
	"errors"
	"fmt"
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

// showCustomerEmails moves the clock on, after the waiting emails were shown
// under the bot's answer.
func showCustomerEmails(t *testing.T, tenant string) func(time.Duration) {
	move := moveDongNghiepClock(t)
	return func(d time.Duration) {
		if err := db.DB.Model(&models.CustomerEmail{}).Where("tenant_id = ? AND status = ? AND shown_at IS NULL", tenant, models.WorkNoticeDraft).
			UpdateColumn("shown_at", dongNghiepClock()).Error; err != nil {
			t.Fatal(err)
		}
		move(d)
	}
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
			later := showCustomerEmails(t, f.tenant)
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
			long["body"] = strings.Repeat("ấ", personalZaloTextLimit-100)
			refused(owner(), long, "không hiện trọn")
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

// The files a staff member sent the bot in their own chat go with the email:
// the ones they were told of, unchanged, and nobody else's.
func TestCustomerEmailChatFilesMySQL(t *testing.T) {
	for _, channel := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channel, func(t *testing.T) {
			testRedis(t)
			setDongNghiepFixtureEnv(t)
			f := newDongNghiepFixture(t, channel)
			call := f.internalGroupCalls(t)
			later := showCustomerEmails(t, f.tenant)
			box := &customerMailbox{}
			SetAgentTasks(agenttask.Toolbox{Mailer: box}, nil)
			old := readSentFile
			t.Cleanup(func() {
				readSentFile = old
				SetAgentTasks(agenttask.Toolbox{}, nil)
				for _, m := range []any{&models.CustomerEmail{}, &models.CachedCustomer{}, &models.AIAgent{}} {
					db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
				}
			})
			const host = "https://f1-zpc.zdn.vn/"
			contents := map[string][]byte{host + "gia": []byte("báo giá"), host + "anh": knowledgeTestPNG(t), host + "la": []byte("MZ"),
				host + "to1": make([]byte, 6<<20), host + "to2": make([]byte, 6<<20)}
			readSentFile = func(_ context.Context, url string, most int64) ([]byte, error) {
				if data, ok := contents[url]; ok && int64(len(data)) <= most {
					return data, nil
				}
				return nil, errors.New("gone")
			}
			if err := db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ERP_ID: 1, MA: "S001 - Huy", HO_VA_TEN: "Huy", EMAIL: "huy@shop.vn"}).Error; err != nil {
				t.Fatal(err)
			}
			chat := agents.PersonalChat{TenantID: f.tenant, ChannelID: f.channel.ID, SenderID: dongNghiepFixtureManager, UserID: f.manager}
			mia := agents.PersonalChat{TenantID: f.tenant, ChannelID: f.channel.ID, SenderID: dongNghiepFixtureMia, UserID: f.mia}
			sentCount := 0
			note := func(chat agents.PersonalChat, files ...models.WorkAttachmentSource) {
				t.Helper()
				sentCount++
				id := fmt.Sprint("m", sentCount)
				if err := agents.NoteSentFiles(t.Context(), chat, id, []agents.SentMessage{{ID: id, SentAt: time.Now().Add(time.Second), Files: files}}); err != nil {
					t.Fatal(err)
				}
			}
			price := models.WorkAttachmentSource{Type: "file", Name: "Báo giá \"T1\".pdf", URL: host + "gia"}

			// Kept only where an agent has the tool and the person may use it.
			// The owner may run assistants: theirs are kept anyway.
			kept := func(chat agents.PersonalChat) int {
				t.Helper()
				files, err := chat.SentFiles(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				return len(files)
			}
			if err := agents.SetEnabled(t.Context(), f.tenant, "admin", true); err != nil {
				t.Fatal(err)
			}
			rights := func(permissions string) {
				t.Helper()
				if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.mia).Update("permissions", permissions).Error; err != nil {
					t.Fatal(err)
				}
			}
			rights(`{"crm":"rw"}`)
			note(mia, price)
			if kept(mia) != 0 {
				t.Error("kept though no agent emails customers")
			}
			agent := models.AIAgent{ID: pkg.NewUUID(), TenantID: f.tenant, Key: "viet-mail", Name: "Viết mail", Audience: agents.AudienceStaff, IsActive: true, Tools: `["email_customer"]`, KnowledgeTags: "[]", Options: "{}"}
			if err := db.DB.Create(&agent).Error; err != nil {
				t.Fatal(err)
			}
			rights(`{"crm":"r"}`)
			note(mia, price)
			if kept(mia) != 0 {
				t.Error("kept for a member who may not email customers")
			}
			rights(`{"crm":"rw"}`)
			note(mia, price)
			if kept(mia) != 1 {
				t.Error("not kept for a member who may email customers")
			}
			note(chat, price)
			note(chat, models.WorkAttachmentSource{Type: "image", URL: host + "anh1"}, models.WorkAttachmentSource{Type: "image", URL: host + "anh"})
			note(chat, models.WorkAttachmentSource{Type: "file", Name: "setup.exe", URL: host + "la"})
			note(chat, models.WorkAttachmentSource{Type: "file", Name: "to1.pdf", URL: host + "to1"}, models.WorkAttachmentSource{Type: "file", Name: "to2.pdf", URL: host + "to2"})
			note(chat, models.WorkAttachmentSource{Type: "file", Name: "mat.pdf", URL: host + "mat"})

			owner := func() *engine.GroupPermissionContext {
				p := f.chat(dongNghiepFixtureManager)
				p.AgentTools = append(p.AgentTools, agents.ToolEmailCustomer)
				p.Groups = []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "customers", IsEnabled: true, ScopeType: "all"}}}}
				return p
			}
			body, failed := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "files"})
			ids := map[string]string{}
			listed, _ := body["files"].([]any)
			for _, row := range listed {
				file := row.(map[string]any)
				ids[file["name"].(string)] = file["file_id"].(string)
			}
			quote := ids["Báo giá T1.pdf"]
			if failed || len(ids) != 7 || quote == "" || ids["Ảnh 1"] == "" || ids["Ảnh 2"] == "" {
				t.Fatalf("files = %v", body)
			}
			draft := func(files ...string) map[string]any {
				return map[string]any{"action": "draft", "customer_code": "S001", "subject": "Báo giá", "body": "Kính gửi anh Huy.", "file_ids": files}
			}
			theirs, err := mia.SentFiles(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for reason, files := range map[string][]string{
				"24 giờ qua":       {theirs[0].ID},
				"chỉ gửi được PDF": {ids["setup.exe"]},
				"quá 10 MB":        {ids["to1.pdf"], ids["to2.pdf"]},
				"chưa tải được":    {quote, ids["mat.pdf"]},
				"tối đa 5 file":    {"1", "2", "3", "4", "5", "6"},
			} {
				if body, failed := call(owner(), agents.ToolEmailCustomer, draft(files...)); !failed || !strings.Contains(body["message"].(string), reason) {
					t.Errorf("%v = %v, want %q", files, body, reason)
				}
			}

			// Zalo is slow: what the person types meanwhile is not their yes.
			fast := readSentFile
			readSentFile = func(ctx context.Context, url string, most int64) ([]byte, error) {
				later(15 * time.Second)
				return fast(ctx, url, most)
			}
			body, failed = call(owner(), agents.ToolEmailCustomer, draft(quote))
			if failed {
				t.Fatalf("draft = %v", body)
			}
			if body, _ := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "send", "email_id": body["email_id"]}); body["status"] != "nothing_sent" {
				t.Errorf("sent before the person could read it: %v", body)
			}
			readSentFile = fast

			// A turn that has no time left to send and tell does not begin to.
			short, cancel := context.WithTimeout(t.Context(), customerEmailSendReserve-time.Second)
			defer cancel()
			if _, err := downloadCustomerEmailFiles(short, []customerEmailFile{{Name: "gia.pdf", URL: host + "gia"}}, customerEmailSendReserve); err == nil {
				t.Error("files are fetched with no time left to send them")
			}

			body, failed = call(owner(), agents.ToolEmailCustomer, draft(quote, ids["Ảnh 2"], quote))
			labels, _ := body["files"].([]any)
			if failed || len(labels) != 2 || !strings.HasPrefix(labels[0].(string), "Báo giá T1.pdf (1 KB, gửi lúc ") || !strings.HasPrefix(labels[1].(string), "Ảnh 2.png (") {
				t.Fatalf("draft = %v", body)
			}
			send := map[string]any{"action": "send", "email_id": body["email_id"]}
			later(time.Minute)
			original := contents[host+"gia"]
			for reason, now := range map[string][]byte{"không còn như lúc soạn": []byte("giá khác"), "chưa tải được": nil} {
				if contents[host+"gia"] = now; now == nil {
					delete(contents, host+"gia")
				}
				if body, failed := call(owner(), agents.ToolEmailCustomer, send); !failed || !strings.Contains(body["message"].(string), reason) || len(box.sent) != 0 {
					t.Errorf("a file that changed: %v, %d sent", body, len(box.sent))
				}
			}
			contents[host+"gia"] = original
			body, failed = call(owner(), agents.ToolEmailCustomer, send)
			if failed || body["status"] != models.WorkNoticeSent || len(box.sent) != 1 {
				t.Fatalf("send = %v", body)
			}
			got := box.sent[0].Files
			if len(got) != 2 || got[0].Name != "Báo giá T1.pdf" || got[0].ContentType != "application/pdf" || string(got[0].Data) != "báo giá" || got[1].Name != "Ảnh 2.png" || got[1].ContentType != "image/png" {
				t.Errorf("sent files = %+v", got)
			}
			if f.count(t, &models.ActivityLog{}, "action = 'customer_email.sent' AND detail LIKE '%Kèm Báo giá%'") != 1 {
				t.Error("the log does not name the files")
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

			// The files of the task go with it, another task's do not.
			other, id := give(), give()
			file := func(task, name string) models.AgentTaskFile {
				t.Helper()
				saved := models.AgentTaskFile{ID: pkg.NewUUID(), TenantID: f.tenant, TaskID: task, Name: name, ContentType: "application/pdf", Size: 4, Data: []byte("%PDF"), CreatedAt: time.Now()}
				if err := db.DB.Create(&saved).Error; err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.DB.Delete(&saved) })
				return saved
			}
			theirs := file(other, "khac.pdf")
			with := func(ids ...string) map[string]any {
				return map[string]any{"customer_code": "S001", "subject": "Báo giá", "body": "Gửi anh báo giá.", "file_ids": ids}
			}
			if text, failed := f.try(t, id, agents.ToolEmailCustomer, with(theirs.ID)); !failed || !strings.Contains(text, "không có file") {
				t.Errorf("another task's file: %s", text)
			}
			id = give()
			quote := file(id, "Báo giá.pdf")
			f.propose(t, id, agents.ToolEmailCustomer, with(quote.ID))
			if q := f.held(t, id); !strings.Contains(q.Text, "File kèm:\n- Báo giá.pdf (1 KB, agent tạo lúc ") {
				t.Errorf("the approver does not read of the file: %s", q.Text)
			}
			before := len(box.sent)
			if text := f.approve(t, id); !strings.Contains(text, "Đã gửi mail") || len(box.sent) != before+1 || len(box.sent[before].Files) != 1 || string(box.sent[before].Files[0].Data) != "%PDF" {
				t.Errorf("approved: %q", text)
			}
			id = give()
			quote = file(id, "Báo giá.pdf")
			f.propose(t, id, agents.ToolEmailCustomer, with(quote.ID))
			if err := db.DB.Model(&quote).Update("data", []byte("khác")).Error; err != nil {
				t.Fatal(err)
			}
			if text := f.approve(t, id); !strings.Contains(text, "không còn như lúc soạn") || len(box.sent) != before+1 {
				t.Errorf("a file that changed after the approver read of it: %q", text)
			}

			if text, failed := f.try(t, give(), agents.ToolEmailCustomer, map[string]any{"customer_code": "S002 - An", "subject": "x", "body": "y"}); !failed || !strings.Contains(text, "chưa có email") {
				t.Errorf("no address: %s", text)
			}
		})
	}
}
