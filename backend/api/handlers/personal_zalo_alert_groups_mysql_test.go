package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

func TestPersonalZaloAlertGroupsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(
		&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupOwner{}, &models.ZaloCustomer{}, &models.Conversation{},
		&models.PersonalZaloThreadApproval{},
	); err != nil {
		t.Fatal(err)
	}

	const tenantID = "staff-alerts"
	const foreignTenantID = "foreign-staff-alerts"
	createFacebookOAuthTenant(t, database, tenantID)
	createFacebookOAuthTenant(t, database, foreignTenantID)
	channel := models.Channel{ID: "alert-bot", TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Bot",
		ExternalID: "101", IsActive: true, CredentialsEncrypted: []byte("fixture"),
		Metadata: `{"complaint_group_customers":{"old-mapping":"KH01"},"personal_zalo_alert_confirmed_groups":["301","309"]}`}
	other := models.Channel{ID: "other-alert-bot", TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Other bot",
		ExternalID: "102", IsActive: true, CredentialsEncrypted: []byte("fixture"),
		Metadata: `{"complaint_group_customers":{"other-mapping":"KH02"}}`}
	create := func(value any) {
		t.Helper()
		if err := database.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&channel)
	create(&other)
	foreign := models.Channel{ID: "foreign-alert-bot", TenantID: foreignTenantID, ChannelType: "personal_zalo_import", Name: "Foreign bot",
		ExternalID: "103", IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	create(&foreign)

	create(&[]models.Conversation{
		{ID: "old-mapping", TenantID: tenantID, ChannelID: channel.ID, ExternalConversationID: "group:305", Metadata: "{}"},
		{ID: "other-mapping", TenantID: tenantID, ChannelID: other.ID, ExternalConversationID: "group:306", Metadata: "{}"},
		{ID: "new-mapping", TenantID: tenantID, ChannelID: channel.ID, ExternalConversationID: "group:301", Metadata: "{}"},
	})
	create(&[]models.CRMGroup{
		{ID: "customer-alias", TenantID: tenantID, ChannelID: channel.ID, Name: "Customer alias", ZaloGroupID: "302"},
		{ID: "customer-primary-code", TenantID: tenantID, ChannelID: channel.ID, Name: "Customer primary code", ZaloGroupID: "303", CustomerCode: "KH03"},
		{ID: "customer-owner", TenantID: tenantID, ChannelID: channel.ID, Name: "Customer owner", ZaloGroupID: "307"},
		{ID: "archived-alias", TenantID: tenantID, ChannelID: channel.ID, Name: "Archived", ZaloGroupID: "304"},
		{ID: "foreign-alias", TenantID: foreignTenantID, ChannelID: foreign.ID, Name: "Other tenant", ZaloGroupID: "309", CustomerCode: "KH09"},
	})
	create(&models.CRMGroupOwner{GroupID: "customer-owner", TenantID: tenantID, ZaloCustomerID: "verified-customer"})
	create(&models.CRMGroupCustomerCode{ID: "customer-alias-code", TenantID: tenantID, GroupID: "customer-alias", CustomerCode: "KH04"})
	if err := database.Where("id = ?", "archived-alias").Delete(&models.CRMGroup{}).Error; err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	addApproval := func(groupID, accountID, name, state, kind string, present bool) {
		t.Helper()
		create(&models.PersonalZaloThreadApproval{
			ChannelID: channel.ID, AccountExternalID: accountID, ThreadType: kind, ThreadID: groupID,
			DisplayName: name, Status: state, Present: present, FirstSeenAt: now,
		})
	}
	for _, id := range []string{"302", "303", "304", "305", "306", "307", "308", "309", "101", "not-digits"} {
		addApproval(id, channel.ExternalID, "", "approved", "group", true)
	}
	addApproval("301", channel.ExternalID, "Nhóm hỗ trợ", "approved", "group", true)
	addApproval("310", channel.ExternalID, "", "pending", "group", true)
	addApproval("311", channel.ExternalID, "", "approved", "group", false)
	addApproval("312", "999", "", "approved", "group", true)
	addApproval("313", channel.ExternalID, "", "approved", "user", true)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
	})
	router.GET("/channels/:channelId/personal-zalo/alert-groups", GetPersonalZaloAlertGroups)
	response := httptest.NewRecorder()
	target := "/channels/" + channel.ID + "/personal-zalo/alert-groups"
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("X-Test-Role", "owner")
	router.ServeHTTP(response, req)
	var groups []personalzaloalerts.Group
	want := []personalzaloalerts.Group{{ID: "308", Name: "308"}, {ID: "309", Name: "309"}, {ID: "301", Name: "Nhóm hỗ trợ"}}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &groups) != nil || !reflect.DeepEqual(groups, want) {
		t.Fatalf("groups: got status %d and %s, want %v", response.Code, response.Body, want)
	}

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &groups) != nil || !reflect.DeepEqual(groups, want[1:]) {
		t.Fatalf("a channel editor should see only confirmed groups, got status=%d body=%s", response.Code, response.Body)
	}

	// Saving and sending both recheck exactly the same group policy as the picker.
	for _, excluded := range []string{"302", "303", "304", "305", "306", "307", "308", "310", "311", "312", "313", "101", "not-digits"} {
		if _, err := personalzaloalerts.ValidateGroup(t.Context(), channel, excluded, nil); !errors.Is(err, personalzaloalerts.ErrGroupUnavailable) {
			t.Errorf("group %q should be unavailable, got %v", excluded, err)
		}
	}
	if group, err := personalzaloalerts.ValidateGroup(t.Context(), channel, "301", nil); err != nil || group.ID != "301" {
		t.Fatalf("valid group was refused: group=%+v, err=%v", group, err)
	}

	pending := map[string]any{
		"complaint_group_customers":           map[string]string{"new-mapping": "KH05"},
		personalzaloalerts.ConfirmedGroupsKey: []string{"301", "305", "306"},
	}
	for groupID, allowed := range map[string]bool{"301": false, "305": true, "306": false} {
		_, err := personalzaloalerts.ValidateGroup(t.Context(), channel, groupID, pending)
		if allowed && err != nil || !allowed && !errors.Is(err, personalzaloalerts.ErrGroupUnavailable) {
			t.Errorf("group %q with pending customer changes: expected allowed=%t, got %v", groupID, allowed, err)
		}
	}

	validSettings := map[string]any{
		"complaint_cases":                       true,
		customercases.MetaFallbackPersonalGroup: "309",
		"complaint_streams":                     []any{map[string]any{"key": "bao_hanh", "name": "Bảo hành", "personal_zalo_group_id": "301"}},
	}
	if err := validatePersonalZaloChatbotMetadata(t.Context(), channel, validSettings); !errors.Is(err, personalzaloalerts.ErrConfirmationRequired) {
		t.Fatalf("an unconfirmed group should fail save validation, got %v", err)
	}
	validSettings[personalzaloalerts.ConfirmedGroupsKey] = []string{"301", "309"}
	if err := database.Model(&channel).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := validatePersonalZaloChatbotMetadata(t.Context(), channel, validSettings); err != nil {
		t.Fatalf("valid personal fallback and stream settings were refused: %v", err)
	}
	if _, err := personalzaloalerts.ValidateGroup(t.Context(), channel, "309", nil); !errors.Is(err, personalzaloalerts.ErrGroupUnavailable) {
		t.Fatalf("an inactive channel must never deliver, got %v", err)
	}
	if err := database.Model(&channel).Update("is_active", true).Error; err != nil {
		t.Fatal(err)
	}
	validSettings["complaint_group_customers"] = pending["complaint_group_customers"]
	if err := validatePersonalZaloChatbotMetadata(t.Context(), channel, validSettings); !errors.Is(err, personalzaloalerts.ErrGroupUnavailable) {
		t.Fatalf("expected refusal when mapping an alert group to a customer in the same save, got %v", err)
	}

	create(&models.CRMGroup{ID: "new-customer", TenantID: tenantID, ChannelID: channel.ID, Name: "Now used by a customer", ZaloGroupID: "301", CustomerCode: "KH06"})
	if _, err := personalzaloalerts.ValidateGroup(t.Context(), channel, "301", nil); !errors.Is(err, personalzaloalerts.ErrGroupUnavailable) {
		t.Fatalf("a saved destination must be disqualified after it gets a customer code, got %v", err)
	}

	t.Run("fallback delivery uses the same bot", func(t *testing.T) {
		redisAddr := os.Getenv("TEST_REDIS_ADDR")
		if redisAddr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		client := redis.NewClient(&redis.Options{Addr: redisAddr, DB: 6})
		old := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = old; _ = client.Close() })
		if err := database.AutoMigrate(&models.NotificationLog{}, &models.AppSetting{}); err != nil {
			t.Fatal(err)
		}
		secret := strings.Repeat("x", 32)
		t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", secret)
		var sends atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+secret {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			switch r.URL.Path {
			case "/api/v1/accounts":
				_, _ = w.Write([]byte(`{"accounts":[{"id":"fixture","tenantId":"staff-alerts","channelId":"alert-bot","accountExternalId":"101","zaloUid":"101","status":"connected"}]}`))
			case "/api/v1/accounts/fixture/orders/notice":
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["groupId"] != "309" || !strings.Contains(body["text"], "Cần hỗ trợ") {
					t.Error("handover notice does not target the selected group")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				sends.Add(1)
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()
		active := channel
		active.Metadata = `{"personal_zalo_handover_group_id":"309","personal_zalo_alert_confirmed_groups":["309"]}`
		cfg := &config.Config{PersonalZaloGatewayBaseURL: server.URL}
		req := personalZaloChatbotRequest{
			TenantID: tenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: "group", ThreadID: "209", SenderID: "501", MessageID: time.Now().Format(time.RFC3339Nano),
			Text: "Cần hỗ trợ", SentAt: time.Now(),
		}
		prepared := engine.ZaloHandoverWork{NeedsAlert: true}
		for range 2 {
			reply := sendPersonalZaloHandoverWork(t.Context(), cfg, active, req, "", "", &prepared, models.CustomerCase{}, false)
			if !strings.Contains(reply, "đã chuyển tin") {
				t.Fatalf("unexpected handover reply: %q", reply)
			}
		}
		req.ThreadID = "309"
		if reply := sendPersonalZaloHandoverWork(t.Context(), cfg, active, req, "", "", &prepared, models.CustomerCase{}, false); reply != personalZaloHandoverUnavailable {
			t.Fatalf("handover must not return to its source chat, got %q", reply)
		}
		if sends.Load() != 1 {
			t.Fatalf("expected exactly one handover notice, got %d", sends.Load())
		}
	})

	if err := database.Model(&channel).Update("external_id", "199").Error; err != nil {
		t.Fatal(err)
	}
	channel.ExternalID = "101"
	if _, err := personalzaloalerts.ValidateGroup(t.Context(), channel, "309", nil); !errors.Is(err, personalzaloalerts.ErrGroupUnavailable) {
		t.Fatalf("a stale account binding must not authorize delivery, got %v", err)
	}
}
