package cloudifyorders

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A new-order notice the personal Zalo Chatbot sent to a customer's CRM
// group is tracked like an OA notice, so the customer's reply can confirm it.
// Supervisor drafts and other notice kinds are not tracked.
func TestTrackPersonalOrderNoticeMySQL(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CloudifyOrderConfirmation{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "dealer"
	now := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	if err := database.AutoMigrate(&models.Tenant{}, &models.Channel{}); err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.Tenant{ID: tenant, Name: tenant, Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.Channel{ID: "pz-channel", TenantID: tenant, Name: "Zalo cá nhân", ChannelType: "personal_zalo_import",
		ExternalID: "8", IsActive: true, CredentialsEncrypted: []byte("local-test-fixture"), Metadata: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: "pz-channel", Name: "Đại lý S084",
		ZaloGroupID: "zalo-group", CustomerCode: "S084", CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	event := models.CloudifyOrderEvent{ID: pkg.NewUUID(), TenantID: tenant, Kind: KindCreated, OrderID: 77,
		OrderCode: "DH077", CustomerCode: "S084", CustomerName: "Đại lý S084"}
	customer := InternbotDraftRecipient{ChannelID: "pz-channel", GroupID: "zalo-group", CustomerDelivery: true}
	supervisor := customer
	supervisor.CustomerDelivery = false
	if err := trackPersonalOrderNotice(t.Context(), database, event, "S084", supervisor, now); err != nil {
		t.Fatal(err)
	}
	status := event
	status.ID, status.Kind = pkg.NewUUID(), KindStatusChanged
	if err := trackPersonalOrderNotice(t.Context(), database, status, "S084", customer, now); err != nil {
		t.Fatal(err)
	}
	for range 2 { // A retried send keeps one row.
		if err := trackPersonalOrderNotice(t.Context(), database, event, "S084", customer, now); err != nil {
			t.Fatal(err)
		}
	}
	var rows []models.CloudifyOrderConfirmation
	if err := database.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].GroupID != group.ID || rows[0].ZaloGroupID != "zalo-group" || rows[0].OrderCode != "DH077" ||
		rows[0].CustomerMA != "S084" || rows[0].OutboundMessageID != "" || rows[0].DeliveredAt == nil || rows[0].ConfirmedAt != nil {
		t.Fatalf("tracked rows = %+v", rows)
	}
}
