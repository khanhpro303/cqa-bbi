package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestChatMemorySearchSharedCodesMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.ChatSession{}, &models.ChatCustomerProfile{}); err != nil {
		t.Fatal(err)
	}
	const tenant, otherTenant = "cm-search-tenant", "cm-search-other"
	now := time.Now()
	for _, id := range []string{tenant, otherTenant} {
		createFacebookOAuthTenant(t, database, id)
	}

	for _, fixture := range []struct {
		id, tenant, channel, groupName, code string
		codes                                []string
	}{
		{"cm-shared", tenant, "cm-internbot", "Nhóm Minh Phát", "", []string{"KH01", "KH02"}},
		{"cm-single", tenant, "cm-oa", "Nhóm Zalo OA", "KH01", nil},
		{"cm-other", otherTenant, "cm-internbot", "Nhóm ngoài tenant", "", []string{"KH01", "KH02"}},
	} {
		if err := database.Create(&models.ChatSession{
			ID: fixture.id, TenantID: fixture.tenant, ChannelID: fixture.channel, SubjectType: "group", SubjectID: fixture.id,
			CustomerName: fixture.groupName, CustomerCode: fixture.code, CustomerCodes: fixture.codes, Status: "summarized",
			StartedAt: now, LastActivityAt: now,
			Intents: "[]", Products: "[]", Issues: "[]",
		}).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&models.ChatCustomerProfile{
			ID: fixture.id, TenantID: fixture.tenant, ChannelID: fixture.channel, SubjectType: "group", SubjectID: fixture.id,
			CustomerName: fixture.groupName, CustomerCode: fixture.code, CustomerCodes: fixture.codes, Profile: "{}",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", tenant) })
	router.GET("/sessions", ListChatSessions)
	router.GET("/profiles", ListChatProfiles)
	for _, path := range []string{"/sessions", "/profiles"} {
		for _, tc := range []struct {
			query string
			total int
		}{
			{"q=KH01", 2},
			{"q=kh02", 1},
			{"q=" + url.QueryEscape("Minh Phát"), 1},
			{"q=cm-shared", 1},
			{"q=KH01&channel_id=cm-internbot", 1},
			{"q=KH03", 0},
		} {
			t.Run(path+"?"+tc.query, func(t *testing.T) {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"?"+tc.query, nil))
				var result struct {
					Data []struct {
						ID            string   `json:"id"`
						CustomerCodes []string `json:"customer_codes"`
					} `json:"data"`
					Total int `json:"total"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != http.StatusOK ||
					result.Total != tc.total || len(result.Data) != tc.total {
					t.Fatalf("search response = %d %s, want %d rows, parse error %v", response.Code, response.Body, tc.total, err)
				}
				if tc.total == 1 && (result.Data[0].ID != "cm-shared" || len(result.Data[0].CustomerCodes) != 2) {
					t.Fatalf("search result = %+v, want the shared group with both codes", result.Data)
				}
			})
		}
	}
}
