package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestGetInternalWorkNamesThePeopleTaggedInItsWordsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{},
		&models.CRMGroup{}, &models.CRMGroupZaloMember{}, &models.User{}, &models.Conversation{}, &models.Message{}, &models.ChatSession{},
		&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}, &models.ManagedInternalWork{}, &models.InternalWorkDeadline{}); err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-a")
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", "")

	now := time.Now().UTC().Round(time.Second)
	for _, row := range []any{
		&models.Channel{ID: "personal-a", TenantID: "tenant-a", ChannelType: "personal_zalo_import", Name: "Bibiai", ExternalID: "900",
			IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&[]models.ZaloWhitelist{
			{ID: "mia", TenantID: "tenant-a", ChannelID: "personal-a", ZaloUserID: "222", Name: "Bbi Mia", Avatar: "https://img.example/mia.jpg", Status: "active"},
			{ID: "chau", TenantID: "tenant-a", ChannelID: "personal-a", ZaloUserID: "111", Name: "Sales Admin 2", Avatar: "https://img.example/chau.jpg", Status: "active"},
		},
		&models.CRMGroup{ID: "crm-group", TenantID: "tenant-a", Name: "Sales", ZaloGroupID: "500", ChannelID: "personal-a", CreatedAt: now, UpdatedAt: now},
		&models.CRMGroupZaloMember{GroupID: "crm-group", SenderID: "222", ZaloGroupID: "500", AccountExternalID: "900", ChannelID: "personal-a", Name: "Bbi Mia"},
		&models.Conversation{ID: "conversation-a", TenantID: "tenant-a", ChannelID: "personal-a", ExternalConversationID: "group:500", CustomerName: "Sales", Metadata: "{}"},
		// Châu is not in the synced group: only the message of the work knows the tag.
		&models.Message{ID: "message-a", TenantID: "tenant-a", ConversationID: "conversation-a", ExternalMessageID: "zalo-1", SenderType: "customer",
			Content: "@Bbi - Châu coi đơn", Attachments: "[]", RawData: `{"zalo_mentions":[{"user_id":"111","tag":"@Bbi - Châu"}]}`, SentAt: now},
		&models.CustomerCase{ID: "work", TenantID: "tenant-a", ChannelID: "personal-a", CaseKind: "internal_work", WorkRef: "T1", SubjectType: "group", SubjectID: "500",
			ZaloGroupID: "500", Title: "Kiểm tra đơn", Detail: "Kiểm tra đơn", Evidence: "@Bbi Mia @Bbi - Châu coi đơn", Images: "[]", CreatedAt: now, UpdatedAt: now},
		&models.InternalWorkMessageLink{ID: "link", TenantID: "tenant-a", CaseID: "work", ChannelID: "personal-a", ThreadType: "group", ThreadID: "500", MessageID: "zalo-1", CreatedAt: now},
		&[]models.CustomerCaseEvent{
			{ID: "event-tag", TenantID: "tenant-a", CaseID: "work", Kind: "followup", Actor: "bot", Text: "@Bbi Mia xong chưa", Images: "[]", CreatedAt: now},
			{ID: "event-stranger", TenantID: "tenant-a", CaseID: "work", Kind: "followup", Actor: "bot", Text: "@Người Lạ xong chưa", Images: "[]", CreatedAt: now},
		},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", "tenant-a")
		c.Set("user_id", "owner")
		c.Set("tenant_role", "owner")
	})
	router.GET("/internal-work/:caseId", InternalWorkOnly, GetCustomerCase)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/internal-work/work", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", res.Code, res.Body.String())
	}
	var body struct {
		Mentions map[string][]conversationMention `json:"mentions"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	mia := conversationMention{Tag: "@Bbi Mia", Name: "Bbi Mia", AvatarURL: "https://img.example/mia.jpg"}
	want := map[string][]conversationMention{
		"evidence":  {mia, {Tag: "@Bbi - Châu", Name: "Sales Admin 2", AvatarURL: "https://img.example/chau.jpg"}},
		"event-tag": {mia},
	}
	if !reflect.DeepEqual(body.Mentions, want) {
		t.Fatalf("mentions = %#v", body.Mentions)
	}
}
