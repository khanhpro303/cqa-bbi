package handlers

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestFormatInternbotSimulations(t *testing.T) {
	got := formatInternbotSimulations([]internbotSimulation{
		{Kind: "complaint", Action: customercases.ActionCreated, Type: "product_defect", Severity: "high", Title: "Kính nứt", Stream: "Bảo hành", CustomerCode: "KH01"},
		{Kind: "complaint", Action: customercases.ActionFollowup, Type: "delivery", Severity: "medium", Title: "Hỏi lại", CaseTitle: "Giao trễ", CaseStatus: customercases.StatusOpen},
		{Kind: "complaint", Action: customercases.ActionReopened, Type: "other", Severity: "low", Title: "Lại hỏng", CaseTitle: "Gọng gãy"},
		{Kind: "order"},
	})
	lines := strings.Split(got, "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	for i, want := range [][]string{
		{"Giả lập ghi khiếu nại (chưa lưu): vấn đề mới", customercases.TypeLabel("product_defect"), "mức cao", `"Kính nứt"`, "luồng Bảo hành", "mã KH KH01"},
		{`gộp vào vấn đề cũ "Giao trễ"`, "mức vừa", `"Hỏi lại"`},
		{`mở lại vấn đề đã xử lý "Gọng gãy"`, "mức thấp"},
	} {
		for _, part := range want {
			if !strings.Contains(lines[i], part) {
				t.Errorf("line %d %q lacks %q", i, lines[i], part)
			}
		}
	}
	if formatInternbotSimulations(nil) != "" {
		t.Error("no simulation must give an empty block")
	}
}

// The draft shows what would have been recorded: through {gia_lap} in the
// default frame, and at the end of a frame saved before it existed.
func TestPersonalZaloInternbotDraftShowsSimulation(t *testing.T) {
	req := personalZaloChatbotRequest{ThreadType: "user", ThreadID: "456", SenderID: "456", SenderName: "An", Text: "kính nứt",
		SentAt: time.Date(2026, 11, 28, 2, 5, 0, 0, time.UTC)}
	sim := "Giả lập ghi khiếu nại (chưa lưu): vấn đề mới"
	got := formatPersonalZaloInternbotDraft(req, "Dạ em ghi nhận ạ.", true, sim, "")
	want := "Internbot · Chat 1:1\nKhách: An · 09:05\nTin nhắn: kính nứt\nCần nhân viên xử lý\n" + sim + "\n\nPhản hồi đề xuất:\nDạ em ghi nhận ạ."
	if got != want {
		t.Fatalf("draft:\n%q\nwant\n%q", got, want)
	}
	if got := formatPersonalZaloInternbotDraft(req, "Dạ.", false, "", ""); strings.Contains(got, "gia_lap") || strings.Contains(got, "Giả lập") {
		t.Fatalf("draft without a simulation = %q", got)
	}
	old := "{khach}: {tin_nhan}\n> {phan_hoi}"
	if got := fillPersonalZaloInternbotDraft(old, req, "Dạ.", true, sim, ""); got != "An: kính nứt\n> Dạ.\n\n"+sim {
		t.Fatalf("old frame draft = %q", got)
	}
}

func testRedis(t *testing.T) {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	saved := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = saved; _ = client.Close() })
}

// complaint_record on a simulated turn answers the bot like the real tool,
// keeps what it would record for the draft, and records nothing.
func TestSimulateComplaintKeepsTheWouldBeRecord(t *testing.T) {
	testRedis(t)
	withoutTenantPrompts(t)
	var previewed []customercases.Report
	saved := previewComplaint
	previewComplaint = func(_ context.Context, r customercases.Report) (customercases.Outcome, error) {
		previewed = append(previewed, r)
		return customercases.Outcome{Action: customercases.ActionFollowup, Stream: "Bảo hành",
			Case: models.CustomerCase{ID: "case-1", Title: "Kính nứt (mã ticket 66656)", Status: customercases.StatusInProgress}}, nil
	}
	t.Cleanup(func() { previewComplaint = saved })

	turn := "turn-sim-" + time.Now().Format("150405.000000000")
	p := &engine.GroupPermissionContext{TenantID: "t", ChannelID: "c", AgentType: "public", PersonalZalo: true, Simulate: true,
		Complaints: true, ComplaintTurnID: turn}
	report := customercases.Report{TenantID: "t", ChannelID: "c", SubjectType: "user", SubjectID: "zu", Type: "product_defect",
		Severity: "high", Detail: "Kính nứt khi nhận", CustomerCode: "KH01"}
	body, isErr := simulateComplaint(t.Context(), p, report)
	if isErr || body["status"] != "success" || body["action"] != customercases.ActionFollowup || body["staff_notified"] != true || body["case"] == nil {
		t.Fatalf("body = %+v, error %v", body, isErr)
	}
	if len(previewed) != 1 {
		t.Fatalf("previews = %d", len(previewed))
	}

	// In a group the bot gets the group's case, as the real tool gives.
	group := *p
	group.ZaloGroupID = "g1"
	body, _ = simulateComplaint(t.Context(), &group, report)
	if body["action"] != customercases.ActionFollowup || body["case"] == nil {
		t.Fatalf("group body = %+v", body)
	}

	sims, err := takeInternbotSimulations(t.Context(), turn)
	if err != nil || len(sims) != 2 || sims[0].CaseTitle != "Kính nứt" || sims[0].Title != "Kính nứt khi nhận" || sims[0].Stream != "Bảo hành" || sims[0].CustomerCode != "KH01" {
		t.Fatalf("simulations = %+v", sims)
	}
	if again, err := takeInternbotSimulations(t.Context(), turn); err != nil || len(again) != 0 {
		t.Fatalf("simulations kept after take: %+v", again)
	}
}

// The real complaint_record handler, on an Internbot draft's token: the same
// report and decision, nothing recorded, the would-be record kept for the
// draft. The Internbot switch decides, not the chatbot's auto-reply.
func TestComplaintToolSimulatesForInternbotMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	testRedis(t)
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })
	orig := recordComplaint
	records := 0
	recordComplaint = func(context.Context, customercases.Report) (customercases.Outcome, error) {
		records++
		return customercases.Outcome{}, nil
	}
	t.Cleanup(func() { recordComplaint = orig })

	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "true", CreatedAt: now, UpdatedAt: now})
	internbotOn := `{"complaint_cases":true,"chatbot_mode":"internbot","internbot_enabled":true}`
	if err := db.DB.Create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "100", Name: "Zalo", IsActive: true,
		CredentialsEncrypted: []byte("x"), Metadata: internbotOn, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	turn := "turn-" + tenant
	p := engine.GroupPermissionContext{TenantID: tenant, ChannelID: channel, AgentType: "public", ZaloUserID: "zu-1",
		PersonalZalo: true, Complaints: true, ComplaintTurnID: turn, Simulate: true}
	call := func(p engine.GroupPermissionContext) string {
		token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(handleComplaintTool(context.Background(), tenant, "public", token, map[string]json.RawMessage{
			"type": json.RawMessage(`"product_defect"`), "title": json.RawMessage(`"Kính nứt"`), "detail": json.RawMessage(`"Kính nứt khi nhận"`)}))
		return string(b)
	}

	out := call(p)
	if !strings.Contains(out, `\"status\":\"success\"`) || strings.Contains(out, "chưa bật") || records != 0 {
		t.Fatalf("simulated call: records=%d %s", records, out)
	}
	var cases int64
	db.DB.Model(&models.CustomerCase{}).Where("tenant_id = ?", tenant).Count(&cases)
	if cases != 0 {
		t.Fatalf("simulation recorded %d cases", cases)
	}
	sims, err := takeInternbotSimulations(context.Background(), turn)
	if err != nil || len(sims) != 1 || sims[0].Action != customercases.ActionCreated || sims[0].Title != "Kính nứt" {
		t.Fatalf("simulations = %+v", sims)
	}

	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, ZaloGroupID: "123",
		Name: "CRM dealer", CustomerCode: "KH01"}
	if err := db.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	groupToken := p
	groupToken.ZaloGroupID = group.ZaloGroupID
	groupToken.ComplaintCRMGroupID, groupToken.ComplaintCustomerCode = group.ID, group.CustomerCode
	priorPreview := previewComplaint
	var scoped customercases.Report
	previewComplaint = func(_ context.Context, report customercases.Report) (customercases.Outcome, error) {
		scoped = report
		return customercases.Outcome{Action: customercases.ActionCreated}, nil
	}
	t.Cleanup(func() { previewComplaint = priorPreview })
	// A token that carries a mã KH the group does not hold is refused.
	foreign := groupToken
	foreign.CustomerCode = "SENDER"
	if out := call(foreign); !strings.Contains(out, "không còn quyền") {
		t.Fatalf("a code outside the group was accepted: %s", out)
	}
	if out := call(groupToken); !strings.Contains(out, `\"status\":\"success\"`) {
		t.Fatalf("linked group preview: %s", out)
	}
	if scoped.CustomerCode != "KH01" || !scoped.MatchCustomerOnly || scoped.SubjectID != group.ZaloGroupID {
		t.Fatalf("preview used the wrong customer or scope: %+v", scoped)
	}
	if _, err := takeInternbotSimulations(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	var sourceChannel models.Channel
	if err := db.DB.Take(&sourceChannel, "id = ?", channel).Error; err != nil {
		t.Fatal(err)
	}
	request := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel, ThreadType: personalZaloThreadGroup, ThreadID: group.ZaloGroupID, SenderID: p.ZaloUserID}
	arrival, err := engine.ResolveZaloGroupAccess(t.Context(), sourceChannel, group.ZaloGroupID, p.ZaloUserID)
	if err != nil || !arrival.Allowed {
		t.Fatalf("arrival access: %+v %v", arrival, err)
	}
	// A plain draft (no ERP grant, no complaint) signs the group access its
	// turn arrived under; one without it is never delivered to the group.
	plain := personalZaloInternbotClaims{IdentityID: "crm-group:" + group.ID, Part: "text", GroupAccess: personalZaloGroupAccessHash(arrival)}
	if allowed, err := authorizePersonalZaloInternbotContent(t.Context(), sourceChannel, request, plain, nil); err != nil || !allowed {
		t.Fatalf("plain group draft: allowed=%v err=%v", allowed, err)
	}
	unsigned := plain
	unsigned.GroupAccess = ""
	if allowed, err := authorizePersonalZaloInternbotContent(t.Context(), sourceChannel, request, unsigned, nil); err != nil || allowed {
		t.Fatalf("group draft without its arrival access: allowed=%v err=%v", allowed, err)
	}
	if err := db.DB.Model(&group).Update("customer_code", "KH02").Error; err != nil {
		t.Fatal(err)
	}
	// The group's codes changed on the same CRM record: the plain draft made
	// under the old codes is no longer delivered.
	if allowed, err := authorizePersonalZaloInternbotContent(t.Context(), sourceChannel, request, plain, nil); err != nil || allowed {
		t.Fatalf("plain draft after the group's codes changed: allowed=%v err=%v", allowed, err)
	}
	// The group's live mã KH changed: the signed code no longer matches.
	if out := call(groupToken); !strings.Contains(out, "không còn quyền") {
		t.Fatalf("stale linked group preview: %s", out)
	}
	current, err := engine.ResolveZaloGroupAccess(t.Context(), sourceChannel, group.ZaloGroupID, p.ZaloUserID)
	if err != nil || !current.Allowed {
		t.Fatalf("current access: %+v %v", current, err)
	}
	claims := personalZaloInternbotClaims{
		IdentityID: "crm-group:" + group.ID, Part: "text", ComplaintCustomer: personalZaloIdentityDigest("KH01"),
		GroupAccess: personalZaloGroupAccessHash(current),
	}
	if allowed, err := authorizePersonalZaloInternbotContent(t.Context(), sourceChannel, request, claims, nil); err != nil || allowed {
		t.Fatalf("stale linked group delivery: allowed=%v err=%v", allowed, err)
	}
	claims.ComplaintCustomer = personalZaloIdentityDigest("KH02")
	if allowed, err := authorizePersonalZaloInternbotContent(t.Context(), sourceChannel, request, claims, nil); err != nil || !allowed {
		t.Fatalf("current linked group delivery: allowed=%v err=%v", allowed, err)
	}

	// Without Simulate, the chatbot's own switch (auto-reply off) refuses.
	real := p
	real.Simulate = false
	if out := call(real); !strings.Contains(out, "chưa bật") || records != 0 {
		t.Fatalf("real call on an Internbot channel: records=%d %s", records, out)
	}
	// Internbot switched off: the simulation is refused too.
	db.DB.Model(&models.Channel{}).Where("id = ?", channel).Update("metadata", `{"complaint_cases":true,"chatbot_mode":"internbot","internbot_enabled":false}`)
	if out := call(p); !strings.Contains(out, "chưa bật") {
		t.Fatalf("Internbot off: %s", out)
	}
	if sims, err := takeInternbotSimulations(context.Background(), turn); err != nil || len(sims) != 0 {
		t.Fatalf("refused simulation kept: %+v", sims)
	}
}
