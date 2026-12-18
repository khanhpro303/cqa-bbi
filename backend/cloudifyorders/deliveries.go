package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Delivery lists (Cloudify "Bảng kê giao hàng", BKGH). When the warehouse
// puts a customer's export slip on a list, the goods are leaving for
// delivery. The watcher diffs list lines the same way it diffs orders and
// writes delivery_* events into the same outbox, so they are delivered by
// the same senders (Zalo OA groups, personal Zalo) as order notices.

// Delivery event kinds.
const (
	// KindDeliveryListCreated is reserved for CRM notifications to internal staff groups.
	KindDeliveryListCreated = "delivery_created"
	// KindDeliveryStarted: a customer's goods appeared on a delivery list.
	KindDeliveryStarted = "delivery_started"
	// KindDeliveryCompleted: the delivery list moved to completed.
	KindDeliveryCompleted = "delivery_completed"
	// KindDeliveryStatus: the status of a delivery list line changed (for
	// example delivered, or delivery failed).
	KindDeliveryStatus = "delivery_status"
	// KindDeliveryCarrier (TB3.2): a carrier picked up an order that is on
	// no delivery list, so the customer follows the carrier's tracking code.
	// The shipping inbox (dropship) raises it; see carrier_pickup.go.
	KindDeliveryCarrier = "delivery_carrier"
)

// DeliveryKinds lists the delivery event kinds in display order.
var DeliveryKinds = []string{KindDeliveryStarted, KindDeliveryCarrier, KindDeliveryCompleted, KindDeliveryStatus}

// deliveryListKinds are the kinds a delivery list (BKGH) line raises.
var deliveryListKinds = []string{KindDeliveryStarted, KindDeliveryCompleted, KindDeliveryStatus}

// IsDeliveryKind reports whether kind is a delivery list event.
func IsDeliveryKind(kind string) bool {
	return slices.Contains(DeliveryKinds, kind)
}

const deliveryListCompleted = "HOAN_THANH"

// Resolve ties when several milestones enter the outbox in the same poll.
const milestoneDeliveryOrder = "CASE kind WHEN 'order_approved' THEN 0 WHEN 'order_packed' THEN 1 WHEN 'delivery_started' THEN 2 WHEN 'delivery_carrier' THEN 2 WHEN 'delivery_completed' THEN 3 ELSE -1 END ASC"

// deliveryWindow is how far back a poll looks for list or line activity.
const deliveryWindow = 3 * 24 * time.Hour

// deliveryStatusNames are Cloudify's list and line statuses.
var deliveryStatusNames = map[string]string{
	"CHO_GIAO":            "Chờ giao",
	"DANG_GIAO":           "Đang giao",
	"DA_GIAO":             "Đã giao",
	deliveryListCompleted: "Hoàn thành",
	"KHONG_THANH_CONG":    "Giao không thành công",
}

// DeliveryStatusName returns the Vietnamese label of a list or line status.
func DeliveryStatusName(code string) string {
	code = strings.TrimSpace(code)
	if name, ok := deliveryStatusNames[strings.ToUpper(code)]; ok {
		return name
	}
	if code == "" {
		return "Không xác định"
	}
	return code
}

// DeliveryLine is one line of a delivery list: one export slip of one
// customer.
type DeliveryLine struct {
	ID         int64   `json:"line_id"`
	ListID     int64   `json:"list_id"`
	ListCode   string  `json:"so_bang_ke"`
	ListStatus string  `json:"trang_thai_bang_ke,omitempty"`
	ListDate   string  `json:"thoi_gian_lap,omitempty"`
	ListNote   string  `json:"dien_giai,omitempty"`
	Shipper    string  `json:"nguoi_giao,omitempty"`
	SlipID     int64   `json:"-"`
	SlipCode   string  `json:"phieu_xuat,omitempty"`
	OrderCode  string  `json:"ma_don,omitempty"`
	Customer   string  `json:"ma_khach_hang,omitempty"`
	CustomerID int64   `json:"-"`
	Name       string  `json:"ten_khach_hang,omitempty"`
	Phone      string  `json:"-"`
	Address    string  `json:"dia_chi_giao_hang,omitempty"`
	Amount     float64 `json:"so_tien_phai_thu"`
	Collected  float64 `json:"so_tien_thu_thuc_te,omitempty"`
	Note       string  `json:"ghi_chu,omitempty"`
	Status     string  `json:"trang_thai,omitempty"`
	Carrier    string  `json:"nha_van_chuyen,omitempty"`
	CreatedAt  string  `json:"-"`
	// TrackingCode and TrackingURL: the carrier's code and tracking page of
	// a TB3.2 notice (KindDeliveryCarrier); empty on delivery list lines.
	TrackingCode string `json:"ma_van_don,omitempty"`
	TrackingURL  string `json:"link_theo_doi,omitempty"`

	Fingerprint string `json:"-"`

	ListCompletedAt string `json:"-"`
	CustomerMA      string `json:"-"`
	previousStatus  *string
}

// persistedDeliveryLine keeps routing and transition metadata private.
// Older events without this metadata remain readable.
type persistedDeliveryLine struct {
	DeliveryLine
	SlipID         int64   `json:"phieu_xuat_id,omitempty"`
	ExactMA        string  `json:"exact_customer_ma,omitempty"`
	PreviousStatus *string `json:"previous_line_status,omitempty"`
}

// ParseDeliveryLists flattens list rows in the REST document's shape (a list
// with its lines under BANG_KE_GIAO_HANG_CHI_TIET) into lines. Lines without
// a numeric id are dropped.
func ParseDeliveryLists(rows []map[string]any) []DeliveryLine {
	var out []DeliveryLine
	for _, list := range rows {
		listID, _ := asInt64(list["id"])
		_, shipperCode := many2one(list["NGUOI_VAN_CHUYEN"])
		shipper := textValue(list["TEN_NGUOI_VAN_CHUYEN"])
		if shipper == "" {
			shipper = shipperCode
		}
		head := DeliveryLine{
			ListID: listID, ListCode: textValue(list["name"]), ListStatus: textValue(list["TRANG_THAI"]),
			ListDate: textValue(list["THOI_GIAN_LAP"]), ListCompletedAt: textValue(list["NGAY_HOAN_THANH"]),
			ListNote: textValue(list["DIEN_GIAI"]), Shipper: shipper,
		}
		lines, _ := list["BANG_KE_GIAO_HANG_CHI_TIET"].([]any)
		for _, raw := range lines {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			id, ok := asInt64(m["id"])
			if !ok || id <= 0 {
				continue
			}
			line := head
			line.ID = id
			line.SlipID, line.SlipCode = many2one(m["SO_PHIEU_XUAT"])
			line.OrderCode = textValue(m["SO_DON_HANG"])
			var label string
			line.CustomerID, label = many2one(m["MA_KHACH_HANG"])
			if label == "" {
				label = textValue(m["MA_KHACH_HANG"])
			}
			line.Customer = customerCode(label)
			if _, direct := m["MA_KHACH_HANG"].(string); direct {
				line.CustomerMA = label
			}
			line.Name = textValue(m["TEN_KHACH_HANG"])
			line.Phone = textValue(m["DIEN_THOAI"])
			line.Address = textValue(m["DIA_CHI_GIAO_HANG"])
			line.Amount, _ = asFloat(m["SO_TIEN_PHAI_THU"])
			line.Collected, _ = asFloat(m["SO_TIEN_THU_THUC_TE"])
			line.Note = textValue(m["GHI_CHU"])
			line.Status = textValue(m["TRANG_THAI"])
			line.Carrier = textValue(m["TEN_VAN_CHUYEN"])
			line.CreatedAt = textValue(m["create_date"])
			line.Fingerprint = line.fingerprint()
			out = append(out, line)
		}
	}
	return out
}

// fingerprint covers what the customer could be told about. The order code
// is a best-effort lookup and the dates move on every edit, so neither is
// part of it.
func (l DeliveryLine) fingerprint() string {
	data, _ := json.Marshal([]any{l.ListID, l.ListCode, l.Shipper, l.SlipID, l.SlipCode, l.CustomerID, l.Customer,
		l.Name, l.Address, l.Amount, l.Collected, l.Note, l.Status, l.Carrier})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// DeliveryChange groups one customer's lines affected by a list milestone
// or by the same line status change in one poll.
type DeliveryChange struct {
	Kind       string
	PrevStatus string
	Lines      []DeliveryLine
	// FollowUpOnly records a transition for a CRM campaign without a second
	// immediate Cloudify notification.
	FollowUpOnly bool
	prevPrints   []string
}

// DiffDeliveries compares fetched lines with their snapshots. Lines whose
// fingerprint changed are returned in updates; the ones worth telling the
// customer about are grouped per list, customer and kind in changes.
func DiffDeliveries(prev map[int64]Previous, lines []DeliveryLine, opts DiffOptions) (changes []DeliveryChange, updates []DeliveryLine) {
	failedOrders := failedOrdersOnCompletedLists(lines, opts.completedDeliveryLists)
	seen := map[int64]bool{}
	index := map[string]int{}
	addChange := func(kind, priorStatus, status string, line DeliveryLine, before Previous, followUpOnly bool) {
		key := strings.Join([]string{kind, strconv.FormatInt(line.ListID, 10), deliveryCustomerKey(line), strings.ToUpper(status), strconv.FormatBool(followUpOnly)}, "|")
		if kind == KindDeliveryStatus {
			line.previousStatus = &priorStatus
		}
		i, ok := index[key]
		if !ok {
			i = len(changes)
			index[key] = i
			changes = append(changes, DeliveryChange{Kind: kind, PrevStatus: priorStatus, FollowUpOnly: followUpOnly})
		}
		changes[i].Lines = append(changes[i].Lines, line)
		changes[i].prevPrints = append(changes[i].prevPrints, before.Fingerprint)
	}
	for _, line := range lines {
		if seen[line.ID] {
			continue
		}
		seen[line.ID] = true
		before, known := prev[line.ID]
		if !opts.observedAt.IsZero() && before.UpdatedAt.After(opts.observedAt) {
			continue
		}
		fingerprintChanged := !known || before.Fingerprint != line.Fingerprint
		if fingerprintChanged {
			updates = append(updates, line)
		}
		if opts.Seeding {
			continue
		}
		canIdentify := deliveryCustomerKey(line) != "" && (line.OrderCode != "" || line.SlipCode != "")
		if prior, finished := opts.completedDeliveryLists[line.ListID]; finished {
			failed := deliveryLineFailed(line)
			if !failed && !failedOrders[deliveryLineOrderKey(line)] && canIdentify {
				addChange(KindDeliveryCompleted, prior, deliveryListCompleted, line, before, false)
			}
			if opts.notifyDeliveryCompleted && (!known || !failed) {
				if opts.followUpDeliveryStatus && known && fingerprintChanged && !strings.EqualFold(before.Status, line.Status) {
					addChange(KindDeliveryStatus, before.Status, line.Status, line, before, true)
				}
				continue
			}
		} else if opts.followUpDeliveryCompletion && known && canIdentify &&
			followUpStatusCode(KindDeliveryStatus, line.ListStatus) == deliveryListCompleted &&
			followUpStatusCode(KindDeliveryStatus, before.Status) != "DA_GIAO" &&
			followUpStatusCode(KindDeliveryStatus, line.Status) == "DA_GIAO" {
			// A correction after the list was closed is a new follow-up
			// milestone. The ordinary header completion notice still fires once.
			addChange(KindDeliveryCompleted, before.Status, deliveryListCompleted, line, before, true)
		}
		if !fingerprintChanged {
			continue
		}
		switch {
		case !known:
			if isBefore(line.CreatedAt, opts.CreatedCutoff) || addedBefore(line.CreatedAt, opts.FreshAfter) {
				continue
			}
			addChange(KindDeliveryStarted, "", line.Status, line, before, false)
		case !strings.EqualFold(before.Status, line.Status):
			addChange(KindDeliveryStatus, before.Status, line.Status, line, before, false)
		}
	}
	return changes, updates
}

func deliveryCustomerKey(line DeliveryLine) string {
	if line.CustomerID > 0 {
		return "id:" + strconv.FormatInt(line.CustomerID, 10)
	}
	if line.CustomerMA != "" {
		return line.CustomerMA
	}
	return strings.TrimSpace(line.Customer)
}

func deliveryLineFailed(line DeliveryLine) bool {
	status := strings.ToUpper(strings.TrimSpace(line.Status))
	return status == "KHONG_THANH_CONG" || status == "GIAO KHÔNG THÀNH CÔNG"
}

type deliveryListOrder struct {
	list     int64
	customer string
	order    string
}

func deliveryLineOrderKey(line DeliveryLine) deliveryListOrder {
	return deliveryListOrder{line.ListID, deliveryCustomerKey(line), strings.ToUpper(strings.TrimSpace(line.OrderCode))}
}

func failedOrdersOnCompletedLists(lines []DeliveryLine, completed map[int64]string) map[deliveryListOrder]bool {
	failed := map[deliveryListOrder]bool{}
	if len(completed) == 0 {
		return failed
	}
	for _, line := range lines {
		if _, finished := completed[line.ListID]; finished && line.OrderCode != "" && deliveryLineFailed(line) {
			failed[deliveryLineOrderKey(line)] = true
		}
	}
	return failed
}

// deliveryDedupKey identifies the transitions of a change, so a repeated
// ingest of the same rows stores no second event.
func deliveryDedupKey(tenantID string, change DeliveryChange) string {
	if change.Kind == KindDeliveryCompleted && !change.FollowUpOnly {
		first := change.Lines[0]
		key := fmt.Sprintf("%s|delivery|%s|%d|%s", tenantID, change.Kind, first.ListID, deliveryCustomerKey(first))
		sum := sha256.Sum256([]byte(key))
		return hex.EncodeToString(sum[:])
	}
	parts := make([]string, 0, len(change.Lines))
	for i, line := range change.Lines {
		parts = append(parts, fmt.Sprintf("%d:%s:%s", line.ID, change.prevPrints[i], line.Fingerprint))
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(tenantID + "|delivery|" + change.Kind + "|" + strings.Join(parts, ",")))
	return hex.EncodeToString(sum[:])
}

// deliveryEvent builds the outbox row of one change.
func deliveryEvent(tenantID, source string, change DeliveryChange, now time.Time) models.CloudifyOrderEvent {
	first := change.Lines[0]
	status := first.Status
	if change.Kind == KindDeliveryCompleted {
		status = deliveryListCompleted
	}
	total := 0.0
	for _, line := range change.Lines {
		total += line.Amount
	}
	persisted := make([]persistedDeliveryLine, 0, len(change.Lines))
	for _, line := range change.Lines {
		persisted = append(persisted, persistedDeliveryLine{
			DeliveryLine: line, SlipID: line.SlipID, ExactMA: line.CustomerMA, PreviousStatus: line.previousStatus,
		})
	}
	data, _ := json.Marshal(persisted)
	event := models.CloudifyOrderEvent{
		ID: pkg.NewUUID(), TenantID: tenantID, DedupKey: deliveryDedupKey(tenantID, change),
		Kind: change.Kind, Source: source, OrderID: first.ListID,
		OrderCode:    truncate(strings.Join(deliveryOrderCodes(change.Lines), ", "), 64),
		CustomerCode: truncate(first.Customer, 64), CustomerERPID: first.CustomerID,
		CustomerName: truncate(first.Name, 255), PrevStatus: truncate(strings.ToUpper(change.PrevStatus), 16),
		Status: truncate(strings.ToUpper(status), 16), OrderDate: truncate(first.ListDate, 32),
		Total: math.Round(total), DeliveryListCode: truncate(first.ListCode, 64), DeliveryData: string(data),
		DeliveryStatus: DeliveryPending, CreatedAt: now,
	}
	if change.FollowUpOnly {
		event.DeliveryStatus = DeliverySkipped
		event.DeliveryNote = "covered_by_delivery_completed"
		if change.Kind == KindDeliveryCompleted {
			event.DeliveryNote = "follow_up_delivery_corrected"
		}
	}
	if event.CustomerCode != "" || event.CustomerERPID > 0 {
		// Personal Zalo customer groups and Internbot supervisor groups.
		if !change.FollowUpOnly {
			event.InternbotDraftStatus = DeliveryPending
		}
	}
	return event
}

// deliveryOrderCodes lists the order codes of lines, or their export slip
// codes when Cloudify did not say which order a slip came from.
func deliveryOrderCodes(lines []DeliveryLine) []string {
	return distinct(lines, func(l DeliveryLine) string {
		if l.OrderCode != "" {
			return l.OrderCode
		}
		return l.SlipCode
	})
}

func distinct(lines []DeliveryLine, value func(DeliveryLine) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range lines {
		v := strings.TrimSpace(value(line))
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// IngestDeliveries diffs raw delivery list rows against the stored line
// snapshots, then stores the new snapshots and one outbox event per change
// in a single transaction. Repeating it with the same rows is harmless.
func IngestDeliveries(ctx context.Context, database *gorm.DB, tenantID string, rows []map[string]any, source string, opts DiffOptions, now time.Time) (IngestResult, error) {
	lines := ParseDeliveryLists(rows)
	result := IngestResult{Fetched: len(lines)}
	if len(rows) == 0 {
		return result, nil
	}
	opts.observedAt = now
	err := database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		opts.completedDeliveryLists, err = observeDeliveryLists(ctx, tx, tenantID, rows, opts.Seeding, now)
		if err != nil {
			return err
		}
		prev, err := loadDeliveryPrevious(ctx, tx, tenantID, lines)
		if err != nil {
			return err
		}
		changes, updates := DiffDeliveries(prev, lines, opts)
		// Refresh every observed line, including unchanged legacy snapshots that
		// predate the order/slip identity columns. DiffDeliveries still decides
		// events from the previous fingerprint, so this backfill emits nothing.
		snapshots := make([]models.CloudifyDeliverySnapshot, 0, len(lines))
		seenLines := make(map[int64]struct{}, len(lines))
		for _, line := range lines {
			if prev[line.ID].UpdatedAt.After(now) {
				continue
			}
			if _, seen := seenLines[line.ID]; seen {
				continue
			}
			seenLines[line.ID] = struct{}{}
			snapshots = append(snapshots, models.CloudifyDeliverySnapshot{
				TenantID: tenantID, LineID: line.ID, ListID: line.ListID, ListCode: truncate(line.ListCode, 64),
				OrderCode: truncate(line.OrderCode, 64), SlipCode: truncate(line.SlipCode, 64),
				CustomerCode: truncate(line.Customer, 64), CustomerERPID: line.CustomerID,
				Status: truncate(strings.ToUpper(line.Status), 32), Fingerprint: line.Fingerprint,
				FirstSeenAt: now, UpdatedAt: now,
			})
		}
		if len(snapshots) > 0 {
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "line_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"list_id", "list_code", "order_code", "slip_code", "customer_code", "customer_erp_id", "status", "fingerprint", "updated_at"}),
			}).CreateInBatches(&snapshots, 200).Error; err != nil {
				return err
			}
		}
		result.Stored = len(updates)
		for _, change := range changes {
			event := deliveryEvent(tenantID, source, change, now)
			res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "dedup_key"}}, DoNothing: true}).Create(&event)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 1 {
				result.Events = append(result.Events, event)
			}
		}
		return nil
	})
	if err != nil {
		result.Stored = 0
		result.Events = nil
	}
	return result, err
}

func loadDeliveryPrevious(ctx context.Context, database *gorm.DB, tenantID string, lines []DeliveryLine) (map[int64]Previous, error) {
	prev := make(map[int64]Previous, len(lines))
	ids := make([]int64, 0, len(lines))
	for _, line := range lines {
		ids = append(ids, line.ID)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for start := 0; start < len(ids); start += snapshotChunk {
		end := min(start+snapshotChunk, len(ids))
		var rows []models.CloudifyDeliverySnapshot
		if err := database.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("line_id", "status", "fingerprint", "updated_at").
			Where("tenant_id = ? AND line_id IN ?", tenantID, ids[start:end]).Order("line_id ASC").Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			prev[row.LineID] = Previous{
				Status: row.Status, Fingerprint: row.Fingerprint, UpdatedAt: row.UpdatedAt,
			}
		}
	}
	return prev, nil
}

// deliveryFreshness is how long after a line was added to a list the
// customer may still be told it is on its way. The watch normally sees a
// line within minutes; an older line was missed (the watch was off or
// Cloudify could not be read) and the goods may have arrived already.
const deliveryFreshness = 6 * time.Hour

// deliveryDiffOptions mirrors diffOptions for the delivery list watch.
func deliveryDiffOptions(watch models.CloudifyOrderWatch, now time.Time) DiffOptions {
	if watch.DeliverySeededAt == nil {
		return DiffOptions{Seeding: true}
	}
	return DiffOptions{CreatedCutoff: watch.DeliverySeededAt.AddDate(0, 0, -1), FreshAfter: now.Add(-deliveryFreshness)}
}

// addedBefore reports whether a line's create_date (Odoo UTC) is before
// fresh. An unreadable date counts as fresh.
func addedBefore(created string, fresh time.Time) bool {
	if fresh.IsZero() {
		return false
	}
	t, ok := ListTime(created)
	return ok && t.Before(fresh)
}

// DeliveryEventLines returns the lines stored with a delivery event.
func DeliveryEventLines(event models.CloudifyOrderEvent) []DeliveryLine {
	var persisted []persistedDeliveryLine
	if strings.TrimSpace(event.DeliveryData) != "" {
		_ = json.Unmarshal([]byte(event.DeliveryData), &persisted)
	}
	lines := make([]DeliveryLine, 0, len(persisted))
	for _, stored := range persisted {
		stored.DeliveryLine.SlipID = stored.SlipID
		stored.DeliveryLine.CustomerMA = stored.ExactMA
		stored.DeliveryLine.previousStatus = stored.PreviousStatus
		lines = append(lines, stored.DeliveryLine)
	}
	return lines
}

// renderDelivery fills a delivery template. Values that differ per line are
// joined; empty values render as empty text.
func renderDelivery(tpl string, event models.CloudifyOrderEvent) string {
	lines := DeliveryEventLines(event)
	codes := deliveryOrderCodes(lines)
	if len(codes) == 0 && event.OrderCode != "" {
		codes = []string{event.OrderCode}
	}
	join := func(value func(DeliveryLine) string) string { return strings.Join(distinct(lines, value), ", ") }
	status := DeliveryStatusName(event.Status)
	replacer := strings.NewReplacer(
		"{ma_don}", strings.Join(codes, ", "),
		"{khach_hang}", event.CustomerName,
		"{so_bang_ke}", event.DeliveryListCode,
		"{phieu_xuat}", join(func(l DeliveryLine) string { return l.SlipCode }),
		"{nha_van_chuyen}", join(func(l DeliveryLine) string { return l.Carrier }),
		"{ma_van_don}", join(func(l DeliveryLine) string { return l.TrackingCode }),
		"{link_theo_doi}", join(func(l DeliveryLine) string { return l.TrackingURL }),
		"{nguoi_giao}", join(func(l DeliveryLine) string { return l.Shipper }),
		"{dia_chi}", join(func(l DeliveryLine) string { return l.Address }),
		"{tien_thu}", FormatVND(event.Total),
		"{tong_tien}", FormatVND(event.Total),
		"{trang_thai_giao}", status,
		"{trang_thai}", status,
		"{trang_thai_cu}", DeliveryStatusName(event.PrevStatus),
		"{ngay}", FormatListDate(event.OrderDate),
	)
	return strings.TrimSpace(replacer.Replace(tpl))
}

var vietnamTime = time.FixedZone("ICT", 7*3600)

// ListTime reads a delivery list's THOI_GIAN_LAP: Odoo sends datetimes in
// UTC as "2006-01-02 15:04:05". The result is in Vietnam time.
func ListTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t.In(vietnamTime), true
		}
	}
	return time.Time{}, false
}

// FormatListDate shows a list time as a Vietnam date, "02/01/2006".
func FormatListDate(value string) string {
	if t, ok := ListTime(value); ok {
		return t.Format("02/01/2006")
	}
	return FormatDate(value)
}

// FormatListTime shows a list time as "15:04 02/01/2006", Vietnam time.
func FormatListTime(value string) string {
	if t, ok := ListTime(value); ok {
		return t.Format("15:04 02/01/2006")
	}
	return FormatDate(value)
}

// DeliveryFetcher reads delivery lists from Cloudify.
type DeliveryFetcher interface {
	// DeliveryLists returns the lists with lines added or changed since,
	// in the REST document's shape. endpoint is the optional REST path.
	DeliveryLists(ctx context.Context, since, now time.Time, endpoint string) ([]map[string]any, error)
}

func (f *cloudifyFetcher) DeliveryLists(ctx context.Context, since, now time.Time, endpoint string) ([]map[string]any, error) {
	return FetchDeliveryLists(ctx, f.client, pkg.DeliveryListFilter{Since: since}, now, endpoint)
}

// FetchDeliveryLists reads delivery lists through the REST endpoint when one
// is configured, otherwise through JSON-RPC. REST rows get the order code of
// each export slip when Cloudify can tell.
func FetchDeliveryLists(ctx context.Context, client *pkg.CloudifyClient, filter pkg.DeliveryListFilter, now time.Time, endpoint string) ([]map[string]any, error) {
	endpoint = strings.Trim(strings.TrimSpace(endpoint), "/")
	if endpoint == "" {
		return client.SearchDeliveryLists(ctx, filter)
	}
	from := filter.Since
	if from.IsZero() {
		from = now.Add(-deliveryWindow)
	}
	rows, err := client.SearchCustomEndpointWithBodyContext(ctx, endpoint, map[string]any{
		"TU_NGAY": from.In(vietnamTime).Format("2006-01-02"), "DEN_NGAY": now.In(vietnamTime).Format("2006-01-02"),
	})
	if err != nil {
		return nil, err
	}
	var slipIDs []int64
	for _, list := range rows {
		lines, _ := list["BANG_KE_GIAO_HANG_CHI_TIET"].([]any)
		for _, raw := range lines {
			if m, ok := raw.(map[string]any); ok {
				if id, _ := many2one(m["SO_PHIEU_XUAT"]); id > 0 {
					slipIDs = append(slipIDs, id)
				}
			}
		}
	}
	orders := client.ExportSlipOrders(ctx, slipIDs)
	for _, list := range rows {
		lines, _ := list["BANG_KE_GIAO_HANG_CHI_TIET"].([]any)
		for _, raw := range lines {
			if m, ok := raw.(map[string]any); ok {
				if id, _ := many2one(m["SO_PHIEU_XUAT"]); orders[id] != "" {
					m["SO_DON_HANG"] = orders[id]
				}
			}
		}
	}
	return rows, nil
}

// many2one reads Cloudify's [id, "label"]; an empty reference is false.
func many2one(v any) (int64, string) {
	pair, ok := v.([]any)
	if !ok || len(pair) == 0 {
		return 0, ""
	}
	id, _ := asInt64(pair[0])
	label := ""
	if len(pair) > 1 {
		label, _ = pair[1].(string)
	}
	return id, strings.TrimSpace(label)
}

// textValue reads a Cloudify text field, where an empty value is false.
func textValue(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	}
	return ""
}
