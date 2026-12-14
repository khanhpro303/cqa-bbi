package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	deliveryCreationPollTimeout = 20 * time.Second
	deliveryCreationOverlap     = 2 * time.Minute
	deliveryCreationReconcile   = 30 * time.Minute
)

type deliveryListCreationFetcher interface {
	DeliveryListsForCreation(ctx context.Context, since, until time.Time) ([]map[string]any, error)
}

func (f *cloudifyFetcher) DeliveryListsForCreation(ctx context.Context, since, until time.Time) ([]map[string]any, error) {
	return f.client.SearchCreatedDeliveryListHeaders(ctx, since, until)
}

func (w *Watcher) pollDeliveryListCreations(ctx context.Context, fetcher Fetcher, tenantID string, watch models.CloudifyOrderWatch, now time.Time) error {
	headers, ok := fetcher.(deliveryListCreationFetcher)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, deliveryCreationPollTimeout)
	defer cancel()
	var campaigns []models.Campaign
	if err := w.DB.WithContext(ctx).Select("follow_up").
		Where("tenant_id = ? AND status = ? AND JSON_UNQUOTE(JSON_EXTRACT(follow_up, '$.trigger')) = ?", tenantID, "active", KindDeliveryListCreated).
		Find(&campaigns).Error; err != nil {
		return fmt.Errorf("load active internal delivery campaigns: %w", err)
	}
	since, enabled := deliveryCreationCutoff(campaigns, watch.DeliveryCreationLastOKAt, now)
	if !enabled {
		return nil
	}
	rows, err := headers.DeliveryListsForCreation(ctx, since, now)
	if err != nil {
		return err
	}

	events := newDeliveryListCreations(tenantID, rows, since, now)
	var inserted int64
	err = w.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(events) > 0 {
			res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "dedup_key"}}, DoNothing: true}).
				CreateInBatches(&events, 200)
			if res.Error != nil {
				return res.Error
			}
			inserted = res.RowsAffected
		}
		return tx.Model(&models.CloudifyOrderWatch{}).
			Where("tenant_id = ? AND (delivery_creation_last_ok_at IS NULL OR delivery_creation_last_ok_at < ?)", tenantID, now).
			Update("delivery_creation_last_ok_at", now).Error
	})
	if err == nil && inserted > 0 && w.OnDeliveryListCreated != nil {
		w.OnDeliveryListCreated()
	}
	return err
}

func deliveryCreationCutoff(campaigns []models.Campaign, lastOK *time.Time, now time.Time) (time.Time, bool) {
	var firstActive time.Time
	for _, campaign := range campaigns {
		if campaign.FollowUp == nil || campaign.FollowUp.ActiveSince == nil {
			continue
		}
		started := *campaign.FollowUp.ActiveSince
		if firstActive.IsZero() || started.Before(firstActive) {
			firstActive = started
		}
	}
	if firstActive.IsZero() || firstActive.After(now) {
		return time.Time{}, false
	}

	since := now.Add(-deliveryWindow)
	if firstActive.After(since) {
		since = firstActive
	}
	// Reconcile the full window twice an hour for Cloudify transactions that
	// committed after the usual overlap. The unique event key makes rescans safe.
	if lastOK != nil && !lastOK.After(now) && lastOK.Truncate(deliveryCreationReconcile).Equal(now.Truncate(deliveryCreationReconcile)) {
		overlap := lastOK.Add(-deliveryCreationOverlap)
		if overlap.After(since) {
			since = overlap
		}
	}
	// Odoo emits UTC timestamps at second precision.
	return since.UTC().Truncate(time.Second), true
}

func newDeliveryListCreations(tenantID string, rows []map[string]any, since, observedAt time.Time) []models.CloudifyOrderEvent {
	events := make([]models.CloudifyOrderEvent, 0, len(rows))
	for _, row := range rows {
		listID, _ := asInt64(row["id"])
		created, ok := ListTime(textValue(row["create_date"]))
		if listID <= 0 || !ok || created.Before(since) || created.After(observedAt) {
			continue
		}
		key := fmt.Sprintf("%s|delivery|%s|%d", tenantID, KindDeliveryListCreated, listID)
		sum := sha256.Sum256([]byte(key))
		events = append(events, models.CloudifyOrderEvent{
			ID: pkg.NewUUID(), TenantID: tenantID, DedupKey: hex.EncodeToString(sum[:]),
			Kind: KindDeliveryListCreated, Source: SourcePoll, OrderID: listID,
			OrderDate: created.UTC().Format(time.RFC3339), DeliveryListCode: truncate(textValue(row["name"]), 64),
			DeliveryStatus: DeliverySkipped, DeliveryNote: "internal_follow_up_only", CreatedAt: observedAt,
		})
	}
	return events
}
