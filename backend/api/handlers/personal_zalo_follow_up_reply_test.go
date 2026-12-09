package handlers

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestPersonalZaloFollowUpReplyChecksExactCustomerMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomer{}, &models.CRMGroupCustomerCode{},
		&models.ZaloCustomer{}, &models.ZaloCustomerCode{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{},
		&models.CampaignFollowUpDelivery{}, &models.Conversation{}, &models.Message{}); err != nil {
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
	insert(&models.Conversation{ID: "conversation", TenantID: tenant, ChannelID: channel.ID,
		ExternalConversationID: composeImportConversationID(personalZaloThreadGroup, group.ZaloGroupID), Metadata: "{}"})
	for _, original := range []struct{ id, rawData string }{
		{"201", `{"sender_uid":"999"}`},
		{"202", `{"sender_uid":"100"}`},
	} {
		insert(&models.Message{ID: original.id, ExternalMessageID: original.id, TenantID: tenant,
			ConversationID: "conversation", SenderType: "agent", ContentType: "text", Content: delivery.MessageText,
			Attachments: "[]", RawData: original.rawData, SentAt: sent})
	}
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
	for _, tc := range []struct{ id, sender, quote, text, want string }{
		{"301", "103", "", "Nhận rồi nhưng đang thiếu 2 món DHWS606343", ""},
		{"302", "102", "", "Nhận rồi nhưng đang thiếu 2 món DHWS606343", ""},
		{"303", "101", "203", "Nhận rồi nhưng đang thiếu 2 món DHWS606343", ""},
		{"304", "101", "201", "Nhận rồi nhưng đang thiếu 2 món DHWS606343", ""},
		{"305", "101", "202", "Nhận rồi nhưng đang thiếu 2 món", cloudifyorders.FollowUpReplyShortage},
	} {
		req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: personalZaloThreadGroup, ThreadID: group.ZaloGroupID, SenderID: tc.sender,
			MessageID: tc.id, Text: tc.text, SentAt: now}
		if tc.quote != "" {
			req.ZaloReply = &engine.ZaloReply{MessageID: tc.quote, Text: delivery.MessageText}
		}
		if err := capturePersonalZaloFollowUpReply(t.Context(), channel, req); err != nil {
			t.Fatal(err)
		}
		var got models.CampaignFollowUpDelivery
		if err := database.Take(&got, "id = ?", delivery.ID).Error; err != nil || got.ReplyStatus != tc.want {
			t.Fatalf("sender %s quote %q reply = %q, want %q, error %v", tc.sender, tc.quote, got.ReplyStatus, tc.want, err)
		}
	}
}
