package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPersonalZaloApprovalPhotosMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.PersonalZaloThreadApproval{}, &models.CRMGroup{}, &models.CRMGroupZaloMember{}); err != nil {
		t.Fatal(err)
	}
	const tenant, channelID, account = "approval-photos", "approval-photo-channel", "110"
	createFacebookOAuthTenant(t, database, tenant)
	channel := models.Channel{
		ID: channelID, TenantID: tenant, ExternalID: account, Name: "Sales", ChannelType: "personal_zalo_import",
		Metadata: `{}`, CredentialsEncrypted: []byte("fixture"),
	}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	seen := time.Now().UTC()
	for i, row := range []struct{ kind, id string }{{"user", "1"}, {"user", "2"}, {"user", "3"}, {"group", "900"}, {"group", "901"}} {
		if err := database.Create(&models.PersonalZaloThreadApproval{
			ChannelID: channelID, AccountExternalID: account, ThreadType: row.kind, ThreadID: row.id,
			DisplayName: row.id, Status: personalZaloPending, Present: true, FirstSeenAt: seen.Add(-time.Duration(i) * time.Second),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	group := models.CRMGroup{ID: "approval-photo-group", TenantID: tenant, Name: "Khách", ChannelID: channelID, ZaloGroupID: "900"}
	if err := database.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	// Saved by CRM earlier: covers the person the gateway no longer describes.
	if err := database.Create(&models.CRMGroupZaloMember{
		GroupID: group.ID, SenderID: "2", ZaloGroupID: "900", ChannelID: channelID, AccountExternalID: account,
		Avatar: "https://s120.zadn.vn/saved-2.jpg",
	}).Error; err != nil {
		t.Fatal(err)
	}

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reply any
		switch {
		case r.URL.Path == "/api/v1/accounts":
			reply = gin.H{"accounts": []gin.H{{
				"id": "gateway-account", "tenantId": tenant, "channelId": channelID,
				"accountExternalId": account, "zaloUid": account, "status": "connected",
			}}}
		case strings.HasSuffix(r.URL.Path, "/profiles"):
			reply = gin.H{"account_external_id": account, "profiles": []gin.H{
				{"id": "1", "name": "Một", "avatar": "https://s120.zadn.vn/1.jpg"},
				{"id": "3", "name": "Ba", "avatar": "http://plain.example/3.jpg"},
			}}
		case strings.HasSuffix(r.URL.Path, "/group-memberships"):
			captured := time.Now()
			reply = gin.H{"account_external_id": account, "groups": []gin.H{
				{"group_id": "900", "total": 3, "captured_at": captured, "status": "partial", "avatar": "https://s120.zadn.vn/group-900.jpg"},
				{"group_id": "901", "total": nil, "captured_at": captured, "status": "unavailable"},
			}}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", "test-gateway-admin-secret-fixture-111")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "fixture")

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", tenant) })
	router.GET("/channels/:channelId/approvals", GetPersonalZaloApprovals)
	list := func() map[string]string {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/channels/"+channelID+"/approvals", nil))
		var body struct {
			Total int `json:"total"`
			Items []struct {
				ThreadType string `json:"thread_type"`
				ThreadID   string `json:"thread_id"`
				Status     string `json:"status"`
				Avatar     string `json:"avatar"`
			} `json:"items"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Total != 5 || len(body.Items) != 5 {
			t.Fatalf("unexpected approval list %d: %s", w.Code, w.Body)
		}
		photos := map[string]string{}
		for _, item := range body.Items {
			if item.Status != personalZaloPending {
				t.Fatalf("listing changed a decision: %+v", item)
			}
			if item.Avatar != "" {
				photos[item.ThreadType+":"+item.ThreadID] = item.Avatar
			}
		}
		return photos
	}

	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	want := map[string]string{
		"user:1": "https://s120.zadn.vn/1.jpg", "user:2": "https://s120.zadn.vn/saved-2.jpg",
		"group:900": "https://s120.zadn.vn/group-900.jpg",
	}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("photos with the gateway = %v, want %v", got, want)
	}

	gateway.Close()
	want = map[string]string{"user:2": "https://s120.zadn.vn/saved-2.jpg"}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("photos without the gateway = %v, want %v", got, want)
	}
}
