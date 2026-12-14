package cloudifyorders

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestDeliveryCreationUsesERPCreateDate(t *testing.T) {
	active := time.Date(2026, 12, 14, 1, 0, 0, 500000000, time.UTC)
	now := active.Add(5 * time.Minute)
	campaigns := []models.Campaign{{FollowUp: &models.CampaignFollowUpConfig{ActiveSince: &active}}}
	cutoff, enabled := deliveryCreationCutoff(campaigns, nil, now)
	if !enabled || !cutoff.Equal(active.Truncate(time.Second)) {
		t.Fatalf("activation cutoff: got %v, enabled=%t", cutoff, enabled)
	}
	rows := []map[string]any{
		{"id": int64(1), "name": "OLD", "create_date": "2026-12-13 03:10:00", "write_date": "2026-12-14 01:05:00"},
		{"id": int64(2), "name": "NO-CREATE-DATE", "THOI_GIAN_LAP": "2026-12-14 01:05:00"},
		{"id": int64(3), "name": "BKGH012", "create_date": "2026-12-14 01:01:00"},
		{"id": int64(4), "name": "FUTURE", "create_date": "2026-12-15 01:05:00"},
	}
	events := newDeliveryListCreations("tenant", rows, cutoff, now)
	if len(events) != 1 || events[0].OrderID != 3 || events[0].DeliveryListCode != "BKGH012" ||
		events[0].OrderDate != "2026-12-14T01:01:00Z" || !events[0].CreatedAt.Equal(now) ||
		events[0].DeliveryStatus != DeliverySkipped || events[0].InternbotDraftStatus != "" {
		t.Fatalf("unexpected internal events: %+v", events)
	}
	recapture := newDeliveryListCreations("tenant", rows, cutoff, now.Add(time.Minute))
	otherTenant := newDeliveryListCreations("other", rows, cutoff, now)
	if recapture[0].DedupKey != events[0].DedupKey || otherTenant[0].DedupKey == events[0].DedupKey {
		t.Fatal("creation dedup must be stable by tenant and list ID")
	}
}

func TestDeliveryCreationPeriodicallyReconcilesLateCommits(t *testing.T) {
	boundary := time.Date(2026, 12, 14, 1, 30, 0, 0, time.UTC)
	oldActivation := boundary.Add(-2 * deliveryWindow)
	lastOK := boundary.Add(-time.Minute)
	campaigns := []models.Campaign{{FollowUp: &models.CampaignFollowUpConfig{ActiveSince: &oldActivation}}}

	regularPoll := boundary.Add(-30 * time.Second)
	if cutoff, enabled := deliveryCreationCutoff(campaigns, &lastOK, regularPoll); !enabled || !cutoff.Equal(lastOK.Add(-deliveryCreationOverlap)) {
		t.Fatalf("ordinary poll should use overlap: got %v, enabled=%t", cutoff, enabled)
	}
	if cutoff, enabled := deliveryCreationCutoff(campaigns, &lastOK, boundary); !enabled || !cutoff.Equal(boundary.Add(-deliveryWindow)) {
		t.Fatalf("crossing the reconciliation boundary should reopen the bounded window: got %v, enabled=%t", cutoff, enabled)
	}
	newActivation := boundary.Add(-time.Hour)
	campaigns[0].FollowUp.ActiveSince = &newActivation
	if cutoff, enabled := deliveryCreationCutoff(campaigns, &lastOK, boundary); !enabled || !cutoff.Equal(newActivation) {
		t.Fatalf("reconciliation should still respect activation: got %v, enabled=%t", cutoff, enabled)
	}
}

type creationWatchFixture struct {
	fakeDeliveryFetcher
	headers    []map[string]any
	headerErr  error
	headerFrom []time.Time
}

func (f *creationWatchFixture) DeliveryListsForCreation(_ context.Context, since, _ time.Time) ([]map[string]any, error) {
	f.headerFrom = append(f.headerFrom, since)
	return f.headers, f.headerErr
}

func TestDeliveryCreationWatchSeedsCustomersAndRetriesHeaderFailure(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.Campaign{}); err != nil {
		t.Fatal(err)
	}
	const tenantID = "delivery-team"
	active := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	now := active.Add(time.Minute)
	setSetting(t, database, tenantID, KeyDeliveryWatchEnabled, "true")
	setSetting(t, database, tenantID, KeyDeliveryEndpoint, "giao_hang_bang_ke/search")
	campaign := models.Campaign{ID: "delivery-campaign", TenantID: tenantID, Status: "active", FollowUp: &models.CampaignFollowUpConfig{
		Trigger: KindDeliveryListCreated, ActiveSince: &active, InternalGroupID: "group-1",
	}}
	if err := database.Create(&campaign).Error; err != nil {
		t.Fatal(err)
	}
	fetcher := &creationWatchFixture{headers: []map[string]any{
		{"id": int64(11), "name": "BKGH11", "create_date": "2026-12-14 01:00:30"},
	}}
	wakeCount := 0
	watcher := &Watcher{
		DB: database, owner: "watcher", Now: func() time.Time { return now },
		NewFetcher: func(string) (Fetcher, error) { return fetcher, nil }, OnDeliveryListCreated: func() { wakeCount++ },
	}
	watcher.Tick(t.Context(), tenantID)
	initial := events(t, database, tenantID)
	if len(initial) != 1 || initial[0].Kind != KindDeliveryListCreated || initial[0].OrderID != 11 || wakeCount != 1 {
		t.Fatalf("first customer seed must still capture a post-activation header: events=%+v, wakes=%d", initial, wakeCount)
	}

	now = now.Add(4 * time.Minute)
	fetcher.headerErr = errors.New("header read temporarily unavailable")
	watcher.Tick(t.Context(), tenantID)
	watch, err := LoadWatch(database, tenantID)
	if err != nil || watch.DeliveryLastOKAt == nil || !watch.DeliveryLastOKAt.Equal(now) ||
		watch.DeliveryCreationLastOKAt == nil || !watch.DeliveryCreationLastOKAt.Equal(active.Add(time.Minute)) {
		t.Fatalf("header failure must not advance its watermark or block the customer scan: watch=%+v err=%v", watch, err)
	}

	now = now.Add(time.Minute)
	fetcher.headerErr = nil
	fetcher.headers = append(fetcher.headers, map[string]any{"id": int64(12), "name": "BKGH12", "create_date": "2026-12-14 01:04:00"})
	watcher.Tick(t.Context(), tenantID)
	recovered := events(t, database, tenantID)
	if len(recovered) != 2 || recovered[1].Kind != KindDeliveryListCreated || recovered[1].OrderID != 12 || wakeCount != 2 ||
		len(fetcher.headerFrom) != 3 || !fetcher.headerFrom[2].Equal(active) {
		t.Fatalf("expected one new event after retry and no repeat: events=%+v, wakes=%d, scans=%v", recovered, wakeCount, fetcher.headerFrom)
	}
}
