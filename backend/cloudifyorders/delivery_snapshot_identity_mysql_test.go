package cloudifyorders

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestIngestDeliveriesBackfillsLegacySnapshotIdentityWithoutEvents(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CloudifyOrderExportSnapshot{}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 7, 30, 0, 0, time.UTC)
	firstSeen := now.Add(-14 * 24 * time.Hour)
	tenant := "dealer"
	rows := []map[string]any{deliveryList(5, "BKGH01212", "2026-12-18 06:00:00",
		deliveryLine(11, "XK0001", "DH0001", "S148 - Biker 176", 2773, "2026-12-18 06:15:00"),
	)}
	line := ParseDeliveryLists(rows)[0]

	// This models a seeded snapshot from before delivery identity was stored.
	if err := database.Create(&models.CloudifyDeliverySnapshot{
		TenantID: tenant, LineID: line.ID, ListID: line.ListID, ListCode: line.ListCode,
		CustomerCode: line.Customer, CustomerERPID: line.CustomerID, Status: line.Status,
		Fingerprint: line.Fingerprint, FirstSeenAt: firstSeen, UpdatedAt: firstSeen,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.CloudifyDeliveryListSnapshot{
		TenantID: tenant, ListID: line.ListID, Status: deliveryListCompleted, SeenAt: firstSeen,
	}).Error; err != nil {
		t.Fatal(err)
	}

	result, err := IngestDeliveries(t.Context(), database, tenant, rows, SourcePoll, DiffOptions{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if result.Stored != 0 || len(result.Events) != 0 {
		t.Fatalf("identity backfill became a semantic change: %+v", result)
	}

	var got models.CloudifyDeliverySnapshot
	if err := database.Where("tenant_id = ? AND line_id = ?", tenant, line.ID).First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.OrderCode != "DH0001" || got.SlipCode != "XK0001" {
		t.Fatalf("identity was not backfilled: %+v", got)
	}
	if !got.FirstSeenAt.Equal(firstSeen) {
		t.Fatalf("first_seen_at changed: got %s want %s", got.FirstSeenAt, firstSeen)
	}
	if !got.UpdatedAt.Equal(now) {
		t.Fatalf("updated_at does not represent last observation: got %s want %s", got.UpdatedAt, now)
	}
	if onList, err := OrderOnDeliveryList(t.Context(), database, tenant, "dh0001", now); err != nil || !onList {
		t.Fatalf("seeded delivery without an outbox event did not block TB3.2: %v %v", onList, err)
	}
	var eventCount int64
	if err := database.Model(&models.CloudifyOrderEvent{}).Where("tenant_id = ?", tenant).Count(&eventCount).Error; err != nil {
		t.Fatal(err)
	}
	if eventCount != 0 {
		t.Fatalf("identity backfill emitted %d delivery events", eventCount)
	}
}
