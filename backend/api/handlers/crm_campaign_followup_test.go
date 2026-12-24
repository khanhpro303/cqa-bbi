package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCampaignFollowUpHelpers(t *testing.T) {
	t.Run("public config does not expose activation marker", func(t *testing.T) {
		activated := time.Date(2026, 12, 9, 9, 30, 0, 0, time.UTC)
		config := &models.CampaignFollowUpConfig{
			Trigger: "delivery_completed", Days: 2, Time: "09:00", ActiveSince: &activated,
		}
		got := publicFollowUp(config)
		if got == nil || got.Trigger != config.Trigger || got.Days != 2 || got.Time != "09:00" {
			t.Fatalf("public config = %+v", got)
		}
		if got.ActiveSince != nil {
			t.Fatal("activation marker must remain internal")
		}
		if config.ActiveSince == nil || !config.ActiveSince.Equal(activated) {
			t.Fatal("public copy mutated persisted config")
		}
	})

	t.Run("event segments cannot register calendar jobs or mentions", func(t *testing.T) {
		segments := buildSegments("campaign", []campaignFormSegment{{
			GroupID: "group", ScheduleKind: "recurring", Cron: "0 9 * * *",
			MentionMode: "selected", MentionUserIds: []string{"customer"},
		}}, "tenant", true)
		if len(segments) != 1 {
			t.Fatalf("segments = %d", len(segments))
		}
		segment := segments[0]
		if segment.ScheduleKind != "event" || segment.Cron != "" || segment.RunAt != nil || segment.NextRunAt != nil {
			t.Fatalf("event schedule = %+v", segment)
		}
		if segment.MentionMode != "none" || len(segment.MentionUserIDs) != 0 {
			t.Fatalf("event mentions = %+v", segment)
		}
	})

	t.Run("campaign type lock distinguishes follow-up", func(t *testing.T) {
		if got := campaignKind(nil, nil, &models.CampaignFollowUpConfig{}); got != "follow_up" {
			t.Fatalf("kind = %q", got)
		}
		if got := campaignKind(nil, &models.CampaignDebtConfig{}, nil); got != "debt" {
			t.Fatalf("kind = %q", got)
		}
		if got := campaignKind(&models.CampaignOfferConfig{}, nil, nil); got != "offer" {
			t.Fatalf("kind = %q", got)
		}
		if got := campaignKind(nil, nil, nil); got != "broadcast" {
			t.Fatalf("kind = %q", got)
		}
	})
}

func TestCampaignFollowUpActivationMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(
		&models.AppSetting{}, &models.ActivityLog{}, &models.Campaign{}, &models.CampaignSegment{},
		&models.CampaignFollowUpEvent{}, &models.CampaignFollowUpDelivery{},
	); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	tenant := models.Tenant{ID: "follow-up-tenant", Name: "Follow-up tenant", Slug: "follow-up-tenant", Settings: "{}", CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&tenant).Error; err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{
		ID: "follow-up-channel", TenantID: tenant.ID, ChannelType: "zalo_oa", Name: "OA",
		ExternalID: "follow-up-oa", CredentialsEncrypted: []byte("test"), IsActive: true, Metadata: "{}", CreatedAt: now, UpdatedAt: now,
	}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.AppSetting{
		ID: "follow-up-watch", TenantID: tenant.ID, SettingKey: cloudifyorders.KeyWatchEnabled,
		ValuePlain: "true", CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	campaign := models.Campaign{
		ID: "follow-up-campaign", TenantID: tenant.ID, Name: "Hỏi nhận hàng", ChannelID: channel.ID,
		Status: "draft", MessageText: "Anh/chị đã nhận đủ đơn {ma_don} chưa ạ?",
		FollowUp:  &models.CampaignFollowUpConfig{Trigger: cloudifyorders.KindCreated, Days: 2, Time: "09:00"},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := database.Create(&campaign).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/campaigns/:id/status", func(c *gin.Context) {
		c.Set("tenant_id", tenant.ID)
		c.Set("user_id", "user-1")
		c.Set("user_email", "owner@example.com")
		SetCampaignStatus(c)
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/campaigns/"+campaign.ID+"/status", bytes.NewBufferString(`{"status":"active"}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("activate status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	var saved models.Campaign
	if err := db.DB.Where("id = ?", campaign.ID).First(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Status != "active" || saved.FollowUp == nil || saved.FollowUp.ActiveSince == nil {
		t.Fatalf("saved campaign = %+v", saved)
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	followUp, ok := response["followUp"].(map[string]any)
	if !ok || followUp["trigger"] != cloudifyorders.KindCreated {
		t.Fatalf("followUp response = %#v", response["followUp"])
	}
	if _, exposed := followUp["activeSince"]; exposed {
		t.Fatal("activation marker exposed in API response")
	}
}

func TestAuthorizedInternalDeliveryGroupConfirmation(t *testing.T) {
	for _, test := range []struct {
		name, channelType, role string
		confirmed, wantAllowed  bool
		wantStatus              int
	}{
		{"OA internal group", "zalo_oa", "member", false, true, http.StatusOK},
		{"personal roster requires permission", "personal_zalo_import", "member", true, false, http.StatusForbidden},
		{"personal group requires confirmation", "personal_zalo_import", "admin", false, false, http.StatusBadRequest},
		{"confirmed personal group", "personal_zalo_import", "owner", true, true, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Set("tenant_role", test.role)
			channel := models.Channel{ChannelType: test.channelType}
			cfg := models.CampaignFollowUpConfig{InternalGroupConfirmed: test.confirmed}
			if allowed := authorizeInternalDeliveryCampaign(c, channel, &cfg); allowed != test.wantAllowed || response.Code != test.wantStatus {
				t.Fatalf("allowed=%t, status=%d, body=%s", allowed, response.Code, response.Body.String())
			}
		})
	}
}

func TestDeleteFollowUpCampaignMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(
		&models.ActivityLog{}, &models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{},
		&models.CampaignFollowUpEvent{}, &models.CampaignFollowUpDelivery{},
	); err != nil {
		t.Fatal(err)
	}

	const tenantID = "follow-up-tenant"
	now := time.Now().UTC()
	reserved := "reserved-transport"
	for _, trigger := range []string{cloudifyorders.KindDeliveryListCreated, cloudifyorders.KindDeliveryCompleted} {
		campaign := models.Campaign{
			ID: trigger, TenantID: tenantID, Name: trigger, ChannelID: "channel", Status: "active",
			FollowUp: &models.CampaignFollowUpConfig{Trigger: trigger}, CreatedAt: now, UpdatedAt: now,
		}
		if err := database.Create(&campaign).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&models.CampaignFollowUpEvent{TenantID: tenantID, CampaignID: trigger, EventID: "event"}).Error; err != nil {
			t.Fatal(err)
		}
		key := reserved + trigger
		for id, transportKey := range map[string]*string{"pending-": nil, "sent-": &key} {
			delivery := models.CampaignFollowUpDelivery{
				ID: id + trigger, TenantID: tenantID, CampaignID: trigger, EventID: "event", Trigger: trigger,
				OrderCode: id, CustomerMA: "customer", GroupID: "group", ChannelID: "channel", ZaloGroupID: "zalo-group",
				DueAt: now, TransportKey: transportKey, Status: "pending",
			}
			if err := database.Create(&delivery).Error; err != nil {
				t.Fatal(err)
			}
		}

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
		c.Params = gin.Params{{Key: "id", Value: trigger}}
		c.Set("tenant_id", tenantID)
		DeleteCampaign(c)
		if recorder.Code != http.StatusOK {
			t.Fatalf("delete %s: status=%d body=%s", trigger, recorder.Code, recorder.Body.String())
		}
	}

	for _, model := range []any{&models.Campaign{}, &models.CampaignFollowUpEvent{}} {
		var left int64
		if err := database.Model(model).Count(&left).Error; err != nil || left != 0 {
			t.Fatalf("%T rows left = %d, err=%v", model, left, err)
		}
	}
	// Only the reserved delivery-list send stays, so the same list is never announced twice.
	var kept []string
	if err := database.Model(&models.CampaignFollowUpDelivery{}).Pluck("id", &kept).Error; err != nil {
		t.Fatal(err)
	}
	if want := "sent-" + cloudifyorders.KindDeliveryListCreated; len(kept) != 1 || kept[0] != want {
		t.Fatalf("kept deliveries = %v, want only %s", kept, want)
	}
}
