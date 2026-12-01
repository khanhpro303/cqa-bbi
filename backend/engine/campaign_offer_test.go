package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCampaignOfferPlainText(t *testing.T) {
	got, err := renderCampaignOffer("Chào {{name}},", "Cửa hàng A", "Mẫu mới đã về.", "https://example.com/product")
	if err != nil || got != "Chào Cửa hàng A,\nMẫu mới đã về.\nhttps://example.com/product" {
		t.Fatalf("draft = %q, err = %v", got, err)
	}
	for _, body := range []string{"", `{"message":{"text":"not plain text"}}`, "[@1]", "Chào {{name}}"} {
		if _, err := renderCampaignOffer("Chào {{name}},", "Cửa hàng A", body, ""); err == nil {
			t.Errorf("unusable model draft accepted: %q", body)
		}
	}
}

func TestCampaignOfferReminderDelivery(t *testing.T) {
	occurrence := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	before := occurrence.Add(-time.Minute)
	group := models.CRMGroup{ID: "crm-a", ZaloGroupID: "gmf-a"}
	initial := models.CampaignOfferDelivery{GroupID: group.ID, ZaloGroupID: group.ZaloGroupID, DeliveredAt: &before}
	for _, tc := range []struct {
		name    string
		records []models.CampaignOfferDelivery
		limit   int
		step    int
		allowed bool
	}{
		{name: "first offer", allowed: true},
		{name: "scheduled reminder", records: []models.CampaignOfferDelivery{initial}, limit: 1, step: 1, allowed: true},
		{name: "manual does not remind", records: []models.CampaignOfferDelivery{initial}, step: 1},
		{name: "same scheduled slot", records: []models.CampaignOfferDelivery{{GroupID: group.ID, ZaloGroupID: group.ZaloGroupID, DeliveredAt: &occurrence}}, limit: 1},
		{name: "unknown send", records: []models.CampaignOfferDelivery{{GroupID: group.ID, ZaloGroupID: group.ZaloGroupID}}, limit: 1},
		{name: "different group", records: []models.CampaignOfferDelivery{{GroupID: "other", ZaloGroupID: "other", DeliveredAt: &before}}, limit: 1},
		{name: "new Zalo link", records: []models.CampaignOfferDelivery{{GroupID: group.ID, ZaloGroupID: "other", DeliveredAt: &before}}, limit: 1},
		{name: "reminder cap", records: []models.CampaignOfferDelivery{initial, {Step: 1, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID, DeliveredAt: &before}}, limit: 1, step: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step, allowed := nextOfferDelivery(tc.records, group, occurrence, tc.limit)
			if step != tc.step || allowed != tc.allowed {
				t.Fatalf("got step=%d allowed=%v", step, allowed)
			}
		})
	}
}

func connectCampaignOfferTestDatabase(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previous := db.DB
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); db.DB = previous })
	if err := db.DB.AutoMigrate(&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignOfferDelivery{},
		&models.CRMGroup{}, &models.CRMGroupCustomerCode{}); err != nil {
		t.Fatal(err)
	}
}

func TestCampaignOfferScheduleClaimMySQL(t *testing.T) {
	connectCampaignOfferTestDatabase(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	due := now.Add(-time.Second)
	campaign := models.Campaign{ID: uuid.NewString(), TenantID: uuid.NewString(), Name: "Offer fixture", Status: "active",
		Offer: &models.CampaignOfferConfig{SKU: "NEW-SKU", HistoryMonths: 12, SourceType: "manual", ProductMarkdown: "Thông tin"}}
	segment := models.CampaignSegment{ID: uuid.NewString(), CampaignID: campaign.ID, ScheduleKind: "once", RunAt: &due, NextRunAt: &due}
	if err := db.DB.Create(&campaign).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignRun{})
		db.DB.Delete(&segment)
		db.DB.Delete(&campaign)
	})
	if err := db.DB.Create(&segment).Error; err != nil {
		t.Fatal(err)
	}
	var saved models.Campaign
	if err := db.DB.First(&saved, "id = ?", campaign.ID).Error; err != nil || saved.Offer == nil || *saved.Offer != *campaign.Offer {
		t.Fatalf("read offer from MySQL: %+v, %v", saved.Offer, err)
	}
	results := make(chan *models.CampaignRun, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { results <- claimScheduledCampaignOffer(context.Background(), campaign, segment, now) })
	}
	wg.Wait()
	close(results)
	claimed := 0
	for run := range results {
		if run != nil && run.Status == "running" {
			claimed++
		}
	}
	if claimed != 1 {
		t.Fatalf("expected one atomic claim, got %d", claimed)
	}
	var reloaded models.CampaignSegment
	if err := db.DB.First(&reloaded, "id = ?", segment.ID).Error; err != nil || reloaded.NextRunAt != nil {
		t.Fatalf("occurrence was not consumed: %+v, %v", reloaded, err)
	}
}

type offerTestTransport func(*http.Request) (*http.Response, error)

func (f offerTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestCampaignOfferDeliveryMySQL(t *testing.T) {
	connectCampaignOfferTestDatabase(t)
	ctx := t.Context()
	tenant := models.Tenant{ID: uuid.NewString(), Slug: uuid.NewString(), Name: "Chào hàng fixture", Settings: `{}`}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant.ID, ChannelType: "zalo_oa", Name: "OA fixture", Metadata: `{}`, CredentialsEncrypted: []byte{}}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant.ID, ChannelID: channel.ID, Name: "Đại lý thử nghiệm", ZaloGroupID: "fixture-gmf", CustomerCode: "S084"}
	campaign := models.Campaign{ID: uuid.NewString(), TenantID: group.TenantID, Name: "Chào hàng", Status: "active",
		UpdatedAt: time.Now().Truncate(time.Millisecond)}
	seg := models.CampaignSegment{ID: uuid.NewString(), CampaignID: campaign.ID, GroupID: group.ID, ScheduleKind: "once"}
	for _, row := range []any{&tenant, &channel, &group, &campaign, &seg} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignOfferDelivery{})
		db.DB.Delete(&seg)
		db.DB.Delete(&campaign)
		db.DB.Unscoped().Delete(&group)
		db.DB.Delete(&channel)
		db.DB.Delete(&tenant)
	})
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	var calls int
	var responseBody string
	var networkError error
	http.DefaultTransport = offerTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "openapi.zalo.me" || req.URL.Path != "/v3.0/oa/group/message" {
			t.Fatalf("unexpected provider request to %s", req.URL)
		}
		calls++
		if networkError != nil {
			return nil, networkError
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(responseBody))}, nil
	})
	b := campaignBroadcast{campaign: &campaign, tenantID: group.TenantID, adapter: channels.NewZaloOAAdapter(channels.ZaloOACredentials{})}
	send := func(step int) (bool, error) {
		return b.sendOffer(ctx, group, seg, "NEW-SKU", "S084", step, "Chào Đại lý thử nghiệm")
	}
	confirmed := `{"error":0,"data":{"message_id":"fixture-msg","group_id":"fixture-gmf"}}`
	responseBody = confirmed
	if ok, err := send(0); !ok || err != nil {
		t.Fatalf("first delivery = %t, %v", ok, err)
	}
	if ok, err := send(0); ok || err != nil || calls != 1 {
		t.Fatalf("duplicate delivery = %t, %v, requests = %d", ok, err, calls)
	}
	responseBody = `{"error":-213,"message":"fixture rejection"}`
	if ok, err := send(1); ok || err == nil || err.Error() != "offer_zalo_rejected (-213)" {
		t.Fatalf("rejection = %t, %v", ok, err)
	}
	responseBody = confirmed
	if ok, err := send(1); !ok || err != nil {
		t.Fatalf("retry after rejection = %t, %v", ok, err)
	}
	networkError = errors.New("fixture transport loss")
	if ok, err := send(2); ok || err == nil || err.Error() != "offer_zalo_outcome_unknown" {
		t.Fatalf("uncertain delivery = %t, %v", ok, err)
	}
	networkError = nil
	if ok, err := send(2); ok || err != nil || calls != 4 {
		t.Fatalf("retry after transport loss = %t, %v, requests = %d", ok, err, calls)
	}
	if err := db.DB.Model(&campaign).Update("status", "paused").Error; err != nil {
		t.Fatal(err)
	}
	campaign.Status = "active" // Keep the sender's stale snapshot.
	if ok, err := send(3); ok || !errors.Is(err, errOfferDestinationChanged) || calls != 4 {
		t.Fatalf("send after pause = %t, %v, requests = %d", ok, err, calls)
	}
}
