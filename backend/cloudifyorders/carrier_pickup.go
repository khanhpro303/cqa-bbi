package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TB3.2. An order that leaves with a carrier (booked through Goship or a
// direct carrier) is on no delivery list (BKGH), so TB3 never fires for it.
// When the shipping inbox sees the carrier pick the parcel up, it hands the
// order over here and the notice goes through the TB3 outbox: the same
// switches, recipients (OA groups, personal Zalo, Internbot drafts) and
// history, rendered from the TB3.2 template.

// SourceCarrier marks events raised by the shipping inbox.
const SourceCarrier = "carrier"

// carrierPickupStatus is the delivery status a TB3.2 notice shows as
// {trang_thai_giao}: the parcel is on its way.
const carrierPickupStatus = "DANG_GIAO"

// deliveryListLookback bounds how far back a delivery list line counts as
// the order's delivery (TB3 then already told the customer).
const deliveryListLookback = 45 * 24 * time.Hour

// LinkedOrder is the Cloudify order a code names, as CQA reads it.
type LinkedOrder struct {
	ID               int64
	Code             string
	CustomerCode     string
	CustomerName     string
	CustomerERPLabel string
	CustomerERPID    int64
	Date             string
	Cancelled        bool
	// CustomerMA is the order customer's exact ERP account, "" when it
	// cannot be told.
	CustomerMA string
}

// CarrierPickup is one parcel a carrier picked up for a Cloudify order.
type CarrierPickup struct {
	// ShipmentID is the shipping inbox's parcel: one notice per parcel.
	ShipmentID   string
	Carrier      string
	TrackingCode string
	TrackingURL  string
}

// ErrOrderAmbiguous: more than one Cloudify order answers to the code.
var ErrOrderAmbiguous = errors.New("several Cloudify orders have this code")

// FindLinkedOrder reads the Cloudify order with this code: from the orders
// the watcher has seen, else from Cloudify through fetcher (nil skips it).
// found is false when no order has the code.
func FindLinkedOrder(ctx context.Context, database *gorm.DB, tenantID, code string, fetcher Fetcher) (LinkedOrder, bool, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 64 {
		return LinkedOrder{}, false, nil
	}
	var snapshots []models.CloudifyOrderSnapshot
	if err := database.WithContext(ctx).Where("tenant_id = ? AND order_code = ?", tenantID, code).
		Limit(3).Find(&snapshots).Error; err != nil {
		return LinkedOrder{}, false, err
	}
	var orders []LinkedOrder
	for _, snapshot := range snapshots {
		if strings.EqualFold(strings.TrimSpace(snapshot.OrderCode), code) {
			orders = append(orders, LinkedOrder{
				ID: snapshot.OrderID, Code: snapshot.OrderCode, CustomerCode: snapshot.CustomerCode,
				CustomerERPLabel: snapshot.CustomerERPLabel, CustomerERPID: snapshot.CustomerERPID,
				Date: snapshot.OrderDate, Cancelled: NormalizeStatus(snapshot.Status) == "3",
			})
		}
	}
	if len(orders) == 0 && fetcher != nil {
		rows, err := fetchWithContext(ctx, func() ([]map[string]any, error) { return fetcher.ByCode(code) })
		if err != nil {
			return LinkedOrder{}, false, err
		}
		for _, raw := range rows {
			order, ok := ParseOrder(raw)
			if ok && strings.EqualFold(strings.TrimSpace(order.Code), code) {
				orders = append(orders, LinkedOrder{
					ID: order.ID, Code: order.Code, CustomerCode: order.CustomerCode, CustomerName: order.CustomerName,
					CustomerERPLabel: order.CustomerERPLabel, CustomerERPID: order.CustomerERPID,
					Date: order.Date, Cancelled: NormalizeStatus(order.Status) == "3",
				})
			}
		}
	}
	switch len(orders) {
	case 0:
		return LinkedOrder{}, false, nil
	case 1:
	default:
		return LinkedOrder{}, false, ErrOrderAmbiguous
	}
	order := orders[0]
	ma, err := exactOrderCustomerMA(ctx, database, models.CloudifyOrderEvent{
		TenantID: tenantID, CustomerERPID: order.CustomerERPID, CustomerERPLabel: order.CustomerERPLabel,
	})
	if err == nil {
		order.CustomerMA = strings.TrimSpace(ma)
	}
	if order.CustomerName == "" && order.CustomerMA != "" {
		var customer models.CachedCustomer
		if database.WithContext(ctx).Select("ho_va_ten").
			Where("tenant_id = ? AND CAST(TRIM(ma) AS BINARY) = CAST(? AS BINARY)", tenantID, order.CustomerMA).
			Take(&customer).Error == nil {
			order.CustomerName = strings.TrimSpace(customer.HO_VA_TEN)
		}
	}
	return order, true, nil
}

// OrderOnDeliveryList reports whether a recent delivery list (BKGH) line
// carries the order: TB3 is then the order's delivery notice.
func OrderOnDeliveryList(ctx context.Context, database *gorm.DB, tenantID, code string, now time.Time) (bool, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return false, nil
	}
	quoted, _ := json.Marshal(code)
	pattern := `%"ma_don":` + likeEscape(string(quoted)) + `%`
	var events []models.CloudifyOrderEvent
	if err := database.WithContext(ctx).Select("id", "kind", "delivery_data").
		Where("tenant_id = ? AND kind IN ? AND created_at >= ? AND delivery_data LIKE ?",
			tenantID, deliveryListKinds, now.Add(-deliveryListLookback), pattern).
		Limit(20).Find(&events).Error; err != nil {
		return false, err
	}
	for _, event := range events {
		for _, line := range DeliveryEventLines(event) {
			if strings.EqualFold(strings.TrimSpace(line.OrderCode), code) {
				return true, nil
			}
		}
	}
	return false, nil
}

func likeEscape(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

// QueueCarrierPickup stores the TB3.2 notice of a parcel in the outbox.
// Each parcel stores one notice; created is false when it already has one.
func QueueCarrierPickup(ctx context.Context, database *gorm.DB, tenantID string, order LinkedOrder, pickup CarrierPickup, now time.Time) (models.CloudifyOrderEvent, bool, error) {
	if strings.TrimSpace(pickup.ShipmentID) == "" || strings.TrimSpace(order.Code) == "" {
		return models.CloudifyOrderEvent{}, false, errors.New("carrier pickup needs a parcel and an order")
	}
	line := persistedDeliveryLine{
		DeliveryLine: DeliveryLine{
			OrderCode: order.Code, Customer: order.CustomerCode, CustomerID: order.CustomerERPID, Name: order.CustomerName,
			Carrier: strings.TrimSpace(pickup.Carrier), Status: carrierPickupStatus,
			TrackingCode: truncate(strings.TrimSpace(pickup.TrackingCode), 100), TrackingURL: truncate(strings.TrimSpace(pickup.TrackingURL), 500),
		},
		ExactMA: order.CustomerERPLabel,
	}
	data, _ := json.Marshal([]persistedDeliveryLine{line})
	sum := sha256.Sum256([]byte(tenantID + "|delivery|" + KindDeliveryCarrier + "|" + pickup.ShipmentID))
	event := models.CloudifyOrderEvent{
		ID: pkg.NewUUID(), TenantID: tenantID, DedupKey: hex.EncodeToString(sum[:]),
		Kind: KindDeliveryCarrier, Source: SourceCarrier, OrderID: order.ID, OrderCode: truncate(order.Code, 64),
		CustomerCode: truncate(order.CustomerCode, 64), CustomerName: truncate(order.CustomerName, 255),
		CustomerERPLabel: order.CustomerERPLabel, CustomerERPID: order.CustomerERPID,
		Status: carrierPickupStatus, OrderDate: truncate(order.Date, 32), DeliveryData: string(data),
		DeliveryStatus: DeliveryPending, CreatedAt: now,
	}
	if event.CustomerCode != "" || event.CustomerERPID > 0 || event.CustomerERPLabel != "" {
		// Personal Zalo customer groups and Internbot supervisor groups.
		event.InternbotDraftStatus = DeliveryPending
	}
	result := database.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "dedup_key"}}, DoNothing: true}).Create(&event)
	if result.Error != nil {
		return models.CloudifyOrderEvent{}, false, result.Error
	}
	return event, result.RowsAffected == 1, nil
}

// carrierPickupSkipReason re-checks a TB3.2 notice before it is sent: an
// order put on a delivery list since is told about by TB3.
func carrierPickupSkipReason(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, now time.Time) (string, error) {
	if event.Kind != KindDeliveryCarrier {
		return "", nil
	}
	onList, err := OrderOnDeliveryList(ctx, database, event.TenantID, event.OrderCode, now)
	if err != nil {
		return "", err
	}
	if onList {
		return "on_delivery_list", nil
	}
	return "", nil
}
