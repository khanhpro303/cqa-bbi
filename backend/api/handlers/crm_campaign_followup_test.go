package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

// Deleting a follow-up campaign leaves no row behind, also when a notice is
// being sent at that moment.
func TestDeleteFollowUpCampaignMySQL(t *testing.T) {
	const tenantID, campaignID = "follow-up-tenant", "follow-up-campaign"
	owned := []any{
		&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignOfferDelivery{},
		&models.CampaignDebtDelivery{}, &models.CampaignFollowUpEvent{}, &models.CampaignFollowUpDelivery{},
		&models.NotificationLog{}, &models.AgentGuardDecision{},
	}
	deleteCampaign := func() int {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
		c.Params = gin.Params{{Key: "id", Value: campaignID}}
		c.Set("tenant_id", tenantID)
		DeleteCampaign(c)
		return recorder.Code
	}
	for _, test := range []struct {
		name    string
		midSend bool
		sendErr error
	}{
		{name: "after a notice was sent"},
		{name: "while a notice is being sent", midSend: true},
		{name: "while a notice is failing", midSend: true, sendErr: errors.New("gateway disconnected")},
	} {
		t.Run(test.name, func(t *testing.T) {
			database := facebookOAuthTestDatabase(t)
			if err := database.AutoMigrate(append(owned, &models.ActivityLog{}, &models.AppSetting{}, &models.CloudifyOrderEvent{})...); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Truncate(time.Second)
			activeSince := now.Add(-time.Minute)
			for _, row := range []any{
				&models.Tenant{ID: tenantID, Name: tenantID, Slug: tenantID, Settings: "{}"},
				&models.Channel{ID: "staff-oa", TenantID: tenantID, Name: "Staff OA", ChannelType: "zalo_oa", ExternalID: "8",
					IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"},
				&models.AppSetting{ID: "watch", TenantID: tenantID, SettingKey: cloudifyorders.KeyDeliveryWatchEnabled, ValuePlain: "true"},
				&models.Campaign{ID: campaignID, TenantID: tenantID, ChannelID: "staff-oa", Status: "active", MessageText: "BKGH mới {so_bang_ke}",
					FollowUp: &models.CampaignFollowUpConfig{Trigger: cloudifyorders.KindDeliveryListCreated, ActiveSince: &activeSince, InternalGroupID: "900"}},
				&models.CampaignSegment{ID: "segment", CampaignID: campaignID, GroupID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("900")).String()},
				&models.CloudifyOrderEvent{ID: "event", TenantID: tenantID, DedupKey: "event", Kind: cloudifyorders.KindDeliveryListCreated, OrderID: 2,
					OrderDate: now.Add(-time.Second).Format(time.RFC3339), DeliveryListCode: "BKGH-MOI", CreatedAt: now.Add(-time.Second), DeliveryStatus: "skipped"},
				// Rows that other campaign kinds and the alerts leave.
				&models.CampaignOfferDelivery{ID: "offer", TenantID: tenantID, CampaignID: campaignID},
				&models.CampaignDebtDelivery{ID: "debt", TenantID: tenantID, CampaignID: campaignID},
				&models.NotificationLog{ID: "alert", TenantID: tenantID, JobID: campaignID, Source: "campaign", SentAt: now},
				&models.AgentGuardDecision{ID: "check", TenantID: tenantID, RefID: campaignID},
			} {
				if err := database.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}

			// One runner cycle, with the real delivery bookkeeping around the send.
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			sent := 0
			runner := cloudifyorders.NewFollowUpRunner(database, "", nil)
			runner.SendInternalDelivery = func(context.Context, models.Channel, string, string, string) (string, error) {
				defer stop()
				sent++
				if test.midSend {
					if code := deleteCampaign(); code != http.StatusOK {
						t.Errorf("delete during a send: status=%d", code)
					}
				}
				return "message", test.sendErr
			}
			runner.Run(ctx)
			if sent != 1 {
				t.Fatalf("sends = %d, want 1", sent)
			}
			if !test.midSend {
				var runs int64
				if database.Model(&models.CampaignRun{}).Count(&runs); runs != 1 {
					t.Fatalf("runs before delete = %d, want 1", runs)
				}
				if code := deleteCampaign(); code != http.StatusOK {
					t.Fatalf("delete status=%d", code)
				}
			}
			for _, model := range owned {
				var left int64
				if err := database.Model(model).Count(&left).Error; err != nil || left != 0 {
					t.Errorf("%T rows left = %d, err=%v", model, left, err)
				}
			}
			if code := deleteCampaign(); code != http.StatusNotFound {
				t.Errorf("second delete status=%d, want 404", code)
			}
		})
	}
}

// The runner claims a delivery, then checks its campaign: the opposite order of
// a delete. The delete must survive being picked as the deadlock victim.
func TestDeleteCampaignRetriesDeadlockMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignOfferDelivery{},
		&models.CampaignDebtDelivery{}, &models.CampaignFollowUpEvent{}, &models.CampaignFollowUpDelivery{},
		&models.NotificationLog{}, &models.AgentGuardDecision{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	campaign := models.Campaign{ID: "campaign", TenantID: "tenant", Status: "active", CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&campaign).Error; err != nil {
		t.Fatal(err)
	}
	deliveries := []models.CampaignFollowUpDelivery{{ID: "claimed", TenantID: "tenant", CampaignID: "campaign", DueAt: now}}
	for range 50 {
		deliveries = append(deliveries, models.CampaignFollowUpDelivery{ID: uuid.NewString(), TenantID: "tenant", CampaignID: "other", OrderCode: uuid.NewString(), DueAt: now})
	}
	if err := database.Create(&deliveries).Error; err != nil {
		t.Fatal(err)
	}

	sender := database.Begin()
	defer sender.Rollback()
	// More changed rows than the delete, so MySQL rolls the delete back.
	if err := sender.Model(&models.CampaignFollowUpDelivery{}).Where("tenant_id = ?", "tenant").Update("status", "sending").Error; err != nil {
		t.Fatal(err)
	}
	var deadlocks atomic.Int32
	if err := database.Callback().Delete().After("gorm:delete").Register("count_deadlocks", func(tx *gorm.DB) {
		if failure := (*mysqldriver.MySQLError)(nil); errors.As(tx.Error, &failure) && failure.Number == 1213 {
			deadlocks.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() {
		_, err := deleteCampaignRows("tenant", "campaign")
		deleted <- err
	}()
	time.Sleep(300 * time.Millisecond) // the delete holds the campaign and waits for the delivery
	if err := sender.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", "campaign").Find(&models.Campaign{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := sender.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deadlocks.Load() == 0 {
		t.Fatal("the delete never met the deadlock")
	}
	var left int64
	if err := database.Model(&models.CampaignFollowUpDelivery{}).Where("campaign_id = ?", "campaign").Count(&left).Error; err != nil || left != 0 {
		t.Fatalf("deliveries left = %d, err=%v", left, err)
	}
}
