package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const dropshipAccountingSettingKey = "dropship_accounting"

// AccountingSettings controls the optional Cloudify accounting side of
// Dropship for one tenant. Carrier booking remains independent of this switch.
type AccountingSettings struct {
	Enabled     bool   `json:"enabled"`
	BranchField string `json:"branch_field"`
	BranchID    int64  `json:"branch_id"`
}

// Both the API and stored settings require an explicit billing choice.
// A missing or null flag must never silently disable accounting.
func (s *AccountingSettings) UnmarshalJSON(data []byte) error {
	var input struct {
		Enabled     *bool  `json:"enabled"`
		BranchField string `json:"branch_field"`
		BranchID    int64  `json:"branch_id"`
	}
	if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	if input.Enabled == nil {
		return errInvalid
	}
	*s = AccountingSettings{Enabled: *input.Enabled, BranchField: input.BranchField, BranchID: input.BranchID}
	return nil
}

func normalizeAccountingSettings(settings AccountingSettings) AccountingSettings {
	settings.BranchField = strings.TrimSpace(settings.BranchField)
	return settings
}

func validateAccountingSettings(settings AccountingSettings) error {
	settings = normalizeAccountingSettings(settings)
	if settings.BranchField == "" && settings.BranchID == 0 && !settings.Enabled {
		return nil
	}
	if !branchFieldPattern.MatchString(settings.BranchField) || settings.BranchID <= 0 {
		return errInvalid
	}
	return nil
}

// AccountingSettings returns the tenant's stored setting. A company that never
// saved one has accounting off.
func (s *Service) AccountingSettings(ctx context.Context, tenant string) (AccountingSettings, error) {
	if s == nil {
		return AccountingSettings{}, errors.New("missing dropship service")
	}
	return loadAccountingSettings(ctx, s.DB, tenant)
}

func loadAccountingSettings(ctx context.Context, database *gorm.DB, tenant string) (AccountingSettings, error) {
	return queryAccountingSettings(ctx, database, tenant, false)
}

func queryAccountingSettings(ctx context.Context, database *gorm.DB, tenant string, lock bool) (AccountingSettings, error) {
	if database == nil || strings.TrimSpace(tenant) == "" {
		return AccountingSettings{}, errors.New("missing accounting tenant")
	}
	var rows []models.AppSetting
	query := database.WithContext(ctx)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	if err := query.Where("tenant_id = ? AND setting_key = ?", tenant, dropshipAccountingSettingKey).Limit(1).Find(&rows).Error; err != nil {
		return AccountingSettings{}, err
	}
	if len(rows) == 0 {
		return AccountingSettings{}, nil
	}
	var settings AccountingSettings
	if err := json.Unmarshal([]byte(rows[0].ValuePlain), &settings); err != nil {
		return AccountingSettings{}, errors.New("invalid dropship accounting setting")
	}
	settings = normalizeAccountingSettings(settings)
	if err := validateAccountingSettings(settings); err != nil {
		return AccountingSettings{}, err
	}
	return settings, nil
}

// AdoptLegacyAccounting stores the former environment-based setup as the BBI
// tenant's setting, once, so the database is the only source read at runtime.
// A setting saved earlier is left as it is. Startup stops on an incomplete
// setup rather than let paid shipments become tracking-only.
func (s *Service) AdoptLegacyAccounting(ctx context.Context) error {
	tenant, ok := bbiTenantID()
	if !ok {
		if legacyAccountingEnabled() {
			return errors.New("CQA_DROPSHIP_BBI_TENANT_ID must be a valid non-zero UUID when CQA_DROPSHIP_ACCOUNTING_ENABLED=true")
		}
		return nil
	}
	settings := legacyAccountingSettings(tenant)
	if !settings.Enabled {
		return nil
	}
	var stored int64
	if err := s.DB.WithContext(ctx).Model(&models.AppSetting{}).
		Where("tenant_id = ? AND setting_key = ?", tenant, dropshipAccountingSettingKey).Count(&stored).Error; err != nil {
		return err
	}
	if stored > 0 {
		return nil
	}
	// Another instance may have saved a setting since the check above.
	// Only the web API may replace an existing setting.
	if err := s.writeAccountingSettings(ctx, tenant, settings, clause.OnConflict{DoNothing: true}); err != nil {
		return fmt.Errorf("adopt the former dropship accounting setup (check CQA_DROPSHIP_ERP_BRANCH_FIELD and _ID): %w", err)
	}
	return nil
}

func legacyAccountingEnabled() bool {
	return os.Getenv("CQA_DROPSHIP_ACCOUNTING_ENABLED") == "true"
}

func legacyAccountingSettings(tenant string) AccountingSettings {
	if !legacyAccountingEnabled() || !bbiProductionTenant(tenant) {
		return AccountingSettings{}
	}
	settings := AccountingSettings{
		Enabled:     true,
		BranchField: strings.TrimSpace(os.Getenv("CQA_DROPSHIP_ERP_BRANCH_FIELD")),
	}
	id, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("CQA_DROPSHIP_ERP_BRANCH_ID")), 10, 64)
	if err != nil || id <= 0 || !branchFieldPattern.MatchString(settings.BranchField) {
		// An incomplete legacy setup must still fail ERP preflight. Never
		// silently turn a billed booking into a tracking-only shipment.
		return AccountingSettings{Enabled: true}
	}
	settings.BranchID = id
	return settings
}

// SaveAccountingSettings stores only local tenant configuration. ERP and bank
// verification still happens at the existing booking and billing boundaries.
func (s *Service) SaveAccountingSettings(ctx context.Context, tenant string, settings AccountingSettings) error {
	return s.writeAccountingSettings(ctx, tenant, settings, clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "value_encrypted", "updated_at"}),
	})
}

func (s *Service) writeAccountingSettings(ctx context.Context, tenant string, settings AccountingSettings, conflict clause.OnConflict) error {
	if s == nil || s.DB == nil || strings.TrimSpace(tenant) == "" {
		return errors.New("missing accounting tenant")
	}
	settings = normalizeAccountingSettings(settings)
	if err := validateAccountingSettings(settings); err != nil {
		return err
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	now := time.Now()
	row := models.AppSetting{
		ID: pkg.NewUUID(), TenantID: tenant, SettingKey: dropshipAccountingSettingKey,
		ValuePlain: string(raw), CreatedAt: now, UpdatedAt: now,
	}
	return s.DB.WithContext(ctx).Clauses(conflict).Create(&row).Error
}

// accountingEnabledLocked holds a shared lock on the tenant setting inside the
// caller's transaction so it cannot be disabled between the check and insert.
func accountingEnabledLocked(ctx context.Context, database *gorm.DB, tenant string) (bool, error) {
	settings, err := queryAccountingSettings(ctx, database, tenant, true)
	return settings.Enabled, err
}

// requireAccountingLocked refuses a manual accounting action for a company
// that has accounting off.
func requireAccountingLocked(ctx context.Context, tx *gorm.DB, tenant string) error {
	enabled, err := accountingEnabledLocked(ctx, tx, tenant)
	if err != nil {
		return err
	}
	if !enabled {
		return &Fault{409, "dropship_erp_required"}
	}
	return nil
}

// accountingUnchangedLocked re-reads the setting before a money write is
// reserved: ERP lookups can outlast a settings change.
func accountingUnchangedLocked(ctx context.Context, tx *gorm.DB, tenant string, seen AccountingSettings) (bool, error) {
	locked, err := queryAccountingSettings(ctx, tx, tenant, true)
	return locked.Enabled && locked == seen, err
}
