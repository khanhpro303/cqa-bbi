package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	approvalPending  = "1"
	approvalApproved = "2"
)

func approvalStatus(row map[string]any) string {
	switch value := firstString(row, "TRANG_THAI_DUYET"); {
	case value == approvalPending || strings.EqualFold(value, "Chưa duyệt"):
		return approvalPending
	case value == approvalApproved || strings.EqualFold(value, "Đã duyệt"):
		return approvalApproved
	}
	return ""
}

func becameApproved(before Previous, order Order) bool {
	return before.ApprovalStatus == approvalPending && order.ApprovalStatus == approvalApproved &&
		NormalizeStatus(order.Status) != "3"
}

func newOrderProgressEvent(tenantID string, order Order, kind, source string, now time.Time) models.CloudifyOrderEvent {
	// A customer gets each milestone once per ERP order, even if it is
	// unapproved and approved again or Cloudify returns multiple slips.
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", tenantID, order.ID, kind))))
	return models.CloudifyOrderEvent{
		ID: pkg.NewUUID(), TenantID: tenantID, DedupKey: key, Kind: kind, Source: source,
		OrderID: order.ID, OrderCode: truncate(order.Code, 64), CustomerCode: truncate(order.CustomerCode, 64),
		CustomerERPLabel: order.CustomerERPLabel, CustomerERPID: order.CustomerERPID,
		CustomerName: truncate(order.CustomerName, 255), Status: truncate(order.Status, 16),
		OrderDate: truncate(order.Date, 32), Total: order.Total, DeliveryStatus: DeliveryPending,
		InternbotDraftStatus: DeliveryPending, CreatedAt: now,
	}
}

// The sales order REST search can omit TRANG_THAI_DUYET. Read only that
// field by ERP ID using the same authenticated order model as delivery dates.
func readMissingApprovalStatuses(ctx context.Context, fetcher Fetcher, tenantID string, rows []map[string]any) map[int64]string {
	cloudify, ok := fetcher.(*cloudifyFetcher)
	if !ok {
		return nil
	}
	var ids []int64
	requested := make(map[int64]bool)
	for _, row := range rows {
		id, ok := asInt64(row["id"])
		if ok && id > 0 && !requested[id] && approvalStatus(row) == "" {
			ids = append(ids, id)
			requested[id] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	statuses := make(map[int64]string)
	for batch := range slices.Chunk(ids, 500) {
		raw, err := cloudify.client.CallKW(ctx, "account.ex.don.dat.hang", "read",
			[]any{batch, []string{"TRANG_THAI_DUYET"}}, nil)
		if err != nil {
			log.Printf("[cloudify-orders] tenant %s could not read approval status: %v", tenantID, err)
			break
		}
		var approvedRows []map[string]any
		if err := json.Unmarshal(raw, &approvedRows); err != nil {
			log.Printf("[cloudify-orders] tenant %s invalid approval status response: %v", tenantID, err)
			break
		}
		for _, row := range approvedRows {
			id, ok := asInt64(row["id"])
			if ok && requested[id] {
				statuses[id] = approvalStatus(row)
			}
		}
	}
	return statuses
}
