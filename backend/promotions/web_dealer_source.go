package promotions

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
)

const (
	maxWebDealerRows    = 5000
	maxWebDealerTargets = 500
	maxWebDealerUsers   = 1000
	webDealerTimeout    = 8 * time.Second
)

var (
	webDealerPrefixPattern       = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)
	webDealerCustomerCodePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_.-]{0,99}$`)
	webDealerTimeZone            = time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60)
)

const webDealerTimeFormat = "2006-01-02T15:04"

type webDealerSource struct {
	config *mysql.Config
	prefix string
}

// NewWebDealerSource configures a bounded, read-only WordPress promotion source.
// The source opens a short-lived connection for each refresh so credentials and
// network failures do not affect CQA's primary MySQL pool.
func NewWebDealerSource(dsn, prefix string) (Source, error) {
	dsn, prefix = strings.TrimSpace(dsn), strings.TrimSpace(prefix)
	if dsn == "" {
		return nil, nil
	}
	if prefix == "" || !webDealerPrefixPattern.MatchString(prefix) {
		return nil, ErrSourceUnavailable
	}
	config, err := mysql.ParseDSN(dsn)
	if err != nil || config.DBName == "" {
		return nil, ErrSourceUnavailable
	}
	config.ParseTime = true
	config.MultiStatements = false
	config.InterpolateParams = false
	config.Timeout = boundedMySQLTimeout(config.Timeout)
	config.ReadTimeout = boundedMySQLTimeout(config.ReadTimeout)
	config.WriteTimeout = boundedMySQLTimeout(config.WriteTimeout)
	return &webDealerSource{config: config, prefix: prefix}, nil
}

func boundedMySQLTimeout(value time.Duration) time.Duration {
	if value <= 0 || value > webDealerTimeout {
		return webDealerTimeout
	}
	return value
}

func (s *webDealerSource) Fetch(ctx context.Context, _ []string) ([]Program, error) {
	ctx, cancel := context.WithTimeout(ctx, webDealerTimeout)
	defer cancel()
	connector, err := mysql.NewConnector(s.config)
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	sourceDB := sql.OpenDB(connector)
	sourceDB.SetMaxOpenConns(1)
	defer sourceDB.Close()
	tx, err := sourceDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	defer tx.Rollback()
	ready, err := s.schemaReady(ctx, tx)
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	if !ready {
		return []Program{}, ErrWebDealerNotReady
	}
	now := time.Now()
	rows, err := tx.QueryContext(ctx, s.selectRulesSQL(), now.In(webDealerTimeZone).Format(webDealerTimeFormat))
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	rawRules, parentIDs, logins, err := scanWebDealerRules(rows)
	if err != nil {
		return nil, err
	}
	variations, err := s.loadVariations(ctx, tx, parentIDs)
	if err != nil {
		return nil, err
	}
	customers, err := s.loadCustomerCodes(ctx, tx, logins)
	if err != nil {
		return nil, err
	}
	programs := make([]Program, 0, len(rawRules))
	for _, raw := range rawRules {
		program, ok := raw.program(variations, customers)
		if !ok {
			// Persist only a marker so CRM can report malformed rules without
			// sending partial conditions or the source audience downstream.
			programs = append(programs, Program{SourceStatus: "incomplete"})
			continue
		}
		if program.EndsAt.IsZero() || !program.EndsAt.Before(now) {
			programs = append(programs, program)
		}
	}
	return programs, nil
}

func (s *webDealerSource) schemaReady(ctx context.Context, tx *sql.Tx) (bool, error) {
	query := `SELECT COUNT(*) FROM information_schema.TABLES
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME IN (?, ?, ?)`
	var count int
	err := tx.QueryRowContext(ctx, query, s.prefix+"flhcm_discount_rules", s.prefix+"flhcm_discount_conditions", s.prefix+"flhcm_discount_targets").Scan(&count)
	return count == 3, err
}

func quoteWebDealerIdentifier(name string) string { return "`" + name + "`" }

func (s *webDealerSource) selectRulesSQL() string {
	table := func(suffix string) string { return quoteWebDealerIdentifier(s.prefix + suffix) }
	return fmt.Sprintf(`SELECT
 r.post_id, r.program_code, r.program_name,
 r.promotion_scope, r.promotion_type, COALESCE(r.status, 'active'), r.starts_at, r.ends_at,
 r.usage_mode, r.warn_if_used, r.multiply_discount_quantity, r.multiply_gift_quantity,
 r.exclude_other_promotions, r.eligible_users, r.note,
 c.sort_order, c.condition_code, c.condition_type, c.min_invoice_amount, c.buy_quantity,
 c.buy_quantity_mode, c.gift_quantity, c.discount_quantity, c.discount_value, c.discount_type,
 c.buy_target_type, c.gift_target_type, c.discount_target_type, c.discounted_target_type,
 t.target_role, t.sort_order, t.target_id, t.target_discount,
 tp.post_type, tp.post_status, tp.post_title,
 sku.meta_value, stock_status.meta_value, stock_qty.meta_value, manage_stock.meta_value
FROM %s r
JOIN %s p ON p.ID = r.post_id AND p.post_type = 'flhcm_discount_rule' AND p.post_status = 'publish'
LEFT JOIN %s c ON c.post_id = r.post_id
LEFT JOIN %s t ON t.post_id = c.post_id AND t.condition_order = c.sort_order
LEFT JOIN %s tp ON tp.ID = CAST(t.target_id AS UNSIGNED)
LEFT JOIN %s sku ON sku.post_id = tp.ID AND sku.meta_key = '_sku'
LEFT JOIN %s stock_status ON stock_status.post_id = tp.ID AND stock_status.meta_key = '_stock_status'
LEFT JOIN %s stock_qty ON stock_qty.post_id = tp.ID AND stock_qty.meta_key = '_stock'
LEFT JOIN %s manage_stock ON manage_stock.post_id = tp.ID AND manage_stock.meta_key = '_manage_stock'
WHERE (r.status IS NULL OR r.status <> 'inactive')
  AND (NULLIF(TRIM(r.ends_at),'') IS NULL OR TRIM(r.ends_at) >= ?)
ORDER BY p.menu_order, p.post_date, r.post_id, c.sort_order, t.target_role, t.sort_order
LIMIT %d`,
		table("flhcm_discount_rules"), table("posts"), table("flhcm_discount_conditions"),
		table("flhcm_discount_targets"), table("posts"), table("postmeta"), table("postmeta"),
		table("postmeta"), table("postmeta"), maxWebDealerRows+1)
}

type webDealerTarget struct {
	order                                                            int64
	role, id, postType, status, title, sku, stockStatus, manageStock string
	stock                                                            sql.NullFloat64
	targetDiscount                                                   float64
}

type webDealerCondition struct {
	buyTargetType, giftTargetType, discountTargetType, discountedTargetType string
	order                                                                   int64
	code, kind, buyMode, discountType                                       string
	minInvoice, discountValue                                               float64
	buyQuantity, giftQuantity, discountQuantity                             int
	targets                                                                 []webDealerTarget
}

type webDealerRule struct {
	id                                                                        int64
	code, name, scope, kind, status, usage, starts, ends, eligibleUsers, note string
	warnIfUsed, multiplyDiscount, multiplyGift, excludeOther                  bool
	conditions                                                                []*webDealerCondition
	incomplete                                                                bool
}

func scanWebDealerRules(rows *sql.Rows) ([]*webDealerRule, []int64, []string, error) {
	defer rows.Close()
	rules := make([]*webDealerRule, 0)
	byID := map[int64]*webDealerRule{}
	parents, users := map[int64]bool{}, map[string]bool{}
	for count := 0; rows.Next(); count++ {
		if count >= maxWebDealerRows {
			return nil, nil, nil, errSnapshotCapacity
		}
		var r webDealerScanRow
		if err := r.scan(rows); err != nil {
			return nil, nil, nil, ErrSourceUnavailable
		}
		rule := byID[r.postID]
		if rule == nil {
			rule = r.rule()
			byID[r.postID] = rule
			rules = append(rules, rule)
			for _, login := range splitEligibleUsers(rule.eligibleUsers) {
				users[login] = true
			}
		} else if !r.sameRule(rule) {
			rule.incomplete = true
		}
		if !r.conditionOrder.Valid {
			rule.incomplete = true
			continue
		}
		condition := rule.condition(r)
		if r.targetRole.Valid {
			target := r.target()
			if n := len(condition.targets); n > 0 {
				previous := condition.targets[n-1]
				if target.order == previous.order && target.role == previous.role {
					rule.incomplete = rule.incomplete || target != previous
					continue
				}
			}
			condition.targets = append(condition.targets, target)
			if target.postType == "product" {
				parents[targetID(target.id)] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, ErrSourceUnavailable
	}
	return rules, sortedInt64Keys(parents), sortedStringKeys(users), nil
}

type webDealerScanRow struct {
	buyTargetType, giftTargetType, discountTargetType, discountedTargetType sql.NullString
	targetOrder                                                             sql.NullInt64
	postID                                                                  int64
	code, name, scope, kind, status, starts, ends, usage                    sql.NullString
	warnIfUsed, multiplyDiscount, multiplyGift, excludeOther                sql.NullBool
	eligibleUsers, note                                                     sql.NullString
	conditionOrder                                                          sql.NullInt64
	conditionCode, conditionType                                            sql.NullString
	minInvoice, buyQty, giftQty, discountQty, discountValue                 sql.NullFloat64
	buyMode, discountType                                                   sql.NullString
	targetRole, targetIDValue                                               sql.NullString
	targetDiscount                                                          sql.NullFloat64
	postType, targetStatus                                                  sql.NullString
	title, sku, stockStatus, stock, manageStock                             sql.NullString
}

func (r *webDealerScanRow) scan(rows *sql.Rows) error {
	return rows.Scan(&r.postID, &r.code, &r.name, &r.scope, &r.kind,
		&r.status, &r.starts, &r.ends, &r.usage, &r.warnIfUsed, &r.multiplyDiscount, &r.multiplyGift,
		&r.excludeOther, &r.eligibleUsers, &r.note, &r.conditionOrder, &r.conditionCode, &r.conditionType,
		&r.minInvoice, &r.buyQty, &r.buyMode, &r.giftQty, &r.discountQty, &r.discountValue, &r.discountType,
		&r.buyTargetType, &r.giftTargetType, &r.discountTargetType, &r.discountedTargetType,
		&r.targetRole, &r.targetOrder, &r.targetIDValue, &r.targetDiscount, &r.postType, &r.targetStatus,
		&r.title, &r.sku, &r.stockStatus, &r.stock, &r.manageStock)
}

func (r webDealerScanRow) rule() *webDealerRule {
	return &webDealerRule{id: r.postID, code: r.code.String, name: r.name.String, scope: r.scope.String,
		kind: r.kind.String, status: r.status.String, usage: r.usage.String, starts: r.starts.String, ends: r.ends.String,
		warnIfUsed: r.warnIfUsed.Bool, multiplyDiscount: r.multiplyDiscount.Bool, multiplyGift: r.multiplyGift.Bool,
		excludeOther: r.excludeOther.Bool, eligibleUsers: r.eligibleUsers.String, note: r.note.String}
}

func (r webDealerScanRow) sameRule(rule *webDealerRule) bool {
	return rule.code == r.code.String && rule.name == r.name.String && rule.scope == r.scope.String && rule.kind == r.kind.String &&
		rule.status == r.status.String && rule.starts == r.starts.String && rule.ends == r.ends.String
}

func (rule *webDealerRule) condition(row webDealerScanRow) *webDealerCondition {
	for _, condition := range rule.conditions {
		if condition.order == row.conditionOrder.Int64 {
			return condition
		}
	}
	condition := &webDealerCondition{order: row.conditionOrder.Int64, code: row.conditionCode.String,
		kind: row.conditionType.String, buyMode: row.buyMode.String, discountType: row.discountType.String,
		buyTargetType: row.buyTargetType.String, giftTargetType: row.giftTargetType.String,
		discountTargetType: row.discountTargetType.String, discountedTargetType: row.discountedTargetType.String,
		minInvoice: row.minInvoice.Float64, discountValue: row.discountValue.Float64,
		buyQuantity: numericCount(row.buyQty), giftQuantity: numericCount(row.giftQty), discountQuantity: numericCount(row.discountQty)}
	rule.conditions = append(rule.conditions, condition)
	return condition
}

func numericCount(value sql.NullFloat64) int {
	if !value.Valid {
		return 0
	}
	if value.Float64 < 0 || value.Float64 > maxQuantity || math.Trunc(value.Float64) != value.Float64 {
		return -1
	}
	return int(value.Float64)
}

func (r webDealerScanRow) target() webDealerTarget {
	target := webDealerTarget{role: r.targetRole.String, id: r.targetIDValue.String, order: r.targetOrder.Int64,
		targetDiscount: r.targetDiscount.Float64, postType: r.postType.String, status: r.targetStatus.String,
		title: strings.Join(strings.Fields(r.title.String), " "), sku: normalizedCode(r.sku.String),
		stockStatus: r.stockStatus.String, manageStock: r.manageStock.String}
	if r.stock.Valid {
		if stock, err := strconv.ParseFloat(strings.TrimSpace(r.stock.String), 64); err == nil {
			target.stock = sql.NullFloat64{Float64: stock, Valid: true}
		}
	}
	return target
}

func targetID(value string) int64 {
	id, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return id
}

type webDealerVariation struct {
	sku, title, stockStatus, manageStock string
	stock                                sql.NullFloat64
}

func (s *webDealerSource) loadVariations(ctx context.Context, tx *sql.Tx, parentIDs []int64) (map[int64][]webDealerVariation, error) {
	out := map[int64][]webDealerVariation{}
	if len(parentIDs) == 0 {
		return out, nil
	}
	if len(parentIDs) > maxWebDealerTargets {
		return nil, errSnapshotCapacity
	}
	table := func(suffix string) string { return quoteWebDealerIdentifier(s.prefix + suffix) }
	query := fmt.Sprintf(`SELECT v.post_parent, v.post_title, sku.meta_value, stock_status.meta_value, stock.meta_value, manage_stock.meta_value
FROM %s v
LEFT JOIN %s sku ON sku.post_id = v.ID AND sku.meta_key = '_sku'
LEFT JOIN %s stock_status ON stock_status.post_id = v.ID AND stock_status.meta_key = '_stock_status'
LEFT JOIN %s stock ON stock.post_id = v.ID AND stock.meta_key = '_stock'
LEFT JOIN %s manage_stock ON manage_stock.post_id = v.ID AND manage_stock.meta_key = '_manage_stock'
WHERE v.post_type = 'product_variation' AND v.post_status = 'publish' AND v.post_parent IN (%s)
ORDER BY v.post_parent, v.menu_order, v.ID`, table("posts"), table("postmeta"), table("postmeta"), table("postmeta"), table("postmeta"), placeholders(len(parentIDs)))
	args := int64Args(parentIDs)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	defer rows.Close()
	for count := 0; rows.Next(); count++ {
		if count >= maxWebDealerTargets {
			return nil, errSnapshotCapacity
		}
		var parent int64
		var title, sku, status, stock, manage sql.NullString
		if rows.Scan(&parent, &title, &sku, &status, &stock, &manage) != nil {
			return nil, ErrSourceUnavailable
		}
		variation := webDealerVariation{sku: normalizedCode(sku.String), title: strings.Join(strings.Fields(title.String), " "), stockStatus: status.String, manageStock: manage.String}
		if value, err := strconv.ParseFloat(strings.TrimSpace(stock.String), 64); stock.Valid && err == nil {
			variation.stock = sql.NullFloat64{Float64: value, Valid: true}
		}
		out[parent] = append(out[parent], variation)
	}
	if rows.Err() != nil {
		return nil, ErrSourceUnavailable
	}
	return out, nil
}

func (s *webDealerSource) loadCustomerCodes(ctx context.Context, tx *sql.Tx, logins []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(logins) == 0 {
		return out, nil
	}
	if len(logins) > maxWebDealerUsers {
		return nil, errSnapshotCapacity
	}
	table := func(suffix string) string { return quoteWebDealerIdentifier(s.prefix + suffix) }
	query := fmt.Sprintf(`SELECT u.user_login, um.meta_key, um.meta_value
FROM %s u LEFT JOIN %s um ON um.user_id = u.ID AND um.meta_key IN ('kv_customer_code', 'kv_customer_code_list')
WHERE u.user_login IN (%s) ORDER BY u.ID, um.meta_key`, table("users"), table("usermeta"), placeholders(len(logins)))
	args := stringArgs(logins)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, ErrSourceUnavailable
	}
	defer rows.Close()
	for count := 0; rows.Next(); count++ {
		if count >= maxWebDealerUsers*2 {
			return nil, errSnapshotCapacity
		}
		var login string
		var key, value sql.NullString
		if rows.Scan(&login, &key, &value) != nil {
			return nil, ErrSourceUnavailable
		}
		codes := []string{}
		if key.String == "kv_customer_code_list" {
			codes = parsePHPSerializedStrings(value.String)
		} else if key.String == "kv_customer_code" {
			codes = []string{value.String}
		}
		for _, code := range codes {
			if code = normalizedCustomerCode(code); webDealerCustomerCodePattern.MatchString(code) {
				out[login] = append(out[login], code)
			}
		}
	}
	for login, codes := range out {
		out[login] = sortedUnique(codes)
	}
	if rows.Err() != nil {
		return nil, ErrSourceUnavailable
	}
	return out, nil
}

func normalizedCustomerCode(value string) string {
	value = strings.TrimSpace(value)
	if before, _, found := strings.Cut(value, " - "); found {
		value = before
	}
	return normalizedCode(value)
}

func parsePHPSerializedStrings(value string) []string {
	value = strings.TrimSpace(value)
	count, offset, ok := consumePHPNumber(value, 0, `a:`, `:{`)
	if !ok || count < 0 || count > maxCustomers {
		return nil
	}
	result := make([]string, 0, count)
	for i := 0; i < count; i++ {
		var valid bool
		if strings.HasPrefix(value[offset:], `i:`) {
			_, offset, valid = consumePHPNumber(value, offset, `i:`, `;`)
		} else {
			_, offset, valid = consumePHPString(value, offset)
		}
		if !valid {
			return nil
		}
		var code string
		code, offset, valid = consumePHPString(value, offset)
		if !valid {
			return nil
		}
		result = append(result, code)
	}
	if offset+1 != len(value) || value[offset] != '}' {
		return nil
	}
	return result
}

func consumePHPString(value string, offset int) (string, int, bool) {
	length, start, valid := consumePHPNumber(value, offset, `s:`, `:"`)
	if !valid || length < 0 || length > 1000 || start+length+2 > len(value) {
		return "", offset, false
	}
	end := start + length
	if value[end:end+2] != `";` {
		return "", offset, false
	}
	return value[start:end], end + 2, true
}

func consumePHPNumber(value string, offset int, prefix, suffix string) (int, int, bool) {
	if offset > len(value) || !strings.HasPrefix(value[offset:], prefix) {
		return 0, offset, false
	}
	start := offset + len(prefix)
	end := strings.Index(value[start:], suffix)
	if end < 0 {
		return 0, offset, false
	}
	end += start
	number, err := strconv.Atoi(value[start:end])
	return number, end + len(suffix), err == nil
}

func splitEligibleUsers(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' || r == '\r' || r == '\n' })
	logins := parts[:0]
	for _, login := range parts {
		if login = strings.TrimSpace(login); login != "" {
			logins = append(logins, login)
		}
	}
	return logins
}

func (rule *webDealerRule) program(variations map[int64][]webDealerVariation, customers map[string][]string) (Program, bool) {
	program := Program{Source: SourceWebDealer, SourceID: strconv.FormatInt(rule.id, 10), ProgramCode: normalizedCode(rule.code),
		ProgramName: strings.Join(strings.Fields(rule.name), " "), Scope: rule.scope, PromotionType: rule.kind,
		SourceStatus: "active", UsageMode: rule.usage, WarnIfUsed: rule.warnIfUsed,
		MultiplyDiscountQuantity: rule.multiplyDiscount, MultiplyGiftQuantity: rule.multiplyGift,
		ExcludeOtherPromotions: rule.excludeOther, Conditions: []Condition{}, SKUNames: map[string]string{}}
	if program.ProgramCode == "" {
		program.ProgramCode = fmt.Sprintf("KM-%05d", rule.id)
	}
	if rule.incomplete || !validCode(program.ProgramCode) || program.ProgramName == "" || !validWebDealerRuleKind(rule.scope, rule.kind) {
		return Program{}, false
	}
	var ok bool
	if program.StartsAt, ok = parseDealerTime(rule.starts); !ok {
		return Program{}, false
	}
	if program.EndsAt, ok = parseDealerTime(rule.ends); !ok {
		return Program{}, false
	}
	if !program.StartsAt.IsZero() && !program.EndsAt.IsZero() && program.EndsAt.Before(program.StartsAt) {
		return Program{}, false
	}
	logins := splitEligibleUsers(rule.eligibleUsers)
	audience := Approval{ProgramCode: program.ProgramCode, CustomerCodes: []string{}}
	if strings.TrimSpace(rule.eligibleUsers) == "" {
		audience.AllCustomers = true
	} else {
		for _, login := range logins {
			audience.CustomerCodes = append(audience.CustomerCodes, customers[login]...)
		}
		audience.CustomerCodes = sortedUnique(audience.CustomerCodes)
	}
	program.Audience = &audience
	program.AudienceUnmapped = !audience.AllCustomers && len(audience.CustomerCodes) == 0
	for _, rawCondition := range rule.conditions {
		condition, names, valid := rawCondition.condition(rule, variations)
		if !valid {
			return Program{}, false
		}
		if condition.ConditionCode == "" {
			condition.ConditionCode = program.ProgramCode
		}
		program.Conditions = append(program.Conditions, condition)
		for sku, name := range names {
			program.SKUNames[sku] = name
		}
	}
	if len(program.Conditions) == 0 {
		return Program{}, false
	}
	return program, true
}

func validWebDealerRuleKind(scope, kind string) bool {
	switch scope + "/" + kind {
	case "invoice/invoice_discount", "invoice/gift_product", "invoice/product_discount",
		"product/buy_discount", "product/buy_gift", "product_combo/buy_discount", "product_combo/buy_gift":
		return true
	default:
		return false
	}
}

func parseDealerTime(value string) (time.Time, bool) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, true
	}
	parsed, err := time.ParseInLocation(webDealerTimeFormat, strings.TrimSpace(value), webDealerTimeZone)
	return parsed, err == nil
}

func (raw *webDealerCondition) condition(rule *webDealerRule, variations map[int64][]webDealerVariation) (Condition, map[string]string, bool) {
	condition := Condition{Kind: raw.kind, ConditionCode: strings.Join(strings.Fields(raw.code), " "),
		BuyQuantity: raw.buyQuantity, BuyQuantityPooled: raw.buyMode != "same_sku", GiftQuantity: raw.giftQuantity,
		MinInvoiceAmount: raw.minInvoice, DiscountType: raw.discountType, DiscountValue: raw.discountValue,
		DiscountQuantity: raw.discountQuantity, DiscountPercentBySKU: map[string]float64{}}
	names := map[string]string{}
	if raw.buyQuantity < 0 || raw.giftQuantity < 0 || raw.discountQuantity < 0 || !(raw.minInvoice >= 0 && raw.minInvoice < 1e15) ||
		(raw.kind != "combo_buy_discount" && !(raw.discountValue >= 0 && raw.discountValue < 1e15)) ||
		!validWebDealerConditionKind(rule.scope, rule.kind, raw.kind) || !validWebDealerDiscount(raw, rule) ||
		(raw.buyMode != "" && raw.buyMode != "mixed" && raw.buyMode != "same_sku") {
		return Condition{}, nil, false
	}
	if raw.kind == "combo_buy_discount" {
		condition.DiscountType, condition.DiscountValue = "", 0
	}
	if raw.kind == "combo_buy_gift" && condition.GiftQuantity == 0 {
		condition.GiftQuantity = 1
	}
	stockStates := []string{}
	for _, target := range raw.targets {
		if !raw.isProductTarget(target.role) {
			return Condition{}, nil, false
		}
		skus, targetNames, states, ok := target.resolve(variations)
		if !ok || len(skus) == 0 {
			return Condition{}, nil, false
		}
		for sku, name := range targetNames {
			names[sku] = name
		}
		switch target.role {
		case "buy":
			condition.BuySKUs = append(condition.BuySKUs, skus...)
			if rule.scope == "product_combo" {
				condition.BuySlots = append(condition.BuySlots, skus)
			}
		case "gift":
			condition.GiftSKUs = append(condition.GiftSKUs, skus...)
			stockStates = append(stockStates, states...)
		case "discount", "discounted":
			condition.DiscountSKUs = append(condition.DiscountSKUs, skus...)
			if raw.kind == "combo_buy_discount" {
				if !(target.targetDiscount > 0 && target.targetDiscount <= 100) {
					return Condition{}, nil, false
				}
				for _, sku := range skus {
					if previous, exists := condition.DiscountPercentBySKU[sku]; exists && previous != target.targetDiscount {
						return Condition{}, nil, false
					}
					condition.DiscountPercentBySKU[sku] = target.targetDiscount
				}
			}
		default:
			return Condition{}, nil, false
		}
	}
	condition.BuySKUs = sortedUnique(condition.BuySKUs)
	condition.GiftSKUs = sortedUnique(condition.GiftSKUs)
	condition.DiscountSKUs = sortedUnique(condition.DiscountSKUs)
	condition.GiftStockState = aggregateStockState(stockStates)
	if !requiredWebDealerTargets(rule.scope, rule.kind, condition) {
		return Condition{}, nil, false
	}
	condition.RequiresConfirmation = rule.usage == "once" || rule.warnIfUsed || strings.TrimSpace(rule.note) != "" ||
		rule.excludeOther || rule.scope == "product_combo" || condition.GiftStockState == "unknown" || condition.GiftStockState == "unavailable"
	return condition, names, true
}

func validWebDealerConditionKind(scope, kind, condition string) bool {
	expected := map[string]string{
		"invoice/invoice_discount": "invoice_discount", "invoice/gift_product": "invoice_gift",
		"invoice/product_discount": "invoice_product_discount", "product/buy_discount": "buy_product_discount_product",
		"product/buy_gift": "buy_product_gift_product", "product_combo/buy_discount": "combo_buy_discount",
		"product_combo/buy_gift": "combo_buy_gift",
	}
	return expected[scope+"/"+kind] == condition
}

func (raw *webDealerCondition) isProductTarget(role string) bool {
	var targetType string
	switch role {
	case "buy":
		if !strings.HasPrefix(raw.kind, "buy_product_") && !strings.HasPrefix(raw.kind, "combo_") {
			return false
		}
		targetType = raw.buyTargetType
	case "gift":
		if raw.kind != "invoice_gift" && raw.kind != "buy_product_gift_product" && raw.kind != "combo_buy_gift" {
			return false
		}
		targetType = raw.giftTargetType
	case "discount":
		if raw.kind != "buy_product_discount_product" && raw.kind != "combo_buy_discount" {
			return false
		}
		targetType = raw.discountTargetType
	case "discounted":
		if raw.kind != "invoice_product_discount" {
			return false
		}
		targetType = raw.discountedTargetType
	default:
		return false
	}
	return targetType == "" || targetType == "product"
}

func validWebDealerDiscount(condition *webDealerCondition, rule *webDealerRule) bool {
	if condition.kind == "combo_buy_discount" {
		return true
	}
	if rule.kind != "buy_discount" && rule.kind != "invoice_discount" && rule.kind != "product_discount" {
		return condition.discountValue == 0
	}
	return condition.discountType == "amount" && condition.discountValue > 0 ||
		condition.discountType == "percent" && condition.discountValue > 0 && condition.discountValue <= 100
}

func requiredWebDealerTargets(scope, kind string, condition Condition) bool {
	switch scope + "/" + kind {
	case "invoice/invoice_discount":
		return condition.MinInvoiceAmount > 0 && condition.DiscountValue > 0
	case "invoice/gift_product":
		return condition.MinInvoiceAmount > 0 && condition.GiftQuantity > 0 && len(condition.GiftSKUs) > 0
	case "invoice/product_discount":
		return condition.MinInvoiceAmount > 0 && condition.DiscountValue > 0 && len(condition.DiscountSKUs) > 0
	case "product/buy_discount":
		return condition.BuyQuantity > 0 && condition.DiscountQuantity > 0 && condition.DiscountValue > 0 && len(condition.BuySKUs) > 0 && len(condition.DiscountSKUs) > 0
	case "product/buy_gift":
		return condition.BuyQuantity > 0 && condition.GiftQuantity > 0 && len(condition.BuySKUs) > 0 && len(condition.GiftSKUs) > 0
	case "product_combo/buy_discount":
		return len(condition.BuySlots) >= 2 && len(condition.BuySlots) <= 4 && len(condition.DiscountPercentBySKU) > 0
	case "product_combo/buy_gift":
		return len(condition.BuySlots) >= 2 && len(condition.BuySlots) <= 4 && condition.GiftQuantity > 0 && len(condition.GiftSKUs) > 0
	default:
		return false
	}
}

func (target webDealerTarget) resolve(variations map[int64][]webDealerVariation) ([]string, map[string]string, []string, bool) {
	if target.status != "publish" || targetID(target.id) <= 0 {
		return nil, nil, nil, false
	}
	if target.postType == "product" && len(variations[targetID(target.id)]) > 0 {
		children := variations[targetID(target.id)]
		skus, names, states := []string{}, map[string]string{}, []string{}
		for _, child := range children {
			sku := normalizedCode(child.sku)
			if !validCode(sku) {
				continue
			}
			skus = append(skus, sku)
			names[sku] = child.title
			states = append(states, stockState(child.stockStatus, child.manageStock, child.stock))
		}
		return sortedUnique(skus), names, states, len(skus) > 0
	}
	sku := normalizedCode(target.sku)
	if target.postType != "product" && target.postType != "product_variation" || !validCode(sku) {
		return nil, nil, nil, false
	}
	return []string{sku}, map[string]string{sku: target.title}, []string{stockState(target.stockStatus, target.manageStock, target.stock)}, true
}

func stockState(status, manage string, stock sql.NullFloat64) string {
	if status == "outofstock" || manage == "yes" && stock.Valid && stock.Float64 <= 0 {
		return "unavailable"
	}
	if status == "onbackorder" || manage == "yes" && (!stock.Valid || math.IsNaN(stock.Float64) || math.IsInf(stock.Float64, 0)) {
		return "unknown"
	}
	if status == "instock" || manage == "yes" && stock.Valid && stock.Float64 > 0 {
		return "available"
	}
	return "unknown"
}

func aggregateStockState(states []string) string {
	if len(states) == 0 {
		return ""
	}
	unknown := false
	for _, state := range states {
		if state == "available" {
			return "available"
		}
		unknown = unknown || state == "unknown"
	}
	if unknown {
		return "unknown"
	}
	return "unavailable"
}

func placeholders(count int) string { return strings.TrimSuffix(strings.Repeat("?,", count), ",") }
func int64Args(values []int64) []any {
	out := make([]any, len(values))
	for i := range values {
		out[i] = values[i]
	}
	return out
}
func stringArgs(values []string) []any {
	out := make([]any, len(values))
	for i := range values {
		out[i] = values[i]
	}
	return out
}
func sortedInt64Keys(values map[int64]bool) []int64 {
	out := make([]int64, 0, len(values))
	for value := range values {
		if value > 0 {
			out = append(out, value)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
func sortedStringKeys(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

var _ Source = (*webDealerSource)(nil)
