package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The AI that looks through the app by itself reads the chats with customers,
// whichever tool leads there. A person who asks reads what their rights open.
func TestLookToolsReadCustomersOnlyMySQL(t *testing.T) {
	h := newHarness(t)
	boss, staff := h.newUser("owner", "", h.tenant), h.newUser("member", "", h.tenant)
	now := time.Now().UTC().Truncate(time.Second)
	company := models.Channel{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelType: "personal_zalo_import", Name: "Zalo công ty", ExternalID: "1000", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"}
	own := models.Channel{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelType: "personal_zalo_import", Name: "Zalo của Lan", ExternalID: "2000", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: `{"` + models.StaffZaloKey + `":true}`}
	page := models.Channel{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelType: "facebook", Name: "Trang", ExternalID: "3000", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"}
	group := func(number, code string, internal bool) *models.CRMGroup {
		return &models.CRMGroup{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: company.ID, ZaloGroupID: number, Name: number, CustomerCode: code, BotInternal: internal}
	}
	h.save(&company, &own, &page, &models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: company.ID, UserID: staff.ID, ZaloUserID: "77", Status: "active"},
		group("501", "KH001", false), group("502", "", true), group("503", "", false))
	job := models.Job{ID: pkg.NewUUID(), TenantID: h.tenant, Name: "QC", JobType: "qc_analysis", InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]"}
	run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: h.tenant, StartedAt: now.Add(-time.Hour), FinishedAt: &now, Status: "success", Summary: "{}"}
	h.save(&job, &run)

	chats := []struct{ name, channel, external, user string }{
		{"KHACH_RIENG", company.ID, "user:11", "11"},
		{"KHACH_NHOM", company.ID, "group:501", "group:501"},
		{"KHACH_TRANG", page.ID, "t_9", "9"},
		{"KIN_DONGNGHIEP", company.ID, "user:77", "77"},
		{"KIN_NHOMNOIBO", company.ID, "group:502", "group:502"},
		{"KIN_CHUAGAN", company.ID, "group:503", "group:503"},
		{"KIN_CHUACO", company.ID, "group:504", "group:504"},
		{"KIN_ZALORIENG", own.ID, "user:12", "12"},
	}
	ids, reported := map[string]string{}, []opsreport.ZaloChat{}
	for _, chat := range chats {
		id := pkg.NewUUID()
		ids[chat.name] = id
		kind, subject := "user", chat.user
		if number, ok := strings.CutPrefix(chat.external, "group:"); ok {
			kind, subject = "group", number
		}
		h.save(&models.Conversation{ID: id, TenantID: h.tenant, ChannelID: chat.channel, ExternalConversationID: chat.external, ExternalUserID: chat.user, CustomerName: chat.name, LastMessageAt: &now, MessageCount: 1, Metadata: "{}"},
			&models.Message{ID: pkg.NewUUID(), TenantID: h.tenant, ConversationID: id, ExternalMessageID: pkg.NewUUID(), SenderType: "customer", SenderName: chat.name, Content: "chuyện của " + chat.name, ContentType: "text", Attachments: "[]", RawData: "{}", SentAt: now},
			&models.JobResult{ID: pkg.NewUUID(), JobRunID: run.ID, TenantID: h.tenant, ConversationID: id, ResultType: "qc_violation", Severity: "NGHIEM_TRONG", RuleName: "trễ", Evidence: chat.name, Detail: "{}", CreatedAt: now},
			&models.ChatSession{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: chat.channel, ConversationID: id, SubjectType: kind, SubjectID: subject, CustomerName: chat.name, AgentType: "public", Status: "summarized",
				StartedAt: now, LastActivityAt: now, Intents: "[]", Products: "[]", Issues: `[{"severity":"high","detail":"` + chat.name + `"}]`, CreatedAt: now, UpdatedAt: now},
			&models.CustomerCase{ID: pkg.NewUUID(), TenantID: h.tenant, CaseKind: "complaint", Title: "Khiếu nại " + chat.name, Severity: "high", Status: "open", ChannelID: chat.channel, SubjectType: kind, SubjectID: subject, Images: "[]", CreatedAt: now, UpdatedAt: now})
		reported = append(reported, opsreport.ZaloChat{ConversationID: id, Name: chat.name})
	}
	h.save(&models.ChatSession{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: page.ID, ConversationID: pkg.NewUUID(), SubjectType: "user", SubjectID: "nv", CustomerName: "BOT_NOI_BO", AgentType: "private", Status: "summarized",
		StartedAt: now, LastActivityAt: now, Intents: "[]", Products: "[]", Issues: "[]", CreatedAt: now, UpdatedAt: now})
	report, _ := json.Marshal(opsreport.Report{Date: "2026-01-02", Zalo: opsreport.ZaloSection{Included: true, Totals: opsreport.ZaloTotals{Chats: len(reported)}, Chats: reported}})
	h.save(&models.OpsReport{ID: pkg.NewUUID(), TenantID: h.tenant, ReportDate: "2026-01-02", Data: string(report), CreatedAt: now})

	for tool, args := range map[string]string{
		"cqa_list_conversations": `{"limit":50}`, "cqa_search_messages": `{"query":"chuyện của"}`,
		"cqa_get_job_results": `{"job_run_id":"` + run.ID + `"}`, "cqa_search_violations": `{"severity":"NGHIEM_TRONG"}`, "cqa_get_ops_report": `{"date":"2026-01-02"}`,
	} {
		look, failed := CallLookTool(t.Context(), h.tenant, boss.ID, tool, json.RawMessage(args))
		asked, refused := CallAppTool(t.Context(), h.tenant, boss.ID, tool, json.RawMessage(args))
		if failed || refused {
			t.Errorf("%s: %s / %s", tool, look, asked)
		}
		for _, chat := range chats {
			if open := strings.HasPrefix(chat.name, "KHACH"); strings.Contains(look, chat.name) != open {
				t.Errorf("%s shows %s = %v: %s", tool, chat.name, !open, look)
			}
			if !strings.Contains(asked, chat.name) {
				t.Errorf("%s keeps %s from the person who asks: %s", tool, chat.name, asked)
			}
		}
	}
	// A complaint is a record of work for everyone with its page, and staff file
	// one for a customer from a chat of their own.
	if complaints, failed := CallLookTool(t.Context(), h.tenant, boss.ID, "cqa_list_complaints", nil); failed || !strings.Contains(complaints, "KIN_DONGNGHIEP") {
		t.Errorf("complaints = %s", complaints)
	}
	// The gateway is asked by a person. A staff member's chat with a bot of ours
	// is in nobody's list.
	sessions, failed := h.call(h.access(boss), "cqa_list_chat_sessions", `{"tenant_id":"`+h.tenant+`","issues":"high"}`)
	if failed || !strings.Contains(sessions, "KHACH_RIENG") || strings.Contains(sessions, "BOT_NOI_BO") {
		t.Errorf("sessions = %s", sessions)
	}
	for name, id := range ids {
		text, failed := CallLookTool(t.Context(), h.tenant, boss.ID, "cqa_get_messages", json.RawMessage(`{"conversation_id":"`+id+`"}`))
		if open := strings.HasPrefix(name, "KHACH"); failed == open || strings.Contains(text, "chuyện của") != open {
			t.Errorf("the messages of %s: %s", name, text)
		}
	}
	reach, err := db.LoadReach(db.DB, h.tenant)
	if err != nil || reach.Unsorted() != 2 {
		t.Errorf("unsorted groups = %d, %v", reach.Unsorted(), err)
	}
}

// What people did is counted by what it was and what it was done to. Who did it
// and what they wrote stays in the log.
func TestActivityIsCountedWithoutNamesMySQL(t *testing.T) {
	h := newHarness(t)
	token := h.access(h.newUser("owner", "", h.tenant))
	day := time.Date(time.Now().Year(), time.Now().Month(), time.Now().Day(), 2, 10, 0, 0, time.UTC).AddDate(0, 0, -1) // 9:10 in Vietnam
	did := func(user, action, thing string, at time.Time) {
		h.save(&models.ActivityLog{ID: pkg.NewUUID(), TenantID: h.tenant, UserID: user, UserEmail: "lan@" + secret, Action: action, ResourceType: "channel", ResourceID: thing, Detail: "Lan đồng bộ " + secret, IPAddress: "10.9.8.7", CreatedAt: at})
	}
	for i := range 3 {
		did("lan", "channel.sync", "kenh-1", day.AddDate(0, 0, -i))
	}
	did("minh", "channel.sync", "kenh-2", day.Add(5*time.Hour))
	did("", "channel.sync", "kenh-1", day)                        // the app by itself
	did("lan", "channel.sync", "kenh-1", day.AddDate(0, 0, -200)) // long ago
	did("lan", "case.update", "kn-1", day)

	text, failed := h.call(token, "cqa_list_activity", `{"tenant_id":"`+h.tenant+`"}`)
	if failed || !strings.Contains(text, `{"action":"channel.sync","times":4,"people":2,"days":3,"things":2,`) || !strings.Contains(text, `"action":"case.update","times":1`) {
		t.Errorf("activity = %s", text)
	}
	things, failed := h.call(token, "cqa_list_activity", `{"tenant_id":"`+h.tenant+`","action":"channel.sync"}`)
	if failed || !strings.Contains(things, `"resource_id":"kenh-1","times":3,"people":1,"days":3,"from_hour":9,"to_hour":9`) || !strings.Contains(things, `"resource_id":"kenh-2","times":1,"people":1,"days":1,"from_hour":14,"to_hour":14`) {
		t.Errorf("things = %s", things)
	}
	for _, forbidden := range []string{secret, "lan@", "10.9.8.7", "Lan đồng bộ", `"lan"`} {
		if strings.Contains(text+things, forbidden) {
			t.Errorf("the count names %q", forbidden)
		}
	}
}
