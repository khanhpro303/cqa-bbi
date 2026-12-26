package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCRMPersonalZaloGroupApprovalMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.Conversation{},
		&models.PersonalZaloInternbotRoster{}, &models.PersonalZaloThreadApproval{}, &models.CachedCustomer{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "crm-approval"
	createFacebookOAuthTenant(t, database, tenant)
	now := time.Now().UTC().Truncate(time.Millisecond)
	fixtures := []any{
		&models.Channel{ID: "bot", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "101", Name: "Bibiai",
			IsActive: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"},
		&models.PersonalZaloInternbotRoster{ChannelID: "bot", AccountExternalID: "101", CapturedAt: now,
			Groups: `[{"id":"901","name":"Pending"},{"id":"902","name":"Rejected"},{"id":"903","name":"Wrong account"},{"id":"904","name":"Departed"},{"id":"905","name":"Shared"}]`},
		&models.Conversation{ID: "chat-pending", TenantID: tenant, ChannelID: "bot", ExternalConversationID: "group:901", CustomerName: "Pending", Metadata: "{}"},
		&models.Conversation{ID: "chat-bibiai-shared", TenantID: tenant, ChannelID: "bot", ExternalConversationID: "group:905", CustomerName: "Shared", Metadata: "{}"},
		&[]models.PersonalZaloThreadApproval{
			{ChannelID: "bot", AccountExternalID: "101", ThreadType: "group", ThreadID: "901", Status: "pending", Present: true, FirstSeenAt: now},
			{ChannelID: "bot", AccountExternalID: "101", ThreadType: "group", ThreadID: "902", Status: "rejected", Present: true, FirstSeenAt: now},
			{ChannelID: "bot", AccountExternalID: "999", ThreadType: "group", ThreadID: "903", Status: "approved", Present: true, FirstSeenAt: now},
			{ChannelID: "bot", AccountExternalID: "101", ThreadType: "group", ThreadID: "904", Status: "approved", Present: false, FirstSeenAt: now},
			{ChannelID: "bot", AccountExternalID: "101", ThreadType: "group", ThreadID: "905", Status: "pending", Present: true, FirstSeenAt: now},
		},
	}
	for _, fixture := range fixtures {
		if err := database.Create(fixture).Error; err != nil {
			t.Fatal(err)
		}
	}

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", tenant) })
	router.GET("/personal", ListUnlinkedPersonalZaloGroups)
	router.GET("/suggestions", ListPersonalZaloLinkSuggestions)
	router.POST("/groups", CreateCRMGroup)
	router.POST("/bulk", BulkLinkPersonalZaloGroups)
	router.PUT("/approvals/:channelId/:threadType/:threadId", DecidePersonalZaloApproval)
	request := func(method, path, body string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != wantStatus {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, wantStatus, res.Body)
		}
		return res
	}
	checkList := func(groupID string, servable ...string) {
		t.Helper()
		for _, path := range []string{"/personal", "/personal?search=" + groupID, "/suggestions"} {
			res := request(http.MethodGet, path, "", http.StatusOK)
			var items []personalZaloGroup
			var err error
			if path == "/suggestions" {
				var payload struct{ Items []personalZaloGroup }
				err = json.Unmarshal(res.Body.Bytes(), &payload)
				items = payload.Items
			} else {
				err = json.Unmarshal(res.Body.Bytes(), &items)
			}
			got := []string{}
			for _, item := range items {
				for _, bot := range item.Bots {
					if bot.CanServe && bot.ZaloGroupID == groupID {
						got = append(got, bot.ChannelID)
					}
				}
			}
			if err != nil || len(items) != min(len(servable), 1) || !slices.Equal(got, servable) {
				t.Fatalf("%s: want %v able to serve %s: %s (%v)", path, servable, groupID, res.Body, err)
			}
		}
	}
	groupBody := `{"name":"CRM group","channel_id":"bot","personal_zalo_group_id":"901","customer_code":"S084"}`
	checkBulk := func(channelID, groupID, wantError string) {
		t.Helper()
		body := fmt.Sprintf(`{"items":[{"key":"row","channel_id":%q,"zalo_group_id":%q,"name":"CRM group","codes":["S084"]}]}`, channelID, groupID)
		res := request(http.MethodPost, "/bulk", body, http.StatusOK)
		var payload struct{ Results []personalZaloBulkLinkResult }
		if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || len(payload.Results) != 1 ||
			payload.Results[0].OK != (wantError == "") || payload.Results[0].Error != wantError {
			t.Fatalf("unexpected bulk result: %s (%v)", res.Body, err)
		}
	}
	decide := func(body string) {
		t.Helper()
		request(http.MethodPut, "/approvals/bot/group/901", body, http.StatusNoContent)
	}

	checkList("901")
	request(http.MethodPost, "/groups", groupBody, http.StatusConflict)
	checkBulk("bot", "901", "personal_zalo_group_approval_required")
	decide(`{"status":"approved","expected_status":"pending"}`)
	checkList("901", "bot")
	decide(`{"status":"rejected","expected_status":"approved"}`)
	checkList("901")
	checkBulk("bot", "901", "personal_zalo_group_approval_required")
	decide(`{"status":"approved","expected_status":"rejected"}`)
	checkBulk("bot", "901", "")
	checkList("901")

	// The same Zalo group is approved on Karien's account and still pending on Bibiai's.
	for _, fixture := range []any{
		&models.Channel{ID: "karien", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "102", Name: "Karien",
			IsActive: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"},
		&models.PersonalZaloInternbotRoster{ChannelID: "karien", AccountExternalID: "102", CapturedAt: now.Add(-time.Second),
			Groups: `[{"id":"905","name":"Shared"}]`},
		&models.Conversation{ID: "chat-karien-shared", TenantID: tenant, ChannelID: "karien", ExternalConversationID: "group:905", CustomerName: "Shared", Metadata: "{}"},
		&models.PersonalZaloThreadApproval{ChannelID: "karien", AccountExternalID: "102", ThreadType: "group", ThreadID: "905",
			Status: "approved", Present: true, FirstSeenAt: now},
	} {
		if err := database.Create(fixture).Error; err != nil {
			t.Fatal(err)
		}
	}
	checkList("905", "karien")
	request(http.MethodPost, "/groups", `{"name":"Shared","channel_id":"bot","personal_zalo_group_id":"905","customer_code":"S084"}`, http.StatusConflict)
	checkBulk("bot", "905", "personal_zalo_group_approval_required")
	checkBulk("karien", "905", "")
	checkList("905")

	// Internbot can already know a group from its starting roster without
	// ever creating an approval row for that group on the current account.
	if err := database.Model(&models.Channel{}).Where("id = ?", "bot").
		Updates(map[string]any{"metadata": `{"chatbot_mode":"internbot","internbot_enabled":true}`,
			"personal_zalo_auto_reply_enabled": false}).Error; err != nil {
		t.Fatal(err)
	}
	res := request(http.MethodGet, "/personal", "", http.StatusOK)
	var groups []personalZaloGroup
	if err := json.Unmarshal(res.Body.Bytes(), &groups); err != nil || len(groups) != 1 || groups[0].Bots[0].ZaloGroupID != "903" {
		t.Fatalf("legacy Internbot groups: %s (%v)", res.Body, err)
	}
	request(http.MethodPost, "/groups", `{"name":"Internbot group","channel_id":"bot","personal_zalo_group_id":"903","customer_code":"S084"}`, http.StatusCreated)
}
