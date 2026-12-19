package db

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The old "Mã khách dự phòng" map marked a group as a customer's chat, so it
// could never be a staff-only alert destination. Retiring the map keeps that
// mark in CRM, as an archived customer group the bot does not serve.
func TestRetireComplaintGroupCustomerFallbackKeepsCustomerGroupsOutOfStaffAlerts(t *testing.T) {
	database := promptMigrationTestDatabase(t)
	if err := database.AutoMigrate(&models.Tenant{}, &models.Channel{}, &models.Conversation{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.CRMGroupCustomer{}, &models.CRMGroupOwner{}); err != nil {
		t.Fatal(err)
	}
	previousDB := DB
	DB = database
	t.Cleanup(func() { DB = previousDB })

	tenant, now := pkg.NewUUID(), time.Now()
	mapped, linked, gone := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "100", Name: "Zalo",
		CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now,
		Metadata: `{"sync_scope":"all","complaint_group_customers":{"` + mapped + `":" S001 ","` + linked + `":"S002","` + gone + `":"S003"}}`}
	odd := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "102", Name: "Zalo 3",
		CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now, Metadata: `{"complaint_group_customers":"S009"}`}
	rows := []any{&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&channel, &odd,
		&models.Conversation{ID: mapped, TenantID: tenant, ChannelID: channel.ID, ExternalConversationID: "group:555", CustomerName: "Shop A", Metadata: "{}", CreatedAt: now, UpdatedAt: now},
		&models.Conversation{ID: linked, TenantID: tenant, ChannelID: channel.ID, ExternalConversationID: "group:666", CustomerName: "Shop B", Metadata: "{}", CreatedAt: now, UpdatedAt: now},
		// Already a customer group in CRM: nothing to add.
		&models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: "666", Name: "Shop B (CRM)", CustomerCode: "S002", CreatedAt: now, UpdatedAt: now},
		// A staff-only group elsewhere that the old map named as a customer's chat.
		&models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: "555", Name: "Nhóm nội bộ", BotInternal: true, CreatedAt: now, UpdatedAt: now},
	}
	for _, row := range rows {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := CheckInternalZaloGroup(database, tenant, "555"); err != nil {
		t.Fatalf("precondition: %v", err)
	}

	for range 2 {
		retireComplaintGroupCustomerFallback()
	}

	var archived []models.CRMGroup
	if err := database.Unscoped().Where("tenant_id = ? AND archived_at IS NOT NULL", tenant).Find(&archived).Error; err != nil {
		t.Fatal(err)
	}
	if len(archived) != 1 || archived[0].ZaloGroupID != "555" || archived[0].CustomerCode != "S001" ||
		archived[0].ChannelID != channel.ID || archived[0].Name != "Shop A" || archived[0].BotInternal {
		t.Fatalf("archived customer groups = %+v", archived)
	}
	var served int64
	database.Model(&models.CRMGroup{}).Where("tenant_id = ? AND zalo_group_id = ? AND customer_code <> ''", tenant, "555").Count(&served)
	if served != 0 {
		t.Fatal("the bot would serve a group the old map only named")
	}
	if err := CheckInternalZaloGroup(database, tenant, "555"); err == nil {
		t.Fatal("a group the old map named as a customer's chat became a staff destination")
	}
	for _, ch := range []models.Channel{channel, odd} {
		var left int64
		database.Model(&models.Channel{}).Where("id = ? AND JSON_CONTAINS_PATH(metadata, 'one', '$.complaint_group_customers')", ch.ID).Count(&left)
		if left != 0 {
			t.Fatalf("channel %s still holds the old map", ch.Name)
		}
	}
	var kept models.Channel
	if err := database.Take(&kept, "id = ?", channel.ID).Error; err != nil || kept.Metadata == "" || !strings.Contains(kept.Metadata, "sync_scope") {
		t.Fatalf("other channel settings were lost: %q %v", kept.Metadata, err)
	}
}
