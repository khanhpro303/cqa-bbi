package agentswitch

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestOn(t *testing.T) {
	for value, want := range map[string]bool{"true": true, " true ": true, "false": false, "": false, "1": false} {
		if On(value) != want {
			t.Errorf("On(%q) = %t", value, !want)
		}
	}
}

func TestSwitchMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	tenant, other := uuid.NewString(), uuid.NewString()
	t.Cleanup(func() { db.DB.Where("tenant_id IN ?", []string{tenant, other}).Delete(&models.AppSetting{}) })
	check := func(step string, want bool) {
		t.Helper()
		on, err := Enabled(db.DB, tenant)
		if err != nil || on != want {
			t.Fatalf("%s: on = %t %v, want %t", step, on, err, want)
		}
		if err := Require(db.DB, tenant); errors.Is(err, ErrOff) == want {
			t.Fatalf("%s: Require = %v", step, err)
		}
		// The pollers' subquery works inside a scoped query.
		var tenants []string
		if err := db.DB.Model(&models.AppSetting{}).Distinct().Where("tenant_id IN (?)", Tenants(db.DB.Where("1 = 0"))).Pluck("tenant_id", &tenants).Error; err != nil {
			t.Fatal(err)
		}
		if slices.Contains(tenants, tenant) != want || slices.Contains(tenants, other) {
			t.Fatalf("%s: tenants = %v", step, tenants)
		}
	}
	check("never set", false)
	for _, on := range []bool{true, false, true} {
		if err := Set(db.DB, tenant, on); err != nil {
			t.Fatal(err)
		}
		check("set", on)
	}
	if err := Set(db.DB, other, false); err != nil {
		t.Fatal(err)
	}
	check("another tenant off", true)
	if _, err := Enabled(nil, tenant); err == nil {
		t.Fatal("no database must be an error, not an answer")
	}
}
