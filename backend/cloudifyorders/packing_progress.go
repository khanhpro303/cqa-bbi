package cloudifyorders

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (w *Watcher) pollPackingProgress(ctx context.Context, fetcher *cloudifyFetcher, tenantID string, seededAt *time.Time, rows []map[string]any, now time.Time) (bool, error) {
	targets := make([]exportTarget, 0, len(rows))
	for _, row := range rows {
		if target, ok := parseExportTarget(row); ok {
			targets = append(targets, target)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, exportPollTimeout)
	defer cancel()
	matched, err := syncOrderExportSlips(ctx, w.DB, fetcher.client, tenantID, targets, now)
	if len(matched) == 0 {
		return err == nil, err
	}
	// An incomplete row can exclude its order while leaving validated rows
	// usable. Total read or write failures return no matches.
	saveErr := recordPackingProgress(ctx, w.DB, tenantID, targets, matched, seededAt, now)
	return saveErr == nil, errors.Join(err, saveErr)
}

func completedExportCodes(slips []ExportSlip) []string {
	var codes []string
	for _, slip := range slips {
		if !strings.EqualFold(slip.PostingStatus, "da_ghi_so") && !strings.EqualFold(slip.PostingStatus, "Đã ghi sổ") {
			continue
		}
		if slip.Type != "" && !strings.EqualFold(slip.Type, "BAN_HANG") {
			continue
		}
		codes = append(codes, slip.Code)
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

func recordPackingProgress(ctx context.Context, database *gorm.DB, tenantID string, targets []exportTarget, matched map[int64][]ExportSlip, seededAt *time.Time, now time.Time) error {
	orders := make(map[int64]Order, len(targets))
	for _, target := range targets {
		orders[target.order.ID] = target.order
	}
	ids := make([]int64, 0, len(matched))
	for id := range matched {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for batch := range slices.Chunk(ids, 200) {
		err := database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var snapshots []models.CloudifyOrderExportSnapshot
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("order_id", "order_code", "customer_code", "customer_erp_label", "customer_erp_id", "packed_observed", "checked_at").
				Where("tenant_id = ? AND order_id IN ?", tenantID, batch).Order("order_id ASC").Find(&snapshots).Error; err != nil {
				return err
			}
			for _, snapshot := range snapshots {
				if err := recordOrderPacked(tx, tenantID, orders[snapshot.OrderID], snapshot, matched[snapshot.OrderID], seededAt, now); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func recordOrderPacked(tx *gorm.DB, tenantID string, order Order, snapshot models.CloudifyOrderExportSnapshot, slips []ExportSlip, seededAt *time.Time, now time.Time) error {
	if snapshot.CheckedAt.After(now) || snapshot.OrderCode != order.Code || snapshot.CustomerCode != order.CustomerCode ||
		snapshot.CustomerERPLabel != order.CustomerERPLabel || snapshot.CustomerERPID != order.CustomerERPID {
		return nil
	}
	codes := completedExportCodes(slips)
	packed := len(codes) > 0
	if snapshot.PackedObserved != nil && (*snapshot.PackedObserved || !packed) {
		return nil
	}
	if packed && seededAt != nil && NormalizeStatus(order.Status) != "3" &&
		(snapshot.PackedObserved != nil || createdAfter(order.Date, *seededAt)) {
		event := newOrderProgressEvent(tenantID, order, KindOrderPacked, SourcePoll, now)
		event.ExportSlipCodes = strings.Join(codes, ", ")
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "dedup_key"}}, DoNothing: true}).Create(&event).Error; err != nil {
			return err
		}
	}
	return tx.Model(&models.CloudifyOrderExportSnapshot{}).
		Where("tenant_id = ? AND order_id = ?", tenantID, order.ID).Update("packed_observed", packed).Error
}

func createdAfter(date string, cutoff time.Time) bool {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, time.DateOnly, "02/01/2006"} {
		created, err := time.ParseInLocation(layout, date, vietnamTime)
		if err == nil {
			if layout == time.DateOnly || layout == "02/01/2006" {
				// Cloudify only supplied the business day. Match at the
				// available precision for orders first seen after seeding.
				y, m, d := cutoff.In(vietnamTime).Date()
				cutoff = time.Date(y, m, d, 0, 0, 0, 0, vietnamTime)
			}
			return !created.Before(cutoff)
		}
	}
	return false
}
