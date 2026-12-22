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
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// People who never wrote to the account: friends, friend requests and silent
// group members can be listed and linked, as staff or as a customer.
func TestPersonalZaloContactsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.Conversation{}, &models.Message{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{},
		&models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "contacts-tenant"
	createFacebookOAuthTenant(t, database, tenant)
	channel := models.Channel{ID: "personal", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "100",
		Name: "Personal", IsActive: true, CredentialsEncrypted: []byte("test"), Metadata: "{}"}
	oa := channel
	oa.ID, oa.ChannelType, oa.ExternalID = "oa", "zalo_oa", "200"
	for _, row := range []any{&channel, &oa,
		&models.ZaloWhitelist{ID: "staff-1", TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "90001", Status: "active", Name: "An"},
		&models.ZaloWhitelist{ID: "staff-2", TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "90002", Status: "active", Name: "Hậu"},
		&models.ZaloCustomer{ID: "customer-1", TenantID: tenant, ZaloUserID: "90003", Status: "approved", Name: "Bình"},
		&models.ZaloCustomer{ID: "customer-pending", TenantID: tenant, ZaloUserID: "90004", Status: "pending", Name: "Chờ"},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	// The gateway owns search and evidence; CQA must pass both through.
	people := map[string][]personalZaloContact{
		"": {{ID: "501", Name: "Bạn", Avatar: "https://zalo.test/501.jpg", Sources: []string{"friend"}},
			{ID: "502", Name: "Lời mời", Avatar: "http://zalo.test/plain.jpg", Sources: []string{"request_received"}},
			{ID: "100", Name: "Chính tài khoản", Sources: []string{"friend"}}},
		"700": {{ID: "503", Name: "Thành viên im lặng", Sources: []string{"group_member"}}},
	}
	account, accountStatus, gatewayStatus := "100", "connected", http.StatusOK
	var queries []string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/accounts" {
			_ = json.NewEncoder(w).Encode(map[string]any{"accounts": []map[string]any{{
				"id": "gw", "tenantId": tenant, "channelId": channel.ID, "status": accountStatus, "zaloUid": "100", "accountExternalId": "100",
			}}})
			return
		}
		if r.URL.Path != "/api/v1/accounts/gw/contacts" {
			t.Errorf("unexpected gateway path %s", r.URL.Path)
		}
		queries = append(queries, r.URL.RawQuery)
		if gatewayStatus != http.StatusOK {
			w.WriteHeader(gatewayStatus)
			return
		}
		found := people[r.URL.Query().Get("group_id")]
		if id := r.URL.Query().Get("id"); id != "" {
			found = slices.DeleteFunc(slices.Clone(found), func(person personalZaloContact) bool { return person.ID != id })
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"account_external_id": account, "contacts": found, "total": len(found),
			"sources": map[string]string{"friend": "ready", "request_sent": "unavailable"}})
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("c", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "fixture")

	router := gin.New()
	routes := router.Group("/channels/:channelId", func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
	}, middleware.RequireRole("owner", "admin"))
	routes.GET("/contacts", ListPersonalZaloContacts)
	routes.POST("/approve-staff", ApprovePersonalZaloStaffLink)
	routes.POST("/approve-customer", ApprovePersonalZaloCustomerLink)
	call := func(method, path, role, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/channels/personal"+path, strings.NewReader(body))
		req.Header.Set("X-Test-Role", role)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s %s returned %d, want %d: %s", method, path, body, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	approve := func(kind, evidence, target string, want int) string {
		t.Helper()
		return call(http.MethodPost, "/approve-"+kind, "admin", fmt.Sprintf(`{%s,"target_id":%q}`, evidence, target), want)
	}

	call(http.MethodGet, "/contacts", "member", "", http.StatusForbidden)
	call(http.MethodGet, "/contacts?group_id=x", "admin", "", http.StatusBadRequest)
	call(http.MethodGet, "/contacts?scope=everyone", "admin", "", http.StatusBadRequest)
	call(http.MethodGet, "/contacts?q="+strings.Repeat("a", 129), "admin", "", http.StatusBadRequest)
	if len(queries) != 0 {
		t.Fatalf("refused requests reached the gateway: %v", queries)
	}
	var page personalZaloContactPage
	if err := json.Unmarshal([]byte(call(http.MethodGet, "/contacts?q=%C4%90%E1%BB%A9c+An&scope=requests&refresh=true", "admin", "", http.StatusOK)), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Contacts) != 2 || page.Contacts[0].Avatar == "" || page.Contacts[1].Avatar != "" || page.Sources["request_sent"] != "unavailable" {
		t.Fatalf("unexpected contacts: %+v", page)
	}
	if queries[0] != "limit=30&q=%C4%90%E1%BB%A9c+An&refresh=1&sources=request_received%2Crequest_sent" {
		t.Fatalf("gateway query = %q", queries[0])
	}

	// Exactly one piece of evidence, and only one the gateway confirms.
	for _, body := range []string{`"contact_id":"501","conversation_id":"chat"`, `"contact_id":"501","group_sender_id":"501"`, `"contact_group_id":"700"`,
		`"conversation_id":"chat","contact_group_id":"700"`} {
		approve("staff", body, "staff-1", http.StatusBadRequest)
	}
	for _, body := range []string{`"contact_id":"999"`, `"contact_id":"503"`, `"contact_id":"501","contact_group_id":"700"`, `"contact_id":"100"`, `"contact_id":"abc"`} {
		approve("staff", body, "staff-1", http.StatusNotFound)
	}
	approve("staff", `"contact_id":"501"`, "missing", http.StatusNotFound)
	approve("staff", `"contact_id":"501"`, "customer-1", http.StatusNotFound)
	approve("customer", `"contact_id":"502"`, "customer-pending", http.StatusNotFound)

	approve("staff", `"contact_id":"501"`, "staff-1", http.StatusOK)
	approve("staff", `"contact_id":"503","contact_group_id":"700"`, "staff-2", http.StatusOK)
	if body := approve("customer", `"contact_id":"501"`, "customer-1", http.StatusConflict); !strings.Contains(body, "personal_zalo_identity_sender_is_staff") {
		t.Fatalf("staff linked as a customer: %s", body)
	}
	// A pending code for the same customer is used up by the approval.
	digest := personalZaloIdentityDigest("pending")
	if err := database.Create(&models.PersonalZaloIdentityLink{ID: "pending", TenantID: tenant, ChannelID: channel.ID, AccountExternalID: "100",
		Kind: personalZaloCustomerIdentity, TargetID: "customer-1", InviteDigest: &digest, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if body := approve("customer", `"contact_id":"502"`, "customer-1", http.StatusOK); !strings.Contains(body, `"id":"pending"`) || !strings.Contains(body, `"kind":"customer"`) {
			t.Fatalf("unexpected customer link: %s", body)
		}
	}
	for sender, want := range map[string]string{"501": "private", "502": "public", "503": "private", "504": ""} {
		identity, err := resolvePersonalZaloERPIdentity(t.Context(), channel, personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID,
			AccountExternalID: "100", ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender})
		if err != nil || identity.AgentType != want {
			t.Fatalf("sender %s resolved to %q, %v; want %q", sender, identity.AgentType, err, want)
		}
	}
	// Linking a person never opens a chat: that stays the approval list's job.
	var approvals int64
	if err := database.Model(&models.PersonalZaloThreadApproval{}).Count(&approvals).Error; err != nil || approvals != 0 {
		t.Fatalf("linking created %d chat approvals, err %v", approvals, err)
	}
	var actions []string
	if err := database.Model(&models.ActivityLog{}).Where("resource_id = ?", channel.ID).Order("action").Pluck("action", &actions).Error; err != nil ||
		!slices.Equal(actions, []string{"personal_zalo.customer_approved", "personal_zalo.staff_approved", "personal_zalo.staff_approved"}) {
		t.Fatalf("audit actions = %v, err %v", actions, err)
	}

	account = "300"
	call(http.MethodGet, "/contacts", "admin", "", http.StatusServiceUnavailable)
	account, gatewayStatus = "100", http.StatusServiceUnavailable
	call(http.MethodGet, "/contacts", "admin", "", http.StatusServiceUnavailable)
	approve("staff", `"contact_id":"501"`, "staff-1", http.StatusServiceUnavailable)
	gatewayStatus, accountStatus = http.StatusOK, "disconnected"
	if body := call(http.MethodGet, "/contacts", "admin", "", http.StatusConflict); !strings.Contains(body, "personal_zalo_account_not_connected") {
		t.Fatalf("unexpected disconnected reply: %s", body)
	}
}
