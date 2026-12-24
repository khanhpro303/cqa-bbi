package handlers

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestPersonalZaloFollowUpReplyChecksGroupCustomerMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomer{}, &models.CRMGroupCustomerCode{},
		&models.ZaloCustomer{}, &models.ZaloCustomerCode{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}, &models.CRMGroupEmployee{}, &models.CRMGroupZaloMember{},
		&models.CampaignFollowUpDelivery{}, &models.Conversation{}, &models.Message{}, &models.ChatSession{}); err != nil {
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
	// Every member who is not staff answers for the group's customer, the
	// same as on the OA; staff never do.
	insert(&models.ZaloWhitelist{ID: "staff", TenantID: tenant, ChannelID: channel.ID, ZaloUserID: "104", Name: "Staff", Status: "active"})
	for _, tc := range []struct{ id, sender, quote, text, want, groupCode string }{
		{"301", "104", "202", "Nhận rồi nhưng đang thiếu 2 món", "", ""},
		{"302", "103", "203", "Nhận rồi nhưng đang thiếu 2 món DHWS606343", "", ""},
		{"303", "103", "201", "Nhận rồi nhưng đang thiếu 2 món DHWS606343", "", ""},
		// The group no longer serves the exact mã KH of the order.
		{"304", "103", "202", "Nhận rồi nhưng đang thiếu 2 món", "", "S062"},
		{"305", "103", "202", "Nhận rồi nhưng đang thiếu 2 món", cloudifyorders.FollowUpReplyShortage, ""},
	} {
		code := delivery.CustomerMA
		if tc.groupCode != "" {
			code = tc.groupCode
		}
		if err := database.Model(&group).Update("customer_code", code).Error; err != nil {
			t.Fatal(err)
		}
		req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: personalZaloThreadGroup, ThreadID: group.ZaloGroupID, SenderID: tc.sender,
			MessageID: tc.id, Text: tc.text, SentAt: now}
		if tc.quote != "" {
			req.ZaloReply = &engine.ZaloReply{MessageID: tc.quote, Text: delivery.MessageText}
		}
		// The access the shared policy resolved when the message arrived.
		access, err := engine.ResolveZaloGroupAccess(t.Context(), channel, req.ThreadID, req.SenderID)
		if err != nil {
			t.Fatal(err)
		}
		if err := capturePersonalZaloFollowUpReply(t.Context(), channel, req, access); err != nil {
			t.Fatal(err)
		}
		var got models.CampaignFollowUpDelivery
		if err := database.Take(&got, "id = ?", delivery.ID).Error; err != nil || got.ReplyStatus != tc.want {
			t.Fatalf("sender %s quote %q reply = %q, want %q, error %v", tc.sender, tc.quote, got.ReplyStatus, tc.want, err)
		}
	}
}
