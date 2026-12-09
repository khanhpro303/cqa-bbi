package handlers

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPersonalZaloFollowUpReplyChecksExactCustomerMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomer{}, &models.CRMGroupCustomerCode{},
		&models.ZaloCustomer{}, &models.ZaloCustomerCode{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{},
		&models.CampaignFollowUpDelivery{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "follow-up-replies"
	createFacebookOAuthTenant(t, database, tenant)
	channel := models.Channel{ID: "personal", TenantID: tenant, ExternalID: "100", Name: "Personal", ChannelType: "personal_zalo_import",
		IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("test")}
	group := models.CRMGroup{ID: "crm-group", TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: "700", Name: "Group", CustomerCode: "S062 - Shop"}
	now := time.Now().UTC()
	sent := now.Add(-time.Hour)
	delivery := models.CampaignFollowUpDelivery{ID: "delivery", TenantID: tenant, CampaignID: "campaign",
		EventID: "event", Trigger: cloudifyorders.KindDeliveryCompleted, OrderID: 10, OrderCode: "DHWS606343",
		CustomerMA: group.CustomerCode, GroupID: group.ID, ChannelID: channel.ID, ZaloGroupID: group.ZaloGroupID,
		DueAt: sent, DeliveredAt: &sent, Status: "sent", MessageText: "Anh/chị đã nhận đủ DHWS606343 chưa ạ?"}
	insert := func(row any) {
		t.Helper()
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	insert(&channel)
	insert(&group)
	insert(&delivery)
	for _, fixture := range []struct{ id, sender, ma string }{
		{"exact", "101", "S062 - Shop"},
		{"other", "102", "S062"},
	} {
		insert(&models.ZaloCustomer{ID: fixture.id, TenantID: tenant, Name: fixture.id, Status: "approved", CustomerCode: fixture.ma})
		insert(&models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: fixture.id})
		insert(&models.PersonalZaloIdentityLink{ID: "link-" + fixture.id, TenantID: tenant, ChannelID: channel.ID,
			AccountExternalID: channel.ExternalID, Kind: personalZaloCustomerIdentity, TargetID: fixture.id,
			SenderID: &fixture.sender, VerifiedAt: &sent, ExpiresAt: sent})
	}
	for _, tc := range []struct{ sender, want string }{
		{"103", ""}, {"102", ""}, {"101", cloudifyorders.FollowUpReplyShortage},
	} {
		req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: personalZaloThreadGroup, ThreadID: group.ZaloGroupID, SenderID: tc.sender,
			MessageID: "reply-" + tc.sender, Text: "Nhận rồi nhưng đang thiếu 2 món DHWS606343", SentAt: now}
		if err := capturePersonalZaloFollowUpReply(t.Context(), channel, req); err != nil {
			t.Fatal(err)
		}
		var got models.CampaignFollowUpDelivery
		if err := database.Take(&got, "id = ?", delivery.ID).Error; err != nil || got.ReplyStatus != tc.want {
			t.Fatalf("sender %s reply = %q, want %q, error %v", tc.sender, got.ReplyStatus, tc.want, err)
		}
	}
}
