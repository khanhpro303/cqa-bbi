package workers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A customer in a personal Zalo CRM group confirms a new-order notice the
// Chatbot sent there, as on OA: the reply must point at the notice (the
// account's message just before it, or the order code), and the AI decides
// whether the words approve the order.
func TestCapturePersonalOrderConfirmationMySQL(t *testing.T) {
	testDB := chatMemoryScopeTestDB(t)
	if err := testDB.AutoMigrate(&models.CloudifyOrderConfirmation{}, &models.CloudifyOrderSnapshot{}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		content := "OTHER"
		if strings.Contains(string(body), "chốt giúp em") {
			content = "CONFIRMED"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "openai/approval",
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 1},
		})
	}))
	t.Cleanup(provider.Close)

	tenantID := pkg.NewUUID()
	now := time.Now().UTC().Truncate(time.Second)
	if err := testDB.Create(&models.Tenant{ID: tenantID, Name: "pz-confirm", Slug: "pz-confirm-" + tenantID[:8],
		Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	settings := []models.AppSetting{
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderAPIKeySettingKey("openrouter"), ValuePlain: "key"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderBaseURLSettingKey("openrouter"), ValuePlain: provider.URL + "/v1"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: engine.AITaskModelSettingPrefix + engine.PromptOrderApproval,
			ValuePlain: `{"provider":"openrouter","model":"openai/approval"}`},
	}
	if err := testDB.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenantID, ChannelType: "personal_zalo_import",
		ExternalID: "acct-" + tenantID[:8], Name: "Zalo cá nhân", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	if err := testDB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channel.ID, Name: "Đại lý A",
		ZaloGroupID: "zg-" + tenantID[:8], CustomerCode: "KH01", CreatedAt: now, UpdatedAt: now}
	if err := testDB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	delivered := now.Add(-time.Minute)
	notice := func(code string) models.CloudifyOrderConfirmation {
		row := models.CloudifyOrderConfirmation{ID: pkg.NewUUID(), TenantID: tenantID, EventID: pkg.NewUUID(),
			GroupID: group.ID, ChannelID: channel.ID, ZaloGroupID: group.ZaloGroupID, GroupName: group.Name,
			OrderID: int64(len(code)) + now.Unix(), OrderCode: code, CustomerCode: "KH01", CustomerName: "Đại lý A",
			DeliveredAt: &delivered}
		if err := testDB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	older := notice("DH001")
	latest := notice("DH0002")
	_ = older

	cfg := &config.Config{EncryptionKey: "0123456789abcdef0123456789abcdef"}
	reply := func(id, text string, previous *PersonalOrderAnchor) PersonalOrderConfirmation {
		got, err := CapturePersonalOrderConfirmation(context.Background(), cfg, PersonalOrderReply{
			Channel: channel, CRMGroupID: group.ID, ZaloGroupID: group.ZaloGroupID,
			SenderID: "customer-1", SenderName: "Anh Ba", MessageID: id, Text: text, At: now, Previous: previous,
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// No anchor: an unrelated message in the group is left to the agent.
	if got := reply("m1", "chốt giúp em", nil); got.Handled || calls.Load() != 0 {
		t.Fatalf("unanchored reply = %+v, calls %d", got, calls.Load())
	}
	// The account's previous message is the newest notice, but the words do
	// not approve it.
	notePrev := &PersonalOrderAnchor{Text: "XÁC NHẬN ĐƠN HÀNG · DH0002", SentAt: delivered}
	if got := reply("m2", "giao chiều nay nhé", notePrev); got.Handled || calls.Load() != 1 {
		t.Fatalf("non-approval = %+v, calls %d", got, calls.Load())
	}
	if got := reply("m3", "chốt giúp em", notePrev); !got.Handled {
		t.Fatalf("approval = %+v", got)
	}
	var saved models.CloudifyOrderConfirmation
	if err := testDB.Where("id = ?", latest.ID).Take(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.ConfirmedAt == nil || saved.SenderID != "customer-1" || saved.SenderName != "Anh Ba" || saved.MessageID != "m3" {
		t.Fatalf("saved confirmation = %+v", saved)
	}
	// The same message again (gateway retry) stays handled without a new AI call.
	before := calls.Load()
	if got := reply("m3", "chốt giúp em", notePrev); !got.Handled || calls.Load() != before {
		t.Fatalf("retry = %+v, calls %d", got, calls.Load())
	}
	// Naming the older order anchors to it; a group that lost the code does not.
	if err := testDB.Model(&models.CRMGroup{}).Where("id = ?", group.ID).Update("customer_code", "KH09").Error; err != nil {
		t.Fatal(err)
	}
	if got := reply("m4", "DH001 chốt giúp em", nil); got.Handled {
		t.Fatalf("group without the code = %+v", got)
	}
	if err := testDB.Model(&models.CRMGroup{}).Where("id = ?", group.ID).Update("customer_code", "KH01").Error; err != nil {
		t.Fatal(err)
	}
	if got := reply("m5", "DH001 chốt giúp em", nil); !got.Handled {
		t.Fatalf("named order = %+v", got)
	}
}
