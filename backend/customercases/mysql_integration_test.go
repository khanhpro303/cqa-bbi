package customercases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// Needs MySQL 8 (or MariaDB 10.11), e.g.
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./customercases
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

type fakeModel struct {
	answers []string
	err     error
	inputs  []string
}

type caseAlertSender struct {
	groups []string
	err    error
}

func (s *caseAlertSender) SendGroupMessage(_ context.Context, groupID, _ string) error {
	s.groups = append(s.groups, groupID)
	return s.err
}

func (s *caseAlertSender) SendTrackedStaffText(ctx context.Context, groupID, text string, group bool) error {
	if !group {
		return errors.New("expected group")
	}
	return s.SendGroupMessage(ctx, groupID, text)
}

func (f *fakeModel) call(_ context.Context, _, _, _ string, input string) (string, error) {
	f.inputs = append(f.inputs, input)
	if f.err != nil {
		return "", f.err
	}
	if len(f.answers) == 0 {
		return "", errors.New("no answer queued")
	}
	a := f.answers[0]
	f.answers = f.answers[1:]
	return a, nil
}

func setupTenant(t *testing.T) (tenantID, channelID string) {
	t.Helper()
	tenantID, channelID = pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Tenant{ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Channel{ID: channelID, TenantID: tenantID, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("x"), Metadata: `{"complaint_cases":true}`, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	return tenantID, channelID
}

func stubAlerts(t *testing.T) *[]engine.CaseAlert {
	t.Helper()
	var sent []engine.CaseAlert
	orig := sendAlert
	sendAlert = func(_ context.Context, _ models.Channel, a engine.CaseAlert) bool {
		sent = append(sent, a)
		return true
	}
	t.Cleanup(func() { sendAlert = orig })
	return &sent
}

func stubModel(t *testing.T, f *fakeModel) {
	t.Helper()
	orig, origName := callModel, nameComplaintTitle
	callModel = f.call
	// Naming has its own tests; here a provisional title stays as is.
	nameComplaintTitle = func(context.Context, engine.ComplaintTitleInput) string { return "" }
	t.Cleanup(func() { callModel, nameComplaintTitle = orig, origName })
}

func reportWithReceipt(r Report, c models.CustomerCase) Report {
	r.LinkEvidence = caselink.Evidence{Messages: []caselink.Message{{ID: r.TurnID, Text: r.Title + " #" + c.DisplayRef()}}}
	return r
}

func TestRecordLifecycleMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	alerts := stubAlerts(t)
	model := &fakeModel{}
	stubModel(t, model)
	start := time.Now().Add(-time.Second)

	base := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-1", ZaloUserID: "zu-1",
		ReporterName: "Anh Bình", CustomerName: "Anh Bình", CustomerCode: "KH01", SessionID: "s1", Source: SourceBot}

	// 1. First report: no earlier case, no model call, staff alerted.
	r1 := base
	r1.Type, r1.Severity, r1.Title, r1.Detail, r1.Evidence = "product_defect", "high", "Kính FF800 bị nứt", "Nhận hàng thấy kính nứt", "kính nứt rồi em"
	r1.Images = []models.CaseImage{{URL: "https://f1.zdn.vn/a.jpg", Description: "kính nứt"}}
	r1.TurnID = "turn-1"
	r1.LinkEvidence = caselink.Evidence{Messages: []caselink.Message{{ID: "msg-case-open", Text: r1.Evidence}}}
	out, err := Record(ctx, r1)
	if err != nil || out.Action != ActionCreated || !out.StaffNotified {
		t.Fatalf("first report: %+v %v", out, err)
	}
	if len(model.inputs) != 0 || len(*alerts) != 1 || (*alerts)[0].Kind != ActionCreated || (*alerts)[0].ImageCount != 1 {
		t.Fatalf("model calls %d, alerts %+v", len(model.inputs), *alerts)
	}
	first := out.Case

	// 2. Customer asks again: the model says same → follow-up, no new
	// alert within the gap.
	model.answers = []string{`{"decision":"same","case":1,"reason":"hỏi tiến độ"}`}
	r2 := base
	r2.Title, r2.Detail, r2.Evidence = "Khách hỏi kính nứt xử lý tới đâu", "Hỏi tiến độ", "sao rồi em"
	out, err = Record(ctx, reportWithReceipt(r2, first))
	if err != nil || out.Action != ActionFollowup || out.Case.ID != first.ID || out.Case.FollowupCount != 1 || !out.StaffNotified {
		t.Fatalf("follow-up: %+v %v", out, err)
	}
	if len(*alerts) != 1 {
		t.Fatalf("follow-up inside the gap must not alert again: %d", len(*alerts))
	}
	if !strings.Contains(model.inputs[0], "[1] Mới, chưa xử lý · Hàng lỗi") {
		t.Fatalf("decision input:\n%s", model.inputs[0])
	}
	var stored models.CustomerCase
	db.DB.Where("id = ?", first.ID).First(&stored)
	if len(ParseImages(stored.Images)) != 1 || stored.FollowupCount != 1 {
		t.Fatalf("stored = %+v", stored)
	}

	// 3. A different problem → new case.
	model.answers = []string{`{"decision":"new","case":0}`}
	r3 := base
	r3.Type, r3.Title, r3.Detail = "delivery", "Đơn DH02 giao thiếu 2 nón", "Thiếu 2 nón"
	out, err = Record(ctx, r3)
	if err != nil || out.Action != ActionCreated || out.Case.ID == first.ID {
		t.Fatalf("new problem: %+v %v", out, err)
	}

	// 4. Staff resolve the first case; the customer says it is still
	// broken → reopened and alerted.
	now := time.Now()
	db.DB.Model(&models.CustomerCase{}).Where("id = ?", first.ID).Updates(map[string]interface{}{"status": StatusResolved, "resolved_at": now})
	model.answers = []string{`{"decision":"same","case":1}`}
	r4 := base
	r4.Title, r4.Detail = "Kính đổi rồi vẫn nứt", "Vẫn còn lỗi"
	out, err = Record(ctx, reportWithReceipt(r4, first))
	if err != nil || out.Action != ActionReopened || out.Case.ID != first.ID || out.Case.Status != StatusOpen {
		t.Fatalf("reopen: %+v %v", out, err)
	}
	if last := (*alerts)[len(*alerts)-1]; last.Kind != ActionReopened {
		t.Fatalf("reopen alert: %+v", last)
	}

	// 5. The summarizer finds the same problem in the session the bot
	// already recorded: linked, no event, no alert, never reopens.
	alertsBefore := len(*alerts)
	var eventsBefore int64
	db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", first.ID).Count(&eventsBefore)
	model.answers = []string{`{"decision":"same","case":1}`}
	r5 := base
	r5.Source, r5.Title = SourceSummary, "Kính nứt"
	r5.LinkEvidence = r1.LinkEvidence
	out, err = Record(ctx, r5)
	if err != nil || out.Action != ActionLinked || out.Case.ID != first.ID {
		t.Fatalf("summary: %+v %v", out, err)
	}
	var eventsAfter int64
	db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", first.ID).Count(&eventsAfter)
	if eventsAfter != eventsBefore || len(*alerts) != alertsBefore {
		t.Fatalf("summary of a recorded session added events %d→%d alerts %d→%d", eventsBefore, eventsAfter, alertsBefore, len(*alerts))
	}

	// 6. The decision model fails → a new case (a duplicate beats a lost
	// complaint).
	model.err = errors.New("timeout")
	r6 := base
	r6.Title = "Sai giá"
	out, err = Record(ctx, reportWithReceipt(r6, first))
	if err != nil || out.Action != ActionCreated {
		t.Fatalf("model error: %+v %v", out, err)
	}
	model.err = nil

	// 7. Customer code links chats: the same shop's group sees the 1:1 case.
	cands, _ := Candidates(ctx, tenantID, "group", "g-1", "KH01", 14*24*time.Hour)
	if len(cands) < 3 {
		t.Fatalf("candidates by customer code = %d", len(cands))
	}
	if open := OpenCases(ctx, tenantID, "user", "zu-other", ""); len(open) != 0 {
		t.Fatalf("other chat sees cases: %d", len(open))
	}

	if rec, notified := TurnCaseState(ctx, tenantID, "turn-1"); !rec || !notified {
		t.Fatalf("TurnCaseState this turn = %t %t", rec, notified)
	}
	if rec, _ := TurnCaseState(ctx, tenantID, "turn-other"); rec {
		t.Fatal("another turn must not see these reports")
	}
	if LastBotReportAt(ctx, tenantID, "user", "zu-1", "zu-1").Before(start) {
		t.Fatal("LastBotReportAt")
	}
}

func TestPersonalZaloCaseAlertUsesRecipientOA(t *testing.T) {
	connectTestMySQL(t)
	tenantID, oaID := setupTenant(t)
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", oaID).Update("is_active", true).Error; err != nil {
		t.Fatal(err)
	}
	personalID := pkg.NewUUID()
	groupID := pkg.NewUUID()
	streamID := pkg.NewUUID()
	now := time.Now()
	personal := models.Channel{
		ID: personalID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Personal", IsActive: true,
		CredentialsEncrypted: []byte("fixture"),
		Metadata:             fmt.Sprintf(`{"complaint_cases":true,"complaint_fallback_group_id":%q,"complaint_streams":[{"key":"bao_hanh","name":"Bảo hành","alert_group_id":%q}]}`, groupID, streamID),
		CreatedAt:            now, UpdatedAt: now,
	}
	if err := db.DB.Create(&personal).Error; err != nil {
		t.Fatal(err)
	}
	groups := []models.CRMGroup{
		{ID: groupID, TenantID: tenantID, ChannelID: oaID, ZaloGroupID: "staff-fallback", Name: "Staff fallback", CreatedAt: now, UpdatedAt: now},
		{ID: streamID, TenantID: tenantID, ChannelID: oaID, ZaloGroupID: "staff-stream", Name: "Staff stream", CreatedAt: now, UpdatedAt: now},
	}
	if err := db.DB.Create(&groups).Error; err != nil {
		t.Fatal(err)
	}

	destination, err := ResolveComplaintGroup(t.Context(), personal, streamID, "", "", nil)
	if err != nil || destination.oa.ID != oaID || destination.groupID != streamID || destination.zaloGroupID != "staff-stream" {
		t.Fatalf("stream destination = %+v, %v", destination, err)
	}
	if err := db.DB.Model(&groups[1]).Update("customer_code", "S001").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveComplaintGroup(t.Context(), personal, streamID, "", "", nil); err == nil {
		t.Fatal("group linked to a customer remained eligible")
	}
	destination, err = ResolveComplaintGroup(t.Context(), personal, ParseSettings(personal.Metadata).FallbackGroupID, "", "", nil)
	if err != nil || destination.oa.ID != oaID || destination.groupID != groupID || destination.zaloGroupID != "staff-fallback" {
		t.Fatalf("fallback destination = %+v, %v", destination, err)
	}
	if _, err := ResolveComplaintGroup(t.Context(), personal, groupID, "", "staff-fallback", nil); err == nil {
		t.Fatal("source chat must never receive the complaint alert")
	}

	streams := TenantStreams(t.Context(), tenantID)
	found := false
	for _, stream := range streams {
		found = found || stream.Key == "bao_hanh" && stream.Name == "Bảo hành"
	}
	if !found {
		t.Fatalf("personal stream missing from tenant streams: %+v", streams)
	}
}

func TestPersonalZaloCaseAlertSendsViaBotMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, _ := setupTenant(t)
	channel := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Personal", IsActive: true,
		ExternalID: "101", CredentialsEncrypted: []byte("fixture"),
		Metadata: `{"complaint_cases":true,"complaint_fallback_personal_zalo_group_id":"201","personal_zalo_alert_confirmed_groups":["201","202"]}`,
	}
	create := func(value any) {
		t.Helper()
		if err := db.DB.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&channel)
	for _, groupID := range []string{"201", "202"} {
		create(&models.PersonalZaloThreadApproval{
			ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ThreadType: "group", ThreadID: groupID,
			DisplayName: "Đội hỗ trợ " + groupID, Status: "approved", Present: true, FirstSeenAt: time.Now(),
		})
	}
	c := models.CustomerCase{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, SubjectType: "user", SubjectID: "500",
		CaseKind: CaseKindComplaint, Type: "complaint", Severity: "medium", Title: "Giao thiếu", Images: "[]", Status: StatusOpen, Source: SourceBot,
	}
	create(&c)
	event := models.CustomerCaseEvent{ID: pkg.NewUUID(), TenantID: tenant, CaseID: c.ID, Kind: "opened", Actor: SourceBot, TurnID: pkg.NewUUID(), Images: "[]"}
	create(&event)

	secret := strings.Repeat("x", 32)
	var groupCalls = make(chan string, 10)
	var code atomic.Int32
	code.Store(http.StatusNoContent)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/accounts":
			fmt.Fprintf(w, `{"accounts":[{"id":"fixture","tenantId":%q,"channelId":%q,"accountExternalId":"101","zaloUid":"101","status":"connected"}]}`, tenant, channel.ID)
		case "/api/v1/accounts/fixture/orders/notice":
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body["deliveryId"]) != 64 || !strings.Contains(body["text"], "Giao thiếu") {
				t.Error("gateway notice missing its complaint, recipient, or delivery key")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			groupCalls <- body["groupId"]
			w.WriteHeader(int(code.Load()))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", secret)
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "fixture")

	alert := engine.CaseAlert{
		TenantID: tenant, CaseID: c.ID, Channel: channel, Kind: ActionCreated, Title: c.Title, PersonalZaloGroupID: "202",
	}
	expectGroup := func(want string) {
		t.Helper()
		select {
		case got := <-groupCalls:
			if got != want {
				t.Fatalf("gateway recipient = %q, want %q", got, want)
			}
		default:
			t.Fatalf("gateway did not receive a notice for %q", want)
		}
	}
	if !sendAlert(t.Context(), channel, alert) {
		t.Fatal("expected confirmed stream notice")
	}
	expectGroup("202")
	rows, err := CaseAlerts(t.Context(), tenant, c.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != "sent" || rows[0].GroupID != "" ||
		rows[0].ZaloGroupID != "202" || rows[0].GroupName != "Đội hỗ trợ 202" {
		t.Fatalf("personal group delivery history: %+v (%v)", rows, err)
	}

	team := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, Name: "Personal team", ZaloGroupID: "201"}
	create(&team)
	other := alert
	other.Channel = models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", IsActive: true}
	other.PersonalZaloGroupID, other.GroupID = "", team.ID
	if code := sendComplaintNotice(t.Context(), other.Channel, other); code != "" {
		t.Fatalf("OA complaint to personal CRM: %s", code)
	}
	expectGroup("201")
	alert.SourceGroupID = "202"
	if !sendAlert(t.Context(), channel, alert) {
		t.Fatal("expected the separate fallback group to receive the notice")
	}
	expectGroup("201")
	alert.SourceGroupID = ""
	create(&models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, Name: "Customer", ZaloGroupID: "202", CustomerCode: "KH202"})
	alert.EventID = event.ID
	code.Store(http.StatusAccepted)
	if sendAlert(t.Context(), channel, alert) {
		t.Fatal("202 does not confirm delivery")
	}
	expectGroup("201")
	if DeliverComplaintFallback(t.Context(), tenant, event.TurnID, func(string, engine.HandoverDeliveryObserver) bool {
		t.Fatal("an unconfirmed personal Zalo notice must not send a second alert through fallback")
		return true
	}) || len(groupCalls) != 0 {
		t.Fatal("a second alert followed an unconfirmed send")
	}

	another := event
	another.ID = pkg.NewUUID()
	create(&another)
	if !DeliverComplaintFallback(t.Context(), tenant, event.TurnID, func(_ string, observe engine.HandoverDeliveryObserver) bool {
		observe("", "201", "fallback", "sent", "")
		return true
	}) {
		t.Fatal("other events on the same turn should still receive a fallback")
	}
	var events []models.CustomerCaseEvent
	if err := db.DB.Where("id IN ?", []string{event.ID, another.ID}).Find(&events).Error; err != nil || len(events) != 2 {
		t.Fatalf("load fallback outcome: %v (%v)", events, err)
	}
	for _, result := range events {
		if result.StaffNotified != (result.ID == another.ID) {
			t.Fatalf("incorrect staff notification result for event %s: %t", result.ID, result.StaffNotified)
		}
	}
}

func TestCaseAlertHistoryRecordsResolvedDestinationAndFailureMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenantID, channelID := setupTenant(t)
	now := time.Now()
	group := models.CRMGroup{
		ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID,
		ZaloGroupID: "staff-zalo-group", Name: "Nhóm bảo hành",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := db.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	metadata := fmt.Sprintf(`{"complaint_cases":true,"handover_alert_group_id":%q}`, group.ID)
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Updates(map[string]interface{}{"metadata": metadata, "is_active": true}).Error; err != nil {
		t.Fatal(err)
	}
	var channel models.Channel
	if err := db.DB.Where("id = ?", channelID).First(&channel).Error; err != nil {
		t.Fatal(err)
	}
	caseID := pkg.NewUUID()
	cc := models.CustomerCase{
		ID: caseID, TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-alert",
		Type: "complaint", Severity: "medium", Title: "Cần hỗ trợ", Images: "[]", Status: StatusOpen,
		Source: SourceBot, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.DB.Create(&cc).Error; err != nil {
		t.Fatal(err)
	}
	sender := &caseAlertSender{}
	a := engine.CaseAlert{TenantID: tenantID, CaseID: caseID, Channel: channel, Kind: ActionCreated, Title: cc.Title}
	if engine.NotifyCaseToGroup(t.Context(), sender, a, group.ID, group.ZaloGroupID) != "" {
		t.Fatal("expected case alert to be delivered")
	}
	rows, err := CaseAlerts(t.Context(), tenantID, caseID)
	if err != nil || len(rows) != 1 || rows[0].Status != "sent" || rows[0].GroupID != group.ID ||
		rows[0].GroupName != group.Name || rows[0].ZaloGroupID != group.ZaloGroupID {
		t.Fatalf("sent alert history = %+v", rows)
	}

	sender.err = errors.New("fixture Zalo send failed")
	a.Kind = ActionFollowup
	if engine.NotifyCaseToGroup(t.Context(), sender, a, group.ID, group.ZaloGroupID) == "" {
		t.Fatal("expected case alert to fail")
	}
	rows, err = CaseAlerts(t.Context(), tenantID, caseID)
	if err != nil || len(rows) != 2 || rows[0].Status != "failed" || rows[0].GroupName != group.Name ||
		rows[0].Error != "delivery_failed" {
		t.Fatalf("failed alert history = %+v", rows)
	}
	if other, err := CaseAlerts(t.Context(), "another-tenant", caseID); err != nil || len(other) != 0 {
		t.Fatalf("cross-tenant alert history = %+v", other)
	}
	turnID := pkg.NewUUID()
	event := models.CustomerCaseEvent{ID: pkg.NewUUID(), TenantID: tenantID, CaseID: caseID, Kind: "followup", Actor: SourceBot, TurnID: turnID, Images: "[]"}
	if err := db.DB.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	sender.err = nil
	fallback := engine.HandoverAlert{TenantID: tenantID, Channel: channel, ZaloUserID: "zu-alert"}
	trace := engine.HandoverTracking{Observe: CaseFallbackObserver(t.Context(), tenantID, turnID)}
	if !engine.NotifyHandover(t.Context(), sender, fallback, trace) {
		t.Fatal("expected fallback handover to be delivered")
	}
	rows, err = CaseAlerts(t.Context(), tenantID, caseID)
	if err != nil || len(rows) != 3 || rows[0].Kind != "fallback" || rows[0].Status != "sent" || rows[0].GroupID != group.ID {
		t.Fatalf("fallback alert history = %+v (%v)", rows, err)
	}
	if _, notified := TurnCaseState(t.Context(), tenantID, turnID); !notified || rows[0].EventID != event.ID {
		t.Fatalf("successful fallback did not mark the saved event: %+v", rows[0])
	}
	blocked := event
	blocked.ID, blocked.TurnID = pkg.NewUUID(), pkg.NewUUID()
	if err := db.DB.Create(&blocked).Error; err != nil {
		t.Fatal(err)
	}
	trace.SourceGroupID = group.ZaloGroupID
	trace.Observe = CaseFallbackObserver(t.Context(), tenantID, blocked.TurnID)
	if engine.NotifyHandover(t.Context(), sender, fallback, trace) {
		t.Fatal("fallback alert must never return to the source group")
	}
	rows, err = CaseAlerts(t.Context(), tenantID, caseID)
	if err != nil || len(rows) != 4 || rows[0].Error != "alert_group_is_source_chat" {
		t.Fatalf("blocked fallback alert history = %+v (%v)", rows, err)
	}
	t.Run("reservation is not a send and confirmed fallback repairs the CRM receipt", func(t *testing.T) {
		addr := os.Getenv("TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		ctx := t.Context()
		previous := db.RedisClient
		client := redis.NewClient(&redis.Options{Addr: addr})
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
		fallback.DedupeKey = pkg.NewUUID()
		key := "handover_alert:" + tenantID + ":" + fallback.DedupeKey + ":" + group.ID
		t.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })
		if err := client.Set(ctx, key, "pending:fixture", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		trace = engine.HandoverTracking{Observe: CaseFallbackObserver(ctx, tenantID, blocked.TurnID)}
		sends := len(sender.groups)
		if engine.NotifyHandover(ctx, sender, fallback, trace) || len(sender.groups) != sends {
			t.Fatal("pending reservation claimed or performed another send")
		}
		if err := client.Set(ctx, key, "confirmed", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		if !engine.NotifyHandover(ctx, sender, fallback, trace) || len(sender.groups) != sends {
			t.Fatal("confirmed reservation did not recover without a new send")
		}
		if _, notified := TurnCaseState(ctx, tenantID, blocked.TurnID); !notified {
			t.Fatal("confirmed send did not repair CRM notification state")
		}
	})

}

func TestRecentImagesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	convID := pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Conversation{ID: convID, TenantID: tenantID, ChannelID: channelID, ExternalConversationID: "g-9", Metadata: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	raw := `{"webhook":{"cqa_signature_verified":true}}`
	add := func(sender, contentType, attachments string, at time.Time) {
		if err := db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: tenantID, ConversationID: convID, ExternalMessageID: pkg.NewUUID(),
			SenderType: "customer", SenderExternalID: sender, Content: "x", ContentType: contentType, Attachments: attachments,
			SentAt: at, RawData: raw, CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	add("zu-a", "image", `[{"type":"image","url":"https://f1.zdn.vn/mine.jpg","description":"móp","image_id":"stored-image"}]`, now.Add(-10*time.Minute))
	add("zu-b", "image", `[{"type":"image","url":"https://f1.zdn.vn/other.jpg"}]`, now.Add(-5*time.Minute))
	add("zu-a", "image", `[{"type":"image","url":"https://f1.zdn.vn/old.jpg"}]`, now.Add(-5*time.Hour))
	add("zu-a", "text", `[]`, now.Add(-time.Minute))
	add("zu-a", "image", `[{"type":"image","url":"http://169.254.169.254/latest"}]`, now.Add(-3*time.Minute))
	// An unsigned webhook's image (log mode) is not evidence.
	raw = `{"webhook":{}}`
	add("zu-a", "image", `[{"type":"image","url":"https://f1.zdn.vn/unsigned.jpg"}]`, now.Add(-2*time.Minute))

	got := RecentImages(ctx, tenantID, channelID, "g-9", "zu-a", now.Add(-2*time.Hour))
	if len(got) != 1 || got[0].URL != "https://f1.zdn.vn/mine.jpg" || got[0].Description != "móp" || got[0].ImageID != "stored-image" {
		t.Fatalf("recent images = %+v", got)
	}
	all := ConversationImages(ctx, tenantID, convID, now.Add(-time.Hour), now)
	if len(all) != 2 {
		t.Fatalf("session images = %+v", all)
	}
}

// An alert failure leaves the report saved but unnotified.
func TestRecordAlertFailureMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	orig := sendAlert
	sendAlert = func(context.Context, models.Channel, engine.CaseAlert) bool { return false }
	t.Cleanup(func() { sendAlert = orig })
	stubModel(t, &fakeModel{})
	start := time.Now().Add(-time.Second)

	out, err := Record(ctx, Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "group", SubjectID: "g-x", ZaloUserID: "zu-a",
		Source: SourceBot, Title: "Giao thiếu hàng", TurnID: "turn-a"})
	if err != nil || out.Action != ActionCreated || out.StaffNotified {
		t.Fatalf("%+v %v", out, err)
	}
	if rec, notified := TurnCaseState(ctx, tenantID, "turn-a"); !rec || notified {
		t.Fatalf("TurnCaseState = %t %t, want recorded and not notified", rec, notified)
	}

	// A second report in the same turn that does reach staff does not hide
	// the first one's failed alert.
	sendAlert = func(context.Context, models.Channel, engine.CaseAlert) bool { return true }
	stubModel(t, &fakeModel{answers: []string{`{"decision":"new","case":0}`}})
	if out, err := Record(ctx, Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "group", SubjectID: "g-x", ZaloUserID: "zu-a",
		Source: SourceBot, Title: "Sai giá đơn DH9", TurnID: "turn-a"}); err != nil || !out.StaffNotified {
		t.Fatalf("%+v %v", out, err)
	}
	if rec, notified := TurnCaseState(ctx, tenantID, "turn-a"); !rec || notified {
		t.Fatalf("TurnCaseState = %t %t, one report still unnotified", rec, notified)
	}
	_ = start

	// The switch off on the channel: recorded, but staff are not alerted.
	db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Update("metadata", `{"complaint_cases":false}`)
	sendAlert = func(context.Context, models.Channel, engine.CaseAlert) bool {
		t.Fatal("alert with the switch off")
		return true
	}
	stubModel(t, &fakeModel{answers: []string{`{"decision":"new","case":0}`}})
	out, err = Record(ctx, Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "group", SubjectID: "g-x", ZaloUserID: "zu-a",
		Source: SourceBot, Title: "Sai giá"})
	if err != nil || out.StaffNotified {
		t.Fatalf("%+v %v", out, err)
	}
}

// Two reports of one shop from two chats at the same moment: the lock makes
// the second see the first, so the model can match them.
func TestRecordConcurrentSameCustomerMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	stubAlerts(t)
	first, err := Record(ctx, Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "group", SubjectID: "g-shop",
		ZaloUserID: "zu-owner", CustomerCode: "KH-SHOP", Source: SourceBot, Title: "Kính nứt"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	calls := 0
	orig := callModel
	callModel = func(context.Context, string, string, string, string) (string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return `{"decision":"same","case":1}`, nil
	}
	t.Cleanup(func() { callModel = orig })

	var wg sync.WaitGroup
	results := make([]Outcome, 2)
	errs := make([]error, 2)
	for i, subject := range []string{"g-shop", "zu-owner"} {
		wg.Add(1)
		go func(i int, subjectType, subject string) {
			defer wg.Done()
			r := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: subjectType, SubjectID: subject,
				ZaloUserID: "zu-owner", CustomerCode: "KH-SHOP", Source: SourceBot, Title: "Kính nứt", Images: []models.CaseImage{{URL: "https://f1.zdn.vn/" + subject + ".jpg"}}}
			results[i], errs[i] = Record(ctx, reportWithReceipt(r, first.Case))
		}(i, map[int]string{0: "group", 1: "user"}[i], subject)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	actions := results[0].Action + "," + results[1].Action
	if actions != ActionFollowup+","+ActionFollowup || calls != 2 {
		t.Fatalf("actions = %s (model calls %d)", actions, calls)
	}
	if results[0].Case.ID != first.Case.ID || results[1].Case.ID != first.Case.ID {
		t.Fatal("verified reports did not update the same case")
	}
	var c models.CustomerCase
	db.DB.Where("id = ?", results[0].Case.ID).First(&c)
	if len(ParseImages(c.Images)) != 2 {
		t.Fatalf("images = %s", c.Images)
	}
}

// Staff cancel a case while the model is deciding: the report opens a new
// case instead of reopening the cancelled one.
func TestRecordCaseCancelledDuringMatchMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	stubAlerts(t)
	stubModel(t, &fakeModel{})
	base := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-c", ZaloUserID: "zu-c", Source: SourceBot}
	r := base
	r.Title = "Kính nứt"
	first, err := Record(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	orig := callModel
	callModel = func(context.Context, string, string, string, string) (string, error) {
		db.DB.Model(&models.CustomerCase{}).Where("id = ?", first.Case.ID).Updates(map[string]interface{}{"status": StatusCancelled, "resolved_at": time.Now()})
		return `{"decision":"same","case":1}`, nil
	}
	t.Cleanup(func() { callModel = orig })
	r.Title = "Kính nứt, hỏi lại"
	out, err := Record(ctx, reportWithReceipt(r, first.Case))
	if err != nil || out.Action != ActionCreated || out.Case.ID == first.Case.ID {
		t.Fatalf("%+v %v", out, err)
	}
	var c models.CustomerCase
	db.DB.Where("id = ?", first.Case.ID).First(&c)
	if c.Status != StatusCancelled {
		t.Fatalf("cancelled case was changed: %s", c.Status)
	}
}

// A summary link counts as known to staff only when the case's current
// opening reached them.
func TestSummaryLinkNotifiedMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	delivered := false
	orig := sendAlert
	sendAlert = func(context.Context, models.Channel, engine.CaseAlert) bool { return delivered }
	t.Cleanup(func() { sendAlert = orig })
	model := &fakeModel{}
	stubModel(t, model)
	base := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-s", ZaloUserID: "zu-s"}

	// Opened by the bot, alert delivered.
	delivered = true
	r := base
	r.Source, r.Title, r.SessionID = SourceBot, "Kính nứt", "s-1"
	first, err := Record(ctx, r)
	if err != nil || !first.StaffNotified {
		t.Fatalf("%+v %v", first, err)
	}
	// Resolved, then reopened, but the reopen alert fails.
	db.DB.Model(&models.CustomerCase{}).Where("id = ?", first.Case.ID).Updates(map[string]interface{}{"status": StatusResolved, "resolved_at": time.Now()})
	delivered = false
	model.answers = []string{`{"decision":"same","case":1}`}
	r.Title, r.SessionID = "Vẫn nứt", "s-2"
	if out, err := Record(ctx, reportWithReceipt(r, first.Case)); err != nil || out.Action != ActionReopened || out.StaffNotified {
		t.Fatalf("%+v %v", out, err)
	}
	// The summary of another session links to it: the old alert does not
	// count for the reopened case.
	model.answers = []string{`{"decision":"same","case":1}`}
	s := base
	s.Source, s.Title, s.SessionID = SourceSummary, "Kính nứt", "s-3"
	s = reportWithReceipt(s, first.Case)
	if out, err := Record(ctx, s); err != nil || out.Action != ActionLinked || out.StaffNotified {
		t.Fatalf("summary link after an undelivered reopen: %+v %v", out, err)
	}
	// The summary of session s-1, whose bot report reached staff.
	model.answers = []string{`{"decision":"same","case":1}`}
	s.SessionID = "s-1"
	if out, err := Record(ctx, s); err != nil || out.Action != ActionLinked || !out.StaffNotified {
		t.Fatalf("summary of a notified session: %+v %v", out, err)
	}
}

// A retried message (same turn id) does not count as asking again, and a
// reopened case gets its own alert even inside the old follow-up cooldown.
func TestRecordRetryAndReopenCooldownMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	alerts := stubAlerts(t)
	model := &fakeModel{}
	stubModel(t, model)
	base := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-r", ZaloUserID: "zu-r", Source: SourceBot}
	r := base
	r.Title, r.TurnID = "Kính nứt", "turn-1"
	first, err := Record(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	r.Title, r.TurnID = "Kính nứt, xử lý chưa", "turn-2"
	r = reportWithReceipt(r, first.Case)
	model.answers = []string{`{"decision":"same","case":1}`}
	if out, err := Record(ctx, r); err != nil || out.Action != ActionFollowup || out.Case.FollowupCount != 1 {
		t.Fatalf("%+v %v", out, err)
	}
	// turn-2 retried
	model.answers = []string{`{"decision":"same","case":1}`}
	out, err := Record(ctx, r)
	if err != nil || out.Case.FollowupCount != 1 || !out.StaffNotified {
		t.Fatalf("retry counted again: %+v %v", out, err)
	}
	var n int64
	db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND turn_id = ?", first.Case.ID, "turn-2").Count(&n)
	if n != 1 {
		t.Fatalf("turn-2 events = %d", n)
	}
	// Retried again, and this time the model says "new": the retry flag
	// returns what the turn already recorded instead of a second case.
	model.answers = []string{`{"decision":"new","case":0}`}
	retry := r
	retry.Retry = true
	out, err = Record(ctx, retry)
	if err != nil || out.Case.ID != first.Case.ID || out.Action != ActionFollowup {
		t.Fatalf("retry opened another case: %+v %v", out, err)
	}
	var cases int64
	db.DB.Model(&models.CustomerCase{}).Where("tenant_id = ?", tenantID).Count(&cases)
	if cases != 1 {
		t.Fatalf("cases = %d", cases)
	}

	// Resolved, then reopened within the follow-up cooldown of the first
	// alert: the reopen alerts, and a later follow-up relies on that alert.
	db.DB.Model(&models.CustomerCase{}).Where("id = ?", first.Case.ID).Updates(map[string]interface{}{"status": StatusResolved, "resolved_at": time.Now()})
	before := len(*alerts)
	orig := sendAlert
	sendAlert = func(context.Context, models.Channel, engine.CaseAlert) bool { return false }
	model.answers = []string{`{"decision":"same","case":1}`}
	r.Title, r.TurnID = "Vẫn nứt", "turn-3"
	if out, err := Record(ctx, reportWithReceipt(r, first.Case)); err != nil || out.Action != ActionReopened || out.StaffNotified {
		t.Fatalf("reopen: %+v %v", out, err)
	}
	sendAlert = orig
	model.answers = []string{`{"decision":"same","case":1}`}
	r.Title, r.TurnID = "Sao rồi em", "turn-4"
	out, err = Record(ctx, reportWithReceipt(r, first.Case))
	if err != nil || out.Action != ActionFollowup || len(*alerts) != before+1 {
		t.Fatalf("follow-up after an undelivered reopen must alert: %+v %v alerts %d→%d", out, err, before, len(*alerts))
	}
}

// A retried turn replays its saved case only while that case is still the
// chat's: not after the group was linked to another mã KH, and never into
// another group that reuses the turn id.
func TestRecordRetryReplaysOnlyInScopeMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	stubAlerts(t)
	stubModel(t, &fakeModel{})
	groupA := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, ZaloGroupID: "g-scope", Name: "Nhóm A (CRM)", CustomerCode: "KH-A"}
	groupB := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, ZaloGroupID: "g-other", Name: "Nhóm khác", CustomerCode: "KH-A"}
	for _, g := range []*models.CRMGroup{&groupA, &groupB} {
		if err := db.DB.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}
	var ch models.Channel
	if err := db.DB.Take(&ch, "id = ?", channelID).Error; err != nil {
		t.Fatal(err)
	}
	// The sender's access as the shared policy gives it now.
	access := func(zaloGroupID string) engine.ZaloGroupAccess {
		t.Helper()
		a, err := engine.ResolveZaloGroupAccess(ctx, ch, zaloGroupID, "zu-member")
		if err != nil || !a.Allowed || a.Staff {
			t.Fatalf("member access in %s: %+v %v", zaloGroupID, a, err)
		}
		return a
	}
	// The surface's own check that its bot still serves the group.
	servingOn := true
	var servingErr error
	serving := func(context.Context) (bool, error) { return servingOn, servingErr }
	r := Report{TenantID: tenantID, ChannelID: channelID, ZaloUserID: "zu-member", Source: SourceBot,
		TurnID: "turn-retry-scope", Title: "Đơn của nhóm giao thiếu"}
	if err := r.FileUnderGroup(ctx, access("g-scope"), "g-scope", nil); err == nil {
		t.Fatal("a group report was filed without its surface's serving check")
	}
	if err := r.FileUnderGroup(ctx, access("g-scope"), "g-scope", serving); err != nil || r.CustomerName != groupA.Name || r.ChatGroup != groupA.Name || r.CustomerCode != "KH-A" {
		t.Fatalf("group report not named as in CRM: %+v %v", r, err)
	}
	if err := r.FileUnderGroup(ctx, access("g-other"), "g-scope", serving); err == nil {
		t.Fatal("a CRM group filed a report for another Zalo group")
	}
	first, err := Record(ctx, r)
	if err != nil || first.Action != ActionCreated || first.Case.CustomerCode != "KH-A" {
		t.Fatalf("first report: %+v %v", first, err)
	}
	retry := r
	retry.Retry = true
	if out, err := Record(ctx, retry); err != nil || out.Case.ID != first.Case.ID {
		t.Fatalf("an in-scope retry must replay the saved case: %+v %v", out, err)
	}
	// A database error while checking the replay is an error to retry, not
	// a scope change that would quietly drop the turn.
	var failScopeCount atomic.Bool
	const failScope = "test:fail-replay-scope-count"
	if err := db.DB.Callback().Query().Before("gorm:query").Register(failScope, func(tx *gorm.DB) {
		if _, count := tx.Statement.Dest.(*int64); count && failScopeCount.Load() && tx.Statement.Table == "customer_cases" {
			tx.AddError(errors.New("injected scope read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(failScope) })
	failScopeCount.Store(true)
	if out, err := Record(ctx, retry); err == nil || errors.Is(err, ErrGroupScopeChanged) || errors.Is(err, errReplayOutOfScope) || out.Case.ID != "" {
		t.Fatalf("a failed scope read was reported as a scope change: %+v %v", out, err)
	}
	failScopeCount.Store(false)
	// Nor is a failed read of what the turn already saved, or of whether
	// the bot still serves the group: the retry writes nothing new.
	var failPrior atomic.Bool
	const failPriorRead = "test:fail-prior-turn-read"
	if err := db.DB.Callback().Query().Before("gorm:query").Register(failPriorRead, func(tx *gorm.DB) {
		if _, event := tx.Statement.Dest.(*models.CustomerCaseEvent); event && failPrior.Load() {
			tx.AddError(errors.New("injected prior turn read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(failPriorRead) })
	failPrior.Store(true)
	if out, err := Record(ctx, retry); err == nil || errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a failed read of the saved report did not stop the retry: %+v %v", out, err)
	}
	failPrior.Store(false)
	servingErr = errors.New("injected serving check failure")
	if out, err := Record(ctx, retry); err == nil || errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a failed serving check was reported as a scope change: %+v %v", out, err)
	}
	servingErr = nil
	// The group changes customer: the stale retry is refused, and so is a
	// retry filed under the new customer (the saved case is the old one's).
	if err := db.DB.Model(&groupA).Update("customer_code", "KH-B").Error; err != nil {
		t.Fatal(err)
	}
	if out, err := Record(ctx, retry); !errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a retry filed before the group changed customer replayed: %+v %v", out, err)
	}
	relinked := retry
	if err := relinked.FileUnderGroup(ctx, access("g-scope"), "g-scope", serving); err != nil || relinked.CustomerCode != "KH-B" {
		t.Fatal(err)
	}
	if out, err := Record(ctx, relinked); !errors.Is(err, errReplayOutOfScope) || !errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a retry after the group changed customer replayed the old case: %+v %v", out, err)
	}
	other := retry
	if err := other.FileUnderGroup(ctx, access("g-other"), "g-other", serving); err != nil {
		t.Fatal(err)
	}
	if out, err := Record(ctx, other); !errors.Is(err, errReplayOutOfScope) || !errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("another group replayed this group's case: %+v %v", out, err)
	}
	// A new report filed under the group, whose customer changes before the
	// write (the models take seconds), writes nothing.
	fresh := Report{TenantID: tenantID, ChannelID: channelID, ZaloUserID: "zu-member", Source: SourceBot,
		TurnID: "turn-scope-change", Title: "Mũ giao bị nứt"}
	if err := fresh.FileUnderGroup(ctx, access("g-scope"), "g-scope", serving); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&groupA).Update("customer_code", "KH-C").Error; err != nil {
		t.Fatal(err)
	}
	if out, err := Record(ctx, fresh); !errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a report was saved after the group changed customer: %+v %v", out, err)
	}
	// Nor once the surface stops serving the group (bot paused, approval
	// revoked) or the channel's cases are switched off, whether the report
	// is new or a retry of a saved one.
	paused := Report{TenantID: tenantID, ChannelID: channelID, ZaloUserID: "zu-member", Source: SourceBot,
		TurnID: "turn-surface-off", Title: "Thiếu phụ kiện"}
	if err := paused.FileUnderGroup(ctx, access("g-scope"), "g-scope", serving); err != nil {
		t.Fatal(err)
	}
	servingOn = false
	if out, err := Record(ctx, paused); !errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a report was saved after the surface stopped serving the group: %+v %v", out, err)
	}
	servingOn = true
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Update("metadata", `{"complaint_cases":false}`).Error; err != nil {
		t.Fatal(err)
	}
	if out, err := Record(ctx, paused); !errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a report was saved after the channel's cases were switched off: %+v %v", out, err)
	}
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Update("metadata", `{"complaint_cases":true}`).Error; err != nil {
		t.Fatal(err)
	}
	saved, err := Record(ctx, paused)
	if err != nil || saved.Action != ActionCreated {
		t.Fatalf("report once the group is served again: %+v %v", saved, err)
	}
	pausedRetry := paused
	pausedRetry.Retry = true
	servingOn = false
	if out, err := Record(ctx, pausedRetry); !errors.Is(err, ErrGroupScopeChanged) || out.Case.ID != "" {
		t.Fatalf("a retry replayed after the surface stopped serving the group: %+v %v", out, err)
	}
	var cases int64
	db.DB.Model(&models.CustomerCase{}).Where("tenant_id = ?", tenantID).Count(&cases)
	if cases != 2 {
		t.Fatalf("cases = %d, want 2", cases)
	}
}

// A personal Zalo account owner who is still a tenant member is staff in
// the account's groups through the channel's metadata. Record rechecks the
// filed access against the whole channel, so the owner's report is saved.
func TestGroupReportKeepsAccountOwnerStaffMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, _ := setupTenant(t)
	stubAlerts(t)
	stubModel(t, &fakeModel{})
	now := time.Now()
	owner := pkg.NewUUID()
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenantID, ChannelType: "personal_zalo_import", ExternalID: "acct-" + owner[:8],
		Name: "Zalo cá nhân", IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now,
		Metadata: `{"complaint_cases":true,"account_owners":[{"account_external_id":"zu-owner","user_id":"` + owner + `"}]}`}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channel.ID, ZaloGroupID: "g-owner", Name: "Shop chủ TK", CustomerCode: "KH-O"}
	for _, row := range []any{
		&channel,
		&models.User{ID: owner, Email: owner + "@test.invalid", PasswordHash: "x", Name: "Chủ tài khoản", CreatedAt: now, UpdatedAt: now},
		&models.UserTenant{UserID: owner, TenantID: tenantID, Role: "member"},
		&group,
		// Synced as a member of this group chat, so staff may use the bot here.
		&models.CRMGroupZaloMember{GroupID: group.ID, SenderID: "zu-owner", ZaloGroupID: group.ZaloGroupID, AccountExternalID: channel.ExternalID, ChannelID: channel.ID},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	access, err := engine.ResolveZaloGroupAccess(ctx, channel, group.ZaloGroupID, "zu-owner")
	if err != nil || !access.Allowed || !access.Staff {
		t.Fatalf("owner access: %+v %v", access, err)
	}
	r := Report{TenantID: tenantID, ChannelID: channel.ID, ZaloUserID: "zu-owner", Source: SourceBot,
		TurnID: "turn-owner", Title: "Khách báo hàng vỡ"}
	if err := r.FileUnderGroup(ctx, access, group.ZaloGroupID, func(context.Context) (bool, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
	if out, err := Record(ctx, r); err != nil || out.Action != ActionCreated || out.Case.CustomerCode != "KH-O" {
		t.Fatalf("owner's group report: %+v %v", out, err)
	}
}

// The bot sees open cases and cases resolved in the last 14 days (so it can
// tell a customer who asks that the problem was handled), never cancelled or
// long-resolved ones.
func TestBotContextListsRecentlyResolvedMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	now := time.Now()
	recent, old := now.Add(-2*24*time.Hour), now.Add(-20*24*time.Hour)
	mk := func(title, status string, resolvedAt *time.Time, update string) {
		c := models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-bot",
			Type: "product_defect", Severity: "medium", Title: title, Status: status, ResolvedAt: resolvedAt, CustomerUpdate: update,
			Images: "[]", Source: SourceBot, CreatedAt: now, UpdatedAt: now}
		if err := db.DB.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk("Kính FF800 nứt", StatusOpen, nil, "")
	mk("Giao thiếu 2 hộp", StatusResolved, &recent, "Đã giao bù 2 hộp sáng nay")
	mk("Sai giá cũ", StatusResolved, &old, "")
	mk("Báo nhầm", StatusCancelled, &recent, "")

	out := BotContext(ctx, tenantID, channelID, "user", "zu-bot", "", func(cases string) string { return cases })
	for _, want := range []string{"Kính FF800 nứt", "Giao thiếu 2 hộp", "Đã xử lý xong lúc", "Đã giao bù 2 hộp sáng nay"} {
		if !strings.Contains(out, want) {
			t.Errorf("bot context missing %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"Sai giá cũ", "Báo nhầm"} {
		if strings.Contains(out, bad) {
			t.Errorf("bot context should not list %q:\n%s", bad, out)
		}
	}
}

// With streams set on the channel, the model files even a first report
// under a stream and the alert goes to that stream's group. The resolved
// window follows complaint_resolved_days.
func TestRecordStreamsAndResolvedDaysMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Update("metadata",
		`{"complaint_cases":true,"complaint_resolved_days":3,"complaint_streams":[{"key":"bao_hanh","name":"Bảo hành","description":"Hàng lỗi","alert_group_id":"grp-bh"},{"key":"marketing","name":"Marketing"}]}`).Error; err != nil {
		t.Fatal(err)
	}
	alerts := stubAlerts(t)
	model := &fakeModel{}
	stubModel(t, model)

	// A case resolved 5 days ago is outside the 3-day window.
	old := time.Now().Add(-5 * 24 * time.Hour)
	oldCase := models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-s",
		Type: "delivery", Severity: "medium", Title: "Giao chậm tuần trước", Status: StatusResolved, ResolvedAt: &old,
		Images: "[]", Source: SourceBot, CreatedAt: old, UpdatedAt: old}
	if err := db.DB.Create(&oldCase).Error; err != nil {
		t.Fatal(err)
	}
	if out := BotContext(ctx, tenantID, channelID, "user", "zu-s", "", func(c string) string { return c }); strings.Contains(out, "Giao chậm") {
		t.Fatalf("case resolved 5 days ago shown with a 3-day window:\n%s", out)
	}

	model.answers = []string{`{"decision":"new","case":0,"stream":"bao_hanh","reason":"hàng lỗi"}`}
	r := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-s", ZaloUserID: "zu-s",
		CustomerName: "Chị Lan", Source: SourceBot, Type: "product_defect", Title: "Kính nứt", TurnID: "t-s1"}
	out, err := Record(ctx, r)
	if err != nil || out.Action != ActionCreated || out.Case.Stream != "bao_hanh" {
		t.Fatalf("first report: %+v %v", out, err)
	}
	if len(model.inputs) != 1 || !strings.Contains(model.inputs[0], "<van_de_cu>\n(không có)") || strings.Contains(model.inputs[0], "Giao chậm") {
		t.Fatalf("decision input:\n%v", model.inputs)
	}
	if len(*alerts) != 1 || (*alerts)[0].GroupID != "grp-bh" || (*alerts)[0].StreamName != "Bảo hành" {
		t.Fatalf("alerts = %+v", *alerts)
	}

	// Model failure on a first report: still a case, no stream, handover group.
	model.err = errors.New("timeout")
	r2 := r
	r2.Title, r2.TurnID = "Sai giá", "t-s2"
	out, err = Record(ctx, r2)
	if err != nil || out.Action != ActionCreated || out.Case.Stream != "" {
		t.Fatalf("model error: %+v %v", out, err)
	}
	if last := (*alerts)[len(*alerts)-1]; last.GroupID != "" || last.StreamName != "" {
		t.Fatalf("alert without stream = %+v", last)
	}
}
