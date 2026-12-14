package cloudifyorders

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The internal "new delivery list" notice can carry what is on the list.
// The staff write the whole message in the CRM campaign; CRM only fills in
// the variables below.
//
// List variables fill in once. A template line that holds any customer
// variable is repeated once per customer on the list, in the list's order.
var (
	internalDeliveryListVariables = []string{
		"{so_bang_ke}", "{ngay}", "{so_khach}", "{so_don}", "{tong_gia_tri}", "{tong_tien_thu}", "{danh_sach_ma_khach}",
	}
	internalDeliveryCustomerVariables = []string{
		"{ma_khach}", "{ten_khach}", "{so_don_khach}", "{ma_don_khach}", "{gia_tri_khach}", "{tien_thu_khach}",
	}
)

const (
	// internalDeliveryMaxRunes matches the campaign text limit.
	internalDeliveryMaxRunes = 1800
	// internalDeliveryValueWait is how long a notice waits for order values
	// Cloudify could not return before it is sent with what is known.
	internalDeliveryValueWait = 30 * time.Minute
	// internalDeliveryLiveLookups bounds the Cloudify order reads of one notice.
	internalDeliveryLiveLookups = 40
)

// InternalDeliveryVariables lists every variable of the internal notice.
func InternalDeliveryVariables() []string {
	return slices.Concat(internalDeliveryListVariables, internalDeliveryCustomerVariables)
}

// needsDeliveryListContent reports whether the template uses anything beyond
// the list number and date, so the list must be read from Cloudify.
func needsDeliveryListContent(template string) bool {
	for _, variable := range followUpVariable.FindAllString(template, -1) {
		if variable != "{so_bang_ke}" && variable != "{ngay}" {
			return true
		}
	}
	return false
}

// deliveryListCustomer is one customer's part of a delivery list.
type deliveryListCustomer struct {
	Code, Name string
	// Orders are the distinct order codes, or the slip code when Cloudify
	// did not say which order a slip came from.
	Orders []string
	// Value sums the known order values; Unknown counts the orders without one.
	Value   float64
	Unknown int
	// Collect sums SO_TIEN_PHAI_THU, the money to collect on delivery.
	Collect float64
}

type deliveryListSummary struct {
	Customers []deliveryListCustomer
	Orders    int
	Value     float64
	Unknown   int
	Collect   float64
	// Unread counts order codes whose value neither the snapshots nor
	// Cloudify returned, so a later attempt may still find them.
	Unread int
}

// summarizeDeliveryList groups list lines per customer. An order shipped on
// two slips of the same list counts once. values maps order codes to their
// Cloudify order value.
func summarizeDeliveryList(lines []DeliveryLine, values map[string]float64) deliveryListSummary {
	var summary deliveryListSummary
	index := map[string]int{}
	seen := map[string]bool{}
	for _, line := range lines {
		code := strings.TrimSpace(line.Customer)
		if code == "" {
			code = strings.TrimSpace(line.CustomerMA)
		}
		key := code
		if key == "" {
			key = "#" + strconv.FormatInt(line.CustomerID, 10)
		}
		at, ok := index[key]
		if !ok {
			at = len(summary.Customers)
			index[key] = at
			summary.Customers = append(summary.Customers, deliveryListCustomer{Code: code, Name: strings.TrimSpace(line.Name)})
		}
		customer := &summary.Customers[at]
		if customer.Name == "" {
			customer.Name = strings.TrimSpace(line.Name)
		}
		customer.Collect += line.Amount
		summary.Collect += line.Amount

		order := strings.TrimSpace(line.OrderCode)
		if order == "" {
			order = strings.TrimSpace(line.SlipCode)
		}
		if order == "" {
			order = "#" + strconv.FormatInt(line.ID, 10)
		}
		if seen[key+"|"+order] {
			continue
		}
		seen[key+"|"+order] = true
		customer.Orders = append(customer.Orders, order)
		summary.Orders++
		if value, known := values[strings.TrimSpace(line.OrderCode)]; known && line.OrderCode != "" {
			customer.Value += value
			summary.Value += value
		} else {
			customer.Unknown++
			summary.Unknown++
		}
	}
	return summary
}

// formatDeliveryValue shows a value that may miss some orders.
func formatDeliveryValue(value float64, unknown, orders int) string {
	switch {
	case unknown == 0:
		return FormatVND(value)
	case unknown >= orders:
		return "chưa rõ"
	default:
		return fmt.Sprintf("%s (chưa tính %d đơn)", FormatVND(value), unknown)
	}
}

// renderInternalDelivery fills the internal notice. With a summary, lines
// holding customer variables repeat per customer; when the message would be
// too long, the last customers are left out and counted on a closing line.
func renderInternalDelivery(template string, event models.CloudifyOrderEvent, summary *deliveryListSummary) string {
	list := []string{"{so_bang_ke}", event.DeliveryListCode, "{ngay}", FormatListDate(event.OrderDate)}
	if summary == nil {
		return strings.TrimSpace(strings.NewReplacer(list...).Replace(template))
	}
	codes := make([]string, 0, len(summary.Customers))
	for _, customer := range summary.Customers {
		if customer.Code != "" {
			codes = append(codes, customer.Code)
		}
	}
	list = append(list,
		"{so_khach}", strconv.Itoa(len(summary.Customers)),
		"{so_don}", strconv.Itoa(summary.Orders),
		"{tong_gia_tri}", formatDeliveryValue(summary.Value, summary.Unknown, summary.Orders),
		"{tong_tien_thu}", FormatVND(summary.Collect),
		"{danh_sach_ma_khach}", strings.Join(codes, ", "),
	)
	listReplacer := strings.NewReplacer(list...)
	render := func(shown int) string {
		var out []string
		for _, line := range strings.Split(template, "\n") {
			if !slices.ContainsFunc(internalDeliveryCustomerVariables, func(v string) bool { return strings.Contains(line, v) }) {
				out = append(out, listReplacer.Replace(line))
				continue
			}
			for _, customer := range summary.Customers[:shown] {
				out = append(out, listReplacer.Replace(strings.NewReplacer(
					"{ma_khach}", customer.Code,
					"{ten_khach}", customer.Name,
					"{so_don_khach}", strconv.Itoa(len(customer.Orders)),
					"{ma_don_khach}", strings.Join(customer.Orders, ", "),
					"{gia_tri_khach}", formatDeliveryValue(customer.Value, customer.Unknown, len(customer.Orders)),
					"{tien_thu_khach}", FormatVND(customer.Collect),
				).Replace(line)))
			}
			if hidden := len(summary.Customers) - shown; hidden > 0 {
				out = append(out, fmt.Sprintf("… và %d khách khác", hidden))
			}
		}
		return strings.TrimSpace(strings.Join(out, "\n"))
	}
	for shown := len(summary.Customers); shown > 0; shown-- {
		if body := render(shown); utf8.RuneCountInString(body) <= internalDeliveryMaxRunes {
			return body
		}
	}
	return render(0)
}

// errDeliveryListEmpty means Cloudify has no lines on the list yet.
var errDeliveryListEmpty = errors.New("delivery list has no lines yet")

// deliveryListSummary reads the list's current lines and the value of each
// order on it: first from the order watcher's snapshots, then from Cloudify.
func (r *FollowUpRunner) deliveryListSummary(ctx context.Context, event models.CloudifyOrderEvent) (*deliveryListSummary, error) {
	lines, err := r.deliveryListLines(ctx, event.TenantID, event.OrderID)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, errDeliveryListEmpty
	}
	var codes []string
	for _, line := range lines {
		if code := strings.TrimSpace(line.OrderCode); code != "" {
			codes = append(codes, code)
		}
	}
	slices.Sort(codes)
	codes = slices.Compact(codes)
	values := map[string]float64{}
	if len(codes) > 0 {
		var snapshots []models.CloudifyOrderSnapshot
		if err := r.db.WithContext(ctx).Select("order_code", "total").
			Where("tenant_id = ? AND order_code IN ?", event.TenantID, codes).Find(&snapshots).Error; err != nil {
			return nil, err
		}
		for _, snapshot := range snapshots {
			values[snapshot.OrderCode] = snapshot.Total
		}
	}
	var missing []string
	for _, code := range codes {
		if _, ok := values[code]; !ok {
			missing = append(missing, code)
		}
	}
	if len(missing) > 0 && r.orderValues != nil {
		live, _ := r.orderValues(ctx, event.TenantID, missing[:min(len(missing), internalDeliveryLiveLookups)])
		for code, value := range live {
			values[code] = value
		}
	}
	summary := summarizeDeliveryList(lines, values)
	for _, code := range codes {
		if _, ok := values[code]; !ok {
			summary.Unread++
		}
	}
	return &summary, nil
}

// cloudifyDeliveryListLines reads one list's lines from Cloudify.
func (r *FollowUpRunner) cloudifyDeliveryListLines(ctx context.Context, tenantID string, listID int64) ([]DeliveryLine, error) {
	if listID <= 0 {
		return nil, errors.New("delivery list id missing")
	}
	fetcher, err := r.newFetcher(tenantID)
	if err != nil {
		return nil, err
	}
	rows, err := fetcher.client.SearchDeliveryLists(ctx, pkg.DeliveryListFilter{ListID: listID})
	if err != nil {
		return nil, err
	}
	lines := ParseDeliveryLists(rows)
	return slices.DeleteFunc(lines, func(line DeliveryLine) bool { return line.ListID != listID }), nil
}

// cloudifyOrderValues reads order values from Cloudify one order at a time.
// It is best effort: orders it cannot read are left out.
func (r *FollowUpRunner) cloudifyOrderValues(ctx context.Context, tenantID string, codes []string) (map[string]float64, error) {
	fetcher, err := r.newFetcher(tenantID)
	if err != nil {
		return nil, err
	}
	values := map[string]float64{}
	var failures error
	for _, code := range codes {
		if ctx.Err() != nil {
			return values, ctx.Err()
		}
		rows, err := fetcher.client.SearchCustomEndpointWithBodyContext(ctx, fetcher.endpoint, map[string]any{"SO_DON_HANG": code})
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		for _, row := range rows {
			if order, ok := ParseOrder(row); ok && strings.EqualFold(order.Code, code) {
				values[code] = order.Total
				break
			}
		}
	}
	return values, failures
}
