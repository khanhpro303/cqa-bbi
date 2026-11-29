package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestAIFailureSwitchesDefaultOn(t *testing.T) {
	for _, metadata := range []string{"", "{}", "not json", `{"ai_failure_alerts_enabled":"yes"}`} {
		if !AIFailureAlertsEnabled(metadata) || !AIFailureHandoverEnabled(metadata) {
			t.Fatalf("metadata %q: switches should be on", metadata)
		}
	}
	off := `{"ai_failure_alerts_enabled":false,"ai_failure_handover_enabled":false}`
	if AIFailureAlertsEnabled(off) || AIFailureHandoverEnabled(off) {
		t.Fatal("switches turned off in metadata must read off")
	}
}

func TestIsPermanentAIError(t *testing.T) {
	permanent := []string{
		"openai: status 401: Incorrect API key provided",
		"provider returned 403 Forbidden",
		"insufficient_quota: You exceeded your current quota",
		"The model `gpt-9` does not exist",
	}
	for _, text := range permanent {
		if !IsPermanentAIError(errors.New(text)) {
			t.Errorf("%q should be permanent", text)
		}
	}
	transient := []string{"context deadline exceeded", "langflow returned 502: bad gateway", "read tcp: connection reset after 4013ms"}
	for _, text := range transient {
		if IsPermanentAIError(errors.New(text)) {
			t.Errorf("%q should be transient", text)
		}
	}
	if IsPermanentAIError(nil) {
		t.Error("nil is not an error")
	}
}

func TestAIFailureErrorTextHidesSecretsAndClips(t *testing.T) {
	fakeKey := "sk-" + strings.Repeat("a", 24)
	text := aiFailureErrorText(AIFailure{Err: errors.New("call https://api.x/v1?api_key=abc123 with Bearer " + fakeKey + " failed: " + strings.Repeat("x", 400))})
	if strings.Contains(text, "abc123") || strings.Contains(text, fakeKey) {
		t.Fatalf("secret leaked: %s", text)
	}
	if n := len([]rune(text)); n > aiFailureMaxErr+1 {
		t.Fatalf("error text has %d runes; want at most %d", n, aiFailureMaxErr+1)
	}
	if got := aiFailureErrorText(AIFailure{Empty: true}); got != "AI trả lời rỗng" {
		t.Fatalf("empty answer text = %q", got)
	}
}

func TestParseAlertOutputsDropsIncomplete(t *testing.T) {
	metadata := `{"ai_failure_alert_outputs":[{"type":"telegram","bot_token":"t","chat_id":"1"},{"type":"telegram","bot_token":"t"},{"type":"email","smtp_host":"h","from":"a@x","to":"b@x"},{"type":"email","route_id":"resend-route"},{"type":"telegram","route_id":"telegram-route"},{"type":"sms","route_id":"irrelevant"}]}`
	outputs := parseAlertOutputs(metadata, MetaAIFailureOutputs)
	if len(outputs) != 4 || outputs[0].Type != "telegram" || outputs[1].Type != "email" ||
		outputs[2].RouteID != "resend-route" || outputs[3].RouteID != "telegram-route" {
		t.Fatalf("outputs = %+v", outputs)
	}
	if len(parseAlertOutputs(metadata, "campaign_alert_outputs")) != 0 {
		t.Fatal("another key must not be read")
	}
}

func TestAIFailureAlertTemplateShowsCustomerLineOnlyWithCustomer(t *testing.T) {
	template := TaskPromptText("", PromptAIFailureAlert)
	vars := map[string]string{"kenh": "OA", "tac_vu": "Bot trả lời khách", "model": "m", "loi": "e", "khach": "", "so_lan": "1", "gio": "09:00"}
	without := FillMessageTemplate(template, vars, map[string]bool{"neu_khach": false})
	if strings.Contains(without, "Khách đang chờ") {
		t.Fatalf("customer line shown without a customer:\n%s", without)
	}
	vars["khach"] = "Lan"
	with := FillMessageTemplate(template, vars, map[string]bool{"neu_khach": true})
	if !strings.Contains(with, "Khách đang chờ: Lan") || !strings.Contains(with, "AI đang lỗi · OA") {
		t.Fatalf("alert:\n%s", with)
	}
}

func resetAIFailureLocal() {
	aiFailureLocal.Lock()
	aiFailureLocal.last = map[string]time.Time{}
	aiFailureLocal.count = map[string]int{}
	aiFailureLocal.Unlock()
}

// Without Redis the gate still throttles within this process: a side task
// alerts on its third failure, then not again within the window.
func TestAIFailureGateWithoutRedis(t *testing.T) {
	saved := db.RedisClient
	db.RedisClient = nil
	t.Cleanup(func() { db.RedisClient = saved; resetAIFailureLocal() })
	resetAIFailureLocal()

	ctx := context.Background()
	for i := 1; i < aiFailureThreshold; i++ {
		if _, ok := aiFailureGate(ctx, "side", false); ok {
			t.Fatalf("failure %d alerted before the threshold", i)
		}
	}
	if n, ok := aiFailureGate(ctx, "side", false); !ok || n != aiFailureThreshold {
		t.Fatalf("threshold failure: n=%d ok=%v", n, ok)
	}
	if _, ok := aiFailureGate(ctx, "side", true); ok {
		t.Fatal("alerted twice within the window")
	}
	if n, ok := aiFailureGate(ctx, "bot", true); !ok || n != 1 {
		t.Fatalf("urgent failure of another task: n=%d ok=%v", n, ok)
	}
}

func TestAIFailureGateRedis(t *testing.T) {
	client := unansweredHandoverTestRedis(t)
	saved := db.RedisClient
	db.RedisClient = client
	key := "test:" + pkg.NewUUID()
	t.Cleanup(func() {
		client.Del(context.Background(), "ai_failure:count:"+key, "ai_failure:gate:"+key)
		db.RedisClient = saved
	})
	ctx := context.Background()
	for i := 1; i < aiFailureThreshold; i++ {
		if _, ok := aiFailureGate(ctx, key, false); ok {
			t.Fatalf("failure %d alerted before the threshold", i)
		}
	}
	if n, ok := aiFailureGate(ctx, key, false); !ok || n != aiFailureThreshold {
		t.Fatalf("threshold failure: n=%d ok=%v", n, ok)
	}
	for i := 0; i < 2; i++ {
		if _, ok := aiFailureGate(ctx, key, true); ok {
			t.Fatal("alerted twice within the window")
		}
	}
	// The window ends: the next failure reports the ones held back.
	client.Del(ctx, "ai_failure:gate:"+key)
	if n, ok := aiFailureGate(ctx, key, true); !ok || n != 3 {
		t.Fatalf("after the window: n=%d ok=%v; want the 2 held back plus this one", n, ok)
	}
	if ttl := client.TTL(ctx, "ai_failure:gate:"+key).Val(); ttl <= 0 || ttl > aiFailureWindow {
		t.Fatalf("gate TTL = %v", ttl)
	}
}

type fakeAIFailureSender struct {
	groups map[string]string
	dms    map[string]string
	err    error
}

func (s *fakeAIFailureSender) SendGroupMessage(_ context.Context, groupID, text string) error {
	s.groups[groupID] = text
	return s.err
}

func (s *fakeAIFailureSender) SendTextMessage(_ context.Context, userID, text string) error {
	s.dms[userID] = text
	return s.err
}

type fakeAIFailureNotifier struct{ sent *[]string }

func (n fakeAIFailureNotifier) Send(_ context.Context, subject, body string) error {
	*n.sent = append(*n.sent, subject+"|"+body)
	return nil
}
func (fakeAIFailureNotifier) HealthCheck(context.Context) error { return nil }

func TestMySQLAIFailureAlertReachesChannelAlertGroup(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	savedRedis := db.RedisClient
	db.RedisClient = nil
	resetAIFailureLocal()
	sender := &fakeAIFailureSender{groups: map[string]string{}, dms: map[string]string{}}
	var usedOA []string
	savedSender, savedDestination := aiFailureSenderFor, aiFailureDestinationFor
	aiFailureSenderFor = func(oa models.Channel) (aiFailureSender, error) {
		usedOA = append(usedOA, oa.ID)
		return sender, nil
	}
	var mails []string
	aiFailureDestinationFor = func(_ context.Context, gotTenant string, output notifications.OutputConfig) (notifications.Destination, error) {
		if gotTenant != tenant || output.RouteID != "saved-email" {
			t.Fatalf("unexpected destination: tenant=%q route=%q", gotTenant, output.RouteID)
		}
		return notifications.Destination{Notifier: fakeAIFailureNotifier{sent: &mails}, Recipient: "ops@example.test"}, nil
	}
	t.Cleanup(func() {
		aiFailureSenderFor, aiFailureDestinationFor = savedSender, savedDestination
		db.RedisClient = savedRedis
		resetAIFailureLocal()
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.NotificationLog{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
	})

	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("id = ?", tenant).Delete(&models.Tenant{}) })
	now := time.Now()
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA chính", ExternalID: "oa-main", IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Quản lý", ZaloGroupID: "zg-managers", ChannelID: oa.ID, CreatedAt: now, UpdatedAt: now}
	oa.Metadata = `{"handover_alert_group_id":"` + group.ID + `","ai_failure_alert_outputs":[{"type":"email","route_id":"saved-email"}]}`
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo Lan", ExternalID: "pz-lan", IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "staff-uid", Name: "Hùng", Status: "active", CreatedAt: now, UpdatedAt: now}
	personal.Metadata = `{"personal_zalo_handover_staff_id":"` + staff.ID + `"}`
	off := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA tắt", ExternalID: "oa-off", IsActive: false, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now,
		Metadata: `{"handover_alert_group_id":"` + group.ID + `","ai_failure_alerts_enabled":false}`}
	for _, row := range []interface{}{&oa, &group, &personal, &staff, &off} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	failure := AIFailure{TenantID: tenant, ChannelID: oa.ID, Task: AIFailureBotTask, Provider: "langflow", Model: "flow-1",
		Err: errors.New("langflow returned 500"), Urgent: true, Customer: "Khách Lan"}
	if !deliverAIFailureAlert(ctx, failure) {
		t.Fatal("first bot failure not delivered")
	}
	body := sender.groups["zg-managers"]
	for _, want := range []string{"AI đang lỗi · OA chính", "Bot trả lời khách", "langflow / flow-1", "langflow returned 500", "Khách đang chờ: Khách Lan"} {
		if !strings.Contains(body, want) {
			t.Fatalf("alert lacks %q:\n%s", want, body)
		}
	}
	if len(mails) != 1 || !strings.Contains(mails[0], "<br>") {
		t.Fatalf("email copy = %v", mails)
	}
	if deliverAIFailureAlert(ctx, failure) {
		t.Fatal("second failure within the window alerted again")
	}

	// A side task alerts from its third failure, without a customer line.
	side := AIFailure{TenantID: tenant, ChannelID: oa.ID, Task: PromptIntentClassifier, Err: errors.New("timeout")}
	delete(sender.groups, "zg-managers")
	for i := 0; i < aiFailureThreshold-1; i++ {
		if deliverAIFailureAlert(ctx, side) {
			t.Fatalf("side failure %d alerted", i+1)
		}
	}
	if !deliverAIFailureAlert(ctx, side) || strings.Contains(sender.groups["zg-managers"], "Khách đang chờ") {
		t.Fatalf("side task alert:\n%s", sender.groups["zg-managers"])
	}

	// A personal Zalo channel without a group falls back to its handover
	// employee, messaged by the OA they belong to.
	usedOA = nil
	if !deliverAIFailureAlert(ctx, AIFailure{TenantID: tenant, ChannelID: personal.ID, Task: AIFailureBotTask, Err: errors.New("boom"), Urgent: true}) {
		t.Fatal("personal channel alert not delivered")
	}
	if !strings.Contains(sender.dms["staff-uid"], "Zalo Lan") || len(usedOA) != 1 || usedOA[0] != oa.ID {
		t.Fatalf("staff DM = %q via %v", sender.dms["staff-uid"], usedOA)
	}

	if deliverAIFailureAlert(ctx, AIFailure{TenantID: tenant, ChannelID: off.ID, Task: AIFailureBotTask, Err: errors.New("boom"), Urgent: true}) {
		t.Fatal("a channel with alerts off was alerted")
	}

	var logs []models.NotificationLog
	db.DB.Where("tenant_id = ? AND source = ?", tenant, aiFailureSource).Find(&logs)
	if len(logs) != 5 { // bot and side task (zalo + email each), personal
		t.Fatalf("notification logs = %d; want 5", len(logs))
	}
	for _, entry := range logs {
		if entry.ChannelType == "email" && entry.Recipient != "ops@example.test" {
			t.Fatalf("email log recipient = %q", entry.Recipient)
		}
	}
}
