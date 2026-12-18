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

type carrierPickupLine struct {
	persistedDeliveryLine
	ShipmentID string `json:"carrier_shipment_id"`
}

type carrierPickupGuardKey struct{}

type carrierPickupGuard struct {
	eligible   func(models.DropshipShipment) bool
	newFetcher func(string) (Fetcher, error)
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
	// A snapshot saved without the ERP customer cannot name the customer:
	// Cloudify can.
	if fetcher != nil && (len(orders) == 0 || len(orders) == 1 && orders[0].CustomerERPID == 0 && strings.TrimSpace(orders[0].CustomerERPLabel) == "") {
		rows, err := fetchWithContext(ctx, func() ([]map[string]any, error) { return fetcher.ByCode(code) })
		if err != nil {
			return LinkedOrder{}, false, err
		}
		var fetched []LinkedOrder
		for _, raw := range rows {
			order, ok := ParseOrder(raw)
			if ok && strings.EqualFold(strings.TrimSpace(order.Code), code) {
				fetched = append(fetched, LinkedOrder{
					ID: order.ID, Code: order.Code, CustomerCode: order.CustomerCode, CustomerName: order.CustomerName,
					CustomerERPLabel: order.CustomerERPLabel, CustomerERPID: order.CustomerERPID,
					Date: order.Date, Cancelled: NormalizeStatus(order.Status) == "3",
				})
			}
		}
		if len(fetched) > 0 {
			orders = fetched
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
	switch {
	case err == nil:
		order.CustomerMA = strings.TrimSpace(ma)
	case !errors.Is(err, errCustomerMAUnresolved):
		return LinkedOrder{}, false, err // a failed read: ask again later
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
// carries the order: TB3 is then the order's delivery notice. A line names
// the order, or only its export slip when Cloudify could not tell the order
// then; the order's known slips (packing notices, slip lookups) match those.
func OrderOnDeliveryList(ctx context.Context, database *gorm.DB, tenantID, code string, now time.Time) (bool, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return false, nil
	}
	slips, err := orderExportSlipCodes(ctx, database, tenantID, code)
	if err != nil {
		return false, err
	}
	observed := database.Where("CAST(UPPER(order_code) AS BINARY) = ?", strings.ToUpper(code))
	if len(slips) > 0 {
		codes := make([]string, 0, len(slips))
		for slip := range slips {
			codes = append(codes, slip)
		}
		observed = observed.Or("order_code = '' AND CAST(UPPER(slip_code) AS BINARY) IN ?", codes)
	}
	var line models.CloudifyDeliverySnapshot
	err = database.WithContext(ctx).Select("line_id").
		Where("tenant_id = ? AND updated_at >= ?", tenantID, now.Add(-deliveryListLookback)).
		Where(observed).Take(&line).Error
	switch {
	case err == nil:
		return true, nil
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return false, err
	}

	patterns := []string{deliveryFieldPattern("ma_don", code)}
	for slip := range slips {
		patterns = append(patterns, deliveryFieldPattern("phieu_xuat", slip))
	}
	match := database.Where("delivery_data LIKE ?", patterns[0])
	for _, pattern := range patterns[1:] {
		match = match.Or("delivery_data LIKE ?", pattern)
	}
	var events []models.CloudifyOrderEvent
	if err := database.WithContext(ctx).Select("id", "kind", "delivery_data").
		Where("tenant_id = ? AND kind IN ? AND created_at >= ?", tenantID, deliveryListKinds, now.Add(-deliveryListLookback)).
		Where(match).Limit(50).Find(&events).Error; err != nil {
		return false, err
	}
	for _, event := range events {
		for _, line := range DeliveryEventLines(event) {
			orderCode := strings.TrimSpace(line.OrderCode)
			if strings.EqualFold(orderCode, code) {
				return true, nil
			}
			if orderCode == "" && slips[strings.ToUpper(strings.TrimSpace(line.SlipCode))] {
				return true, nil
			}
		}
	}
	return false, nil
}

// orderExportSlipCodes are the export slips CQA saw for the order, in upper
// case: from packing notices and from saved slip lookups.
func orderExportSlipCodes(ctx context.Context, database *gorm.DB, tenantID, code string) (map[string]bool, error) {
	codes := map[string]bool{}
	add := func(value string) {
		if value = strings.ToUpper(strings.TrimSpace(value)); value != "" && len(codes) < 20 {
			codes[value] = true
		}
	}
	var packed []string
	if err := database.WithContext(ctx).Model(&models.CloudifyOrderEvent{}).
		Where("tenant_id = ? AND order_code = ? AND export_slip_codes IS NOT NULL AND export_slip_codes <> ''", tenantID, code).
		Limit(20).Pluck("export_slip_codes", &packed).Error; err != nil {
		return nil, err
	}
	for _, joined := range packed {
		for _, slip := range strings.Split(joined, ",") {
			add(slip)
		}
	}
	var saved []string
	if err := database.WithContext(ctx).Model(&models.CloudifyOrderExportSnapshot{}).
		Where("tenant_id = ? AND order_code = ?", tenantID, code).Limit(5).Pluck("export_slips", &saved).Error; err != nil {
		return nil, err
	}
	for _, data := range saved {
		var slips []ExportSlip
		if json.Unmarshal([]byte(data), &slips) == nil {
			for _, slip := range slips {
				add(slip.Code)
			}
		}
	}
	return codes, nil
}

// deliveryFieldPattern finds a stored delivery line field holding value.
func deliveryFieldPattern(field, value string) string {
	quoted, _ := json.Marshal(value)
	return `%"` + field + `":` + likeEscape(string(quoted)) + `%`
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
		ExactMA: order.CustomerMA,
	}
	data, _ := json.Marshal([]carrierPickupLine{{persistedDeliveryLine: line, ShipmentID: pickup.ShipmentID}})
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
	if result.RowsAffected == 0 {
		var existing models.CloudifyOrderEvent
		err := database.WithContext(ctx).Where("tenant_id = ? AND dedup_key = ?", tenantID, event.DedupKey).Take(&existing).Error
		return existing, false, err
	}
	return event, true, nil
}

// carrierPickupSkipReason rechecks the delivery list, shipment phase and
// exact ERP customer before either Zalo transport sends TB3.2.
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
	var lines []carrierPickupLine
	if err := json.Unmarshal([]byte(event.DeliveryData), &lines); err != nil || len(lines) != 1 ||
		lines[0].ShipmentID == "" || lines[0].ExactMA == "" {
		return "missing_carrier_binding", nil
	}
	guard, _ := ctx.Value(carrierPickupGuardKey{}).(carrierPickupGuard)
	if guard.eligible == nil {
		return "", errors.New("shipping inbox phase check unavailable")
	}
	var shipment models.DropshipShipment
	err = database.WithContext(ctx).Where("tenant_id = ? AND id = ?", event.TenantID, lines[0].ShipmentID).Take(&shipment).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "missing_shipment", nil
	}
	if err != nil {
		return "", err
	}
	if !guard.eligible(shipment) {
		return "shipment_no_longer_in_transit", nil
	}
	if shipment.OrderCode != event.OrderCode || strings.TrimSpace(shipment.CustomerCode) != lines[0].ExactMA {
		return "shipment_order_changed", nil
	}
	current, found, err := FindLinkedOrder(ctx, database, event.TenantID, event.OrderCode, nil)
	if err != nil {
		return "", err
	}
	if !found || (!current.Cancelled && current.CustomerERPLabel == "" && current.CustomerERPID == 0) {
		if guard.newFetcher == nil {
			return "", errors.New("cannot recheck the current Cloudify order")
		}
		fetcher, err := guard.newFetcher(event.TenantID)
		if err != nil {
			return "", err
		}
		current, found, err = FindLinkedOrder(ctx, database, event.TenantID, event.OrderCode, fetcher)
		if err != nil {
			return "", err
		}
	}
	switch {
	case !found || current.ID != event.OrderID || current.Code != event.OrderCode:
		return "order_code_changed", nil
	case current.Cancelled:
		return "order_cancelled", nil
	case current.CustomerMA != lines[0].ExactMA:
		return "order_customer_changed", nil
	}
	routed, err := exactOrderCustomerMA(ctx, database, event)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(routed) != lines[0].ExactMA {
		return "order_customer_changed", nil
	}
	return "", nil
}
