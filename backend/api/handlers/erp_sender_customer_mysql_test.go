package handlers

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// "Của mình" is the customer who asks. A staff member whose Zalo also carries a
// customer record is not that customer, 1:1 or in a customer's group.
func TestStaffAreNotTheirOwnCustomerMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })
	if err := db.DB.AutoMigrate(&models.Tenant{}, &models.Channel{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.ZaloCustomerCode{}); err != nil {
		t.Fatal(err)
	}
	now, tenant, channel := time.Now(), pkg.NewUUID(), pkg.NewUUID()
	rows := []any{
		&models.Tenant{ID: tenant, Name: "Hai vai", Slug: "hv-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&models.Channel{ID: channel, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, ZaloUserID: "10001", Name: "Nam", Status: "active", CreatedAt: now, UpdatedAt: now},
		&models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: "10001", Name: "Shop của Nam", CustomerCode: "S001", Status: "approved", CreatedAt: now, UpdatedAt: now},
		&models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: "20002", Name: "Chị Thuần", CustomerCode: "S084", Status: "approved", CreatedAt: now, UpdatedAt: now},
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.ZaloCustomer{}, &models.ZaloWhitelist{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	for _, tc := range []struct{ name, sender, tier, group, want string }{
		{"customer 1:1", "20002", "public", "", "S084"},
		{"customer in a group", "20002", "public", "g1", "S084"},
		{"staff 1:1", "10001", agents.TierPrivate, "", ""},
		{"staff in a customer group", "10001", "public", "g1", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &engine.GroupPermissionContext{TenantID: tenant, ChannelID: channel, ZaloUserID: tc.sender, AgentType: tc.tier, ZaloGroupID: tc.group}
			if got := strings.Join(zaloSenderCustomerCodes(t.Context(), p, tenant), ","); got != tc.want {
				t.Fatalf("own codes = %q, want %q", got, tc.want)
			}
		})
	}
	// The same person reporting a complaint: under the name they work by, or the
	// one they buy by.
	if staff, customer := zaloPersonName(tenant, "10001", true), zaloPersonName(tenant, "10001", false); staff != "Nam" || customer != "Shop của Nam" {
		t.Fatalf("reporter = %q as staff, %q as the customer", staff, customer)
	}
}
