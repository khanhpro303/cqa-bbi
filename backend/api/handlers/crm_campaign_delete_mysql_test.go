package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

const campaignCleanupTenant = "cleanup-tenant"

func campaignCleanupDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ActivityLog{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignOfferDelivery{},
		&models.CampaignDebtDelivery{}, &models.CampaignFollowUpEvent{}, &models.CampaignFollowUpDelivery{},
		&models.NotificationLog{}, &models.AgentGuardDecision{}); err != nil {
		t.Fatal(err)
	}
	previousRoot := campaignOfferImageRoot
	campaignOfferImageRoot = t.TempDir()
	t.Cleanup(func() { campaignOfferImageRoot = previousRoot })
	for _, row := range []any{
		&models.Tenant{ID: campaignCleanupTenant, Name: "Cleanup", Slug: campaignCleanupTenant, Settings: "{}"},
		&models.Channel{ID: "zalo", TenantID: campaignCleanupTenant, Name: "Zalo", ChannelType: "personal_zalo_import",
			ExternalID: "1", IsActive: true, CredentialsEncrypted: []byte{}, Metadata: "{}"},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return database
}

func storeCampaignTestImage(t *testing.T, tenantID string) string {
	t.Helper()
	rel := tenantID + "/campaigns/" + uuid.NewString() + ".jpg"
	full := filepath.Join(campaignOfferImageRoot, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	return rel
}

func campaignTestImageExists(rel string) bool {
	_, err := os.Stat(filepath.Join(campaignOfferImageRoot, rel))
	return err == nil
}

func deleteTestCampaign(id string) int {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodDelete, "/", nil)
	c.Params = gin.Params{{Key: "id", Value: id}}
	c.Set("tenant_id", campaignCleanupTenant)
	DeleteCampaign(c)
	return recorder.Code
}

// createBroadcastTestCampaign adds an active campaign that sends to one group
// per id, with failure alerts on.
func createBroadcastTestCampaign(t *testing.T, database *gorm.DB, groups ...string) models.Campaign {
	t.Helper()
	t.Setenv("DB_PASSWORD", "test")
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("k", 32))
	if err := database.Model(&models.Channel{}).Where("id = ?", "zalo").Update("metadata",
		`{"campaign_alerts_enabled":true,"campaign_alert_outputs":[{"type":"telegram","route_id":"missing"}]}`).Error; err != nil {
		t.Fatal(err)
	}
	campaign := models.Campaign{ID: "broadcast", TenantID: campaignCleanupTenant, Name: "Broadcast", Status: "active", ChannelID: "zalo", MessageText: "Chào shop"}
	if err := database.Create(&campaign).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range groups {
		for _, row := range []any{
			&models.CRMGroup{ID: id, TenantID: campaignCleanupTenant, ChannelID: "zalo", Name: id, ZaloGroupID: "group-" + id},
			&models.CRMGroupCustomerCode{ID: id, TenantID: campaignCleanupTenant, GroupID: id, CustomerCode: "KH-" + id, IsPrimary: true},
			&models.CampaignSegment{ID: id, CampaignID: campaign.ID, GroupID: id, ScheduleKind: "recurring", Cron: "0 9 * * *"},
		} {
			if err := database.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	return campaign
}

// updateTestCampaign saves the campaign form with one group.
func updateTestCampaign(id, groupID string) int {
	body, _ := json.Marshal(map[string]any{"name": "Edited", "channelId": "zalo", "message": map[string]any{"text": "Chào"},
		"segments": []map[string]any{{"groupId": groupID, "scheduleKind": "recurring", "cron": "0 9 * * *"}}})
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(body))
	c.Params = gin.Params{{Key: "id", Value: id}}
	c.Set("tenant_id", campaignCleanupTenant)
	UpdateCampaign(c)
	return recorder.Code
}

// Deleting a broadcast while "Gửi ngay" is running stops it before the next
// message and leaves no record of it.
func TestDeleteCampaignDuringBroadcastMySQL(t *testing.T) {
	for _, test := range []struct {
		name      string
		duringAI  bool // deleted during the AI check of the second group, not its send
		sendErr   error
		wantSends int
	}{
		{name: "while a message is sent", wantSends: 2},
		{name: "while a message is failing", sendErr: errors.New("gateway disconnected"), wantSends: 2},
		{name: "while the AI checks a message", duringAI: true, wantSends: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			database := campaignCleanupDatabase(t)
			campaign := createBroadcastTestCampaign(t, database, "a", "b", "c")
			remove := func() {
				if code := deleteTestCampaign(campaign.ID); code != http.StatusOK {
					t.Errorf("delete status=%d", code)
				}
			}
			sends, checks := 0, 0
			engine.RegisterActionGuard(func(_ context.Context, check engine.ActionCheck) engine.ActionDecision {
				checks++
				if test.duringAI && checks == 2 {
					remove()
				}
				decision := models.AgentGuardDecision{ID: uuid.NewString(), TenantID: check.TenantID, Kind: check.Kind, RefID: check.RefID, Decision: "allow"}
				if err := database.Create(&decision).Error; err != nil {
					t.Error(err)
				}
				return engine.ActionDecision{DecisionID: decision.ID}
			})
			t.Cleanup(func() { engine.RegisterActionGuard(nil) })
			engine.RegisterCampaignOfferPersonalSender(func(context.Context, engine.CampaignOfferNotice) (engine.CampaignOfferPersonalResult, error) {
				sends++
				if !test.duringAI && sends == 2 {
					remove()
				}
				if test.sendErr != nil {
					return engine.CampaignOfferPersonalResult{}, test.sendErr
				}
				return engine.CampaignOfferPersonalResult{Status: engine.CampaignDebtSent}, nil
			})
			t.Cleanup(func() { engine.RegisterCampaignOfferPersonalSender(nil) })

			if _, _, err := engine.SendCampaignNow(t.Context(), campaign.ID, campaignCleanupTenant); err != nil {
				t.Fatal(err)
			}
			if sends != test.wantSends || checks != 2 {
				t.Errorf("sends=%d checks=%d, want %d and 2", sends, checks, test.wantSends)
			}
			for _, model := range []any{&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{},
				&models.NotificationLog{}, &models.AgentGuardDecision{}} {
				var left int64
				if err := database.Model(model).Count(&left).Error; err != nil || left != 0 {
					t.Errorf("%T rows left = %d, err=%v", model, left, err)
				}
			}
		})
	}
}

// onFirst is a GORM callback that runs fn at the first statement on table.
func onFirst(table string, fn func()) func(*gorm.DB) {
	done := false
	return func(tx *gorm.DB) {
		if tx.Statement.Table == table && !done {
			done = true
			fn()
		}
	}
}

// A campaign deleted while someone saves an edit of it stays deleted.
func TestUpdateCampaignKeepsItDeletedMySQL(t *testing.T) {
	for _, test := range []struct {
		name       string
		duringSave bool
		want       int
	}{
		{name: "deleted before the save", want: http.StatusNotFound},
		{name: "deleted during the save", duringSave: true, want: http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			database := campaignCleanupDatabase(t)
			campaign := createBroadcastTestCampaign(t, database, "a")
			deleted := make(chan int, 1)
			hook := onFirst("campaigns", func() {
				if !test.duringSave {
					deleted <- deleteTestCampaign(campaign.ID)
					return
				}
				go func() { deleted <- deleteTestCampaign(campaign.ID) }()
				time.Sleep(300 * time.Millisecond) // enough for a delete that is not made to wait
			})
			var err error
			if test.duringSave {
				err = database.Callback().Update().Before("gorm:update").Register("delete_meanwhile", hook)
			} else {
				err = database.Callback().Query().After("gorm:query").Register("delete_meanwhile", hook)
			}
			if err != nil {
				t.Fatal(err)
			}
			if code := updateTestCampaign(campaign.ID, "a"); code != test.want {
				t.Errorf("update status=%d, want %d", code, test.want)
			}
			if code := <-deleted; code != http.StatusOK {
				t.Errorf("delete status=%d", code)
			}
			for _, model := range []any{&models.Campaign{}, &models.CampaignSegment{}} {
				var left int64
				if err := database.Model(model).Count(&left).Error; err != nil || left != 0 {
					t.Errorf("%T rows left = %d, err=%v", model, left, err)
				}
			}
		})
	}
}

// A group removed by an edit during "Gửi ngay" or a status change stays removed.
func TestCampaignKeepsEditedGroupsMySQL(t *testing.T) {
	for name, act := range map[string]func(t *testing.T, database *gorm.DB, id string, edit func()){
		"send now": func(t *testing.T, _ *gorm.DB, id string, edit func()) {
			sends := 0
			engine.RegisterCampaignOfferPersonalSender(func(context.Context, engine.CampaignOfferNotice) (engine.CampaignOfferPersonalResult, error) {
				if sends++; sends == 1 {
					edit()
				}
				return engine.CampaignOfferPersonalResult{Status: engine.CampaignDebtSent}, nil
			})
			t.Cleanup(func() { engine.RegisterCampaignOfferPersonalSender(nil) })
			if _, _, err := engine.SendCampaignNow(t.Context(), id, campaignCleanupTenant); err != nil {
				t.Fatal(err)
			}
		},
		"pause": func(t *testing.T, database *gorm.DB, id string, edit func()) {
			if err := database.Callback().Query().After("gorm:query").Register("edit_meanwhile", onFirst("campaign_segments", edit)); err != nil {
				t.Fatal(err)
			}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"status":"paused"}`))
			c.Params = gin.Params{{Key: "id", Value: id}}
			c.Set("tenant_id", campaignCleanupTenant)
			SetCampaignStatus(c)
			if recorder.Code != http.StatusOK {
				t.Errorf("pause status=%d body=%s", recorder.Code, recorder.Body)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			database := campaignCleanupDatabase(t)
			campaign := createBroadcastTestCampaign(t, database, "a", "b")
			act(t, database, campaign.ID, func() {
				if code := updateTestCampaign(campaign.ID, "a"); code != http.StatusOK {
					t.Errorf("update status=%d", code)
				}
			})
			var groups []string
			if err := database.Model(&models.CampaignSegment{}).Pluck("group_id", &groups).Error; err != nil || !slices.Equal(groups, []string{"a"}) {
				t.Fatalf("groups = %v, err=%v, want only a", groups, err)
			}
		})
	}
}

// Uploaded images go with the last campaign that uses them.
func TestDeleteCampaignRemovesImagesMySQL(t *testing.T) {
	database := campaignCleanupDatabase(t)
	own, shared := storeCampaignTestImage(t, campaignCleanupTenant), storeCampaignTestImage(t, campaignCleanupTenant)
	foreign := storeCampaignTestImage(t, "other-tenant")
	outside := campaignCleanupTenant + "/campaigns/../document.jpg"
	if err := os.WriteFile(filepath.Join(campaignOfferImageRoot, outside), []byte("document"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, campaign := range []models.Campaign{
		{ID: "one", TenantID: campaignCleanupTenant, Name: "One", Status: "draft", ChannelID: "zalo", MessageImages: models.JSONStringSlice{own, shared, foreign, outside}},
		{ID: "two", TenantID: campaignCleanupTenant, Name: "Two", Status: "draft", ChannelID: "zalo", MessageImages: models.JSONStringSlice{shared}},
	} {
		if err := database.Create(&campaign).Error; err != nil {
			t.Fatal(err)
		}
	}
	expect := func(step string, want ...string) {
		t.Helper()
		for _, image := range []string{own, shared, foreign, outside} {
			if got := campaignTestImageExists(image); got != slices.Contains(want, image) {
				t.Errorf("%s: %s exists = %t", step, image, got)
			}
		}
	}

	if code := deleteTestCampaign("one"); code != http.StatusOK {
		t.Fatalf("delete status=%d", code)
	}
	expect("after deleting the first campaign", shared, foreign, outside)
	if code := deleteTestCampaign("two"); code != http.StatusOK {
		t.Fatalf("delete status=%d", code)
	}
	expect("after deleting both", foreign, outside)
}

// A campaign can only be saved with images its own tenant uploaded for campaigns.
func TestCampaignRefusesOtherFilesAsImagesMySQL(t *testing.T) {
	database := campaignCleanupDatabase(t)
	own := campaignCleanupTenant + "/campaigns/" + uuid.NewString() + ".jpg"
	if err := database.Create(&models.Campaign{ID: "stored", TenantID: campaignCleanupTenant, Name: "Stored", Status: "draft",
		ChannelID: "zalo", MessageImages: models.JSONStringSlice{"flash-sale.jpg"}}).Error; err != nil {
		t.Fatal(err)
	}
	for image, want := range map[string]int{
		own: http.StatusOK,
		"other-tenant/campaigns/" + uuid.NewString() + ".jpg":                http.StatusBadRequest,
		campaignCleanupTenant + "/conversation/" + uuid.NewString() + ".jpg": http.StatusBadRequest,
		"flash-sale.jpg": http.StatusOK, // stored before uploads existed
	} {
		body, _ := json.Marshal(map[string]any{"name": "Stored", "channelId": "zalo", "message": map[string]any{"text": "Chào", "images": []string{"flash-sale.jpg", image}}})
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(body))
		c.Params = gin.Params{{Key: "id", Value: "stored"}}
		c.Set("tenant_id", campaignCleanupTenant)
		UpdateCampaign(c)
		if recorder.Code != want {
			t.Errorf("update with %s: status=%d body=%s, want %d", image, recorder.Code, recorder.Body, want)
		}

		body, _ = json.Marshal(map[string]any{"name": "New", "channelId": "zalo", "message": map[string]any{"text": "Chào", "images": []string{image}}})
		recorder = httptest.NewRecorder()
		c, _ = gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		c.Set("tenant_id", campaignCleanupTenant)
		CreateCampaign(c)
		if want = http.StatusBadRequest; image == own {
			want = http.StatusCreated
		}
		if recorder.Code != want {
			t.Errorf("create with %s: status=%d body=%s, want %d", image, recorder.Code, recorder.Body, want)
		}
	}
}
