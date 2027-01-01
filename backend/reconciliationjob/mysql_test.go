package reconciliationjob

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/reconciliation"
	"gorm.io/gorm"
)

// Needs MySQL 8 or MariaDB, e.g.
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./reconciliationjob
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

type fakeWorld struct {
	mu        sync.Mutex
	files     map[string]bool // codes with a file
	blocked   map[string]string
	outcome   map[string]string // code -> outcome of the personal send
	sent      []ZaloDelivery
	emails    []string
	asked     []string
	aiFails   bool
	notified  []string
	rechecked int
}

func (w *fakeWorld) runner(now time.Time) *Runner {
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	rn := &Runner{Cfg: &config.Config{}, Now: func() time.Time { return now }}
	rn.Ask = func(_ context.Context, _, task, system, input string) (string, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.asked = append(w.asked, task+"|"+system+"|"+input)
		if w.aiFails {
			return `{"oops":true}`, nil
		}
		return "Dạ em chào anh Hùng, BBI gửi anh **bảng đối soát tháng 11/2026** ở tin ngay sau ạ.", nil
	}
	rn.Personal = func(ctx context.Context, d ZaloDelivery) SendResult {
		if err := d.Recheck(ctx); err != nil {
			return SendResult{Outcome: OutcomeFailed, Reason: err.Error()}
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		w.rechecked++
		w.sent = append(w.sent, d)
		if o := w.outcome[d.Destination.CustomerCode]; o != "" {
			return SendResult{Outcome: o, Reason: "Zalo không xác nhận."}
		}
		return SendResult{Outcome: OutcomeSent}
	}
	rn.senderMode = func(context.Context, *gorm.DB, models.Channel) (string, error) {
		return reconciliation.ModeChatbot, nil
	}
	rn.authorize = func(_ context.Context, database *gorm.DB, tenantID, channelID string, r reconciliation.ScheduledRecipient) (reconciliation.ScheduledDestination, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if reason := w.blocked[r.CustomerCode]; reason != "" {
			return reconciliation.ScheduledDestination{}, &reconciliation.ScheduledError{Code: "not_managed", Text: reason}
		}
		var channel models.Channel
		if err := database.Where("id = ? AND tenant_id = ?", channelID, tenantID).Take(&channel).Error; err != nil {
			return reconciliation.ScheduledDestination{}, err
		}
		thread := "1000" + r.CustomerCode[2:]
		return reconciliation.ScheduledDestination{Channel: channel, Mode: reconciliation.ModeChatbot, ThreadID: thread,
			IsGroup: r.Via == reconciliation.ViaGroup, CustomerCode: r.CustomerCode}, nil
	}
	rn.codeManaged = func(_ context.Context, _ *gorm.DB, _, code string) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		if reason := w.blocked[code]; reason != "" {
			return &reconciliation.ScheduledError{Code: "not_managed", Text: reason}
		}
		return nil
	}
	rn.sourceReady = func(string) bool { return true }
	rn.lookup = func(_ context.Context, code string, y, m int) (reconciliation.DocumentInfo, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.files[code] {
			return reconciliation.DocumentInfo{}, errors.New("no reconciliation file matches")
		}
		return reconciliation.DocumentInfo{Filename: "DoiSoat_Thang11_" + code + "_XuatNgay_30112026_1000.pdf"}, nil
	}
	rn.fetch = func(ctx context.Context, code string, y, m int) (reconciliation.Document, error) {
		info, err := rn.lookup(ctx, code, y, m)
		if err != nil {
			return reconciliation.Document{}, err
		}
		if y != 2026 || m != 11 {
			return reconciliation.Document{}, errors.New("wrong month")
		}
		return reconciliation.Document{Filename: info.Filename, Period: "11/2026", CustomerCode: code, PDF: []byte("%PDF-1.4 test")}, nil
	}
	rn.summary = func(context.Context, string, int, int) (string, error) {
		return "- Dư nợ cuối kỳ: 12.500.000 đ", nil
	}
	rn.sendEmail = func(_ context.Context, _, _ string, to []string, subject, html string, a notifications.EmailAttachment) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.emails = append(w.emails, strings.Join(to, ",")+"|"+subject+"|"+a.Filename)
		return nil
	}
	rn.emailFrom = func(context.Context, string, string) (string, error) { return "ketoan@bbi.vn", nil }
	rn.location = func(string) *time.Location { return loc }
	rn.notify = func(_ context.Context, _ models.Job, _ string, text string) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.notified = append(w.notified, text)
	}
	return rn
}

func seedJob(t *testing.T, cfg Config) models.Job {
	t.Helper()
	now := time.Now()
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	must := func(v interface{}) {
		if err := db.DB.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	must(&models.Tenant{ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	must(&models.Channel{ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Zalo BBI", ExternalID: "123456",
		CredentialsEncrypted: []byte("x"), Metadata: "{}", IsActive: true, CreatedAt: now, UpdatedAt: now})
	cfg.Sender = Sender{Kind: SenderPersonalZalo, ChannelID: channelID}
	normalized, err := cfg.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	job := models.Job{ID: pkg.NewUUID(), TenantID: tenantID, Name: "Đối soát tháng", JobType: JobType, InputChannelIDs: `["` + channelID + `"]`,
		RulesConfig: normalized.JSON(), Outputs: "[]", ScheduleType: "cron", ScheduleCron: normalized.Schedule.Cron(), IsActive: true,
		CreatedAt: now, UpdatedAt: now}
	must(&job)
	return job
}

func rowsByCode(t *testing.T, jobID, occurrence string) map[string]models.ReconciliationSend {
	t.Helper()
	var rows []models.ReconciliationSend
	if err := db.DB.Where("job_id = ? AND occurrence = ?", jobID, occurrence).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := map[string]models.ReconciliationSend{}
	for _, r := range rows {
		out[r.CustomerCode] = r
	}
	return out
}

func TestRunnerSendsOncePerRoundMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	id := func(n string) string { return "aaaaaaaa-0000-0000-0000-00000000000" + n }
	job := seedJob(t, Config{
		Recipients: []Recipient{
			{Code: "KH01", Name: "Anh Hùng", Via: "direct", CustomerID: id("1")},
			{Code: "KH02", Via: "group", GroupID: id("2")},
			{Code: "KH03", Via: "direct", CustomerID: id("3")},
			{Code: "KH04", Via: "group", GroupID: id("4")},
		},
		Schedule: Schedule{Repeat: "monthly", MonthDay: 1, Time: "09:00"},
		Period:   Period{MonthsBack: 1},
		Message:  Message{Mode: MessageAI, IncludeSummary: true, ExtraInstructions: "Nhắc thanh toán trước ngày 10."},
	})
	w := &fakeWorld{
		files:   map[string]bool{"KH01": true, "KH02": true, "KH04": true},
		blocked: map[string]string{"KH02": "Nhóm CRM chưa bật nhãn \"Cần quản lý\"."},
		outcome: map[string]string{"KH04": OutcomeUnconfirmed},
	}
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	due := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)

	// A day the schedule skips creates no run.
	if run, err := w.runner(due.AddDate(0, 0, 1)).Run(ctx, job, RunOptions{Mode: ModeScheduled}); run != nil || err != nil {
		t.Fatalf("off-schedule run: %v %v", run, err)
	}

	rn := w.runner(due)
	run, err := rn.Run(ctx, job, RunOptions{Mode: ModeScheduled})
	if err != nil || run == nil || run.Status != "partial" {
		t.Fatalf("first run: %+v %v", run, err)
	}
	rows := rowsByCode(t, job.ID, "2026-12-01")
	if rows["KH01"].Status != StatusSent || rows["KH01"].SentAt == nil || rows["KH01"].MessageSource != MessageAI || rows["KH01"].Period != "2026-11" {
		t.Fatalf("KH01: %+v", rows["KH01"])
	}
	if rows["KH02"].Status != StatusSkipped || rows["KH02"].ReasonCode != "not_managed" {
		t.Fatalf("KH02: %+v", rows["KH02"])
	}
	if rows["KH03"].Status != StatusSkipped || rows["KH03"].ReasonCode != "no_file" || !strings.Contains(rows["KH03"].Reason, "11/2026") {
		t.Fatalf("KH03: %+v", rows["KH03"])
	}
	if rows["KH04"].Status != StatusUnconfirmed {
		t.Fatalf("KH04: %+v", rows["KH04"])
	}
	if len(w.sent) != 2 || len(w.sent[0].DeliveryID) != 64 || !strings.Contains(w.sent[0].Message, "Dư nợ cuối kỳ") ||
		!strings.Contains(w.sent[0].Message, "gửi anh bảng đối soát tháng 11/2026 ở tin") {
		t.Fatalf("sends: %+v", w.sent)
	}
	if len(w.asked) != 2 || !strings.Contains(w.asked[0], "Nhắc thanh toán trước ngày 10.") || !strings.HasPrefix(w.asked[0], engine.PromptReconSendZaloAI) {
		t.Fatalf("AI input: %v", w.asked)
	}
	if len(w.notified) != 1 || !strings.Contains(w.notified[0], "đã gửi 1/4") {
		t.Fatalf("notify: %v", w.notified)
	}

	// The cron firing again (restart) sends nobody twice.
	if _, err := w.runner(due.Add(time.Minute)).Run(ctx, job, RunOptions{Mode: ModeScheduled}); err != nil {
		t.Fatal(err)
	}
	if len(w.sent) != 2 || len(w.notified) != 1 {
		t.Fatalf("second scheduled run sent again: %d sends, %d reports", len(w.sent), len(w.notified))
	}

	// The file arrives and the label is set: a retry sends KH02 and KH03,
	// never KH01 (sent) or KH04 (maybe sent). The file is still November's.
	w.files["KH03"] = true
	delete(w.blocked, "KH02")
	w.aiFails = true
	if _, err := w.runner(due.AddDate(0, 0, 3)).Run(ctx, job, RunOptions{Mode: ModeRetry, Occurrence: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	rows = rowsByCode(t, job.ID, "2026-12-01")
	for _, code := range []string{"KH01", "KH02", "KH03"} {
		if rows[code].Status != StatusSent {
			t.Fatalf("%s after retry: %+v", code, rows[code])
		}
	}
	if rows["KH04"].Status != StatusUnconfirmed || len(w.sent) != 4 {
		t.Fatalf("retry touched a maybe-sent row: %+v, %d sends", rows["KH04"], len(w.sent))
	}
	if rows["KH03"].MessageSource != MessageTemplate || !strings.Contains(rows["KH03"].Reason, "AI chưa soạn được") ||
		!strings.Contains(rows["KH03"].Message, "KH03") {
		t.Fatalf("AI fallback: %+v", rows["KH03"])
	}

	// A check sends nothing and keeps its own rows.
	w.blocked["KH01"] = "Khách chưa được duyệt trong CRM."
	check, err := w.runner(due.AddDate(0, 0, 5)).Run(ctx, job, RunOptions{Mode: ModeCheck})
	if err != nil || check.Status != "partial" {
		t.Fatalf("check: %+v %v", check, err)
	}
	checked := rowsByCode(t, job.ID, "check:"+check.ID)
	if checked["KH01"].Status != StatusProblem || checked["KH02"].Status != StatusReady || checked["KH02"].Filename == "" || len(w.sent) != 4 {
		t.Fatalf("check rows: %+v, %d sends", checked, len(w.sent))
	}

	// Two manual runs at once: the second is refused.
	unlock, err := rn.lock(ctx, job.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rn.Run(ctx, job, RunOptions{Mode: ModeNow}); !ErrBusy(err) {
		t.Fatalf("expected busy, got %v", err)
	}
	unlock()
}

func TestRunnerFailsWithoutUsableSenderMySQL(t *testing.T) {
	connectTestMySQL(t)
	job := seedJob(t, Config{
		Recipients: []Recipient{{Code: "KH01", Via: "direct", CustomerID: "aaaaaaaa-0000-0000-0000-000000000001"}},
		Schedule:   Schedule{Repeat: "weekly", Weekdays: []int{1}},
	})
	w := &fakeWorld{files: map[string]bool{"KH01": true}}
	rn := w.runner(time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC))
	rn.senderMode = func(context.Context, *gorm.DB, models.Channel) (string, error) {
		return "", &reconciliation.ScheduledError{Code: "internbot_mode", Text: "Kênh đang chạy Internbot. Chỉ kênh chạy Chatbot mới gửi được."}
	}
	run, err := rn.Run(context.Background(), job, RunOptions{Mode: ModeNow})
	if err == nil || run == nil || run.Status != "error" || !strings.Contains(run.ErrorMessage, "Internbot") || len(w.sent) != 0 {
		t.Fatalf("internbot sender must not send: %+v %v", run, err)
	}
}

// An Internbot sender gets the same file and message, framed as a draft for
// the supervisor group.
func TestRunnerInternbotSendsSupervisorDraftMySQL(t *testing.T) {
	connectTestMySQL(t)
	job := seedJob(t, Config{
		Recipients: []Recipient{{Code: "KH01", Via: "direct", CustomerID: "aaaaaaaa-0000-0000-0000-000000000001"}},
		Schedule:   Schedule{Repeat: "weekly", Weekdays: []int{1}},
		Period:     Period{MonthsBack: 1},
	})
	w := &fakeWorld{files: map[string]bool{"KH01": true}}
	rn := w.runner(time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC))
	rn.senderMode = func(context.Context, *gorm.DB, models.Channel) (string, error) {
		return reconciliation.ModeInternbot, nil
	}
	chatbotAuthorize := rn.authorize
	rn.authorize = func(ctx context.Context, database *gorm.DB, tenantID, channelID string, r reconciliation.ScheduledRecipient) (reconciliation.ScheduledDestination, error) {
		dest, err := chatbotAuthorize(ctx, database, tenantID, channelID, r)
		dest.Mode, dest.SupervisorDraft = reconciliation.ModeInternbot, true
		dest.CustomerThreadID, dest.CustomerIsGroup = dest.ThreadID, dest.IsGroup
		dest.ThreadID, dest.IsGroup = "800001", true
		return dest, err
	}
	run, err := rn.Run(context.Background(), job, RunOptions{Mode: ModeNow})
	if err != nil || run.Status != "success" || len(w.sent) != 1 {
		t.Fatalf("run: %+v %v, sends %d", run, err, len(w.sent))
	}
	sent := w.sent[0]
	if sent.Destination.ThreadID != "800001" || !strings.HasPrefix(sent.Message, "[Internbot] BẢN NHÁP ĐỐI SOÁT") ||
		!strings.Contains(sent.Message, "KH KH01") || !strings.Contains(sent.Message, "chat riêng của khách") ||
		!strings.Contains(sent.Message, "bảng đối soát tháng 11/2026") {
		t.Fatalf("draft: %+v", sent)
	}
}

func TestRunnerEmailMySQL(t *testing.T) {
	connectTestMySQL(t)
	job := seedJob(t, Config{
		Recipients: []Recipient{{Code: "KH01", Via: "direct", CustomerID: "aaaaaaaa-0000-0000-0000-000000000001"}},
		Schedule:   Schedule{Repeat: "monthly", MonthDay: 0, Time: "17:00"},
		Period:     Period{MonthsBack: 0},
	})
	// Switch the job to email.
	cfg, _ := ParseConfig(job.RulesConfig)
	cfg.Sender = Sender{Kind: SenderEmail, RouteID: "bbbbbbbb-0000-0000-0000-000000000001"}
	cfg.Recipients = []Recipient{{Code: "KH01", Name: "Cửa hàng Hùng", Email: "ke.toan@example.com"}, {Code: "KH02", Email: "kh02@example.com"}}
	cfg, err := cfg.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.Job{}).Where("id = ?", job.ID).Update("rules_config", cfg.JSON()).Error; err != nil {
		t.Fatal(err)
	}
	w := &fakeWorld{files: map[string]bool{"KH01": true, "KH02": true}, blocked: map[string]string{"KH02": "Mã KH chưa có nhãn \"Cần quản lý\"."}}
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	run, err := w.runner(time.Date(2026, 11, 30, 17, 0, 0, 0, loc)).Run(context.Background(), job, RunOptions{Mode: ModeScheduled})
	if err != nil || run == nil || run.Status != "partial" {
		t.Fatalf("email run: %+v %v", run, err)
	}
	rows := rowsByCode(t, job.ID, "2026-11-30")
	if rows["KH01"].Status != StatusSent || rows["KH01"].Destination != "Email: ke.toan@example.com" || rows["KH02"].Status != StatusSkipped {
		t.Fatalf("rows: %+v", rows)
	}
	if len(w.emails) != 1 || !strings.HasPrefix(w.emails[0], "ke.toan@example.com|[BBI] Đối soát công nợ tháng 11/2026 - KH01|DoiSoat_") {
		t.Fatalf("emails: %v", w.emails)
	}
	if !strings.Contains(rows["KH01"].Message, "Cửa hàng Hùng") {
		t.Fatalf("template not filled: %q", rows["KH01"].Message)
	}
}

// What staff taught the AI holds a customer's file: staff are told, a plain
// retry leaves the customer alone, and a person can still send it.
func TestRunnerHeldByMemoryMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	job := seedJob(t, Config{
		Recipients: []Recipient{
			{Code: "KH01", Name: "Anh Hùng", Via: "direct", CustomerID: "aaaaaaaa-0000-0000-0000-000000000001"},
			{Code: "KH02", Via: "group", GroupID: "aaaaaaaa-0000-0000-0000-000000000002"},
		},
		Schedule: Schedule{Repeat: "monthly", MonthDay: 1, Time: "09:00"}, Period: Period{MonthsBack: 1}, Message: Message{Mode: MessageTemplate},
	})
	w := &fakeWorld{files: map[string]bool{"KH01": true, "KH02": true}}
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	due := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)
	var asked []engine.ActionCheck
	var warned []engine.HeldAction
	runner := func(at time.Time) *Runner {
		rn := w.runner(at)
		rn.check = func(_ context.Context, a engine.ActionCheck) engine.ActionDecision {
			asked = append(asked, a)
			return engine.ActionDecision{Hold: a.CustomerCodes[0] == "KH02", Reason: "KH02 chỉ nhận đối soát sau ngày 5"}
		}
		rn.warnHeld = func(_ context.Context, held []engine.HeldAction) bool {
			warned = append(warned, held...)
			return true
		}
		return rn
	}
	if _, err := runner(due).Run(ctx, job, RunOptions{Mode: ModeScheduled}); err != nil {
		t.Fatal(err)
	}
	row := rowsByCode(t, job.ID, "2026-12-01")["KH02"]
	if row.Status != StatusSkipped || row.ReasonCode != engine.HeldReasonCode || !strings.Contains(row.Reason, "sau ngày 5") || len(w.sent) != 1 || len(warned) != 1 {
		t.Fatalf("held row = %+v, %d sends, %d warnings", row, len(w.sent), len(warned))
	}
	if len(asked) != 2 || asked[1].Kind != engine.ActionReconciliation || asked[1].CRMGroupID == "" || asked[1].ZaloGroupID == "" || asked[0].ZaloGroupID != "" {
		t.Fatalf("asked %+v", asked)
	}
	if _, err := runner(due.AddDate(0, 0, 1)).Run(ctx, job, RunOptions{Mode: ModeRetry, Occurrence: "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	if row = rowsByCode(t, job.ID, "2026-12-01")["KH02"]; row.ReasonCode != engine.HeldReasonCode || len(w.sent) != 1 || len(asked) != 2 {
		t.Fatalf("a plain retry touched the held customer: %+v, %d sends", row, len(w.sent))
	}
	if _, err := runner(due.AddDate(0, 0, 2)).Run(ctx, job, RunOptions{Mode: ModeRetry, Occurrence: "2026-12-01", Held: true}); err != nil {
		t.Fatal(err)
	}
	if row = rowsByCode(t, job.ID, "2026-12-01")["KH02"]; row.Status != StatusSent || row.ReasonCode != "" || len(w.sent) != 2 || len(asked) != 2 {
		t.Fatalf("a person's send = %+v, %d sends, asked %d", row, len(w.sent), len(asked))
	}
}
