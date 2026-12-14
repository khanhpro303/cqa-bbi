package cloudifyorders

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestInternalDeliveryFollowUpUsesCloudifyCreationTime(t *testing.T) {
	active := time.Date(2026, 12, 14, 8, 30, 0, 125, time.UTC)
	config := models.CampaignFollowUpConfig{
		Trigger: KindDeliveryListCreated, ActiveSince: &active, InternalGroupID: "900",
	}
	if err := ValidateFollowUpConfig(&config, "Bảng kê {so_bang_ke} lập ngày {ngay}"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFollowUpConfig(&config, "{khach_hang}"); err == nil {
		t.Fatal("accepted a customer variable for an internal notice")
	}
	scheduled := config
	scheduled.Days, scheduled.Time = 1, "09:00"
	if err := ValidateFollowUpConfig(&scheduled, "{so_bang_ke}"); err == nil {
		t.Fatal("accepted a delayed internal notice")
	}
	observed := active.Add(10 * time.Second)
	if due := followUpDueAt(config, observed); !due.Equal(observed) {
		t.Fatalf("due = %v, want detection time %v", due, observed)
	}
	for _, test := range []struct {
		name, created string
		observed      time.Time
		want          bool
	}{
		{"before activation", "2026-12-14 08:29:59", observed, false},
		{"unverified creation", "2026-12-14", observed, false},
		{"activation second", "2026-12-14 08:30:00", observed, true},
		{"after activation", "2026-12-14T08:30:05Z", observed, true},
		{"observed before activation", "2026-12-14 08:30:00", active.Add(-time.Second), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := models.CloudifyOrderEvent{Kind: KindDeliveryListCreated, OrderDate: test.created, CreatedAt: test.observed}
			if got := deliveryListCreatedDuringCampaign(config, event); got != test.want {
				t.Fatalf("creation eligible = %t, want %t", got, test.want)
			}
		})
	}
}

func TestInternalDeliveryFollowUpImmediatelyDeduplicatesCampaigns(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignFollowUpEvent{},
		&models.CampaignFollowUpDelivery{}, &models.Channel{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "tenant"
	if err := database.Create(&models.Tenant{ID: tenant, Name: tenant, Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	active := now.Add(-time.Minute)
	setSetting(t, database, tenant, KeyDeliveryWatchEnabled, "true")
	setSetting(t, database, tenant, KeyDeliveryNotifyEnabled, "false")
	channel := models.Channel{
		ID: "staff-oa", TenantID: tenant, Name: "Staff OA", ChannelType: "zalo_oa", ExternalID: "8",
		IsActive: true, CredentialsEncrypted: []byte("local-test-fixture"), Metadata: "{}",
	}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}

	// The first two campaigns point to the same group. The third is separate.
	for index, group := range []string{"900", "900", "901"} {
		campaign := models.Campaign{
			ID: fmt.Sprintf("campaign-%d", index), TenantID: tenant, ChannelID: channel.ID, Status: "active",
			MessageText: "BKGH mới {so_bang_ke} ngày {ngay}",
			FollowUp:    &models.CampaignFollowUpConfig{Trigger: KindDeliveryListCreated, ActiveSince: &active, InternalGroupID: group},
		}
		if err := database.Create(&campaign).Error; err != nil {
			t.Fatal(err)
		}
	}
	events := []models.CloudifyOrderEvent{
		{ID: "existing", TenantID: tenant, DedupKey: "existing", Kind: KindDeliveryListCreated, OrderID: 1,
			OrderDate: active.Add(-time.Second).Format(time.RFC3339), DeliveryListCode: "BKGH-CU", CreatedAt: now, DeliveryStatus: DeliverySkipped},
		{ID: "first", TenantID: tenant, DedupKey: "first", Kind: KindDeliveryListCreated, OrderID: 2,
			OrderDate: now.Add(-time.Second).Format(time.RFC3339), DeliveryListCode: "BKGH-MOI", CreatedAt: now, DeliveryStatus: DeliverySkipped},
		{ID: "later-slip", TenantID: tenant, DedupKey: "later-slip", Kind: KindDeliveryStarted, OrderID: 2,
			OrderDate: now.Format(time.RFC3339), DeliveryListCode: "BKGH-MOI", CreatedAt: now, DeliveryStatus: DeliverySkipped},
	}
	if err := database.Create(&events).Error; err != nil {
		t.Fatal(err)
	}
	runner := NewFollowUpRunner(database, "", nil)
	calls := map[string]int{}
	runner.SendInternalDelivery = func(_ context.Context, channel models.Channel, group, deliveryID, message string) (string, error) {
		calls[group]++
		if channel.ID != "staff-oa" || len(deliveryID) != 64 ||
			message != "BKGH mới BKGH-MOI ngày "+now.Add(-time.Second).In(vietnamTime).Format("02/01/2006") {
			t.Errorf("unexpected send to channel %s group %s: %q (%s)", channel.ID, group, message, deliveryID)
		}
		if group == "901" {
			return "", &PersonalNoticeDeliveryUncertain{Err: errors.New("test: provider outcome unknown")}
		}
		return "tracked-message", nil
	}
	for _, at := range []time.Time{now, now.Add(time.Minute), now.Add(10 * time.Minute)} {
		if err := runner.tick(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 2 || calls["900"] != 1 || calls["901"] != 1 {
		t.Fatalf("expected one send to each group and no uncertain resend, got %v", calls)
	}
	var jobs []models.CampaignFollowUpDelivery
	if err := database.Order("campaign_id").Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[0].Status != followUpSent || jobs[1].Reason != "duplicate_destination" ||
		jobs[2].Status != followUpUnknown || jobs[0].DeliveryListCode != "BKGH-MOI" || !jobs[0].DueAt.Equal(now) {
		t.Fatalf("unexpected delivery history: %+v", jobs)
	}
}
