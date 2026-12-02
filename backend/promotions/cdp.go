package promotions

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/lib/pq"
)

const (
	maxCDPRows        = 500
	maxTargetSKUs     = 100
	cdpConnectTimeout = 4 * time.Second
)

// Include future and inactive programs for CRM review. Only CQA approvals
// and active states make a fetched program available to the AI.
const cdpSelect = `
SELECT p.program_code, p.program_name, p.starts_at, p.ends_at,
       p.status, COALESCE(p.promotion_scope::text, ''), COALESCE(p.promotion_type::text, ''), COALESCE(p.usage_mode::text, ''), COALESCE(p.warn_if_used, false),
       NULLIF(BTRIM(p.note), '') IS NOT NULL,
       c.id, COALESCE(c.condition_code, ''), COALESCE(c.min_invoice_amount, 0)::float8,
       COALESCE(c.buy_quantity, 0)::float8, COALESCE(c.buy_target_skus, '[]'::jsonb), COALESCE(c.buy_target_ids, '[]'::jsonb),
       COALESCE(c.gift_quantity, 0)::float8, COALESCE(c.gift_target_skus, '[]'::jsonb), COALESCE(c.gift_target_ids, '[]'::jsonb),
       COALESCE(c.discount_type::text, ''), COALESCE(c.discount_value, 0)::float8,
       COALESCE(c.discount_quantity, 0)::float8, COALESCE(c.discount_target_skus, '[]'::jsonb), COALESCE(c.discount_target_ids, '[]'::jsonb)
FROM public.za_promotion AS p
LEFT JOIN public.za_promotion_condition AS c ON c.promotion_id = p.id AND c.deleted_at IS NULL
WHERE ($1::text[] IS NULL OR UPPER(BTRIM(p.program_code)) = ANY($1::text[]))
  AND (p.status = 'active' OR ($1::text[] IS NULL AND p.status = 'inactive'))
  AND p.deleted_at IS NULL AND p.program_code IS NOT NULL AND p.starts_at IS NOT NULL
  AND p.ends_at >= CURRENT_TIMESTAMP
ORDER BY p.starts_at, p.program_code, c.sort_order, c.id
LIMIT $2`

type cdpSource struct{ dsn string }

func NewCDPSource(dsn string) Source {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil
	}
	return cdpSource{dsn: dsn}
}

func (s cdpSource) Fetch(ctx context.Context, programCodes []string) ([]Program, error) {
	programs := make([]Program, 0)
	if programCodes != nil && len(programCodes) == 0 {
		return programs, nil
	}
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	connection, err := cdpConnectionConfig(s.dsn)
	if err != nil {
		return nil, err
	}
	connector, err := pq.NewConnectorConfig(connection)
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	sourceDB := sql.OpenDB(connector)
	defer sourceDB.Close()
	tx, err := sourceDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, cdpSelect, pq.Array(programCodes), maxCDPRows+1)
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	defer rows.Close()
	type sourceEntry struct {
		index      int
		rawCode    string
		incomplete bool
	}
	entries := make(map[string]sourceEntry)
	for count := 1; rows.Next(); count++ {
		var row cdpRow
		if count > maxCDPRows {
			return nil, errSnapshotCapacity
		}
		if row.scan(rows) != nil {
			return nil, ErrSourceUnavailable
		}
		code := normalizedCode(row.code)
		if !validCode(code) || row.endsAt.Before(row.startsAt) {
			continue
		}
		entry, exists := entries[code]
		if !exists {
			entry = sourceEntry{index: len(programs), rawCode: row.code}
			programs = append(programs, Program{
				ProgramCode: code, ProgramName: strings.Join(strings.Fields(row.name), " "),
				StartsAt: row.startsAt, EndsAt: row.endsAt, PromotionType: row.kind,
				SourceStatus: row.status, Conditions: []Condition{},
			})
		}
		program := &programs[entry.index]
		// Treat inconsistent source rows or a code collision as incomplete.
		// Never surface the remaining valid tiers as if they were the whole rule.
		if !entry.incomplete {
			condition, err := row.condition()
			if entry.rawCode != row.code || program.ProgramName == "" || !row.valid() || err != nil {
				entry.incomplete = true
				program.Conditions = []Condition{}
			} else {
				program.Conditions = append(program.Conditions, condition)
			}
		}
		entries[code] = entry
	}
	if rows.Err() != nil {
		return nil, ErrSourceUnavailable
	}
	return programs, nil
}

func cdpConnectionConfig(dsn string) (pq.Config, error) {
	config, err := pq.NewConfig(dsn)
	if err != nil {
		return pq.Config{}, ErrSourceUnavailable
	}
	if config.ConnectTimeout <= 0 || config.ConnectTimeout > cdpConnectTimeout {
		config.ConnectTimeout = cdpConnectTimeout
	}
	return config, nil
}

type cdpRow struct {
	code, name, status, scope, kind, usage string
	startsAt, endsAt                       time.Time
	warnIfUsed, hasNote                    bool
	conditionID                            sql.NullInt64
	conditionCode, discountType            string
	minInvoice, discountValue              float64
	buyQty, giftQty, discountQty           float64
	buySKUs, giftSKUs, discountSKUs        []byte
	buyIDs, giftIDs, discountIDs           []byte
}

func (row *cdpRow) scan(rows *sql.Rows) error {
	return rows.Scan(&row.code, &row.name, &row.startsAt, &row.endsAt, &row.status, &row.scope, &row.kind, &row.usage, &row.warnIfUsed, &row.hasNote,
		&row.conditionID, &row.conditionCode, &row.minInvoice, &row.buyQty, &row.buySKUs, &row.buyIDs,
		&row.giftQty, &row.giftSKUs, &row.giftIDs, &row.discountType, &row.discountValue, &row.discountQty, &row.discountSKUs, &row.discountIDs)
}

func (row cdpRow) valid() bool {
	return row.conditionID.Valid && !row.endsAt.Before(row.startsAt) && row.name != "" &&
		validCount(row.buyQty) && validCount(row.giftQty) && validCount(row.discountQty) &&
		row.minInvoice >= 0 && row.minInvoice < 1e15 && row.discountValue >= 0 && row.discountValue < 1e15
}

func validCount(count float64) bool {
	return count >= 0 && count <= maxQuantity && count == math.Trunc(count)
}

func (row cdpRow) condition() (Condition, error) {
	condition := Condition{
		ConditionCode: strings.Join(strings.Fields(row.conditionCode), " "), MinInvoiceAmount: row.minInvoice,
		BuyQuantity: int(row.buyQty), GiftQuantity: int(row.giftQty), DiscountQuantity: int(row.discountQty),
		DiscountType: row.discountType, DiscountValue: row.discountValue,
	}
	fields := []struct {
		skus, ids []byte
		field     *[]string
	}{
		{row.buySKUs, row.buyIDs, &condition.BuySKUs},
		{row.giftSKUs, row.giftIDs, &condition.GiftSKUs},
		{row.discountSKUs, row.discountIDs, &condition.DiscountSKUs},
	}
	for _, field := range fields {
		var err error
		var unmapped bool
		*field.field, unmapped, err = decodeTargets(field.skus, field.ids)
		if err != nil {
			return Condition{}, err
		}
		condition.RequiresConfirmation = condition.RequiresConfirmation || unmapped
	}
	condition.RequiresConfirmation = condition.RequiresConfirmation || row.usage == "once" || row.warnIfUsed || row.hasNote ||
		(row.buyQty > 0 && len(condition.BuySKUs) == 0) || !row.supportsCondition(condition)
	return condition, nil
}

func (row cdpRow) supportsCondition(condition Condition) bool {
	gift := row.giftQty > 0 && len(condition.GiftSKUs) == 1
	discount := row.discountValue > 0 && (row.discountType == "amount" || row.discountType == "percent" && row.discountValue <= 100)
	switch row.kind {
	case "buy_gift":
		return row.scope == "product" && row.buyQty > 0 && gift
	case "gift_product":
		return gift && (row.scope == "invoice" && row.minInvoice > 0 || row.scope == "invoice_product" && row.minInvoice > 0 && row.buyQty > 0)
	case "invoice_discount":
		return discount && (row.scope == "invoice" || row.scope == "invoice_product" && row.buyQty > 0)
	case "buy_discount":
		return row.scope == "product" && row.buyQty > 0 && discount
	case "product_discount":
		return row.scope == "invoice" && len(condition.DiscountSKUs) > 0 && discount
	default:
		return false
	}
}

func decodeTargets(skusJSON, idsJSON []byte) ([]string, bool, error) {
	var raw []string
	if err := json.Unmarshal(skusJSON, &raw); err != nil || len(raw) > maxTargetSKUs {
		return nil, false, ErrSourceUnavailable
	}
	var ids []json.RawMessage
	if err := json.Unmarshal(idsJSON, &ids); err != nil || len(ids) > maxTargetSKUs {
		return nil, false, ErrSourceUnavailable
	}
	skus := make([]string, 0, len(raw))
	for _, value := range raw {
		code := normalizedCode(value)
		if !validCode(code) {
			return nil, false, ErrSourceUnavailable
		}
		skus = append(skus, code)
	}
	skus = sortedUnique(skus)
	return skus, len(ids) > len(skus), nil
}
