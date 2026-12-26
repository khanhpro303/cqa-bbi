package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPersonalZaloCRMMemberCountsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.PersonalZaloIdentityLink{},
		&models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "crm-members-tenant"
	const foreignTenant = "other-members-tenant"
	const groupID = "0d7ca5d9-1ccb-44fa-a53a-1157d88bc2a9"
	const otherID = "8fe0ba92-00b8-408b-bd62-a86100ac237f"
	createFacebookOAuthTenant(t, database, tenant)
	createFacebookOAuthTenant(t, database, foreignTenant)
	now := time.Now().UTC()
	fixtures := []any{
		&[]models.Channel{
			{ID: "personal", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "100", Name: "Personal", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"},
			{ID: "oa", TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "200", Name: "OA", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"},
			{ID: "foreign", TenantID: foreignTenant, ChannelType: "personal_zalo_import", ExternalID: "100", Name: "Foreign", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"},
		},
		&[]models.CRMGroup{
			{ID: groupID, TenantID: tenant, ChannelID: "personal", ZaloGroupID: "9001", Name: "Personal group"},
			{ID: otherID, TenantID: foreignTenant, ChannelID: "foreign", ZaloGroupID: "9001", Name: "Other tenant's group"},
		},
		&[]models.ZaloWhitelist{
			{ID: "local-staff", TenantID: tenant, ChannelID: "personal", ZaloUserID: "101", Status: "active", Name: "Local staff"},
			{ID: "linked-staff", TenantID: tenant, ChannelID: "oa", ZaloUserID: "700", Status: "active", Name: "Linked staff", Avatar: "https://example.test/staff.jpg"},
			{ID: "same-number-oa", TenantID: tenant, ChannelID: "oa", ZaloUserID: "104", Status: "active", Name: "Other namespace"},
		},
		&[]models.ZaloCustomer{
			{ID: "approved-customer", TenantID: tenant, Status: "approved", Name: "Approved customer"},
			{ID: "wrong-account-customer", TenantID: tenant, Status: "approved", Name: "Wrong account"},
			{ID: "pending-customer", TenantID: tenant, Status: "pending_approval", Name: "Pending customer"},
		},
		&[]models.PersonalZaloIdentityLink{
			{ID: "staff-link", TenantID: tenant, ChannelID: "personal", AccountExternalID: "100", Kind: "staff", TargetID: "linked-staff", SenderID: stringPointerForCRMMembers("102"), VerifiedAt: &now, ExpiresAt: now},
			{ID: "customer-link", TenantID: tenant, ChannelID: "personal", AccountExternalID: "100", Kind: "customer", TargetID: "approved-customer", SenderID: stringPointerForCRMMembers("103"), VerifiedAt: &now, ExpiresAt: now},
			{ID: "wrong-account-link", TenantID: tenant, ChannelID: "personal", AccountExternalID: "999", Kind: "customer", TargetID: "wrong-account-customer", SenderID: stringPointerForCRMMembers("104"), VerifiedAt: &now, ExpiresAt: now},
			{ID: "pending-link", TenantID: tenant, ChannelID: "personal", AccountExternalID: "100", Kind: "customer", TargetID: "pending-customer", SenderID: stringPointerForCRMMembers("105"), VerifiedAt: &now, ExpiresAt: now},
		},
	}
	for _, fixture := range fixtures {
		if err := database.Create(fixture).Error; err != nil {
			t.Fatal(err)
		}
	}

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"accounts": []map[string]string{
				{"id": "gateway-account", "tenantId": tenant, "channelId": "personal", "accountExternalId": "100", "zaloUid": "100", "avatarUrl": "https://example.test/bot.jpg"},
			}})
		case "/api/v1/accounts/gateway-account/group-memberships":
			if got := r.URL.Query().Get("ids"); got != "9001" {
				t.Errorf("gateway group IDs = %q", got)
			}
			group := map[string]any{"group_id": "9001", "total": 6, "captured_at": now, "status": "ready"}
			if r.URL.Query().Get("details") == "1" {
				group["members"] = []map[string]string{
					{"id": "101", "name": "Zalo 101", "avatar": "https://example.test/live.jpg"},
					{"id": "102", "name": "Zalo 102", "avatar": "http://example.test/rejected.jpg"},
					{"id": "103", "name": "Zalo 103", "avatar": "https://example.test/customer.jpg"},
					{"id": "104", "name": "Zalo 104", "avatar": "https://example.test/unverified.jpg"},
					{"id": "105", "name": "Zalo 105", "avatar": "http://example.test/unsafe.jpg"},
					{"id": "100", "name": "Connected account"},
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"account_external_id": "100", "groups": []map[string]any{group}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("x", 32))
	cfg := &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", tenant) })
	router.GET("/groups/personal/member-counts", ListPersonalZaloCRMMemberCounts(cfg))
	router.GET("/groups/:id/personal-members", GetPersonalZaloCRMMembers(cfg))
	get := func(path string, want int) []byte {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != want {
			t.Fatalf("GET %s: %d %s", path, recorder.Code, recorder.Body)
		}
		return recorder.Body.Bytes()
	}

	var response struct {
		Groups []personalZaloCRMMemberSummary `json:"groups"`
	}
	if err := json.Unmarshal(get("/groups/personal/member-counts?ids="+groupID+","+otherID, http.StatusOK), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Groups) != 1 || response.Groups[0].GroupID != groupID || response.Groups[0].Total == nil || *response.Groups[0].Total != 6 {
		t.Fatalf("summaries = %+v", response.Groups)
	}
	get("/groups/"+otherID+"/personal-members", http.StatusNotFound)
	for _, settings := range []struct {
		name, metadata string
		autoReply      bool
		botEnabled     bool
	}{
		{name: "import only", metadata: "{}"},
		{name: "active chatbot", metadata: "{}", autoReply: true, botEnabled: true},
		{name: "active internbot", metadata: `{"chatbot_mode":"internbot","internbot_enabled":true}`, botEnabled: true},
		{name: "paused internbot", metadata: `{"chatbot_mode":"internbot","internbot_enabled":false}`},
	} {
		t.Run(settings.name, func(t *testing.T) {
			if err := database.Model(&models.Channel{}).Where("tenant_id = ? AND id = ?", tenant, "personal").
				UpdateColumns(map[string]any{
					"metadata": settings.metadata, "personal_zalo_auto_reply_enabled": settings.autoReply,
				}).Error; err != nil {
				t.Fatal(err)
			}
			var detail personalZaloCRMMemberDetail
			if err := json.Unmarshal(get("/groups/"+groupID+"/personal-members", http.StatusOK), &detail); err != nil {
				t.Fatal(err)
			}
			staffCount, unverifiedCount, ownRole := 2, 3, "unverified"
			if settings.botEnabled {
				staffCount, unverifiedCount, ownRole = 3, 2, "staff"
			}
			if detail.Status != "ready" || detail.StaffCount != staffCount ||
				detail.CustomerCount != 1 || detail.UnverifiedCount != unverifiedCount {
				t.Fatalf("detail = %+v", detail)
			}
			if len(detail.Members) != 6 || detail.Members[0].Name != "Local staff" || detail.Members[1].Role != "staff" ||
				detail.Members[2].Role != "customer" || detail.Members[3].Role != "unverified" || detail.Members[4].Role != "unverified" ||
				detail.Members[5].Role != ownRole || detail.Members[5].Name != "Connected account" {
				t.Fatalf("members = %+v", detail.Members)
			}
			wantAvatars := []string{
				"https://example.test/live.jpg", "https://example.test/staff.jpg",
				"https://example.test/customer.jpg", "https://example.test/unverified.jpg", "", "",
			}
			if settings.botEnabled {
				wantAvatars[5] = "https://example.test/bot.jpg"
			}
			for i, member := range detail.Members {
				if member.Avatar != wantAvatars[i] {
					t.Errorf("member %s avatar = %q, want %q", member.ID, member.Avatar, wantAvatars[i])
				}
			}
		})
	}
}

func TestPersonalZaloCRMMemberDetailTracksIncompleteRoster(t *testing.T) {
	now := time.Now().UTC()
	total := 13
	snapshot := personalZaloGatewayMemberSnapshot{personalZaloCRMMemberSummary: personalZaloCRMMemberSummary{
		GroupID: "test", Total: &total, CapturedAt: &now, Status: "ready",
	}}
	got, err := classifyPersonalZaloCRMMembers(nil, models.Channel{}, snapshot)
	if err != nil || got.Status != "partial" || len(got.Members) != 0 || got.UnverifiedCount != 0 {
		t.Fatalf("partial snapshot = %+v, %v", got, err)
	}
	snapshot.Status = "stale"
	got, err = classifyPersonalZaloCRMMembers(nil, models.Channel{}, normalizePersonalZaloCRMMemberSnapshot(snapshot))
	if err != nil || got.Status != "stale" || got.Total == nil || *got.Total != total || len(got.Members) != 0 {
		t.Fatalf("stale snapshot = %+v, %v", got, err)
	}
}

func stringPointerForCRMMembers(value string) *string { return &value }
