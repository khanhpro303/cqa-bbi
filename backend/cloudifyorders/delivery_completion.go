package cloudifyorders

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// observeDeliveryLists records header states in the same transaction as the
// line changes and outbox. Only an already observed list can complete.
func observeDeliveryLists(ctx context.Context, tx *gorm.DB, tenantID string, rows []map[string]any, seeding bool, now time.Time) (map[int64]string, error) {
	statuses := make(map[int64]string, len(rows))
	for _, row := range rows {
		id, _ := asInt64(row["id"])
		status := strings.ToUpper(textValue(row["TRANG_THAI"]))
		if status == "HOÀN THÀNH" {
			status = deliveryListCompleted
		}
		if id > 0 && status != "" {
			statuses[id] = truncate(status, 32)
		}
	}
	if len(statuses) == 0 {
		return nil, nil
	}
	ids := slices.Sorted(maps.Keys(statuses))
	previous := make(map[int64]models.CloudifyDeliveryListSnapshot, len(ids))
	for start := 0; start < len(ids); start += snapshotChunk {
		var snapshots []models.CloudifyDeliveryListSnapshot
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND list_id IN ?", tenantID, ids[start:min(start+snapshotChunk, len(ids))]).
			Order("list_id ASC").Find(&snapshots).Error; err != nil {
			return nil, err
		}
		for _, snapshot := range snapshots {
			previous[snapshot.ListID] = snapshot
		}
	}
	completed := make(map[int64]string)
	updates := make([]models.CloudifyDeliveryListSnapshot, 0, len(ids))
	for _, id := range ids {
		prior, known := previous[id]
		if prior.SeenAt.After(now) {
			continue
		}
		status := statuses[id]
		if !seeding && known && prior.Status != deliveryListCompleted && status == deliveryListCompleted {
			completed[id] = prior.Status
		}
		updates = append(updates, models.CloudifyDeliveryListSnapshot{TenantID: tenantID, ListID: id, Status: status, SeenAt: now})
	}
	if len(updates) == 0 {
		return completed, nil
	}
	err := tx.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "list_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"status", "seen_at"}),
	}).CreateInBatches(&updates, 200).Error
	return completed, err
}
