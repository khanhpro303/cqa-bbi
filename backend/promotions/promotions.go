package promotions

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
)

const (
	StateUnconfigured = "unconfigured"
	StatePending      = "pending"
	StateCurrent      = "current"
	StateStale        = "stale"
	StateUnavailable  = "unavailable"
	StateNotReady     = "not_ready"

	SourceMiniApp   = "mini_app"
	SourceWebDealer = "web_dealer"

	snapshotMaxAge = 25 * time.Minute
	maxApprovals   = 100
	maxCustomers   = 500
	maxQuantity    = 1_000_000
)

var (
	ErrRunning                  = errors.New("đang đồng bộ khuyến mãi")
	ErrInvalidApprovals         = errors.New("phạm vi khuyến mãi không hợp lệ")
	ErrSourceUnavailable        = errors.New("chưa đọc được nguồn khuyến mãi CDP")
	ErrApprovalsChanged         = errors.New("phạm vi khuyến mãi đã thay đổi trong lúc đồng bộ")
	ErrProgramNotDiscovered     = errors.New("chương trình chưa có thể lệ đầy đủ trong lần đồng bộ gần nhất")
	ErrApprovalRevisionConflict = errors.New("cấu hình duyệt đã thay đổi, vui lòng tải lại")
	ErrWebDealerNotReady        = errors.New("Web Dealer chưa có dữ liệu thể lệ CTKM theo schema được hỗ trợ")
	errSnapshotCapacity         = errors.New("promotion snapshot exceeds capacity")
)

type Approval struct {
	ProgramCode   string   `json:"program_code"`
	AllCustomers  bool     `json:"all_customers"`
	CustomerCodes []string `json:"customer_codes"`
	RepeatGifts   bool     `json:"repeat_gifts"`
	PoolBuySKUs   bool     `json:"pool_buy_skus"`
}

type Item struct {
	SKU      string `json:"sku"`
	Quantity int    `json:"quantity"`
}

type LookupRequest struct {
	CustomerCode         string
	Search               string
	Items                []Item
	SubtotalVND          *int64
	IncludeStale         bool
	IncludePending       bool // CRM managers only
	IncludeUpcoming      bool // CRM only
	IncludeActiveCatalog bool // Web Dealer staff catalog without a customer code
}

type Catalog struct {
	State            string     `json:"state"`
	Source           string     `json:"source"`
	LastSuccessAt    *time.Time `json:"last_success_at"`
	LastAttemptAt    *time.Time `json:"last_attempt_at"`
	Programs         []Program  `json:"programs"`
	PendingPrograms  []Program  `json:"pending_programs,omitempty"`
	DiscoveryLimited bool       `json:"discovery_limited,omitempty"`
	IncompleteCount  int        `json:"incomplete_count,omitempty"`
}

type Program struct {
	ProgramCode              string            `json:"program_code"`
	ProgramName              string            `json:"program_name"`
	StartsAt                 time.Time         `json:"starts_at,omitzero"`
	EndsAt                   time.Time         `json:"ends_at,omitzero"`
	PromotionType            string            `json:"promotion_type"`
	SourceStatus             string            `json:"source_status,omitempty"`
	Conditions               []Condition       `json:"conditions"`
	Audience                 *Approval         `json:"audience,omitempty"`
	SKUNames                 map[string]string `json:"sku_names,omitempty"`
	Source                   string            `json:"source,omitempty"`
	SourceID                 string            `json:"source_id,omitempty"`
	Scope                    string            `json:"scope,omitempty"`
	UsageMode                string            `json:"usage_mode,omitempty"`
	WarnIfUsed               bool              `json:"warn_if_used,omitempty"`
	MultiplyGiftQuantity     bool              `json:"multiply_gift_quantity,omitempty"`
	MultiplyDiscountQuantity bool              `json:"multiply_discount_quantity,omitempty"`
	ExcludeOtherPromotions   bool              `json:"exclude_other_promotions,omitempty"`
	AudienceUnmapped         bool              `json:"audience_unmapped,omitempty"`
}

type Condition struct {
	ConditionCode        string             `json:"condition_code,omitempty"`
	BuyQuantity          int                `json:"buy_quantity"`
	BuySKUs              []string           `json:"buy_skus"`
	BuyQuantityPooled    bool               `json:"buy_quantity_pooled,omitempty"`
	GiftQuantity         int                `json:"gift_quantity"`
	GiftSKUs             []string           `json:"gift_skus"`
	MinInvoiceAmount     float64            `json:"min_invoice_amount"`
	DiscountType         string             `json:"discount_type,omitempty"`
	DiscountValue        float64            `json:"discount_value,omitempty"`
	DiscountQuantity     int                `json:"discount_quantity,omitempty"`
	DiscountSKUs         []string           `json:"discount_skus,omitempty"`
	RequiresConfirmation bool               `json:"requires_confirmation,omitempty"`
	Eligible             *bool              `json:"eligible,omitempty"`
	MissingQuantity      *int               `json:"missing_quantity,omitempty"`
	EarnedGiftQuantity   *int               `json:"earned_gift_quantity,omitempty"`
	Kind                 string             `json:"kind,omitempty"`
	BuySlots             [][]string         `json:"buy_slots,omitempty"`
	DiscountPercentBySKU map[string]float64 `json:"discount_percent_by_sku,omitempty"`
	GiftStockState       string             `json:"gift_stock_state,omitempty"`
	ThresholdMet         *bool              `json:"threshold_met,omitempty"`
}

type Source interface {
	// A nil filter discovers all unexpired programs. A nonnil filter requests only active matching codes.
	Fetch(ctx context.Context, programCodes []string) ([]Program, error)
}

type Service struct {
	db           *gorm.DB
	source       Source
	now          func() time.Time
	tenantID     string
	tenantScoped bool
	webDealer    bool
}

func New(gdb *gorm.DB, source Source) *Service {
	return &Service{db: gdb, source: source, now: time.Now}
}

func (s *Service) Configured() bool { return s != nil && s.source != nil }

// ForTenant binds the connection to the one CQA tenant served by this CDP database.
func (s *Service) ForTenant(tenantID string) *Service {
	copy := *s
	copy.tenantID = tenantID
	copy.tenantScoped = true
	return &copy
}

func (s *Service) ConfiguredFor(tenantID string) bool {
	return s.Configured() && s.matchesTenant(tenantID)
}

func (s *Service) matchesTenant(tenantID string) bool {
	return s != nil && tenantID != "" && (!s.tenantScoped || s.tenantID == tenantID)
}

func normalizeApprovals(input []Approval) ([]Approval, error) {
	if len(input) > maxApprovals {
		return nil, fmt.Errorf("%w: tối đa %d chương trình", ErrInvalidApprovals, maxApprovals)
	}
	approvals := make([]Approval, 0, len(input))
	seen := make(map[string]bool, len(input))
	for index, item := range input {
		item.ProgramCode = normalizedCode(item.ProgramCode)
		if !validCode(item.ProgramCode) || seen[item.ProgramCode] {
			return nil, fmt.Errorf("%w: mã chương trình trống, không hợp lệ hoặc trùng tại dòng %d", ErrInvalidApprovals, index+1)
		}
		if len(item.CustomerCodes) > maxCustomers || item.AllCustomers == (len(item.CustomerCodes) != 0) {
			return nil, fmt.Errorf("%w: chọn tất cả đại lý hoặc nhập danh sách mã KH tại dòng %d", ErrInvalidApprovals, index+1)
		}
		codes := make([]string, 0, len(item.CustomerCodes))
		for _, value := range item.CustomerCodes {
			code := normalizedCode(value)
			if !validCode(code) {
				return nil, fmt.Errorf("%w: mã KH trống hoặc không hợp lệ tại dòng %d", ErrInvalidApprovals, index+1)
			}
			codes = append(codes, code)
		}
		item.CustomerCodes = sortedUnique(codes)
		approvals = append(approvals, item)
		seen[item.ProgramCode] = true
	}
	sort.Slice(approvals, func(i, j int) bool { return approvals[i].ProgramCode < approvals[j].ProgramCode })
	return approvals, nil
}

func normalizedCode(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

func validCode(code string) bool {
	return code != "" && utf8.RuneCountInString(code) <= 100 && strings.IndexFunc(code, unicode.IsControl) < 0
}

func sortedUnique(codes []string) []string {
	sort.Strings(codes)
	if len(codes) < 2 {
		return codes
	}
	out := codes[:1]
	for _, code := range codes[1:] {
		if out[len(out)-1] != code {
			out = append(out, code)
		}
	}
	return out
}

func catalogState(age time.Duration, lastSuccess bool, failed bool) string {
	if !lastSuccess {
		if failed {
			return StateUnavailable
		}
		return StatePending
	}
	if failed || age > snapshotMaxAge {
		return StateStale
	}
	return StateCurrent
}

func selectPrograms(programs []Program, approvals []Approval, request LookupRequest, now time.Time, current bool) []Program {
	customerCode := normalizedCode(request.CustomerCode)
	audiences := make(map[string]Approval, len(approvals))
	for _, approval := range approvals {
		audiences[approval.ProgramCode] = approval
	}
	quantities := itemQuantities(request.Items)
	search := searchText(request.Search)
	results := make([]Program, 0)
	for _, program := range programs {
		approval, approved := audiences[program.ProgramCode]
		if !approved || (program.SourceStatus != "" && program.SourceStatus != "active") || len(program.Conditions) == 0 ||
			now.Before(program.StartsAt) || now.After(program.EndsAt) {
			continue
		}
		if customerCode != "" && !approval.AllCustomers && !containsCode(approval.CustomerCodes, customerCode) {
			continue
		}
		if !programMatches(program, search) {
			continue
		}
		program.Audience = nil
		if customerCode == "" {
			program.Audience = &approval
		}
		conditions := make([]Condition, len(program.Conditions))
		for index, condition := range program.Conditions {
			// CDP stores a threshold and a SKU list without the B2B counting rule.
			if condition.BuyQuantity > 0 && len(condition.BuySKUs) > 1 {
				condition.BuyQuantityPooled = approval.PoolBuySKUs
				condition.RequiresConfirmation = condition.RequiresConfirmation || !condition.BuyQuantityPooled
			}
			if current && (request.Items != nil || request.SubtotalVND != nil) {
				condition = evaluate(condition, quantities, request.SubtotalVND, approval.RepeatGifts, len(program.Conditions) == 1)
			}
			conditions[index] = condition
		}
		program.Conditions = conditions
		results = append(results, program)
	}
	return results
}

func selectPendingPrograms(programs []Program, approvals []Approval, search string, now time.Time) []Program {
	approved := make(map[string]bool, len(approvals))
	for _, approval := range approvals {
		approved[approval.ProgramCode] = true
	}
	pending := make([]Program, 0)
	search = searchText(search)
	for _, program := range programs {
		if approved[program.ProgramCode] || now.After(program.EndsAt) || !programMatches(program, search) {
			continue
		}
		program.Audience = nil
		pending = append(pending, program)
	}
	return pending
}

func containsCode(codes []string, code string) bool {
	index := sort.SearchStrings(codes, code)
	return index < len(codes) && codes[index] == code
}

func itemQuantities(items []Item) map[string]int {
	if items == nil {
		return nil
	}
	quantities := make(map[string]int, len(items))
	for _, item := range items {
		if code := normalizedCode(item.SKU); validCode(code) && item.Quantity > 0 {
			quantities[code] = min(maxQuantity, quantities[code]+min(item.Quantity, maxQuantity))
		}
	}
	return quantities
}

func evaluate(condition Condition, quantities map[string]int, subtotal *int64, repeat, singleCondition bool) Condition {
	if condition.RequiresConfirmation {
		return condition
	}
	var counted int
	verified, belowThreshold := true, false
	if condition.BuyQuantity > 0 {
		if quantities == nil || len(condition.BuySKUs) == 0 {
			verified = false
		} else {
			for _, sku := range condition.BuySKUs {
				counted = min(maxQuantity, counted+quantities[sku])
			}
			missing := max(0, condition.BuyQuantity-counted)
			condition.MissingQuantity = &missing
			belowThreshold = missing > 0
		}
	}
	if condition.MinInvoiceAmount > 0 {
		if subtotal == nil || *subtotal < 0 {
			verified = false
		} else if float64(*subtotal) < condition.MinInvoiceAmount {
			belowThreshold = true
		}
	}
	if belowThreshold {
		eligible := false
		condition.Eligible = &eligible
		return condition
	}
	if !verified || condition.GiftQuantity == 0 {
		return condition
	}
	eligible := true
	condition.Eligible = &eligible
	if singleCondition {
		quantity := condition.GiftQuantity
		if repeat && condition.BuyQuantity > 0 {
			quantity *= counted / condition.BuyQuantity
		}
		condition.EarnedGiftQuantity = &quantity
	}
	return condition
}

func programMatches(program Program, search string) bool {
	if search == "" || strings.Contains(searchText(program.ProgramCode), search) || strings.Contains(searchText(program.ProgramName), search) {
		return true
	}
	for _, condition := range program.Conditions {
		if program.Source == SourceWebDealer && strings.Contains(searchText(condition.ConditionCode), search) {
			return true
		}
		for _, codes := range [][]string{condition.BuySKUs, condition.GiftSKUs, condition.DiscountSKUs} {
			for _, code := range codes {
				if strings.Contains(searchText(code), search) || strings.Contains(searchText(program.SKUNames[code]), search) {
					return true
				}
			}
		}
	}
	return false
}

func searchText(text string) string {
	plain := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		if r == 'đ' {
			return 'd'
		}
		return r
	}, norm.NFD.String(strings.ToLower(text)))
	return strings.Join(strings.Fields(plain), " ")
}
