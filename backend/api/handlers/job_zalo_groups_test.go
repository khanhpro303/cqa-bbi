package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func TestJobGroupConfirmation(t *testing.T) {
	ch := models.Channel{Metadata: "{}"}
	meta := map[string]any{"personal_zalo_notification_groups": []string{"123"}, personalzaloalerts.ConfirmedGroupsKey: []string{"123", "456"}}
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, false); !errors.Is(err, errPersonalZaloAlertConfirmationForbidden) {
		t.Fatalf("member added group: %v", err)
	}
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, true); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(meta)
	ch.Metadata = string(raw)
	if strings.Contains(ch.Metadata, "456") {
		t.Fatal("retained unselected confirmation")
	}
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, false); err != nil {
		t.Fatal(err)
	}
	delete(meta, "personal_zalo_notification_groups")
	if err := normalizePersonalZaloAlertConfirmations(ch, meta, true); err != nil || meta[personalzaloalerts.ConfirmedGroupsKey] != nil {
		t.Fatal("confirmation not revoked")
	}
}

func TestSePayPersonalGroupMySQL(t *testing.T) {
	tenant, _, _ := setupSePayMySQL(t)
	ctx := t.Context()
	ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Staff bot", ChannelType: "personal_zalo_import", ExternalID: "700001", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: `{"personal_zalo_alert_confirmed_groups":["700101"],"personal_zalo_notification_groups":["700101"]}`}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&ch).Error)
	t.Cleanup(func() {
		db.DB.Where("channel_id = ?", ch.ID).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Delete(&ch)
	})
	bot := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, Name: "Paused Internbot", ChannelType: "personal_zalo_import",
		ExternalID: "700002", IsActive: true, CredentialsEncrypted: []byte("fixture"),
		Metadata: `{"chatbot_mode":"internbot","internbot_enabled":false}`,
	}
	must(db.DB.Create(&bot).Error)
	t.Cleanup(func() { db.DB.Delete(&bot) })
	approval := models.PersonalZaloThreadApproval{ChannelID: ch.ID, AccountExternalID: ch.ExternalID, ThreadType: "group", ThreadID: "700101", DisplayName: "Internal", Status: "approved", Present: true, FirstSeenAt: time.Now()}
	must(db.DB.Create(&approval).Error)
	staff := models.User{ID: pkg.NewUUID(), Email: pkg.NewUUID() + "@example.test", Name: "Linked staff", PasswordHash: "fixture"}
	must(db.DB.Create(&staff).Error)
	membership := models.UserTenant{UserID: staff.ID, TenantID: tenant, Role: "member"}
	must(db.DB.Create(&membership).Error)
	entry := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, UserID: staff.ID, ZaloUserID: "700201", Status: "active"}
	must(db.DB.Create(&entry).Error)
	t.Cleanup(func() {
		db.DB.Delete(&entry)
		db.DB.Delete(&membership)
		db.DB.Delete(&staff)
	})
	type notice struct {
		GroupID        string   `json:"groupId"`
		ChannelID      string   `json:"channelId"`
		DeliveryID     string   `json:"deliveryId"`
		Text           string   `json:"text"`
		StaffMemberIDs []string `json:"staffMemberIds"`

		BotChannels map[string]string `json:"botChannels"`
	}
	posts := make(chan notice, 4)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/accounts":
			fmt.Fprintf(w, `{"accounts":[{"id":"bound","tenantId":"%s","channelId":"%s","accountExternalId":"700001","zaloUid":"700001","status":"connected"}]}`, tenant, ch.ID)
		case "POST /api/v1/accounts/bound/staff/notice":
			var body notice
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posts <- body
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gateway.Close()
	for _, key := range []string{"JWT_SECRET", "ENCRYPTION_KEY", "PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", "DB_PASSWORD"} {
		t.Setenv(key, strings.Repeat("x", 32))
	}
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	job := createSePayJob(t, tenant, "incoming", sepay.DefaultConfig())
	out := notifications.OutputConfig{Type: "zalo", ChannelID: ch.ID, GroupID: approval.ThreadID}
	raw, _ := json.Marshal([]notifications.OutputConfig{out})
	must(notifications.ValidateZaloOutputs(ctx, tenant, string(raw)))
	if notifications.ValidateZaloOutputs(ctx, pkg.NewUUID(), string(raw)) == nil {
		t.Fatal("foreign tenant accepted")
	}
	must(db.DB.Model(&job).Update("outputs", string(raw)).Error)
	d := jobevents.NewDispatcher(db.DB)
	d.Send = jobevents.DefaultSender
	tx := models.SePayTransaction{ID: pkg.NewUUID(), TenantID: tenant, SePayID: 900001, TransactionDate: time.Now(), TransferAmount: 200000, TransferType: sepay.DirectionOut}
	fire := func() { t.Helper(); _, err := d.Fire(ctx, sepay.Event(tx)); must(err) }
	fire()
	if len(posts) != 0 {
		t.Fatal("outgoing transfer sent")
	}
	tx.SePayID++
	tx.TransferType = sepay.DirectionIn
	fire()
	fire()
	if len(posts) != 1 {
		var row models.JobEventDelivery
		db.DB.Where("job_id = ?", job.ID).Last(&row)
		t.Fatalf("expected a single notice, got %d, %+v", len(posts), row)
	}
	post := <-posts
	if len(post.BotChannels) != 1 || post.BotChannels[bot.ID] != bot.ExternalID {
		t.Fatalf("missing paused Internbot binding: %+v", post.BotChannels)
	}
	if post.GroupID != approval.ThreadID || post.ChannelID != ch.ID || len(post.DeliveryID) != 64 || post.Text == "" ||
		len(post.StaffMemberIDs) != 1 || post.StaffMemberIDs[0] != entry.ZaloUserID {
		t.Fatalf("bad payload %+v", post)
	}
	dest, err := notifications.ResolveDestination(ctx, tenant, out)
	must(err)
	if result := d.SendTest(ctx, job, sepay.Event(tx)); result.Sent != 1 {
		t.Fatalf("SePay test failed: %+v", result)
	}
	if test := <-posts; test.BotChannels[bot.ID] != bot.ExternalID {
		t.Fatal("test send omitted the paused Internbot")
	}
	must(db.DB.Model(&bot).Update("is_active", false).Error)
	must(dest.SendTest(ctx))
	if test := <-posts; len(test.BotChannels) != 0 {
		t.Fatalf("inactive channel trusted: %+v", test.BotChannels)
	}

	// An import-only account and a paused legacy Chatbot have the same settings.
	legacy := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, Name: "Personal Zalo", ChannelType: ch.ChannelType,
		ExternalID: "700003", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}",
	}
	must(db.DB.Create(&legacy).Error)
	t.Cleanup(func() { db.DB.Delete(&legacy) })
	conv := models.Conversation{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelID: legacy.ID, ExternalConversationID: "user:700201",
		Metadata: `{"account_external_id":"700003","thread_type":"user"}`,
	}
	must(db.DB.Create(&conv).Error)
	t.Cleanup(func() { db.DB.Delete(&conv) })
	checkLegacy := func(reason string, want string) {
		t.Helper()
		must(dest.SendTest(ctx))
		if got := (<-posts).BotChannels[legacy.ID]; got != want {
			t.Fatalf("%s: legacy bot UID = %q, want %q", reason, got, want)
		}
	}
	checkLegacy("imported conversation alone", "")
	session := models.ChatSession{
		ID: "pz:" + pkg.NewUUID(), TenantID: tenant, ChannelID: legacy.ID, ConversationID: conv.ID,
		SubjectType: "user", SubjectID: "700201", Source: models.ChatSessionSourceInternbot,
		StartedAt: time.Now(), LastActivityAt: time.Now(), Intents: "[]", Products: "[]", Issues: "[]",
	}
	must(db.DB.Create(&session).Error)
	t.Cleanup(func() { db.DB.Delete(&session) })
	checkLegacy("unrelated session source", "")
	must(db.DB.Model(&session).Update("source", models.ChatSessionSourcePersonalZalo).Error)
	checkLegacy("personal Chatbot session on the same account", legacy.ExternalID)
	must(db.DB.Model(&session).Update("tenant_id", pkg.NewUUID()).Error)
	checkLegacy("session from another tenant", "")
	must(db.DB.Model(&session).Updates(map[string]any{"tenant_id": tenant, "channel_id": ch.ID}).Error)
	checkLegacy("session from another channel", "")
	must(db.DB.Model(&session).Update("channel_id", legacy.ID).Error)
	must(db.DB.Model(&conv).Update("metadata", `{"account_external_id":"700004"}`).Error)
	checkLegacy("different Zalo account", "")

	must(db.DB.Model(&bot).Update("is_active", true).Error)
	must(db.DB.Delete(&membership).Error)
	if dest.Notifier.Send(ctx, "", "staff removed") == nil || len(posts) != 0 {
		t.Fatal("unlinked staff still usable")
	}
	must(db.DB.Create(&membership).Error)
	must(db.DB.Model(&approval).Update("present", false).Error)
	if dest.Notifier.Send(ctx, "", "revoked") == nil || notifications.ValidateZaloOutputs(ctx, tenant, string(raw)) == nil || len(posts) != 0 {
		t.Fatal("revoked approval still usable")
	}
}
