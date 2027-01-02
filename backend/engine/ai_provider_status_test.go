package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const notActiveBody = `{"error":{"message":"Your account is not active, please check your billing details on our website.","type":"billing_not_active","code":"billing_not_active"}}`

func saveTestSettings(t *testing.T, tenant string, kv map[string]string) {
	t.Helper()
	for key, value := range kv {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.AppSetting{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.AIProviderStatus{})
	})
}

// statusOf waits for the status written beside the call.
func statusOf(t *testing.T, tenant, provider string, ready func(models.AIProviderStatus) bool) models.AIProviderStatus {
	t.Helper()
	var row models.AIProviderStatus
	for range 50 {
		rows, err := AIProviderStatuses(context.Background(), tenant)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Provider == provider {
				if row = r; ready(r) {
					return r
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("status of %s = %+v", provider, row)
	return row
}

// The incident of 2027-01-02: the OpenAI account was not active. The agent's
// turn names it at once, its backup answers, and the status tells staff.
func TestMySQLAgentBackupAnswersWhenTheAccountIsNotActive(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	var active atomic.Bool
	var refused atomic.Int32
	openai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if active.Load() {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"từ openai"}}]}`))
			return
		}
		refused.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(notActiveBody))
	}))
	defer openai.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"từ dự phòng"}}]}`))
	}))
	defer backup.Close()
	saveTestSettings(t, tenant, map[string]string{
		"ai_provider":                         "claude",
		ai.ProviderAPIKeySettingKey("openai"): "k", ai.ProviderBaseURLSettingKey("openai"): openai.URL,
		ai.ProviderAPIKeySettingKey("9router"): "k", ai.ProviderBaseURLSettingKey("9router"): backup.URL + "/v1",
	})
	cfg := &config.Config{}
	ask := func() (ai.ToolChatResponse, error) {
		resolved, err := ResolveTenantAIModel(tenant, cfg, "openai", "gpt-5.4")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return resolved.Client.(ai.ToolCaller).ChatWithTools(ctx, ai.ToolChatRequest{Messages: []ai.ToolChatMessage{{Role: "user", Text: "x"}}})
	}

	_, err := ask() // no backup saved: as before, but with the real reason
	if !IsPermanentAIError(err) || errors.Is(err, context.DeadlineExceeded) || refused.Load() != 1 {
		t.Fatalf("err = %v after %d calls", err, refused.Load())
	}
	row := statusOf(t, tenant, "openai", func(r models.AIProviderStatus) bool { return r.Failures == 1 })
	if !AIStatusFailing(row) || row.Kind != "quota" || row.Code != "HTTP 429 billing_not_active" || row.Task != AITaskAgentReply || row.Model != "gpt-5.4" {
		t.Fatalf("status = %+v", row)
	}
	if shown, _ := json.Marshal(row); strings.Contains(string(shown), "check your billing") {
		t.Fatalf("the provider's own words are kept: %s", shown)
	}

	saveTestSettings(t, tenant, map[string]string{AITaskModelSettingPrefix + AITaskAgentReply: `{"provider":"","model":"","fallbacks":[{"provider":"9router","model":"m"}]}`})
	answer, err := ask()
	if err != nil || answer.Content != "từ dự phòng" || answer.Provider != "9router" {
		t.Fatalf("backup: %+v, %v", answer.AIResponse, err)
	}
	statusOf(t, tenant, "9router", func(r models.AIProviderStatus) bool { return r.LastOKAt != nil && r.Failures == 0 })
	first := statusOf(t, tenant, "openai", func(r models.AIProviderStatus) bool { return r.Failures == 2 })
	if !first.FailingSince.Equal(*row.FailingSince) {
		t.Fatalf("failing since moved from %v to %v", row.FailingSince, first.FailingSince)
	}

	active.Store(true)
	if answer, err = ask(); err != nil || answer.Content != "từ openai" {
		t.Fatalf("the agent's own model comes first: %+v, %v", answer.AIResponse, err)
	}
	row = statusOf(t, tenant, "openai", func(r models.AIProviderStatus) bool { return r.Failures == 0 })
	if AIStatusFailing(row) || row.Kind != "" || row.FailingSince != nil || row.LastOKAt == nil {
		t.Fatalf("recovered status = %+v", row)
	}

	// A missing key shows in the health check although a backup would answer.
	if err := CheckTenantAIModel(tenant, cfg, "gemini", "gemini-3.8-flash"); err == nil {
		t.Fatal("no gemini key is saved")
	}
	if resolved, err := ResolveTenantAIModel(tenant, cfg, "gemini", "gemini-3.8-flash"); err != nil || resolved.Provider != "9router" {
		t.Fatalf("resolved = %+v, %v", resolved, err)
	}
}

func TestMySQLAIStatusLeavesOutWhatIsNotAboutTheProvider(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	saveTestSettings(t, tenant, nil)
	for _, err := range []error{
		httpFailure{400, `openai api error 400: {"error":{"message":"Khách 0903 nói gì đó"}}`},
		errors.New("video model returned no description"),
	} {
		noteAIProviderCall(db.DB, time.Now(), tenant, "openai", "m", "x", err)
	}
	if rows, err := AIProviderStatuses(context.Background(), tenant); err != nil || len(rows) != 0 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	// One slow call is a blip, three in a row are not.
	for i := 1; i <= aiFailureThreshold; i++ {
		noteAIProviderCall(db.DB, time.Now(), tenant, "openai", "m", "x", context.DeadlineExceeded)
		rows, err := AIProviderStatuses(context.Background(), tenant)
		if err != nil || len(rows) != 1 || rows[0].Failures != i || AIStatusFailing(rows[0]) != (i == aiFailureThreshold) {
			t.Fatalf("after %d: %+v, %v", i, rows, err)
		}
	}
	// It may pass by itself, so an hour later it tells nothing. A refused key does.
	rows, _ := AIProviderStatuses(context.Background(), tenant)
	old := time.Now().Add(-2 * time.Hour)
	rows[0].LastErrorAt, rows[0].LastOKAt = &old, &old
	if AIStatusFailing(rows[0]) || AIStatusAnswering(rows[0]) {
		t.Fatal("slow answers two hours ago say nothing about now")
	}
	if rows[0].Kind = "refused"; !AIStatusFailing(rows[0]) {
		t.Fatal("a refused key two hours ago no longer counts")
	}
	// Notes are written side by side: the later call wins, whichever comes first.
	later := time.Now().Add(time.Minute)
	noteAIProviderCall(db.DB, later, tenant, "openai", "m", "x", nil)
	noteAIProviderCall(db.DB, time.Now(), tenant, "openai", "m", "x", context.DeadlineExceeded)
	if rows, _ = AIProviderStatuses(context.Background(), tenant); rows[0].Failures != 0 || rows[0].Kind != "" || rows[0].FailingSince != nil {
		t.Fatalf("an older failure replaced a later answer: %+v", rows[0])
	}
	noteAIProviderCall(db.DB, later.Add(time.Minute), tenant, "openai", "m", "x", context.DeadlineExceeded)
	noteAIProviderCall(db.DB, later, tenant, "openai", "m", "x", nil)
	if rows, _ = AIProviderStatuses(context.Background(), tenant); rows[0].Failures != 1 || rows[0].FailingSince == nil {
		t.Fatalf("an older answer replaced a later failure: %+v", rows[0])
	}
	ForgetAIModelFailures(context.Background(), tenant, AITaskModel{Provider: "openai", Model: "other"})
	if rows, _ = AIProviderStatuses(context.Background(), tenant); len(rows) != 1 {
		t.Fatal("another model's failure was cleared")
	}
	ForgetAIModelFailures(context.Background(), tenant, AITaskModel{Provider: "openai", Model: "m"})
	if rows, _ = AIProviderStatuses(context.Background(), tenant); len(rows) != 0 {
		t.Fatalf("kept after the model was replaced: %+v", rows)
	}
	noteAIProviderCall(db.DB, time.Now(), tenant, "openai", "m", "x", context.DeadlineExceeded)
	ForgetAIProviderFailures(context.Background(), tenant, "openai")
	if rows, _ := AIProviderStatuses(context.Background(), tenant); len(rows) != 0 {
		t.Fatalf("kept after the key was changed: %+v", rows)
	}
}

// Work without a channel (the customer memory of that incident) tells staff
// once, through the first channel whose alert reaches someone.
func TestMySQLBackgroundAIFailureAlertsOnce(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	savedRedis, savedSender := db.RedisClient, aiFailureSenderFor
	db.RedisClient = nil
	resetAIFailureLocal()
	sender := &fakeAIFailureSender{groups: map[string]string{}, dms: map[string]string{}}
	aiFailureSenderFor = func(models.Channel) (aiFailureSender, error) { return sender, nil }
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Quản lý", ZaloGroupID: "zg-" + tenant, BotInternal: true}
	off := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "Tắt báo", ExternalID: "off-" + tenant, CredentialsEncrypted: []byte("x"), IsActive: true,
		CreatedAt: time.Now().Add(-time.Hour), Metadata: `{"ai_failure_alerts_enabled":false,"handover_alert_group_id":"` + group.ID + `"}`}
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "oa-" + tenant, CredentialsEncrypted: []byte("x"), IsActive: true,
		Metadata: `{"handover_alert_group_id":"` + group.ID + `"}`}
	group.ChannelID = oa.ID
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}, &off, &oa, &group} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.NotificationLog{}, &models.CRMGroup{}, &models.Channel{}} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.RedisClient, aiFailureSenderFor = savedRedis, savedSender
		resetAIFailureLocal()
	})
	failure := AIFailure{TenantID: tenant, Task: AITaskEmbedding, Provider: "openai", Model: "text-embedding-3-small",
		Err: httpFailure{429, "embed text: status 429: " + notActiveBody}}
	if !deliverBackgroundAIFailureAlert(context.Background(), failure) {
		t.Fatal("not delivered")
	}
	body := sender.groups[group.ZaloGroupID]
	for _, want := range []string{"Việc chạy nền", "Tìm kiếm theo nghĩa", "OpenAI đã hết hạn mức sử dụng", "kiểm tra gói cước và hạn mức của OpenAI", "billing_not_active"} {
		if !strings.Contains(body, want) {
			t.Fatalf("alert lacks %q:\n%s", want, body)
		}
	}
	failure.Task = PromptChatMemorySummary
	if deliverBackgroundAIFailureAlert(context.Background(), failure) {
		t.Fatal("the same cause alerted twice")
	}

	// A customer's group never gets one, even when it was picked as the alert group.
	resetAIFailureLocal()
	clear(sender.groups)
	if err := db.DB.Model(&group).Updates(map[string]any{"bot_internal": false, "customer_code": "KH1"}).Error; err != nil {
		t.Fatal(err)
	}
	if deliverBackgroundAIFailureAlert(context.Background(), failure) || len(sender.groups) != 0 {
		t.Fatalf("a customer's group was told: %v", sender.groups)
	}
	// Nobody heard of it, so it does not stay quiet for six hours.
	cause, _, _ := aiFailureWords(failure)
	if since := time.Since(aiFailureLocal.last[tenant+":background:"+cause]); since < aiBackgroundFailureWindow-aiFailureRetryAfter {
		t.Fatalf("closed for another %v", aiBackgroundFailureWindow-since)
	}
}

// What runs on the server's own key or another endpoint is not the company's
// OpenAI account.
func TestMySQLOnlyTheCompanysEmbeddingsAreWatched(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	watched := func(cfg EmbeddingConfig) bool {
		_ = db.DB.Where("tenant_id = ?", tenant).Delete(&models.AIProviderStatus{})
		client := BuildTenantEmbedder(tenant, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
		defer cancel()
		_, _ = client.Embed(ctx, "x") // ends before it leaves this machine
		time.Sleep(200 * time.Millisecond)
		rows, _ := AIProviderStatuses(context.Background(), tenant)
		return len(rows) > 0
	}
	saveTestSettings(t, tenant, nil)
	if watched(EmbeddingConfig{FallbackAPIKey: "server"}) {
		t.Error("the server's key")
	}
	saveTestSettings(t, tenant, map[string]string{ai.ProviderAPIKeySettingKey("openai"): "k"})
	if !watched(EmbeddingConfig{}) {
		t.Error("the company's key is not watched")
	}
	if watched(EmbeddingConfig{BaseURL: "https://gateway.invalid"}) {
		t.Error("another endpoint")
	}
}
