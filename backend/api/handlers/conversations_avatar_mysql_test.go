package handlers

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestConversationMessageStaffAvatarsAreScopedToVerifiedActiveStaff(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{},
		&models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-a")
	createFacebookOAuthTenant(t, database, "tenant-b")

	channels := []models.Channel{
		{ID: "personal-a", TenantID: "tenant-a", ChannelType: "personal_zalo_import", Name: "Personal A", ExternalID: "900", IsActive: true, Metadata: "{}"},
		{ID: "personal-other", TenantID: "tenant-a", ChannelType: "personal_zalo_import", Name: "Personal Other", ExternalID: "901", IsActive: true, Metadata: "{}"},
		{ID: "oa-a", TenantID: "tenant-a", ChannelType: "zalo_oa", Name: "OA A", ExternalID: "oa-a", IsActive: true, Metadata: "{}"},
		{ID: "oa-other", TenantID: "tenant-a", ChannelType: "zalo_oa", Name: "OA Other", ExternalID: "oa-other", IsActive: true, Metadata: "{}"},
		{ID: "personal-b", TenantID: "tenant-b", ChannelType: "personal_zalo_import", Name: "Personal B", ExternalID: "902", IsActive: true, Metadata: "{}"},
	}
	for i := range channels {
		channels[i].CredentialsEncrypted = []byte("test")
	}
	if err := database.Create(&channels).Error; err != nil {
		t.Fatal(err)
	}

	whitelist := []models.ZaloWhitelist{
		{ID: "local-active", TenantID: "tenant-a", ChannelID: "personal-a", ZaloUserID: "111", Name: "Local", Avatar: "https://img.example/local.jpg", Status: "active"},
		{ID: "oa-active", TenantID: "tenant-a", ChannelID: "oa-a", ZaloUserID: "811", Name: "OA Staff", Avatar: "https://img.example/oa.jpg", Status: "active"},
		{ID: "local-revoked", TenantID: "tenant-a", ChannelID: "personal-a", ZaloUserID: "333", Name: "Revoked", Avatar: "https://img.example/revoked.jpg", Status: "pending"},
		{ID: "other-channel", TenantID: "tenant-a", ChannelID: "personal-other", ZaloUserID: "444", Name: "Other", Avatar: "https://img.example/other.jpg", Status: "active"},
		{ID: "other-oa", TenantID: "tenant-a", ChannelID: "oa-other", ZaloUserID: "888", Name: "Other OA", Avatar: "https://img.example/other-oa.jpg", Status: "active"},
		{ID: "other-tenant", TenantID: "tenant-b", ChannelID: "personal-b", ZaloUserID: "555", Name: "Other Tenant", Avatar: "https://img.example/other-tenant.jpg", Status: "active"},
		{ID: "unsafe-avatar", TenantID: "tenant-a", ChannelID: "personal-a", ZaloUserID: "666", Name: "Unsafe", Avatar: "http://img.example/unsafe.jpg", Status: "active"},
	}
	if err := database.Create(&whitelist).Error; err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	linkedSender := "222"
	link := models.PersonalZaloIdentityLink{
		ID: "linked-staff", TenantID: "tenant-a", ChannelID: "personal-a", AccountExternalID: "900",
		Kind: personalZaloStaffIdentity, TargetID: "oa-active", SenderID: &linkedSender, VerifiedAt: &now,
		ExpiresAt: now, CreatedAt: now,
	}
	if err := database.Create(&link).Error; err != nil {
		t.Fatal(err)
	}

	conversation := models.Conversation{ID: "conversation-a", TenantID: "tenant-a", ChannelID: "personal-a"}
	messages := []models.Message{
		{ID: "local-current", SenderExternalID: "111", RawData: "{\"sender_uid\":\"999\"}"},
		{ID: "local-history", RawData: "{\"sender_uid\":\"111\"}"},
		{ID: "system", SenderType: "system", SenderExternalID: "111", RawData: "{\"sender_uid\":\"111\"}"},
		{ID: "linked-oa", RawData: "{\"sender_uid\":\"222\"}"},
		{ID: "revoked", RawData: "{\"sender_uid\":\"333\"}"},
		{ID: "cross-channel", RawData: "{\"sender_uid\":\"444\"}"},
		{ID: "cross-tenant", RawData: "{\"sender_uid\":\"555\"}"},
		{ID: "unsafe", RawData: "{\"sender_uid\":\"666\"}"},
		{ID: "invalid", RawData: "{\"sender_uid\":\"not-a-zalo-uid\"}"},
	}
	avatars, err := conversationMessageStaffAvatars(database, conversation, messages)
	if err != nil {
		t.Fatal(err)
	}
	if avatars["local-current"] != "https://img.example/local.jpg" ||
		avatars["local-history"] != "https://img.example/local.jpg" ||
		avatars["linked-oa"] != "https://img.example/oa.jpg" {
		t.Fatalf("resolved avatars = %#v", avatars)
	}
	for _, messageID := range []string{"system", "revoked", "cross-channel", "cross-tenant", "unsafe", "invalid"} {
		if avatars[messageID] != "" {
			t.Fatalf("message %s leaked avatar %q", messageID, avatars[messageID])
		}
	}

	mismatchedConversation := conversation
	mismatchedConversation.Metadata = `{"account_external_id":"rebound-account"}`
	avatars, err = conversationMessageStaffAvatars(database, mismatchedConversation, messages)
	if err != nil {
		t.Fatal(err)
	}
	if len(avatars) != 0 {
		t.Fatalf("account-rebound conversation leaked avatars = %#v", avatars)
	}

	if err := database.Model(&models.ZaloWhitelist{}).Where("id = ?", link.TargetID).Update("status", "pending").Error; err != nil {
		t.Fatal(err)
	}
	avatars, err = conversationMessageStaffAvatars(database, conversation, messages)
	if err != nil {
		t.Fatal(err)
	}
	if avatars["linked-oa"] != "" || avatars["local-current"] == "" {
		t.Fatalf("avatars after revoking the linked whitelist entry = %#v", avatars)
	}
}

func TestConversationMessageStaffAvatarsForZaloOAUseExactChannel(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.ZaloWhitelist{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant")
	channels := []models.Channel{
		{ID: "oa", TenantID: "tenant", ChannelType: "zalo_oa", Name: "OA", ExternalID: "oa", IsActive: true, Metadata: "{}"},
		{ID: "other", TenantID: "tenant", ChannelType: "zalo_oa", Name: "Other", ExternalID: "other", IsActive: true, Metadata: "{}"},
	}
	for i := range channels {
		channels[i].CredentialsEncrypted = []byte("test")
	}
	if err := database.Create(&channels).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&[]models.ZaloWhitelist{
		{ID: "matched", TenantID: "tenant", ChannelID: "oa", ZaloUserID: "777", Name: "Matched", Avatar: "https://img.example/matched.jpg", Status: "active"},
		{ID: "wrong-channel", TenantID: "tenant", ChannelID: "other", ZaloUserID: "888", Name: "Other", Avatar: "https://img.example/other.jpg", Status: "active"},
	}).Error; err != nil {
		t.Fatal(err)
	}

	avatars, err := conversationMessageStaffAvatars(database,
		models.Conversation{ID: "conversation", TenantID: "tenant", ChannelID: "oa", ExternalConversationID: "777", ExternalUserID: "777"},
		[]models.Message{
			{ID: "matched", SenderExternalID: "777"},
			{ID: "wrong-channel", SenderExternalID: "888"},
			{ID: "direct-archive", SenderType: "customer"},
			{ID: "oa-sender", SenderType: "agent"},
		})
	if err != nil {
		t.Fatal(err)
	}
	if avatars["matched"] != "https://img.example/matched.jpg" || avatars["direct-archive"] != avatars["matched"] ||
		avatars["wrong-channel"] != "" || avatars["oa-sender"] != "" {
		t.Fatalf("OA avatars = %#v", avatars)
	}
}

func TestConversationMessageSenderIDUsesOnlyKnownSources(t *testing.T) {
	tests := []struct {
		name        string
		message     models.Message
		allowLegacy bool
		oaPeer      string
		want        string
	}{
		{name: "stored exact ID wins", message: models.Message{SenderExternalID: " 111 ", RawData: `{"sender_uid":"222"}`}, allowLegacy: true, want: "111"},
		{name: "known personal archive", message: models.Message{RawData: `{"sender_uid":"222"}`}, allowLegacy: true, want: "222"},
		{name: "OA cannot use personal archive", message: models.Message{RawData: `{"sender_uid":"222"}`}, want: ""},
		{name: "OA direct incoming message", message: models.Message{SenderType: "customer"}, oaPeer: "333", want: "333"},
		{name: "OA outgoing message has no peer avatar", message: models.Message{SenderType: "agent"}, oaPeer: "333"},
		{name: "malformed archive", message: models.Message{RawData: `{`}, allowLegacy: true, want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := conversationMessageSenderID(test.message, test.allowLegacy, test.oaPeer); got != test.want {
				t.Fatalf("sender ID = %q, want %q", got, test.want)
			}
		})
	}
}
