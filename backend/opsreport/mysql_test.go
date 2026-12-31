package opsreport

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Needs MySQL 8, e.g.
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./opsreport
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

type fakeAsk struct {
	mu    sync.Mutex
	calls map[string][]string
}

func (f *fakeAsk) ask(_ context.Context, _, task, _, input string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string][]string{}
	}
	f.calls[task] = append(f.calls[task], input)
	switch task {
	case engine.PromptOpsReportDigest:
		return "```json\n" + `{"summary":"Khách hỏi giá mũ FF399, nhân viên đã báo giá.","open_issues":["Chờ giao hàng lỗi đổi"],"resolved_issues":["Đã báo giá FF399"],"complaints":["Hàng giao bị trầy"],"orders":[]}` + "\n```", nil
	case engine.PromptOpsReportZaloOverview:
		return "Tổng quan: 2 nhóm có trao đổi.", nil
	default:
		return "Page A: khách hỏi giá nhiều.", nil
	}
}

func mustCreate(t *testing.T, v interface{}) {
	t.Helper()
	if err := db.DB.Create(v).Error; err != nil {
		t.Fatal(err)
	}
}

func TestBuildReportMySQL(t *testing.T) {
	connectTestMySQL(t)
	chatmemory.SetEnabled(true)
	t.Cleanup(func() { chatmemory.SetEnabled(false) })

	now := time.Now()
	tenantID, oaID, fbID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	mustCreate(t, &models.Tenant{ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	mustCreate(t, &models.Channel{ID: oaID, TenantID: tenantID, ChannelType: "zalo_oa", Name: "OA BBI", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now})
	// A staff member's own Zalo is in no report that did not ask for it.
	staffID := pkg.NewUUID()
	mustCreate(t, &models.Channel{ID: staffID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Zalo Lan", CredentialsEncrypted: []byte("x"), Metadata: `{"staff_account":true}`, CreatedAt: now, UpdatedAt: now})
	for want, chosen := range map[string][]string{oaID: nil, staffID: {staffID}} {
		if section, err := collectZalo(t.Context(), db.DB, tenantID, chosen, now.Add(-time.Hour), now); err != nil || len(section.Channels) != 1 || section.Channels[0].ID != want {
			t.Errorf("chosen %v: %+v %v", chosen, section.Channels, err)
		}
	}
	mustCreate(t, &models.Channel{ID: fbID, TenantID: tenantID, ChannelType: "facebook", Name: "Page A", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now})

	loc, _ := time.LoadLocation(engine.TenantTimezone(tenantID))
	day := now.In(loc).AddDate(0, 0, -1)
	date := day.Format("2006-01-02")
	at := func(h, m int) time.Time { return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc) }
	ctx := context.Background()

	// Group 1: staff and customer talk with no bot session; a complaint case.
	g1, g2 := "grp1-"+tenantID[:8], "grp2-"+tenantID[:8]
	mustCreate(t, &models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenantID, Name: "Cửa hàng Một", ZaloGroupID: g1, ChannelID: oaID, CustomerCode: "KH001", CreatedAt: now, UpdatedAt: now})
	chatmemory.RecordGroupLine(ctx, chatmemory.GroupLine{TenantID: tenantID, ChannelID: oaID, ZaloGroupID: g1, GroupName: "Cửa hàng Một", SenderID: "u1", SenderName: "Chị Lan",
		Inbound: chatmemory.Inbound{MessageID: "m1-" + tenantID[:8], Text: "Giá FF399 bao nhiêu em?", SentAt: at(9, 0)}})
	chatmemory.RecordGroupLine(ctx, chatmemory.GroupLine{TenantID: tenantID, ChannelID: oaID, ZaloGroupID: g1, GroupName: "Cửa hàng Một", SenderID: "s1", SenderName: "NV Hòa", Staff: true,
		Inbound: chatmemory.Inbound{MessageID: "m2-" + tenantID[:8], Text: "Dạ 350k chị ạ", SentAt: at(9, 5)}})
	// A message from the day before must not count.
	chatmemory.RecordGroupLine(ctx, chatmemory.GroupLine{TenantID: tenantID, ChannelID: oaID, ZaloGroupID: g1, GroupName: "Cửa hàng Một", SenderID: "u1",
		Inbound: chatmemory.Inbound{MessageID: "m0-" + tenantID[:8], Text: "hôm trước", SentAt: at(0, 0).Add(-time.Hour)}})
	var g1Sessions int64
	db.DB.Model(&models.ChatSession{}).Where("tenant_id = ? AND subject_id = ?", tenantID, g1).Count(&g1Sessions)
	if g1Sessions != 0 {
		t.Fatalf("group lines outside a session must not open a chat session, got %d", g1Sessions)
	}
	created := at(10, 0)
	mustCreate(t, &models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: oaID, SubjectType: "group", SubjectID: g1, ZaloGroupID: g1, CustomerCode: "KH001",
		Type: "product_defect", Severity: "high", Title: "Mũ giao bị trầy", Status: "open", Source: "bot", Images: "[]", CreatedAt: created, UpdatedAt: created})

	// Group 2: a summarized bot session and a confirmed Cloudify order.
	sessID := "sess-" + tenantID[:8]
	turn := chatmemory.Turn{TenantID: tenantID, ChannelID: oaID, SessionID: sessID, ZaloUserID: "u2", ZaloGroupID: g2, GroupName: "Cửa hàng Hai", CustomerCode: "KH002", AgentType: "public"}
	chatmemory.RecordInbound(ctx, turn, chatmemory.Inbound{MessageID: "m3-" + tenantID[:8], Text: "tồn kho FF399", SentAt: at(11, 0)})
	if err := db.DB.Model(&models.ChatSession{}).Where("id = ?", sessID).Updates(map[string]interface{}{
		"status": "summarized", "summary": "Khách hỏi tồn kho FF399, bot trả lời còn hàng.", "outcome": "answered",
		"intents": `["hỏi tồn kho"]`, "issues": `[{"type":"price","severity":"low","detail":"Khách thấy giá cao"}]`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	confirmed := at(15, 0)
	mustCreate(t, &models.CloudifyOrderConfirmation{ID: pkg.NewUUID(), TenantID: tenantID, EventID: pkg.NewUUID(), GroupID: pkg.NewUUID(), ChannelID: oaID, ZaloGroupID: g2,
		GroupName: "Cửa hàng Hai", OrderID: 7, OrderCode: "SO-7", CustomerCode: "KH002", CustomerName: "Cửa hàng Hai", OutboundMessageID: "x", ConfirmedAt: &confirmed})
	mustCreate(t, &models.CloudifyOrderSnapshot{TenantID: tenantID, OrderID: 7, OrderCode: "SO-7", CustomerCode: "KH002", Total: 1250000, Fingerprint: strings.Repeat("a", 64), FirstSeenAt: now, UpdatedAt: now})

	// Messenger: two conversations, one with a "high" insight.
	for i, level := range []string{"high", ""} {
		convID := pkg.NewUUID()
		last := at(14, i)
		mustCreate(t, &models.Conversation{ID: convID, TenantID: tenantID, ChannelID: fbID, ExternalConversationID: "fb" + convID[:8], CustomerName: "K", LastMessageAt: &last, Metadata: "{}", CreatedAt: now, UpdatedAt: now})
		mustCreate(t, &models.Message{ID: pkg.NewUUID(), TenantID: tenantID, ConversationID: convID, ExternalMessageID: "a" + convID[:8], SenderType: "customer", Content: "giá?", SentAt: at(13, i), Attachments: "[]", RawData: "{}", CreatedAt: now})
		mustCreate(t, &models.Message{ID: pkg.NewUUID(), TenantID: tenantID, ConversationID: convID, ExternalMessageID: "b" + convID[:8], SenderType: "customer", Content: "còn không", SentAt: at(13, i+1), Attachments: "[]", RawData: "{}", CreatedAt: now})
		mustCreate(t, &models.Message{ID: pkg.NewUUID(), TenantID: tenantID, ConversationID: convID, ExternalMessageID: "c" + convID[:8], SenderType: "agent", Content: "dạ còn", SentAt: last, Attachments: "[]", RawData: "{}", CreatedAt: now})
		if level != "" {
			detail, _ := json.Marshal(map[string]interface{}{"summary": "Khách hỏi giá", "need": "price", "lead_quality": map[string]string{"level": level}, "source_last_message_at": last.UTC().Format(time.RFC3339Nano)})
			mustCreate(t, &models.JobResult{ID: pkg.NewUUID(), JobRunID: pkg.NewUUID(), TenantID: tenantID, ConversationID: convID, ResultType: "conversation_insight", Detail: string(detail), Evidence: "Khách hỏi giá", CreatedAt: now})
		}
	}

	f := &fakeAsk{}
	r, err := Build(ctx, db.DB, f.ask, tenantID, nil, ParseOptions(""), now, date)
	if err != nil {
		t.Fatal(err)
	}
	if r.Date != date || len(r.Zalo.Chats) != 2 {
		t.Fatalf("date %s chats %+v", r.Date, r.Zalo.Chats)
	}
	byName := map[string]ZaloChat{}
	for _, c := range r.Zalo.Chats {
		byName[c.Name] = c
	}
	one, two := byName["Cửa hàng Một"], byName["Cửa hàng Hai"]
	if one.CustomerMessages != 1 || one.StaffMessages != 1 || one.SummarySource != "ai" || len(one.Cases) != 1 || !one.Cases[0].Opened || one.CustomerCode != "KH001" {
		t.Fatalf("group one: %+v", one)
	}
	if len(one.ChatComplaints) != 0 {
		t.Fatalf("a chat with a case must not list chat complaints twice: %+v", one.ChatComplaints)
	}
	if two.SummarySource != "sessions" || !strings.Contains(two.Summary, "tồn kho") || len(two.Orders) != 1 || two.Orders[0].Total != 1250000 || len(two.OpenIssues) != 1 || len(two.ResolvedIssues) != 1 {
		t.Fatalf("group two: %+v", two)
	}
	if r.Zalo.Chats[0].Name != "Cửa hàng Một" {
		t.Fatalf("chat with an open high case should come first, got %s", r.Zalo.Chats[0].Name)
	}
	if len(f.calls[engine.PromptOpsReportDigest]) != 1 || !strings.Contains(f.calls[engine.PromptOpsReportDigest][0], "Dạ 350k") || strings.Contains(f.calls[engine.PromptOpsReportDigest][0], "hôm trước") {
		t.Fatalf("digest inputs: %v", f.calls[engine.PromptOpsReportDigest])
	}
	if r.Zalo.Overview == "" || r.Messenger.Note == "" || r.Zalo.Totals.OrdersConfirmed != 1 || r.Zalo.Totals.ComplaintsNew != 1 {
		t.Fatalf("totals/overview: %+v %q %q", r.Zalo.Totals, r.Zalo.Overview, r.Messenger.Note)
	}
	if len(r.Messenger.Pages) != 1 {
		t.Fatalf("pages: %+v", r.Messenger.Pages)
	}
	p := r.Messenger.Pages[0]
	if p.Conversations != 2 || p.CustomerMessages != 4 || p.AgentMessages != 2 || p.LeadConversations["high"] != 1 || p.LeadMessages["unknown"] != 2 || p.Needs["price"] != 1 || p.Unanalyzed != 1 || p.Quality == nil {
		t.Fatalf("page: %+v", p)
	}

	msgs := Messages(r, ParseOptions(""), "https://cqa.example/x")
	joined := strings.Join(msgs, "\n")
	for _, want := range []string{"Cửa hàng Một (KH001)", "Mũ giao bị trầy", "SO-7 (1.250.000đ)", "Page A", "Tiềm năng cao 1", "Xem đầy đủ"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("messages miss %q:\n%s", want, joined)
		}
	}
	img, err := MessengerChart(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(img)); err != nil {
		t.Fatal(err)
	}

	// The job runner stores the report and hands it to delivery.
	job := models.Job{ID: pkg.NewUUID(), TenantID: tenantID, Name: "Báo cáo", JobType: JobType, InputChannelIDs: "[]", RulesConfig: "{}", Outputs: `[{"type":"telegram","chat_id":"1"}]`, CreatedAt: now, UpdatedAt: now}
	mustCreate(t, &job)
	delivered := 0
	rn := &Runner{Ask: f.ask, Now: time.Now, Deliver: func(_ context.Context, _ models.Job, _ string, _ *Report, _ string) Delivery {
		delivered++
		return Delivery{Sent: 1}
	}}
	run, stored, err := rn.Run(ctx, job, date, true)
	if err != nil || run.Status != "success" || stored == nil || delivered != 1 {
		t.Fatalf("run: %+v %+v %v delivered=%d", run, stored, err, delivered)
	}
	var count int64
	db.DB.Model(&models.OpsReport{}).Where("tenant_id = ? AND report_date = ?", tenantID, date).Count(&count)
	if count != 1 {
		t.Fatalf("stored reports: %d", count)
	}
}

// The day of the customers has no chat among colleagues in it, and a colleague
// who writes in a customer's group is no customer. A complaint or an order that
// staff recorded from their own chat is still the customer's.
func TestReportLeavesColleaguesOutMySQL(t *testing.T) {
	connectTestMySQL(t)
	now := time.Now()
	tenantID, oaID, botID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	account := "acc-" + tenantID[:8]
	mustCreate(t, &models.Tenant{ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	mustCreate(t, &models.Channel{ID: oaID, TenantID: tenantID, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("x"), Metadata: "{}", IsActive: true, CreatedAt: now, UpdatedAt: now})
	mustCreate(t, &models.Channel{ID: botID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Zalo Bot", ExternalID: account, CredentialsEncrypted: []byte("x"), Metadata: `{"chatbot_mode":"chatbot"}`, IsActive: true, CreatedAt: now, UpdatedAt: now})
	record := pkg.NewUUID()
	mustCreate(t, &models.ZaloWhitelist{ID: record, TenantID: tenantID, ChannelID: oaID, ZaloUserID: "staff-oa", Name: "Hòa", Status: "active"})
	onBot := "staff-bot"
	mustCreate(t, &models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: botID, AccountExternalID: account, Kind: "staff", TargetID: record, SenderID: &onBot, VerifiedAt: &now, ExpiresAt: now, CreatedAt: now})
	for _, group := range []models.CRMGroup{{Name: "Đại lý Một", ZaloGroupID: "shop", CustomerCode: "KH001"}, {Name: "Phòng kho", ZaloGroupID: "room", BotInternal: true}} {
		group.ID, group.TenantID, group.ChannelID = pkg.NewUUID(), tenantID, botID
		mustCreate(t, &group)
	}

	loc, _ := time.LoadLocation(engine.TenantTimezone(tenantID))
	day := now.In(loc).AddDate(0, 0, -1)
	at := func(minute int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), 9, minute, 0, 0, loc)
	}
	chat := func(channelID, thread, name string, messages ...models.Message) {
		id := pkg.NewUUID()
		mustCreate(t, &models.Conversation{ID: id, TenantID: tenantID, ChannelID: channelID, ExternalConversationID: thread, CustomerName: name, Metadata: "{}", CreatedAt: now, UpdatedAt: now})
		for i, m := range messages {
			m.ID, m.TenantID, m.ConversationID, m.ExternalMessageID, m.SentAt, m.Attachments, m.CreatedAt = pkg.NewUUID(), tenantID, id, pkg.NewUUID(), at(i), "[]", now
			mustCreate(t, &m)
		}
	}
	says := func(sender, name, text string) models.Message {
		return models.Message{SenderType: "customer", SenderName: name, Content: text, RawData: `{"sender_uid":"` + sender + `"}`}
	}
	chat(botID, "group:shop", "Đại lý Một", says("customer", "Chị Lan", "Mũ này còn không?"), says(onBot, "Hòa", "Dạ còn chị ạ"))
	chat(botID, "group:room", "Phòng kho", says(onBot, "Hòa", "Chuyện nội bộ của kho"))
	chat(botID, "user:"+onBot, "Hòa", says(onBot, "Hòa", "Chuyện nội bộ một"))
	chat(oaID, "staff-oa", "Hòa", says("staff-oa", "Hòa", "Chuyện nội bộ hai"))
	for channelID, subject := range map[string]string{botID: onBot, oaID: "staff-oa"} {
		mustCreate(t, &models.ChatSession{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: subject, CustomerName: "Hòa", CustomerCodes: []string{}, AgentType: "private",
			Status: "summarized", Summary: "Chuyện nội bộ", Outcome: "answered", Intents: `[]`, Products: `[]`, Issues: `[{"type":"price","severity":"low","detail":"Chuyện nội bộ"}]`, StartedAt: at(0), LastActivityAt: at(1), CreatedAt: now, UpdatedAt: now})
	}
	// The bot's session and a complaint name the group by its number alone.
	mustCreate(t, &models.ChatSession{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: botID, SubjectType: "group", SubjectID: "shop", CustomerCodes: []string{}, AgentType: "public",
		Status: "summarized", Summary: "Hỏi mũ", Outcome: "answered", Intents: `["hỏi hàng"]`, Products: `[]`, Issues: `[]`, StartedAt: at(0), LastActivityAt: at(1), CreatedAt: now, UpdatedAt: now})
	mustCreate(t, &models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: botID, SubjectType: "group", SubjectID: "shop", CustomerCode: "KH001",
		Type: "product_defect", Severity: "low", Title: "Mũ bị xước", Status: "resolved", Source: "bot", Images: "[]", CreatedAt: at(2), UpdatedAt: at(2)})
	mustCreate(t, &models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: oaID, SubjectType: "user", SubjectID: "staff-oa", CustomerCode: "KH009", CustomerName: "Đại lý Chín",
		Type: "product_defect", Severity: "high", Title: "Kính bị nứt", Status: "open", Source: "bot", Images: "[]", CreatedAt: at(2), UpdatedAt: at(2)})

	f := &fakeAsk{}
	r, err := Build(t.Context(), db.DB, f.ask, tenantID, nil, ParseOptions(""), now, day.Format("2006-01-02"))
	if err != nil || len(r.Warnings) != 0 {
		t.Fatal(err, r.Warnings)
	}
	chats := map[string]ZaloChat{}
	for _, c := range r.Zalo.Chats {
		chats[c.Name] = c
	}
	shop, reported := chats["Đại lý Một"], chats["Đại lý Chín"]
	if !r.Zalo.CustomersOnly || len(r.Zalo.Chats) != 2 || shop.CustomerMessages != 1 || shop.StaffMessages != 1 || len(shop.Cases) != 1 || shop.Kind != "group" || shop.CustomerCode != "KH001" {
		t.Errorf("chats: %+v", r.Zalo.Chats)
	}
	if len(reported.Cases) != 1 || reported.CustomerCode != "KH009" || reported.CustomerMessages != 0 || reported.Summary != "" || len(reported.OpenIssues) != 0 {
		t.Errorf("the complaint staff recorded: %+v", reported)
	}
	if r.Zalo.Totals.CustomerMessages != 1 || r.Zalo.Totals.StaffMessages != 1 || r.Zalo.Totals.ComplaintsOpen != 1 {
		t.Errorf("totals: %+v", r.Zalo.Totals)
	}
	digests := f.calls[engine.PromptOpsReportDigest]
	if len(digests) != 1 || !strings.Contains(digests[0], "Chị Lan (Khách): Mũ này") || !strings.Contains(digests[0], "Hòa (Nhân viên): Dạ còn") {
		t.Errorf("read by the AI: %q", digests)
	}
	if data, _ := json.Marshal(r); strings.Contains(string(data), "nội bộ") || strings.Contains(strings.Join(f.calls[engine.PromptOpsReportZaloOverview], ""), "nội bộ") {
		t.Errorf("the report tells what colleagues wrote to each other: %s", data)
	}
}
