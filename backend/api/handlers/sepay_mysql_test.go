package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/sepay"
	"gorm.io/gorm"
)

const sepayTestKey = "0123456789abcdef0123456789abcdef"

type sepaySentMessage struct {
	Output notifications.OutputConfig
	Body   string
}

type sepayFakeSender struct {
	mu   sync.Mutex
	sent []sepaySentMessage
	fail error
	// thread makes the sender report Zalo messages of this group.
	thread string
}

// messageID is the Zalo id of the n-th message sent (from 1).
func (f *sepayFakeSender) messageID(n int) string { return fmt.Sprintf("%s%04d", f.thread, n) }

func (f *sepayFakeSender) send(_ context.Context, _ string, output notifications.OutputConfig, msg jobevents.Message) (jobevents.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return jobevents.Receipt{Recipient: output.ChatID}, f.fail
	}
	f.sent = append(f.sent, sepaySentMessage{Output: output, Body: msg.Body})
	receipt := jobevents.Receipt{Recipient: output.ChatID}
	if f.thread != "" {
		receipt.SentMessage = notifications.SentMessage{ThreadID: f.thread, MessageID: f.messageID(len(f.sent))}
	}
	return receipt, nil
}

func (f *sepayFakeSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func setupSePayMySQL(t *testing.T) (string, *config.Config, *sepayFakeSender) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })
	tenant := pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "SePay fixture", Slug: "sepay-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.SePayTransaction{}, &models.SePayNoticeMessage{}, &models.ActivityLog{}, &models.JobEventDelivery{}, &models.Job{}, &models.NotificationLog{}, &models.AppSetting{}, &models.CachedCustomer{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	cfg := &config.Config{EncryptionKey: "0123456789abcdef0123456789abcdef"}
	if err := sepay.SaveAuth(context.Background(), db.DB, tenant, cfg.EncryptionKey, sepay.AuthHMAC, sepayTestKey); err != nil {
		t.Fatal(err)
	}
	jobevents.Register(sepay.Spec(func() *gorm.DB { return db.DB }))
	fake := &sepayFakeSender{}
	savedSend := jobevents.SendFunc
	jobevents.SendFunc = fake.send
	t.Cleanup(func() { jobevents.SendFunc = savedSend })
	return tenant, cfg, fake
}

func createSePayJob(t *testing.T, tenant, name string, cfg sepay.Config) models.Job {
	t.Helper()
	outputs, _ := json.Marshal([]notifications.OutputConfig{{Type: "telegram", ChatID: "chat-" + name}})
	now := time.Now()
	job := models.Job{
		ID: pkg.NewUUID(), TenantID: tenant, Name: name, JobType: sepay.JobType, InputChannelIDs: "[]",
		RulesConfig: cfg.JSON(), Outputs: string(outputs), OutputSchedule: "instant",
		ScheduleType: jobevents.ScheduleType, IsActive: true, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.DB.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	return job
}

func postSePay(t *testing.T, cfg *config.Config, tenant, body string, signed bool) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/v1/webhooks/sepay/:tenantId", SePayWebhookHandler(cfg))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/sepay/"+tenant, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if signed {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(sepayTestKey))
		mac.Write([]byte(ts + "." + body))
		req.Header.Set("X-SePay-Timestamp", ts)
		req.Header.Set("X-SePay-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func sepayBody(id int64, accountNumber string, amount int64) string {
	return `{"id":` + strconv.FormatInt(id, 10) + `,"gateway":"Vietcombank","transactionDate":"2026-12-13 09:15:00","accountNumber":"` + accountNumber +
		`","subAccount":"","code":"KH0123","content":"KH0123 thanh toan","transferType":"in","description":"","transferAmount":` +
		strconv.FormatInt(amount, 10) + `,"accumulated":0,"referenceCode":"FT1"}`
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSePayWebhookNotifiesGroupOnceMySQL(t *testing.T) {
	tenant, cfg, fake := setupSePayMySQL(t)
	now := time.Now()
	db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "KH0123", HO_VA_TEN: "Cửa hàng An", CreatedAt: now, UpdatedAt: now})
	job := createSePayJob(t, tenant, "vcb", sepay.Config{Directions: []string{"in"}, Accounts: []sepay.Account{{Number: "1017588888", Label: "VCB công ty"}}, MatchCustomer: true})
	other := createSePayJob(t, tenant, "big", sepay.Config{Directions: []string{"in"}, MinAmount: 10_000_000})
	body := sepayBody(900001, "1017588888", 5_000_000)

	// Unsigned: rejected, nothing stored, the reason shows in settings.
	if w := postSePay(t, cfg, tenant, body, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned call: %d", w.Code)
	}
	var n int64
	db.DB.Model(&models.SePayTransaction{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 0 {
		t.Fatal("unsigned call stored a transaction")
	}
	if st, _ := sepay.LoadStatus(context.Background(), db.DB, tenant, cfg.EncryptionKey); st.LastError == nil {
		t.Fatal("rejected call not recorded")
	}

	// Signed: stored, the reply is SePay's success body.
	w := postSePay(t, cfg, tenant, body, true)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"success":true}` {
		t.Fatalf("signed call: %d %s", w.Code, w.Body.String())
	}
	waitFor(t, "notice", func() bool { return fake.count() == 1 })
	msg := fake.sent[0]
	if msg.Output.ChatID != "chat-vcb" || !strings.Contains(msg.Body, "5.000.000đ") || !strings.Contains(msg.Body, "VCB công ty (••8888)") || !strings.Contains(msg.Body, "Cửa hàng An (KH0123)") {
		t.Fatalf("notice: %+v", msg)
	}
	waitFor(t, "processed", func() bool {
		var tx models.SePayTransaction
		db.DB.Where("tenant_id = ? AND sepay_id = ?", tenant, 900001).First(&tx)
		return tx.Status == sepay.StatusProcessed
	})

	// SePay retries / replays the same id, twice at once: still one row, one notice.
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := postSePay(t, cfg, tenant, body, true); w.Code != http.StatusOK {
				t.Errorf("replay: %d", w.Code)
			}
		}()
	}
	wg.Wait()
	time.Sleep(200 * time.Millisecond)
	db.DB.Model(&models.SePayTransaction{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 1 || fake.count() != 1 {
		t.Fatalf("replay: %d rows, %d notices", n, fake.count())
	}
	var deliveries []models.JobEventDelivery
	db.DB.Where("tenant_id = ?", tenant).Find(&deliveries)
	if len(deliveries) != 1 || deliveries[0].JobID != job.ID || deliveries[0].Status != jobevents.StatusSent {
		t.Fatalf("deliveries: %+v (job %s, filtered job %s)", deliveries, job.ID, other.ID)
	}
	var reloaded models.Job
	db.DB.First(&reloaded, "id = ?", job.ID)
	if reloaded.LastRunStatus != "success" || reloaded.LastRunAt == nil {
		t.Fatalf("job last run not updated: %+v", reloaded)
	}

	// The transaction the filters left out can be sent to that job by hand, once.
	var tx models.SePayTransaction
	db.DB.Where("tenant_id = ? AND sepay_id = ?", tenant, 900001).First(&tx)
	d := jobevents.NewDispatcher(db.DB)
	if _, err := d.FireJob(context.Background(), other, sepay.Event(tx)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.FireJob(context.Background(), other, sepay.Event(tx)); !errors.Is(err, jobevents.ErrAlreadyDelivered) {
		t.Fatalf("second manual send: %v", err)
	}
	if fake.count() != 2 {
		t.Fatalf("manual send count %d", fake.count())
	}
}

func TestSePayFailedNoticeCanBeResentMySQL(t *testing.T) {
	tenant, cfg, fake := setupSePayMySQL(t)
	job := createSePayJob(t, tenant, "all", sepay.DefaultConfig())
	fake.fail = errors.New("zalo down")
	if w := postSePay(t, cfg, tenant, sepayBody(900002, "123456789", 200_000), true); w.Code != http.StatusOK {
		t.Fatalf("webhook: %d", w.Code)
	}
	var row models.JobEventDelivery
	var reloaded models.Job
	waitFor(t, "failed delivery and job status", func() bool {
		return db.DB.Where("job_id = ?", job.ID).First(&row).Error == nil && row.Status == jobevents.StatusFailed &&
			db.DB.First(&reloaded, "id = ?", job.ID).Error == nil && reloaded.LastRunStatus == "error"
	})
	fake.mu.Lock()
	fake.fail = nil
	fake.mu.Unlock()
	d := jobevents.NewDispatcher(db.DB)
	started, resume := make(chan struct{}), make(chan struct{})
	d.Send = func(ctx context.Context, tenantID string, output notifications.OutputConfig, msg jobevents.Message) (jobevents.Receipt, error) {
		close(started)
		<-resume
		return fake.send(ctx, tenantID, output, msg)
	}
	type resendResult struct {
		outcome jobevents.Outcome
		err     error
	}
	completed := make(chan resendResult, 1)
	go func() {
		outcome, err := d.Resend(context.Background(), tenant, job.ID, row.ID)
		completed <- resendResult{outcome, err}
	}()
	select {
	case <-started:
	case result := <-completed:
		close(resume)
		t.Fatalf("resend stopped before sending: %+v %v", result.outcome, result.err)
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatal("resend did not start")
	}
	_, concurrentErr := jobevents.NewDispatcher(db.DB).Resend(context.Background(), tenant, job.ID, row.ID)
	close(resume)
	result := <-completed
	if !errors.Is(concurrentErr, jobevents.ErrDeliveryUnconfirmed) {
		t.Fatalf("resend while sending: %v", concurrentErr)
	}
	outcome, err := result.outcome, result.err
	if err != nil || outcome.Status != jobevents.StatusSent || fake.count() != 1 {
		t.Fatalf("resend: %+v %v (sent %d)", outcome, err, fake.count())
	}
	if fake.sent[0].Output.DeliveryKey != "event:"+row.ID+":0" {
		t.Fatal("retry lost its original delivery key")
	}
	if _, err := d.Resend(context.Background(), tenant, job.ID, row.ID); !errors.Is(err, jobevents.ErrNotResendable) {
		t.Fatalf("second resend: %v", err)
	}
	db.DB.First(&row, "id = ?", row.ID)
	if row.Attempts != 2 || row.Status != jobevents.StatusSent {
		t.Fatalf("row after resend: %+v", row)
	}
}

func TestSePayWebhookWithoutKeyRejectsEverythingMySQL(t *testing.T) {
	tenant, cfg, _ := setupSePayMySQL(t)
	db.DB.Where("tenant_id = ? AND setting_key = ?", tenant, sepay.KeySecret).Delete(&models.AppSetting{})
	if w := postSePay(t, cfg, tenant, sepayBody(900003, "1", 1), true); w.Code != http.StatusUnauthorized {
		t.Fatalf("no key configured: %d", w.Code)
	}
	if w := postSePay(t, cfg, pkg.NewUUID(), sepayBody(900003, "1", 1), true); w.Code != http.StatusUnauthorized {
		t.Fatalf("unknown tenant: %d", w.Code)
	}
	var n int64
	db.DB.Model(&models.AppSetting{}).Where("setting_key = ? AND tenant_id NOT IN (SELECT id FROM tenants)", sepay.KeyLastError).Count(&n)
	if n != 0 {
		t.Fatal("unknown tenant got a settings row")
	}
}

func TestSePayNoticeListsEveryCodeOfTheSameRootMySQL(t *testing.T) {
	tenant, cfg, fake := setupSePayMySQL(t)
	now := time.Now()
	for _, c := range [][2]string{{"S052", "Đen Helmets"}, {"S052 - Đen Helmets ký gửi", "Đen Helmets"}, {"S0520", "Tài Đạt"}, {"S071 - Phượt 4P", "Phượt 4P"}} {
		if err := db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: c[0], HO_VA_TEN: c[1], CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	createSePayJob(t, tenant, "all", sepay.Config{Directions: []string{"in"}, MatchCustomer: true})
	send := func(id int64, memo string) string {
		body := strings.Replace(sepayBody(id, "1017588888", 5_000_000), `"code":"KH0123","content":"KH0123 thanh toan"`, `"code":null,"content":"`+memo+`"`, 1)
		sent := fake.count()
		if w := postSePay(t, cfg, tenant, body, true); w.Code != http.StatusOK {
			t.Fatalf("webhook: %d", w.Code)
		}
		waitFor(t, "notice", func() bool { return fake.count() == sent+1 })
		return fake.sent[sent].Body
	}
	if got := send(900101, "S071"); !strings.Contains(got, "\nKhách: S071 - Phượt 4P\n") {
		t.Fatalf("one customer:\n%s", got)
	}
	if got := send(900102, "S052"); !strings.Contains(got, "cần xác nhận (trùng nhiều mã): Đen Helmets (S052); S052 - Đen Helmets ký gửi\n") || strings.Contains(got, "S0520") {
		t.Fatalf("several codes:\n%s", got)
	}
	if got := send(900103, "tien hang"); strings.Contains(got, "Khách") {
		t.Fatalf("no code:\n%s", got)
	}
}
