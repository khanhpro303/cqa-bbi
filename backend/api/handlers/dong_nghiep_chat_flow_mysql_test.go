package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A manager assigns, follows up and checks progress only by chatting with
// Đồng nghiệp, using the short forms people type on Zalo.
func TestDongNghiepManagerRunsWorkByChatMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	channelID, oaID := uuid.NewString(), uuid.NewString()
	manager, mia, chau := uuid.NewString(), uuid.NewString(), uuid.NewString()
	const account, managerZalo, miaZalo, chauZalo = "88222", "88111", "88112", "88113"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	create := func(row any) { t.Helper(); must(db.DB.Create(row).Error) }
	t.Cleanup(func() {
		for _, model := range []any{&models.DongNghiepSession{}, &models.InternalWorkReminderSchedule{},
			&models.InternalWorkReminderDelivery{}, &models.InternalWorkAttachment{}, &models.CustomerCaseEvent{},
			&models.ManagedInternalWork{}, &models.InternalWorkBatch{}, &models.CustomerCase{}, &models.ZaloWhitelist{},
			&models.UserTenant{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id IN ?", []string{manager, mia, chau}).Delete(&models.User{})
		db.DB.Where("channel_id = ?", channelID).Delete(&models.PersonalZaloThreadApproval{})
	})
	channel := models.Channel{ID: channelID, TenantID: tenant, Name: "Đồng nghiệp", ChannelType: "personal_zalo_import",
		ExternalID: account, IsActive: true, PersonalZaloAutoReplyEnabled: true, Metadata: `{"sync_scope":"direct"}`, CredentialsEncrypted: []byte("fixture")}
	create(&channel)
	create(&models.Channel{ID: oaID, TenantID: tenant, Name: "OA nội bộ", ChannelType: "zalo_oa", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("fixture")})
	for _, staff := range []struct{ id, zalo, name, role string }{
		{manager, managerZalo, "Quản lý fixture", "owner"}, {mia, miaZalo, "Bbi Mia Mỹ Anh", "member"}, {chau, chauZalo, "Bbi - Châu Châu", "member"},
	} {
		create(&models.User{ID: staff.id, Name: staff.name, Email: staff.id + "@example.test"})
		create(&models.UserTenant{TenantID: tenant, UserID: staff.id, Role: staff.role})
		create(&models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: channelID, UserID: staff.id, ZaloUserID: staff.zalo, Name: staff.name, Status: "active"})
		if staff.id != manager {
			create(&models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: oaID, UserID: staff.id, ZaloUserID: staff.zalo, Name: staff.name, Status: "active"})
		}
		create(&models.PersonalZaloThreadApproval{ChannelID: channelID, AccountExternalID: account, ThreadType: personalZaloThreadUser,
			ThreadID: staff.zalo, Present: true, Status: personalZaloApproved, FirstSeenAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)})
	}
	agent, err := agents.SaveAgent(ctx, tenant, manager, agents.Agent{Key: "dong-nghiep-chat", Name: "Đồng nghiệp",
		Audience: agents.AudienceStaff, IsActive: true, SystemPrompt: "Hỗ trợ việc nội bộ.",
		Tools: []string{agents.ToolInternalWorkCommit, agents.ToolInternalWorkFind, agents.ToolInternalWorkPlan}})
	must(err)
	team, err := agents.SaveTeam(ctx, tenant, manager, agents.TeamInput{Name: "Đồng nghiệp", DefaultAgentID: agent.ID,
		Members: []agents.MemberInput{{AgentID: agent.ID, Enabled: true}}})
	must(err)
	must(db.DB.Model(&channel).Update("ai_team_id", team.ID).Error)
	must(agents.SetEnabled(ctx, tenant, manager, true))

	// 14:00 in Ho Chi Minh City on Saturday 12/12/2026.
	now := time.Date(2026, 12, 12, 7, 0, 0, 0, time.UTC)
	approve := func() (bool, error) { return true, nil }
	say := func(sender, text string) dongNghiepTurnResult {
		t.Helper()
		now = now.Add(time.Second)
		req := personalZaloChatbotRequest{SchemaVersion: personalZaloDirectProtocol, TenantID: tenant, ChannelID: channelID,
			AccountExternalID: account, ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender,
			RequestID: uuid.NewString(), MessageID: uuid.NewString(), Text: text, SentAt: now}
		scope, enabled, err := loadDongNghiepScope(ctx, req)
		must(err)
		if !enabled {
			t.Fatal("Đồng nghiệp is not enabled on the fixture channel")
		}
		result, err := handleDongNghiepTurn(ctx, req, scope, text, now, approve)
		must(err)
		return result
	}
	reply := func(sender, text string, want ...string) string {
		t.Helper()
		result := say(sender, text)
		if !result.handled || result.reply == "" {
			t.Fatalf("%q was not answered: %+v", text, result)
		}
		for _, expected := range want {
			if !strings.Contains(result.reply, expected) {
				t.Fatalf("%q reply missing %q:\n%s", text, expected, result.reply)
			}
		}
		return result.reply
	}
	cards := func() int64 {
		t.Helper()
		var count int64
		must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&count).Error)
		return count
	}
	work := func(assignee, text string) casework.ManagedWorkView {
		t.Helper()
		items, err := casework.SearchManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenant, UserID: manager},
			casework.ManagedWorkQuery{Text: text, AssigneeID: assignee})
		must(err)
		if len(items) != 1 {
			t.Fatalf("work for %s matching %q = %d", assignee, text, len(items))
		}
		return items[0]
	}

	// A summary left for more than 30 minutes expires with a clear message.
	reply(managerZalo, "Nhờ @Mia gọi lại khách S062, hạn 15h", "1 thẻ", "Bbi Mia Mỹ Anh", "15:00 12/12", "14:30 12/12")
	now = now.Add(31 * time.Minute)
	reply(managerZalo, "Giao việc", "đã hết hạn")
	if cards() != 0 {
		t.Fatalf("expired summary created %d cards", cards())
	}
	// Short tag and "14h45": the preview reminds 30 minutes before the deadline.
	now = time.Date(2026, 12, 12, 7, 0, 0, 0, time.UTC)
	db.DB.Where("tenant_id = ?", tenant).Delete(&models.DongNghiepSession{})
	reply(managerZalo, "Nhờ @Mia gọi lại khách S062, hạn 14h45", "1 thẻ", "Bbi Mia Mỹ Anh", "14:45 12/12", "14:15 12/12")
	// The manager confirms after 14:15. The task is still created, without a
	// reminder in the past.
	now = time.Date(2026, 12, 12, 7, 20, 0, 0, time.UTC)
	created := reply(managerZalo, "Giao việc", "Đã giao 1 việc")
	if strings.Contains(created, "nhắc người chưa xong") || cards() != 1 {
		t.Fatalf("late confirmation = %q cards=%d", created, cards())
	}
	call := work(mia, "S062")
	var reminders int64
	must(db.DB.Model(&models.InternalWorkReminderSchedule{}).Where("case_id = ? AND kind = ?", call.ID, "reminder").Count(&reminders).Error)
	if reminders != 0 || !strings.Contains(created, call.DisplayRef()) {
		t.Fatalf("reminders=%d reply=%q", reminders, created)
	}
	// Mia answers the assignment without the code.
	reply(miaZalo, "Em xong rồi ạ", call.DisplayRef(), "hoàn thành")
	reply(managerZalo, call.DisplayRef()+" tới đâu rồi?", "Đã xong")

	// Unaccented tag, a date and an explicit reminder time. A generic "ok"
	// only repeats the preview.
	reply(managerZalo, "Giao việc cho @Chau và @Mia: báo khách KM2612, hạn 17:00 20/12, nhắc lúc 16:00",
		"2 thẻ", "17:00 20/12", "16:00 20/12")
	reply(managerZalo, "ok", "Trả lời “giao việc”")
	if cards() != 1 {
		t.Fatalf("generic assent created cards: %d", cards())
	}
	reply(managerZalo, "Giao việc.", "Đã giao 2 việc", "16:00 20/12")
	miaPromo, chauPromo := work(mia, "KM2612"), work(chau, "KM2612")
	var schedule models.InternalWorkReminderSchedule
	must(db.DB.Where("case_id = ? AND kind = ?", chauPromo.ID, "reminder").Take(&schedule).Error)
	if want := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC); schedule.NextRunAt == nil || !schedule.NextRunAt.Equal(want) {
		t.Fatalf("reminder at %v, want %v", schedule.NextRunAt, want)
	}

	reply(managerZalo, "Nhờ @Châu gửi báo giá cho khách S063 trước 3h chiều mai", "15:00 13/12")
	reply(managerZalo, "giao việc", "Đã giao 1 việc")
	// Châu has two open tasks, so a bare "xong rồi" asks which one.
	reply(chauZalo, "xong rồi", "2 việc chưa xong", chauPromo.DisplayRef())
	reply(chauZalo, chauPromo.DisplayRef()+" đã báo khách xong", "hoàn thành")
	reply(managerZalo, "KM2612 tới đâu rồi?", "Đã xong 1/2", miaPromo.DisplayRef(), "Cần làm")

	// Messages that are not about tracked work stay with the normal assistant.
	for _, turn := range []struct{ sender, text string }{
		{miaZalo, "Đơn hàng S062 tới đâu rồi?"},
		{managerZalo, "xong rồi, cảm ơn"},
		{miaZalo, "KM9999 tới đâu rồi?"},
		{miaZalo, "gửi giúp mình báo cáo cho ketoan@bbi.vn"},
	} {
		if result := say(turn.sender, turn.text); result.handled {
			t.Fatalf("%q was taken by Đồng nghiệp: %+v", turn.text, result)
		}
	}

	// The agent's read tool answers "Mia còn việc gì?" without a code.
	raw := map[string]json.RawMessage{"assignee": json.RawMessage(`"Mia"`)}
	result, err := runDongNghiepMCPTool(ctx, tenant, manager, agents.ToolInternalWorkFind, raw)
	must(err)
	encoded, err := json.Marshal(result)
	must(err)
	if !strings.Contains(string(encoded), `"count":1`) || !strings.Contains(string(encoded), miaPromo.DisplayRef()) ||
		!strings.Contains(string(encoded), "17:00 20/12/2026") {
		t.Fatalf("open work for Mia = %s", encoded)
	}
	raw["scope"] = json.RawMessage(`"all"`)
	result, err = runDongNghiepMCPTool(ctx, tenant, manager, agents.ToolInternalWorkFind, raw)
	must(err)
	encoded, err = json.Marshal(result)
	must(err)
	if !strings.Contains(string(encoded), `"count":2`) || !strings.Contains(string(encoded), `"done":1`) {
		t.Fatalf("all work for Mia = %s", encoded)
	}
	raw = map[string]json.RawMessage{"mine": json.RawMessage(`"assigned_to_me"`)}
	result, err = runDongNghiepMCPTool(ctx, tenant, chau, agents.ToolInternalWorkFind, raw)
	must(err)
	encoded, err = json.Marshal(result)
	must(err)
	if !strings.Contains(string(encoded), `"count":1`) || !strings.Contains(string(encoded), "S063") {
		t.Fatalf("Châu's open work = %s", encoded)
	}
}
