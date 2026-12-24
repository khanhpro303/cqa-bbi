package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		&models.CampaignDebtDelivery{}, &models.CampaignFollowUpEvent{}, &models.CampaignFollowUpDelivery{}); err != nil {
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

func callCampaignHandler(handler gin.HandlerFunc, method, id string, body any) int {
	payload, _ := json.Marshal(body)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, "/", strings.NewReader(string(payload)))
	c.Params = gin.Params{{Key: "id", Value: id}}
	c.Set("tenant_id", campaignCleanupTenant)
	handler(c)
	return recorder.Code
}

// Deleting a broadcast while "Gửi ngay" is running stops it before the next
// group and leaves no run log.
func TestDeleteCampaignDuringBroadcastMySQL(t *testing.T) {
	database := campaignCleanupDatabase(t)
	t.Setenv("DB_PASSWORD", "test")
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("k", 32))
	campaign := models.Campaign{ID: "broadcast", TenantID: campaignCleanupTenant, Name: "Broadcast", Status: "active", ChannelID: "zalo", MessageText: "Chào shop"}
	if err := database.Create(&campaign).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		for _, row := range []any{
			&models.CRMGroup{ID: id, TenantID: campaignCleanupTenant, ChannelID: "zalo", Name: id, ZaloGroupID: "group-" + id},
			&models.CRMGroupCustomerCode{ID: id, TenantID: campaignCleanupTenant, GroupID: id, CustomerCode: "KH-" + id, IsPrimary: true},
			&models.CampaignSegment{ID: id, CampaignID: campaign.ID, GroupID: id, ScheduleKind: "once"},
		} {
			if err := database.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	sends := 0
	engine.RegisterCampaignOfferPersonalSender(func(context.Context, engine.CampaignOfferNotice) (engine.CampaignOfferPersonalResult, error) {
		sends++
		if sends == 2 {
			if code := callCampaignHandler(DeleteCampaign, http.MethodDelete, campaign.ID, nil); code != http.StatusOK {
				t.Errorf("delete status=%d", code)
			}
		}
		return engine.CampaignOfferPersonalResult{Status: engine.CampaignDebtSent}, nil
	})
	t.Cleanup(func() { engine.RegisterCampaignOfferPersonalSender(nil) })

	sent, failed, err := engine.SendCampaignNow(t.Context(), campaign.ID, campaignCleanupTenant)
	if err != nil || sent != 2 || failed != 0 || sends != 2 {
		t.Fatalf("sent=%d failed=%d err=%v sends=%d, want the third group skipped", sent, failed, err, sends)
	}
	for _, model := range []any{&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}} {
		var left int64
		if err := database.Model(model).Count(&left).Error; err != nil || left != 0 {
			t.Errorf("%T rows left = %d, err=%v", model, left, err)
		}
	}
}

// Uploaded images go with the campaign, or with the edit that drops them.
func TestCampaignImagesAreRemovedMySQL(t *testing.T) {
	database := campaignCleanupDatabase(t)
	kept, dropped, shared := storeCampaignTestImage(t, campaignCleanupTenant), storeCampaignTestImage(t, campaignCleanupTenant), storeCampaignTestImage(t, campaignCleanupTenant)
	foreign := storeCampaignTestImage(t, "other-tenant")
	outside := campaignCleanupTenant + "/campaigns/../document.jpg"
	if err := os.WriteFile(filepath.Join(campaignOfferImageRoot, outside), []byte("document"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, campaign := range []models.Campaign{
		{ID: "one", TenantID: campaignCleanupTenant, Name: "One", Status: "draft", ChannelID: "zalo", MessageImages: models.JSONStringSlice{kept, dropped, shared, foreign, outside}},
		{ID: "two", TenantID: campaignCleanupTenant, Name: "Two", Status: "draft", ChannelID: "zalo", MessageImages: models.JSONStringSlice{shared}},
	} {
		if err := database.Create(&campaign).Error; err != nil {
			t.Fatal(err)
		}
	}
	expect := func(step string, want ...string) {
		t.Helper()
		for _, image := range []string{kept, dropped, shared, foreign, outside} {
			if got := campaignTestImageExists(image); got != slices.Contains(want, image) {
				t.Errorf("%s: %s exists = %t", step, image, got)
			}
		}
	}

	form := map[string]any{"name": "One", "channelId": "zalo", "message": map[string]any{"text": "Chào", "images": []string{kept, shared, foreign, outside}}}
	if code := callCampaignHandler(UpdateCampaign, http.MethodPut, "one", form); code != http.StatusOK {
		t.Fatalf("update status=%d", code)
	}
	expect("after the edit", kept, shared, foreign, outside)
	if code := callCampaignHandler(DeleteCampaign, http.MethodDelete, "one", nil); code != http.StatusOK {
		t.Fatalf("delete status=%d", code)
	}
	expect("after deleting the first campaign", shared, foreign, outside)
	if code := callCampaignHandler(DeleteCampaign, http.MethodDelete, "two", nil); code != http.StatusOK {
		t.Fatalf("delete status=%d", code)
	}
	expect("after deleting both", foreign, outside)
}
