package customerdebt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	HoldModeOff       = "off"
	HoldModeStaffOnly = "staff_only"
	HoldModeOn        = "on"

	HoldReasonOverdueDebt    = "overdue_debt"
	HoldReasonUnderThreshold = "under_threshold"
	HoldReasonExempt         = "exempt"
	HoldReasonOff            = "off"
	HoldReasonNotConfigured  = "not_configured"
	HoldReasonNoRecords      = "no_records"
	HoldReasonUnknownDue     = "unknown_due"
	HoldReasonERPError       = "erp_error"

	holdModeSettingKey   = "order_debt_hold_mode"
	holdDaysSettingKey   = "order_debt_hold_min_overdue_days"
	holdAmountSettingKey = "order_debt_hold_min_overdue_amount"
	holdExemptSettingKey = "order_debt_hold_exempt_customer_codes"
	holdCacheTTL         = 10 * time.Minute
	holdErrorCacheTTL    = time.Minute
	holdCheckTimeout     = 4 * time.Second
	holdCacheTimeout     = 200 * time.Millisecond
)

type HoldSettings struct {
	Mode                string   `json:"mode"`
	MinOverdueDays      int      `json:"min_overdue_days"`
	MinOverdueAmount    Amount   `json:"min_overdue_amount"`
	ExemptCustomerCodes []string `json:"exempt_customer_codes"`
}

type Hold struct {
	Mode             string `json:"mode"`
	Blocked          bool   `json:"blocked"`
	Reason           string `json:"reason"`
	OverdueAmount    Amount `json:"overdue_amount"`
	UnknownDueAmount Amount `json:"unknown_due_amount"`
	MaxOverdueDays   int    `json:"max_overdue_days"`
	OldestDueDate    string `json:"oldest_due_date,omitempty"`
	ClosingBalance   Amount `json:"closing_balance"`
	Estimated        bool   `json:"estimated,omitempty"`
	Currency         string `json:"currency,omitempty"`
}

type cachedHold struct {
	Hold
	Settings HoldSettings `json:"settings"`
	Error    string       `json:"error,omitempty"`
}

var (
	holdLoadSettings  = LoadHoldSettings
	holdLoadJobConfig = LoadJobConfig
	holdFetch         = Fetch
	holdErrorLogMu    sync.Mutex
	holdErrorLoggedAt = map[string]time.Time{}
)

func defaultHoldSettings() HoldSettings {
	return HoldSettings{Mode: HoldModeOff, ExemptCustomerCodes: []string{}}
}

func ValidateHoldSettings(settings HoldSettings) error {
	settings = normalizeHoldSettings(settings)
	switch settings.Mode {
	case HoldModeOff, HoldModeStaffOnly, HoldModeOn:
	default:
		return errors.New("Chế độ giữ đơn phải là off, staff_only hoặc on.")
	}
	if settings.MinOverdueDays < 0 {
		return errors.New("Số ngày quá hạn tối thiểu không được âm.")
	}
	if settings.MinOverdueAmount < 0 {
		return errors.New("Số tiền quá hạn tối thiểu không được âm.")
	}
	seen := make(map[string]bool, len(settings.ExemptCustomerCodes))
	for _, code := range settings.ExemptCustomerCodes {
		code = strings.TrimSpace(code)
		if code == "" || len([]rune(code)) > 100 || strings.ContainsAny(code, ",\r\n") {
			return errors.New("Danh sách mã khách miễn giữ đơn không hợp lệ.")
		}
		if seen[code] {
			return errors.New("Danh sách mã khách miễn giữ đơn bị trùng.")
		}
		seen[code] = true
	}
	return nil
}

func LoadHoldSettings(ctx context.Context, database *gorm.DB, tenantID string) (HoldSettings, error) {
	settings := defaultHoldSettings()
	if database == nil || strings.TrimSpace(tenantID) == "" {
		return settings, errors.New("missing debt-hold tenant")
	}
	keys := []string{holdModeSettingKey, holdDaysSettingKey, holdAmountSettingKey, holdExemptSettingKey}
	var rows []models.AppSetting
	if err := database.WithContext(ctx).Select("setting_key", "value_plain").
		Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&rows).Error; err != nil {
		return settings, err
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.SettingKey] = strings.TrimSpace(row.ValuePlain)
	}
	if mode := values[holdModeSettingKey]; mode != "" {
		settings.Mode = mode
	}
	if raw := values[holdDaysSettingKey]; raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			return settings, errors.New("Số ngày quá hạn tối thiểu không hợp lệ.")
		}
		settings.MinOverdueDays = value
	}
	if raw := values[holdAmountSettingKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &settings.MinOverdueAmount); err != nil {
			return settings, errors.New("Số tiền quá hạn tối thiểu không hợp lệ.")
		}
	}
	if raw := values[holdExemptSettingKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &settings.ExemptCustomerCodes); err != nil {
			return settings, errors.New("Danh sách mã khách miễn giữ đơn không hợp lệ.")
		}
	}
	settings = normalizeHoldSettings(settings)
	return settings, ValidateHoldSettings(settings)
}

func SaveHoldSettings(ctx context.Context, database *gorm.DB, tenantID string, settings HoldSettings) error {
	if database == nil || strings.TrimSpace(tenantID) == "" {
		return errors.New("missing debt-hold tenant")
	}
	settings = normalizeHoldSettings(settings)
	if err := ValidateHoldSettings(settings); err != nil {
		return err
	}
	amount, _ := settings.MinOverdueAmount.MarshalJSON()
	exempt, err := json.Marshal(settings.ExemptCustomerCodes)
	if err != nil {
		return err
	}
	values := map[string]string{
		holdModeSettingKey:   settings.Mode,
		holdDaysSettingKey:   strconv.Itoa(settings.MinOverdueDays),
		holdAmountSettingKey: string(amount),
		holdExemptSettingKey: string(exempt),
	}
	now := time.Now()
	return database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for key, value := range values {
			row := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value, CreatedAt: now, UpdatedAt: now}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
				DoUpdates: clause.Assignments(map[string]any{"value_plain": value, "updated_at": now}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func CheckHold(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, customerCode string) (Hold, error) {
	return checkCreationHold(ctx, database, tenantID, encryptionKey, customerCode, true)
}

// CheckHoldFresh applies the creation rules to current Cloudify data at confirmation.
func CheckHoldFresh(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, customerCode string) (Hold, error) {
	return checkCreationHold(ctx, database, tenantID, encryptionKey, customerCode, false)
}

func checkCreationHold(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, customerCode string, useCache bool) (Hold, error) {
	settings, err := holdLoadSettings(ctx, database, tenantID)
	if err != nil {
		return holdFailure(tenantID, HoldModeOff, fmt.Errorf("%w: %w", ErrHoldSettingsUnavailable, err))
	}
	hold := Hold{Mode: settings.Mode, Reason: HoldReasonOff}
	if settings.Mode == HoldModeOff {
		return hold, nil
	}
	customerCode = strings.TrimSpace(customerCode)
	if customerCode == "" {
		return holdFailure(tenantID, settings.Mode, errors.New("missing debt-hold customer code"))
	}
	for _, exempt := range settings.ExemptCustomerCodes {
		if customerCode == exempt {
			hold.Reason = HoldReasonExempt
			return hold, nil
		}
	}
	if useCache {
		if cached, ok := readCachedHold(ctx, tenantID, customerCode); ok && sameHoldSettings(cached.Settings, settings) {
			if cached.Error != "" {
				return cached.Hold, errors.New(cached.Error)
			}
			return cached.Hold, nil
		}
	}

	hold, err = evaluateHoldFresh(ctx, database, tenantID, encryptionKey, customerCode, settings, true)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeCachedHold(ctx, tenantID, customerCode, cachedHold{Hold: hold, Settings: settings}, holdErrorCacheTTL)
		return hold, nil
	}
	if err != nil {
		return cacheHoldFailure(ctx, tenantID, customerCode, settings, err)
	}
	writeCachedHold(ctx, tenantID, customerCode, cachedHold{Hold: hold, Settings: settings}, holdCacheTTL)
	return hold, nil
}

// EvaluateHold runs a fresh creation-hold preview using the supplied settings.
// It deliberately evaluates an off configuration so the settings screen can
// show what would happen before an administrator enables the feature.
func EvaluateHold(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, customerCode string, settings HoldSettings) (Hold, error) {
	settings = normalizeHoldSettings(settings)
	if err := ValidateHoldSettings(settings); err != nil {
		return Hold{Mode: settings.Mode, Reason: HoldReasonERPError}, err
	}
	customerCode = strings.TrimSpace(customerCode)
	if customerCode == "" {
		return holdFailure(tenantID, settings.Mode, errors.New("missing debt-hold customer code"))
	}
	for _, exempt := range settings.ExemptCustomerCodes {
		if customerCode == exempt {
			return Hold{Mode: settings.Mode, Reason: HoldReasonExempt}, nil
		}
	}
	hold, err := evaluateHoldFresh(ctx, database, tenantID, encryptionKey, customerCode, settings, true)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return hold, nil
	}
	return hold, err
}

// CheckApprovalHold always uses fresh Cloudify data. In on mode approval is
// blocked for any positive overdue amount, independently of creation thresholds
// and exemptions. An unavailable or ambiguous debt result also blocks approval.
func CheckApprovalHold(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, customerCode string) (Hold, error) {
	settings, err := holdLoadSettings(ctx, database, tenantID)
	if err != nil {
		return approvalHoldFailure(tenantID, HoldModeOn, HoldReasonERPError, err)
	}
	if settings.Mode == HoldModeOff {
		return Hold{Mode: settings.Mode, Reason: HoldReasonOff}, nil
	}
	customerCode = strings.TrimSpace(customerCode)
	if customerCode == "" {
		return approvalHoldFailure(tenantID, settings.Mode, HoldReasonERPError, errors.New("missing debt-hold customer code"))
	}
	hold, err := evaluateHoldFresh(ctx, database, tenantID, encryptionKey, customerCode, settings, false)
	if err != nil {
		if settings.Mode == HoldModeOn {
			hold.Blocked = true
		}
		logHoldError(tenantID, err)
		return hold, err
	}
	if hold.Reason == HoldReasonUnknownDue {
		err = errors.New("cannot verify overdue debt because due dates are unavailable")
		if settings.Mode == HoldModeOn {
			hold.Blocked = true
		}
		logHoldError(tenantID, err)
		return hold, err
	}
	if hold.Reason == HoldReasonNoRecords {
		err = errors.New("cannot verify overdue debt because the scoped report returned no records")
		if settings.Mode == HoldModeOn {
			hold.Blocked = true
		}
		logHoldError(tenantID, err)
		return hold, err
	}
	hold.Blocked = settings.Mode == HoldModeOn && hold.Reason == HoldReasonOverdueDebt
	return hold, nil
}

func evaluateHoldFresh(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, customerCode string, settings HoldSettings, thresholds bool) (Hold, error) {
	hold := Hold{Mode: settings.Mode, Reason: HoldReasonUnderThreshold}
	checkCtx, cancel := context.WithTimeout(ctx, holdCheckTimeout)
	defer cancel()
	cfg, err := holdLoadJobConfig(checkCtx, database, tenantID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		hold.Reason = HoldReasonNotConfigured
		return hold, err
	}
	if err != nil {
		hold.Reason = HoldReasonERPError
		return hold, err
	}
	report, err := holdFetch(checkCtx, database, tenantID, encryptionKey, cfg, []string{customerCode}, time.Now())
	if err != nil {
		hold.Reason = HoldReasonERPError
		return hold, err
	}
	hold.Currency = report.Currency
	customer, found := report.Customer(customerCode)
	if !found {
		hold.Reason = HoldReasonNoRecords
		return hold, nil
	}
	hold.OverdueAmount = customer.Totals.OverdueAmount
	hold.UnknownDueAmount = customer.Totals.UnknownDueAmount
	hold.MaxOverdueDays = customer.MaxOverdueDays
	hold.OldestDueDate = customer.OldestDueDate
	hold.ClosingBalance = customer.ClosingBalance
	hold.Estimated = report.DueDatesEstimated
	switch {
	case hold.OverdueAmount > 0 && (!thresholds ||
		(hold.OverdueAmount >= settings.MinOverdueAmount && hold.MaxOverdueDays >= settings.MinOverdueDays)):
		hold.Blocked = true
		hold.Reason = HoldReasonOverdueDebt
	case hold.OverdueAmount == 0 && hold.UnknownDueAmount > 0:
		hold.Reason = HoldReasonUnknownDue
	default:
		hold.Reason = HoldReasonUnderThreshold
	}
	return hold, nil
}

func cacheHoldFailure(ctx context.Context, tenantID, customerCode string, settings HoldSettings, err error) (Hold, error) {
	hold, returned := holdFailure(tenantID, settings.Mode, err)
	writeCachedHold(ctx, tenantID, customerCode, cachedHold{Hold: hold, Settings: settings, Error: returned.Error()}, holdErrorCacheTTL)
	return hold, returned
}

func approvalHoldFailure(tenantID, mode, reason string, err error) (Hold, error) {
	hold := Hold{Mode: mode, Reason: reason, Blocked: mode == HoldModeOn}
	logHoldError(tenantID, err)
	return hold, err
}

func sameHoldSettings(left, right HoldSettings) bool {
	if left.Mode != right.Mode || left.MinOverdueDays != right.MinOverdueDays ||
		left.MinOverdueAmount != right.MinOverdueAmount ||
		len(left.ExemptCustomerCodes) != len(right.ExemptCustomerCodes) {
		return false
	}
	for i := range left.ExemptCustomerCodes {
		if left.ExemptCustomerCodes[i] != right.ExemptCustomerCodes[i] {
			return false
		}
	}
	return true
}

func normalizeHoldSettings(settings HoldSettings) HoldSettings {
	settings.Mode = strings.TrimSpace(settings.Mode)
	codes := make([]string, len(settings.ExemptCustomerCodes))
	for i, code := range settings.ExemptCustomerCodes {
		codes[i] = strings.TrimSpace(code)
	}
	settings.ExemptCustomerCodes = codes
	return settings
}

// ErrHoldSettingsUnavailable: the tenant's debt-hold settings could not be
// read, so whether the rule is on is unknown. Its Hold says Off only because
// it has to say something: a caller must not read it as "the rule is off".
var ErrHoldSettingsUnavailable = errors.New("debt-hold settings unavailable")

func holdFailure(tenantID, mode string, err error) (Hold, error) {
	hold := Hold{Mode: mode, Reason: HoldReasonERPError}
	logHoldError(tenantID, err)
	return hold, err
}

func logHoldError(tenantID string, err error) {
	now := time.Now()
	holdErrorLogMu.Lock()
	last := holdErrorLoggedAt[tenantID]
	if now.Sub(last) >= time.Hour {
		holdErrorLoggedAt[tenantID] = now
		holdErrorLogMu.Unlock()
		log.Printf("[order-debt-hold] tenant %s check failed: %v", tenantID, err)
		return
	}
	holdErrorLogMu.Unlock()
}

func holdCacheKey(tenantID, customerCode string) string {
	return fmt.Sprintf("debt-hold:%s:%s", tenantID, customerCode)
}

func readCachedHold(ctx context.Context, tenantID, customerCode string) (cachedHold, bool) {
	if db.RedisClient == nil {
		return cachedHold{}, false
	}
	cacheCtx, cancel := context.WithTimeout(ctx, holdCacheTimeout)
	defer cancel()
	data, err := db.RedisClient.Get(cacheCtx, holdCacheKey(tenantID, customerCode)).Bytes()
	if err != nil {
		return cachedHold{}, false
	}
	var cached cachedHold
	if json.Unmarshal(data, &cached) != nil {
		return cachedHold{}, false
	}
	return cached, true
}

func writeCachedHold(ctx context.Context, tenantID, customerCode string, cached cachedHold, ttl time.Duration) {
	if db.RedisClient == nil {
		return
	}
	data, err := json.Marshal(cached)
	if err == nil {
		cacheCtx, cancel := context.WithTimeout(ctx, holdCacheTimeout)
		defer cancel()
		_ = db.RedisClient.Set(cacheCtx, holdCacheKey(tenantID, customerCode), data, ttl).Err()
	}
}
