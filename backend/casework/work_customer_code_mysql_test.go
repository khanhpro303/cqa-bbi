package casework_test

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Work opened in a customer's Zalo group carries that group's mã KH (S052,
// 2026-12-14: case T117222517375 had none), so it shows when staff filter
// cases by customer. A group serving several codes, or no CRM group, has none.
func TestWorkInACustomerGroupCarriesItsCodeMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.Tenant{}, &models.Channel{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenant := "3c1f5b0e-cc0d-4a51-9d2b-7f0e1a2b3c4d"
	clean := func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CRMGroupCustomerCode{})
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	}
	clean()
	t.Cleanup(clean)
	now := time.Date(2026, 12, 14, 2, 51, 0, 0, time.UTC)
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo cá nhân",
		ExternalID: "pz-" + tenant[:8], Metadata: "{}", IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	group := func(zaloGroupID, legacy string, codes ...string) {
		row := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: zaloGroupID, ZaloGroupID: zaloGroupID,
			ChannelID: channel.ID, CustomerCode: legacy, CreatedAt: now, UpdatedAt: now}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		for _, code := range codes {
			if err := db.DB.Create(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: row.ID,
				CustomerCode: code, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	group("g-s052", "s052")
	group("g-linked", "", "S084")
	group("g-two", "", "S090", "S091")
	for thread, want := range map[string]string{"g-s052": "s052", "g-linked": "S084", "g-two": "", "g-none": ""} {
		work, err := casework.Save(ctx, casework.Input{
			TenantID: tenant, ChannelID: channel.ID, ThreadType: "group", ThreadID: thread,
			SenderID: "customer", TurnID: "turn-" + thread, Source: "internbot", Ref: pkg.NewUUID()[:12],
			Title: "Gửi bill đơn", At: now,
		})
		if err != nil || work.CustomerCode != want {
			t.Errorf("%s: customer code = %q, want %q (%v)", thread, work.CustomerCode, want, err)
		}
	}
}
