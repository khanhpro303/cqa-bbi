package dropship

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestValidateAccountingSettings(t *testing.T) {
	for _, test := range []struct {
		name     string
		settings AccountingSettings
		valid    bool
	}{
		{name: "disabled empty", settings: AccountingSettings{}, valid: true},
		{name: "enabled complete", settings: AccountingSettings{Enabled: true, BranchField: "DON_VI_ID", BranchID: 7}, valid: true},
		{name: "disabled configured", settings: AccountingSettings{BranchField: "DON_VI_ID", BranchID: 7}, valid: true},
		{name: "enabled empty", settings: AccountingSettings{Enabled: true}, valid: false},
		{name: "missing branch id", settings: AccountingSettings{BranchField: "DON_VI_ID"}, valid: false},
		{name: "invalid branch field", settings: AccountingSettings{BranchField: "DON VI", BranchID: 7}, valid: false},
		{name: "negative branch id", settings: AccountingSettings{BranchField: "DON_VI_ID", BranchID: -1}, valid: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := validateAccountingSettings(test.settings) == nil; got != test.valid {
				t.Fatalf("valid=%v, want %v", got, test.valid)
			}
		})
	}
}

func TestLegacyAccountingSettingsRequiresCompleteExplicitConfiguration(t *testing.T) {
	tenant := uuid.NewString()
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tenant)
	t.Setenv("CQA_DROPSHIP_ACCOUNTING_ENABLED", "true")
	t.Setenv("CQA_DROPSHIP_ERP_BRANCH_FIELD", "DON_VI_ID")
	t.Setenv("CQA_DROPSHIP_ERP_BRANCH_ID", "7")

	got := legacyAccountingSettings(tenant)
	if !got.Enabled || got.BranchField != "DON_VI_ID" || got.BranchID != 7 {
		t.Fatalf("legacyAccountingSettings()=%+v", got)
	}
	if other := legacyAccountingSettings(uuid.NewString()); other.Enabled {
		t.Fatal("legacy settings leaked to another tenant")
	}
	for _, id := range []string{"", "9223372036854775808"} {
		t.Setenv("CQA_DROPSHIP_ERP_BRANCH_ID", id)
		if incomplete := legacyAccountingSettings(strings.ToUpper(tenant)); !incomplete.Enabled || validateAccountingSettings(incomplete) == nil {
			t.Fatalf("incomplete legacy setup must block ERP preflight: %+v", incomplete)
		}
	}
}

func TestAccountingSettingsRoundTripMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := database.AutoMigrate(&models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	tenant := uuid.NewString()
	t.Cleanup(func() {
		database.Where("tenant_id = ? AND setting_key = ?", tenant, dropshipAccountingSettingKey).Delete(&models.AppSetting{})
	})
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tenant)
	t.Setenv("CQA_DROPSHIP_ACCOUNTING_ENABLED", "true")
	t.Setenv("CQA_DROPSHIP_ERP_BRANCH_FIELD", "LEGACY_BRANCH_ID")
	t.Setenv("CQA_DROPSHIP_ERP_BRANCH_ID", "99")

	service := New(database, "")
	stored := func(want AccountingSettings) {
		t.Helper()
		if got, err := service.AccountingSettings(t.Context(), tenant); err != nil || got != want {
			t.Fatalf("AccountingSettings()=%+v, %v want %+v", got, err, want)
		}
	}
	adopt := func() {
		t.Helper()
		if err := service.AdoptLegacyAccounting(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	stored(AccountingSettings{}) // the environment is not read at runtime
	t.Setenv("CQA_DROPSHIP_ERP_BRANCH_ID", "")
	if service.AdoptLegacyAccounting(t.Context()) == nil {
		t.Fatal("an incomplete former setup must stop startup")
	}
	stored(AccountingSettings{})
	t.Setenv("CQA_DROPSHIP_ERP_BRANCH_ID", "99")
	adopt()
	stored(AccountingSettings{Enabled: true, BranchField: "LEGACY_BRANCH_ID", BranchID: 99})

	want := AccountingSettings{Enabled: true, BranchField: "DON_VI_ID", BranchID: 7}
	if err := service.SaveAccountingSettings(t.Context(), tenant, want); err != nil {
		t.Fatal(err)
	}
	got, err := service.AccountingSettings(t.Context(), tenant)
	if err != nil || got != want {
		t.Fatalf("AccountingSettings()=%+v, %v want %+v", got, err, want)
	}
	if err := database.Transaction(func(tx *gorm.DB) error {
		enabled, err := accountingEnabledLocked(t.Context(), tx, tenant)
		if err != nil {
			return err
		}
		if !enabled {
			return errors.New("saved tenant setting did not override legacy environment")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	want.Enabled = false
	if err := service.SaveAccountingSettings(t.Context(), tenant, want); err != nil {
		t.Fatal(err)
	}
	got, err = service.AccountingSettings(t.Context(), tenant)
	if err != nil || got != want {
		t.Fatalf("disabled settings = %+v, %v want %+v", got, err, want)
	}
	for _, raw := range []string{"null", "{}", `{"enabled":null}`} {
		if err := database.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", tenant, dropshipAccountingSettingKey).
			Update("value_plain", raw).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := service.AccountingSettings(t.Context(), tenant); err == nil {
			t.Errorf("accepted incomplete stored setting %s", raw)
		}
	}
}
