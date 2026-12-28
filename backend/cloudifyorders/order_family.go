package cloudifyorders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var orderFamilyCode = regexp.MustCompile(`^((?:DH|ĐH)[A-Z]*[0-9]+)(?:-([0-9]+))?$`)

// SplitOrderCode recognizes a sales order parent and its optional numeric suffix.
func SplitOrderCode(code string) (parent string, suffix uint64, ok bool) {
	match := orderFamilyCode.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(code)))
	if match == nil {
		return "", 0, false
	}
	if match[2] == "" {
		return match[1], 0, true
	}
	n, err := strconv.ParseUint(match[2], 10, 64)
	return match[1], n, err == nil && n > 0
}

var (
	ErrOrderFamilyNotFound = errors.New("no matching active order family for customer")
	ErrOrderFamilyPending  = errors.New("order family is still pending approval")
)

// OrderFamilyReader reads orders through the authenticated Cloudify model, and
// through the order API that the order watcher reads.
type OrderFamilyReader interface {
	CallKW(context.Context, string, string, []any, map[string]any) (json.RawMessage, error)
	SearchCustomEndpointWithBodyContext(ctx context.Context, endpoint string, body any) ([]map[string]any, error)
}

// OrderFamilyCustomerID resolves the exact ERP account, including branch codes.
func OrderFamilyCustomerID(ctx context.Context, database *gorm.DB, tenantID, customerMA string) (int64, error) {
	if database == nil || customerMA == "" {
		return 0, ErrOrderFamilyNotFound
	}
	var customers []models.CachedCustomer
	if err := database.WithContext(ctx).Select("erp_id", "ma").
		Where("tenant_id = ? AND ma = ?", tenantID, customerMA).Limit(2).Find(&customers).Error; err != nil {
		return 0, err
	}
	if len(customers) != 1 || strings.TrimSpace(customers[0].MA) != customerMA || customers[0].ERP_ID <= 0 {
		return 0, ErrOrderFamilyNotFound
	}
	return customers[0].ERP_ID, nil
}

func orderFamilyDomain(parent string) []any {
	return []any{"|", []any{"SO_DON_HANG", "=ilike", parent}, []any{"SO_DON_HANG", "=ilike", parent + "-%"}}
}

// OrderParentExists detects occupied parent codes, including codes with only child rows.
func OrderParentExists(ctx context.Context, client OrderFamilyReader, parent string) (bool, error) {
	raw, err := client.CallKW(ctx, "account.ex.don.dat.hang", "search_read", []any{orderFamilyDomain(parent)},
		map[string]any{"fields": []string{"SO_DON_HANG"}, "limit": 1})
	if err != nil {
		return false, err
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		return false, err
	}
	if rows == nil {
		return false, errors.New("Cloudify did not return an order code list")
	}
	return len(rows) > 0, nil
}

// NextSupplementOrderCode verifies the full family in Cloudify and calculates
// the next code. Managed families can start with the base code on the first order.
func NextSupplementOrderCode(ctx context.Context, client OrderFamilyReader, customerID int64, parent string, managed bool) (string, error) {
	base, suffix, ok := SplitOrderCode(parent)
	if !ok || suffix != 0 || base != parent || len(parent) > 62 || customerID <= 0 {
		return "", ErrOrderFamilyNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	const maxRows = 500
	// Read the base and every suffixed row, including cancelled orders, so
	// there is no chance of reusing a suffix from an older order.
	raw, err := client.CallKW(ctx, "account.ex.don.dat.hang", "search_read",
		[]any{orderFamilyDomain(parent)},
		map[string]any{"fields": []string{"SO_DON_HANG", "KHACH_HANG_ID", "TRANG_THAI", "TRANG_THAI_DUYET"}, "limit": maxRows + 1})
	if err != nil {
		return "", err
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		return "", err
	}
	if rows == nil || len(rows) > maxRows {
		return "", errors.New("Cloudify did not return a complete order family")
	}
	if err := readMissingFamilyStatuses(ctx, client, rows, parent); err != nil {
		return "", err
	}
	return nextSupplementOrderCode(rows, customerID, parent, managed)
}

// readMissingFamilyStatuses reads the status again through the order API for
// each order whose model row has no known status. On 2026-12-28 the model gave
// none for an order cancelled by hand, while the order API gave "3", and the
// customer could not order for the rest of the day.
func readMissingFamilyStatuses(ctx context.Context, client OrderFamilyReader, rows []map[string]any, parent string) error {
	for _, row := range rows {
		code := firstString(row, "SO_DON_HANG")
		if base, _, _ := SplitOrderCode(code); base != parent || knownStatus(firstString(row, "TRANG_THAI")) {
			continue
		}
		id, ok := asInt64(row["id"])
		if !ok || id <= 0 {
			continue
		}
		found, err := client.SearchCustomEndpointWithBodyContext(ctx, DefaultOrdersEndpoint, map[string]any{"SO_DON_HANG": code})
		if err != nil {
			return fmt.Errorf("read the status of order %s again: %w", code, err)
		}
		for _, raw := range found {
			if order, ok := ParseOrder(raw); ok && order.ID == id && knownStatus(order.Status) {
				log.Printf("[order_family] order %s: model status %#v, order API status %q", code, row["TRANG_THAI"], order.Status)
				row["TRANG_THAI"] = order.Status
				break
			}
		}
	}
	return nil
}

func knownStatus(value string) bool {
	_, ok := statusNames[NormalizeStatus(value)]
	return ok
}

func nextSupplementOrderCode(rows []map[string]any, customerID int64, parent string, managed bool) (string, error) {
	latest := uint64(1) // The unsuffixed first order uses sequence number 1.
	var active, approved int
	seen := make(map[uint64]bool, len(rows))
	for _, row := range rows {
		code := firstString(row, "SO_DON_HANG")
		base, suffix, valid := SplitOrderCode(code)
		if base != parent {
			continue
		}
		if !valid || seen[suffix] {
			return "", errors.New("Cloudify returned ambiguous order family codes")
		}
		seen[suffix] = true
		latest = max(latest, suffix)
		_, id := customerERPReference(row["KHACH_HANG_ID"])
		if id != customerID {
			return "", ErrOrderFamilyNotFound
		}
		status := NormalizeStatus(firstString(row, "TRANG_THAI"))
		if !knownStatus(status) {
			return "", fmt.Errorf("Cloudify did not return the order status (order %s: %#v)", code, row["TRANG_THAI"])
		}
		if status == "3" {
			continue
		}
		approval := approvalStatus(row)
		if approval == "" {
			return "", errors.New("Cloudify did not return the order approval state")
		}
		active++
		if approval == approvalApproved {
			approved++
		}
	}
	switch {
	case managed && len(seen) == 0:
		return parent, nil
	case !managed && active == 0:
		return "", ErrOrderFamilyNotFound
	case active != approved:
		return "", ErrOrderFamilyPending
	}
	if latest == math.MaxUint64 {
		return "", errors.New("order family suffix is exhausted")
	}
	code := fmt.Sprintf("%s-%d", parent, latest+1)
	if len(code) > 64 {
		return "", errors.New("order family code is too long")
	}
	return code, nil
}
