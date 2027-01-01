package handlers

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// useMessagesPage serves the app's real pages behind the bots, and takes what
// the Messages page sends from tenant: outgoing reads it, run delivers it.
func useMessagesPage(t *testing.T, cfg *config.Config, tenant string) (outgoing func() []models.InboxOutgoing) {
	t.Helper()
	middleware.SetJWTSecret(stockFixtureSigningKey)
	pages := *cfg
	pages.RateLimitPerIP = 5000
	app, sender := servedAppChat.Load(), inboxSender
	api := NewAppChatAPI(&pages)
	api.WithPages(AppRoutes(&pages))
	SetAppChat(api)
	SetInbox(inbox.New(db.DB, map[string]inbox.Route{"zalo_oa": sentRoute{mu: &sync.Mutex{}, sent: &[]string{}}, "personal_zalo_import": sentRoute{mu: &sync.Mutex{}, sent: &[]string{}}}))
	inboxSender.FilesRoot = t.TempDir()
	t.Cleanup(func() {
		servedAppChat.Store(app)
		inboxSender = sender
		for _, m := range []any{&models.CustomerEmail{}, &models.InboxOutgoing{}, &models.InboxRead{}, &models.Message{}, &models.Conversation{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	return func() (rows []models.InboxOutgoing) {
		t.Helper()
		if err := db.DB.Where("tenant_id = ?", tenant).Order("created_at, id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		return rows
	}
}

func messagesPageChat(t *testing.T, tenant, channel, name string) string {
	t.Helper()
	at, id := time.Now().UTC().Add(-time.Hour), pkg.NewUUID()
	if err := db.DB.Create(&models.Conversation{ID: id, TenantID: tenant, ChannelID: channel, ExternalConversationID: id, CustomerName: name, Metadata: "{}", LastMessageAt: &at}).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

// In their own Zalo chat a staff member has the bot send or schedule a message
// with the rights they have on the Messages page, as in the in-app chat: they
// read it, and their yes in a later message does it once.
func TestCustomerMessageChatMySQL(t *testing.T) {
	t.Run("dependent drafts that have been shown or claimed are kept", testDropUnshownDependentDraft)
	for _, channel := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channel+" a quoted message", func(t *testing.T) { testCustomerMessageSources(t, channel) })
		t.Run(channel, func(t *testing.T) {
			setDongNghiepFixtureEnv(t)
			f := newDongNghiepFixture(t, channel)
			call := f.internalGroupCalls(t)
			later := showCustomerEmails(t, f.tenant)
			outgoing := useMessagesPage(t, &config.Config{EncryptionKey: dongNghiepFixtureKey}, f.tenant)
			anh, lan := messagesPageChat(t, f.tenant, f.channel.ID, "Lê Tuấn Anh"), messagesPageChat(t, f.tenant, f.channel.ID, "Chị Lan")
			zone := tenantLocation(f.tenant)
			at := func(ahead time.Duration) (given, shown string) {
				when := time.Now().Add(ahead).In(zone)
				return when.Format("2006-01-02 15:04"), when.Format("15:04 02/01/2006")
			}
			owner := func() *engine.GroupPermissionContext { return f.chat(dongNghiepFixtureManager) }
			mia := func() *engine.GroupPermissionContext { return f.chat(dongNghiepFixtureMia) }
			may := func(permissions string) {
				t.Helper()
				if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.mia).Update("permissions", permissions).Error; err != nil {
					t.Fatal(err)
				}
			}
			must := func(p *engine.GroupPermissionContext, args map[string]any) map[string]any {
				t.Helper()
				body, failed := call(p, agents.ToolMessageCustomer, args)
				if failed {
					t.Fatalf("%v = %v", args, body)
				}
				return body
			}
			refused := func(p *engine.GroupPermissionContext, args map[string]any, reason string) {
				t.Helper()
				if body, failed := call(p, agents.ToolMessageCustomer, args); !failed || !strings.Contains(fmt.Sprint(body["message"]), reason) || strings.Contains(fmt.Sprint(body), "app_find") {
					t.Errorf("%v = %v, want %q", args, body, reason)
				}
			}
			draft := func(conversation, text, sendAt string) map[string]any {
				return map[string]any{"action": "draft", "conversation_id": conversation, "text": text, "send_at": sendAt}
			}
			send := func(id any) map[string]any { return map[string]any{"action": "send", "draft_id": id} }
			readBack := func(id any) string {
				t.Helper()
				var row models.CustomerEmail
				if err := db.DB.Take(&row, "id = ?", id).Error; err != nil {
					t.Fatal(err)
				}
				return row.ReadBack
			}

			// Who has it: nobody ticks it, the right on the Messages page decides.
			for name, change := range map[string]func(*engine.GroupPermissionContext){
				"no agent":   func(p *engine.GroupPermissionContext) { p.AgentKey, p.AgentTools = "", nil },
				"dry run":    func(p *engine.GroupPermissionContext) { p.DryRun = true },
				"group chat": func(p *engine.GroupPermissionContext) { p.GroupChat = true },
				"stranger":   func(p *engine.GroupPermissionContext) { p.ZaloUserID = "99888" },
				"no message": func(p *engine.GroupPermissionContext) { p.InternalWorkTurnID = "" },
				"a customer": func(p *engine.GroupPermissionContext) { p.AgentType = agents.TierPublic },
				"reads only": func(p *engine.GroupPermissionContext) { may(`{"messages":"r"}`); *p = *mia() },
			} {
				p := owner()
				change(p)
				if body, failed := call(p, agents.ToolMessageCustomer, draft(anh, "Chào anh", "")); !failed {
					t.Errorf("%s: %v", name, body)
				}
				if names, _ := call(p, "", nil); names[agents.ToolMessageCustomer] == true {
					t.Errorf("%s: listed", name)
				}
			}
			if names, _ := call(owner(), "", nil); names[agents.ToolMessageCustomer] != true {
				t.Fatalf("not listed to the owner: %v", names)
			}
			may(`{"messages":"rw"}`)
			if names, _ := call(mia(), "", nil); names[agents.ToolMessageCustomer] != true {
				t.Error("not listed to a member who answers customers")
			}
			refused(mia(), draft(anh, "Chào anh", ""), "Nhắn bằng Zalo công ty")
			may(`{"messages":"rw","company_zalo":"rw"}`)

			// Whom to write to comes from the Messages page, not from the staff.
			found := must(mia(), map[string]any{"action": "find", "query": "Tuấn Anh"})
			items, _ := found["items"].([]any)
			if len(items) != 1 || items[0].(map[string]any)["conversation_id"] != anh || items[0].(map[string]any)["id"] != nil || found["now"] == nil || found["actions"] != nil {
				t.Fatalf("found = %v", found)
			}

			// Refused with the reason, and nothing waits.
			past, _ := at(-time.Hour)
			refused(mia(), draft(anh, "Chào anh", past), "đã qua")
			refused(mia(), draft(anh, "Chào anh", "chiều mai"), "send_at không hợp lệ")
			refused(mia(), draft(anh, "", ""), "text")
			refused(mia(), draft("", "Chào anh", ""), "conversation_id")
			refused(mia(), draft(pkg.NewUUID(), "Chào anh", ""), "Không có mục nào")
			refused(mia(), draft(anh, strings.Repeat("ấ", 1800), ""), "không hiện trọn")
			refused(mia(), map[string]any{"action": "cancel", "scheduled_id": pkg.NewUUID()}, "không có tin nào đang hẹn")

			// Scheduled: shown whole, and nothing goes before the yes to it.
			given, shown := at(3 * time.Hour)
			const words = "Anh nhớ mang <hợp đồng>\ntheo giúp em nhé."
			turn := mia()
			id := must(turn, draft(anh, words, given))["draft_id"]
			for _, want := range []string{"💬 TIN CHỜ DUYỆT, CHƯA GỬI\nTới: Lê Tuấn Anh\nGửi từ: Đồng nghiệp (Zalo công ty)\nGiờ gửi: " + shown + "\n", "\n\n" + words + "\n\n"} {
				if text := readBack(id); !strings.Contains(text, want) {
					t.Errorf("the person does not read %q:\n%s", want, text)
				}
			}
			if strings.Contains(readBack(id), "Thay cho") || strings.Contains(readBack(id), "Tin khác") {
				t.Errorf("read back:\n%s", readBack(id))
			}
			for name, p := range map[string]*engine.GroupPermissionContext{"in the same message": turn, "before it was shown": mia()} {
				if body := must(p, send(id)); body["status"] != "nothing_sent" {
					t.Errorf("sent %s: %v", name, body)
				}
			}
			later(time.Minute)
			if body := must(owner(), send(id)); body["status"] != "nothing_sent" || body["waiting"] != nil {
				t.Errorf("somebody else agreed to it: %v", body)
			}
			note := mia()
			note.SecondBrain = &engine.SecondBrainGrant{OnlyNote: true}
			refused(note, send(id), "lưu ghi chú")
			if body := must(mia(), send("")); fmt.Sprint(body["waiting"]) == "<nil>" {
				t.Errorf("what waits is not told: %v", body)
			}
			if len(outgoing()) != 0 {
				t.Fatalf("outgoing = %+v", outgoing())
			}
			for range 2 {
				body := must(mia(), send(id))
				if result := fmt.Sprint(body["result"]); body["status"] != models.WorkNoticeSent || !strings.Contains(result, "Đã hẹn gửi lúc "+shown) || !strings.Contains(result, "báo lại trong Hỏi CQA") {
					t.Fatalf("send = %v", body)
				}
			}
			rows := outgoing()
			if len(rows) != 1 || rows[0].Text != words || rows[0].ConversationID != anh || rows[0].UserID != f.mia || rows[0].Status != inbox.Scheduled || rows[0].ThreadID != "" {
				t.Fatalf("scheduled = %+v", rows)
			}

			// Its time changes, its words do not: they are never written again.
			list := must(mia(), map[string]any{"action": "scheduled"})["items"].([]any)
			if len(list) != 1 || list[0].(map[string]any)["scheduled_id"] != rows[0].ID {
				t.Fatalf("their scheduled = %v", list)
			}
			if list := must(owner(), map[string]any{"action": "scheduled"})["items"]; len(list.([]any)) != 0 {
				t.Errorf("the owner changes what Mia scheduled: %v", list)
			}
			// The list calls it scheduled_id, and a draft may too: the one read back
			// as replaced is the one replaced.
			given, shown = at(4 * time.Hour)
			slip := must(mia(), map[string]any{"action": "draft", "scheduled_id": rows[0].ID, "send_at": given})["draft_id"]
			var stored models.CustomerEmail
			if err := db.DB.Take(&stored, "id = ?", slip).Error; err != nil || !strings.Contains(stored.ReadBack, "Thay cho tin đã hẹn: ") || !strings.Contains(stored.Args, `"replaces":"`+rows[0].ID+`"`) {
				t.Errorf("replaced as scheduled_id = %s, %v", stored.Args, err)
			}
			given, shown = at(5 * time.Hour)
			id = must(mia(), map[string]any{"action": "draft", "replaces": rows[0].ID, "send_at": given})["draft_id"]
			if text := readBack(id); !strings.Contains(text, "Thay cho tin đã hẹn: ") || !strings.Contains(text, "Giờ gửi: "+shown) || !strings.Contains(text, words) {
				t.Errorf("read back:\n%s", text)
			}
			later(time.Minute)
			must(mia(), send(id))
			old := rows[0].ID
			if rows = outgoing(); len(rows) != 1 || rows[0].ID == old || rows[0].Text != words || rows[0].SendAt.In(zone).Format("15:04 02/01/2006") != shown {
				t.Fatalf("after the change = %+v", rows)
			}

			// A new wish takes the place of one not agreed to, and says so; the
			// wishes of one message wait together.
			first := must(mia(), draft(lan, "Chào chị", ""))["draft_id"]
			turn = mia()
			body := must(turn, draft(lan, "Dạ em chào chị ạ", ""))
			if dropped := fmt.Sprint(body["dropped_not_sent"]); !strings.Contains(dropped, "Chào chị") {
				t.Errorf("dropped = %v", body)
			}
			cancel := must(turn, map[string]any{"action": "cancel", "scheduled_id": rows[0].ID, "replaces": "another"})["draft_id"]
			if text := readBack(cancel); !strings.Contains(text, "HỦY TIN ĐÃ HẸN, CHƯA HỦY\nTới: Lê Tuấn Anh") || !strings.Contains(text, words) {
				t.Errorf("read back:\n%s", text)
			}
			if text := readBack(body["draft_id"]); !strings.Contains(text, "Giờ gửi: ngay khi anh/chị đồng ý") {
				t.Errorf("read back:\n%s", text)
			}
			later(time.Minute)
			if gone := must(mia(), send(first)); gone["status"] != "nothing_sent" {
				t.Errorf("the replaced draft = %v", gone)
			}
			if gone := must(mia(), send(cancel)); gone["status"] != models.WorkNoticeSent || !strings.Contains(fmt.Sprint(gone["result"]), "Đã hủy tin hẹn") || len(outgoing()) != 0 {
				t.Errorf("cancel = %v", gone)
			}

			// A right taken away meanwhile counts, and the yes is not lost in
			// silence.
			may(`{"messages":"rw"}`)
			if body := must(mia(), send(body["draft_id"])); body["status"] != models.WorkNoticeFailed || !strings.Contains(fmt.Sprint(body["reason"]), "Nhắn bằng Zalo công ty") {
				t.Errorf("without the right = %v", body)
			}
			may(`{"messages":"rw","company_zalo":"rw"}`)
			turn = mia()
			gone, tonight := must(turn, draft(lan, "Chào chị", ""))["draft_id"], must(turn, draft(lan, "Em nhắc chị ạ", given))
			if tonight["dropped_not_sent"] != nil {
				t.Errorf("one now and one later are two wishes: %v", tonight)
			}
			must(mia(), map[string]any{"action": "discard", "draft_id": gone})
			must(mia(), map[string]any{"action": "discard", "draft_id": tonight["draft_id"]})
			now := must(mia(), draft(anh, "Dạ em gửi ngay ạ", ""))
			later(time.Minute)
			if body := must(mia(), send(now["draft_id"])); body["status"] != models.WorkNoticeSent || !strings.Contains(fmt.Sprint(body["result"]), "trong ít giây") {
				t.Errorf("now = %v", body)
			}
			if rows = outgoing(); len(rows) != 1 || rows[0].Text != "Dạ em gửi ngay ạ" || rows[0].SendAt != nil {
				t.Errorf("outgoing = %+v", rows)
			}
		})
	}
}

func testDropUnshownDependentDraft(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	now := time.Now().UTC()
	for _, test := range []struct {
		name    string
		changed map[string]any
		removed bool
	}{
		{name: "unshown", removed: true},
		{name: "shown since lookup", changed: map[string]any{"shown_at": now}},
		{name: "claimed since lookup", changed: map[string]any{"status": models.WorkNoticeSending}},
	} {
		t.Run(test.name, func(t *testing.T) {
			draft := models.CustomerEmail{ID: pkg.NewUUID(), TenantID: tenant, Kind: models.CustomerChatMessage,
				Status: models.WorkNoticeDraft, ExpiresAt: now.Add(time.Minute)}
			if err := db.DB.Create(&draft).Error; err != nil {
				t.Fatal(err)
			}
			rows := func() *gorm.DB { return db.DB.Where("tenant_id = ?", tenant) }
			if len(test.changed) > 0 {
				if err := rows().Model(&draft).Updates(test.changed).Error; err != nil {
					t.Fatal(err)
				}
			}
			removed, err := dropUnshownDependentDraft(rows(), draft.ID)
			if err != nil || removed != test.removed {
				t.Fatalf("removed = %v, err = %v, want removed = %v", removed, err, test.removed)
			}
			var remaining int64
			if err := rows().Model(&models.CustomerEmail{}).Where("id = ?", draft.ID).Count(&remaining).Error; err != nil {
				t.Fatal(err)
			}
			if (remaining == 0) != test.removed {
				t.Fatalf("remaining = %d, want removed = %v", remaining, test.removed)
			}
		})
	}
}

// An email and a message that wait in one chat are two questions: each tool
// tells its agent of the other, and carries out its own alone.
func TestCustomerMessageBesideAnEmailMySQL(t *testing.T) {
	setDongNghiepFixtureEnv(t)
	f := newDongNghiepFixture(t, "zalo_oa")
	call := f.internalGroupCalls(t)
	later := showCustomerEmails(t, f.tenant)
	useMessagesPage(t, &config.Config{EncryptionKey: dongNghiepFixtureKey}, f.tenant)
	anh := messagesPageChat(t, f.tenant, f.channel.ID, "Lê Tuấn Anh")
	now := time.Now().UTC()
	email := models.CustomerEmail{ID: pkg.NewUUID(), TenantID: f.tenant, ActorUserID: f.manager, SourceChannelID: f.channel.ID, SenderZaloID: dongNghiepFixtureManager, AgentKey: f.agent.Key,
		DraftTurnID: "m-before", CustomerMA: "S001", CustomerName: "Huy", Recipients: "huy@shop.vn", Subject: "Nghỉ Tết", Body: "Kính gửi anh", ReadBack: "📧 MAIL", Status: models.WorkNoticeDraft,
		ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&email).Error; err != nil {
		t.Fatal(err)
	}
	// The answer shows an email nobody has seen yet too: both must fit in it.
	p := f.chat(dongNghiepFixtureManager)
	long := func(text string) {
		t.Helper()
		if err := db.DB.Model(&models.CustomerEmail{}).Where("id = ?", email.ID).Update("read_back", text).Error; err != nil {
			t.Fatal(err)
		}
	}
	long(strings.Repeat("a", 1750))
	if body, failed := call(p, agents.ToolMessageCustomer, map[string]any{"action": "draft", "conversation_id": anh, "text": "Chào anh"}); !failed || !strings.Contains(fmt.Sprint(body["message"]), "không hiện trọn") {
		t.Errorf("beside a long email = %v", body)
	}
	long(email.ReadBack)
	body, failed := call(p, agents.ToolMessageCustomer, map[string]any{"action": "draft", "conversation_id": anh, "text": "Chào anh"})
	if failed || body["dropped_not_sent"] != nil {
		t.Fatalf("draft = %v", body)
	}
	later(time.Minute)
	caller, ok, err := customerMessageMCPCaller(context.Background(), f.tenant, agents.TierPrivate, f.chat(dongNghiepFixtureManager))
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if note := caller.waitingNote(t.Context()); !strings.Contains(note, fmt.Sprint(body["draft_id"])) || strings.Contains(note, email.ID) || !strings.Contains(note, "Họ còn mail chờ gửi trong chat này") {
		t.Errorf("note of messages = %s", note)
	}
	if note := (customerEmailCaller{internalNoticeCaller: caller.internalNoticeCaller}).waitingNote(t.Context()); !strings.Contains(note, email.ID) || strings.Contains(note, fmt.Sprint(body["draft_id"])) || !strings.Contains(note, "Họ còn tin nhắn chờ gửi") {
		t.Errorf("note of emails = %s", note)
	}
	if body, _ := call(f.chat(dongNghiepFixtureManager), agents.ToolMessageCustomer, map[string]any{"action": "send", "draft_id": email.ID}); body["status"] != "nothing_sent" {
		t.Errorf("the yes to a message sends the email: %v", body)
	}
	if err := db.DB.Take(&email, "id = ?", email.ID).Error; err != nil || email.Status != models.WorkNoticeDraft {
		t.Errorf("the email = %s, %v", email.Status, err)
	}
}
