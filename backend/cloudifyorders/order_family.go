package cloudifyorders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// ErrOrderFamilyNotFound means the parent code has no order of this customer.
var ErrOrderFamilyNotFound = errors.New("no matching order family for customer")

// OrderFamilyReader reads orders through the authenticated Cloudify model.
type OrderFamilyReader interface {
	CallKW(context.Context, string, string, []any, map[string]any) (json.RawMessage, error)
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

// NextSupplementOrderCode reads the full family in Cloudify and calculates the
// next code. Managed families can start with the base code on the first order.
// The state of the earlier orders does not matter: a customer who confirms a
// new order gets a new order.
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
		map[string]any{"fields": []string{"SO_DON_HANG", "KHACH_HANG_ID"}, "limit": maxRows + 1})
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
	return nextSupplementOrderCode(rows, customerID, parent, managed)
}

func nextSupplementOrderCode(rows []map[string]any, customerID int64, parent string, managed bool) (string, error) {
	latest := uint64(1) // The unsuffixed first order uses sequence number 1.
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
	}
	if len(seen) == 0 {
		if managed {
			return parent, nil
		}
		return "", ErrOrderFamilyNotFound
	}
	return orderCodeAfter(parent, latest)
}

// orderCodeAfter returns the family's code that follows the sequence number.
func orderCodeAfter(parent string, number uint64) (string, error) {
	if number == math.MaxUint64 {
		return "", errors.New("order family suffix is exhausted")
	}
	code := fmt.Sprintf("%s-%d", parent, number+1)
	if len(code) > 64 {
		return "", errors.New("order family code is too long")
	}
	return code, nil
}

// FollowingOrderCode returns the code after one the family already used.
func FollowingOrderCode(code string) (string, error) {
	parent, suffix, ok := SplitOrderCode(code)
	if !ok {
		return "", errors.New("not an order family code")
	}
	return orderCodeAfter(parent, max(suffix, 1))
}
