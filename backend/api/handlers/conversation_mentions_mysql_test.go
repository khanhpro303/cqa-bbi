package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestConversationMessageMentionsNameLinkedPeopleOfTheReceivingAccount(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{},
		&models.CRMGroup{}, &models.CRMGroupZaloMember{}, &models.User{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	// The User relation creates a bare join table; this adds its other columns.
	if err := database.AutoMigrate(&models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-a")
	createFacebookOAuthTenant(t, database, "tenant-b")

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/accounts" {
			_, _ = w.Write([]byte(`{"accounts":[{"id":"gw","tenantId":"tenant-a","channelId":"personal-a","zaloUid":"900","accountExternalId":"900","avatarUrl":"https://img.example/bot.jpg"}]}`))
			return
		}
		if ids := r.URL.Query().Get("ids"); ids != "555,666,900" {
			t.Errorf("profile ids = %q", ids)
		}
		_, _ = w.Write([]byte(`{"account_external_id":"900","profiles":[{"id":"555","name":"Khách lạ","avatar":"https://img.example/guest.jpg"},{"id":"666","name":"Unsafe","avatar":"http://img.example/unsafe.jpg"}]}`))
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("c", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "fixture")

	channels := []models.Channel{
		{ID: "personal-a", TenantID: "tenant-a", ChannelType: "personal_zalo_import", Name: "Bibiai", ExternalID: "900", IsActive: true,
			Metadata: `{"internal_work_assignees":[{"zalo_user_id":"222","user_id":"user-mia"},{"zalo_user_id":"555","user_id":"user-mia"}]}`},
		{ID: "personal-b", TenantID: "tenant-b", ChannelType: "personal_zalo_import", Name: "B", ExternalID: "901", IsActive: true, Metadata: "{}"},
	}
	for i := range channels {
		channels[i].CredentialsEncrypted = []byte("test")
	}
	now := time.Now().UTC()
	user := models.User{ID: "user-mia", Email: "mia@example.com", PasswordHash: "x", Name: "Mia Nguyễn", CreatedAt: now, UpdatedAt: now}
	group := models.CRMGroup{ID: "crm-group", TenantID: "tenant-a", Name: "BBI", ZaloGroupID: "500", ChannelID: "personal-a", CreatedAt: now, UpdatedAt: now}
	for _, row := range []any{&channels, &user,
		&models.UserTenant{UserID: "user-mia", TenantID: "tenant-a", Role: "member"},
		&[]models.ZaloWhitelist{
			{ID: "chau", TenantID: "tenant-a", ChannelID: "personal-a", ZaloUserID: "111", Name: "Sales Admin 2", Avatar: "https://img.example/chau.jpg", Status: "active"},
			{ID: "mia", TenantID: "tenant-a", ChannelID: "personal-a", ZaloUserID: "222", Name: "Mia", Avatar: "https://img.example/mia.jpg", Status: "active"},
			{ID: "other", TenantID: "tenant-b", ChannelID: "personal-b", ZaloUserID: "555", Name: "Other tenant", Avatar: "https://img.example/other.jpg", Status: "active"},
		}, &group,
		&models.CRMGroupZaloMember{GroupID: "crm-group", SenderID: "444", ZaloGroupID: "500", AccountExternalID: "900", ChannelID: "personal-a", Name: "Le Tuan Anh", Avatar: "https://img.example/anh.jpg"},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	conversation := models.Conversation{ID: "conversation-a", TenantID: "tenant-a", ChannelID: "personal-a", ExternalConversationID: "group:500"}
	messages := []models.Message{
		{ID: "stored", SenderType: "customer", Content: "@Bbi - Châu @Mia @Khách @Lạ @Bibiai", RawData: `{"zalo_mentions":[
			{"user_id":"111","tag":"@Bbi - Châu"},{"user_id":"222","tag":"@Mia"},{"user_id":"555","tag":"@Khách"},{"user_id":"666","tag":"@Lạ"},{"user_id":"900","tag":"@Bibiai"}]}`},
		{ID: "old", SenderType: "customer", Content: "@Le Tuan Anh ơi", RawData: "{}"},
		{ID: "plain", SenderType: "customer", Content: "không tag", RawData: "{}"},
	}
	got, err := conversationMessageMentions(context.Background(), database, conversation, messages)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]conversationMention{
		"stored": {
			{Tag: "@Bbi - Châu", Name: "Sales Admin 2", AvatarURL: "https://img.example/chau.jpg"},
			{Tag: "@Mia", Name: "Mia Nguyễn", AvatarURL: "https://img.example/mia.jpg"},
			{Tag: "@Khách", AvatarURL: "https://img.example/guest.jpg"}, {Tag: "@Lạ"},
			{Tag: "@Bibiai", AvatarURL: "https://img.example/bot.jpg"},
		},
		"old": {{Tag: "@Le Tuan Anh", AvatarURL: "https://img.example/anh.jpg"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mentions = %#v", got)
	}

	for name, other := range map[string]models.Conversation{
		"direct chat":     {TenantID: "tenant-a", ChannelID: "personal-a", ExternalConversationID: "user:500"},
		"another account": {TenantID: "tenant-a", ChannelID: "personal-a", ExternalConversationID: "group:500", Metadata: `{"account_external_id":"rebound"}`},
	} {
		if got, err := conversationMessageMentions(context.Background(), database, other, messages); err != nil || len(got) != 0 {
			t.Fatalf("%s mentions = %#v, %v", name, got, err)
		}
	}
}
