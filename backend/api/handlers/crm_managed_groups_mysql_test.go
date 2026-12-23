package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCRMManagedGroupsFromPersonalRosterMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupZaloMember{}, &models.PersonalZaloIdentityLink{}, &models.ZaloCustomer{}, &models.CRMGroupOwner{}, &models.CRMGroupCustomerCode{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "crm-management-tenant"
	const foreignTenant = "other-tenant"
	const groupID = "230e0c1a-95ed-45be-bb89-d97067bab1c9"
	const otherGroupID = "a6310e2f-9784-4227-b058-8c09bf0042aa"
	const foreignGroupID = "647a8706-8e8a-4d41-bda3-95836e08fe82"
	createFacebookOAuthTenant(t, database, tenant)
	createFacebookOAuthTenant(t, database, foreignTenant)
	now := time.Now().UTC()
	fixtures := []any{
		&models.Channel{ID: "pz", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "200",
			Name: "Personal fixture", Metadata: "{}", CredentialsEncrypted: []byte("fixture")},
		&models.Channel{ID: "foreign-pz", TenantID: foreignTenant, ChannelType: "personal_zalo_import", ExternalID: "200",
			Name: "Other tenant fixture", Metadata: "{}", CredentialsEncrypted: []byte("fixture")},
		&[]models.CRMGroup{
			{ID: foreignGroupID, TenantID: foreignTenant, ChannelID: "foreign-pz", ZaloGroupID: "901", Name: "Other tenant group"},
			{ID: groupID, TenantID: tenant, ChannelID: "pz", ZaloGroupID: "901", Name: "Primary group"},
			{ID: otherGroupID, TenantID: tenant, ChannelID: "pz", ZaloGroupID: "902", Name: "Second group"},
		},
		&models.ZaloCustomer{ID: "customer", TenantID: tenant, Status: "approved", Name: "CRM customer"},
		&models.ZaloWhitelist{ID: "staff", TenantID: tenant, ChannelID: "pz", ZaloUserID: "203", Status: "active", Name: "Staff fixture"},
	}
	for _, fixture := range fixtures {
		if err := database.Create(fixture).Error; err != nil {
			t.Fatal(err)
		}
	}

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/accounts" {
			_ = json.NewEncoder(w).Encode(map[string]any{"accounts": []map[string]string{{
				"id": "fixture-account", "tenantId": tenant, "channelId": "pz", "accountExternalId": "200", "zaloUid": "200",
			}}})
			return
		}
		if r.URL.Path != "/api/v1/accounts/fixture-account/group-memberships" || r.URL.Query().Get("members") != "1" {
			http.NotFound(w, r)
			return
		}
		groups := []map[string]any{}
		for _, group := range strings.Split(r.URL.Query().Get("ids"), ",") {
			rows := []map[string]string{{"id": "201", "name": "Pending member"}}
			if group == "901" {
				rows = append(rows, map[string]string{"id": "200", "name": "Connected account"}, map[string]string{"id": "203", "name": "Staff"})
			} else {
				rows = append(rows, map[string]string{"id": "202", "name": "Other peer"})
			}
			groups = append(groups, map[string]any{"group_id": group, "total": len(rows), "captured_at": now, "status": "ready", "members": rows})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"account_external_id": "200", "groups": groups})
	}))
	defer gateway.Close()

	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("f", 32))
	cfg := &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", c.GetHeader("Test-Role"))
	})
	r.POST("/management", middleware.RequireRole("admin", "owner"), SetCRMGroupManagement(cfg))
	r.GET("/groups", ListCRMGroups)
	r.GET("/customers", ListCRMManagedUnverifiedCustomers(cfg))
	r.GET("/counts", ListPersonalZaloCRMMemberCounts(cfg))
	request := func(method, path, role, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Test-Role", role)
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s: %d want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response.Body.String()
	}

	mark := `{"group_ids":["` + groupID + `"],"needs_management":true}`
	request(http.MethodPost, "/management", "member", mark, http.StatusForbidden)
	request(http.MethodPost, "/management", "admin", `{"group_ids":["`+groupID+`","`+foreignGroupID+`"],"needs_management":true}`, http.StatusNotFound)
	if got := request(http.MethodPost, "/management", "admin", mark, http.StatusOK); !strings.Contains(got, `"pending_roster":0`) {
		t.Fatalf("roster was not recorded: %s", got)
	}
	request(http.MethodGet, "/counts?ids="+groupID+","+otherGroupID, "admin", "", http.StatusOK)
	if got := request(http.MethodGet, "/customers", "admin", "", http.StatusOK); !strings.Contains(got, "Pending member") ||
		strings.Contains(got, "Staff fixture") || strings.Contains(got, "Connected account") || strings.Contains(got, "Other peer") {
		t.Fatalf("invalid pending records: %s", got)
	}
	pendingGroups, err := db.ManagedCustomerGroupIDs(database, tenant)
	if err != nil || !pendingGroups[otherGroupID] {
		t.Fatalf("same pending identity did not mark its other group: %v %v", pendingGroups, err)
	}

	// Unassigning before identity verification clears both the direct group label
	// and pending unverified propagation, then re-assigning restores them.
	unmark := strings.Replace(mark, "true", "false", 1)
	if got := request(http.MethodPost, "/management", "admin", unmark, http.StatusOK); !strings.Contains(got, `"updated":1`) || !strings.Contains(got, `"pending_roster":0`) {
		t.Fatalf("unassign failed: %s", got)
	}
	if got := request(http.MethodGet, "/customers", "admin", "", http.StatusOK); strings.Contains(got, "Pending member") {
		t.Fatalf("unassigned group left pending unverified members: %s", got)
	}
	var listedGroups []models.CRMGroup
	if err := json.Unmarshal([]byte(request(http.MethodGet, "/groups", "admin", "", http.StatusOK)), &listedGroups); err != nil {
		t.Fatal(err)
	}
	for _, grp := range listedGroups {
		if grp.NeedsManagementExplicit || grp.NeedsManagement {
			t.Fatalf("unassigned group still managed: %+v", grp)
		}
	}
	if got := request(http.MethodPost, "/management", "admin", mark, http.StatusOK); !strings.Contains(got, `"pending_roster":0`) {
		t.Fatalf("re-assign failed: %s", got)
	}

	link := models.PersonalZaloIdentityLink{ID: "customer-link", TenantID: tenant, ChannelID: "pz",
		AccountExternalID: "200", Kind: "customer", TargetID: "customer", SenderID: stringPointerForCRMMembers("201"), VerifiedAt: &now, ExpiresAt: now}
	if err := database.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, "/customers", "admin", "", http.StatusOK); strings.Contains(got, "Pending member") {
		t.Fatalf("verified peer still listed as pending: %s", got)
	}
	managed, err := db.ManagedViaGroupCustomerIDs(database, tenant, []string{"customer"})
	if err != nil || !managed["customer"] {
		t.Fatalf("customer did not inherit the previous group designation: %v %v", managed, err)
	}
	groupsFromInherited, err := db.ManagedCustomerGroupIDs(database, tenant)
	if err != nil || !groupsFromInherited[groupID] || !groupsFromInherited[otherGroupID] {
		t.Fatalf("effective customer did not mark all their groups: %v %v", groupsFromInherited, err)
	}
	if got := request(http.MethodGet, "/customers", "admin", "", http.StatusOK); strings.Contains(got, "Other peer") {
		t.Fatalf("derived group cascaded to another peer: %s", got)
	}
	// Unassigning clears customer-inherited management across groups when the
	// customer has no direct label of their own.
	request(http.MethodPost, "/management", "admin", unmark, http.StatusOK)
	if err := json.Unmarshal([]byte(request(http.MethodGet, "/groups", "admin", "", http.StatusOK)), &listedGroups); err != nil {
		t.Fatal(err)
	}
	for _, grp := range listedGroups {
		if grp.NeedsManagementExplicit || grp.NeedsManagement {
			t.Fatalf("unassigned group kept inherited status without direct customer label: %+v", grp)
		}
	}

	request(http.MethodPost, "/management", "admin", mark, http.StatusOK)
	if err := database.Model(&models.ZaloCustomer{}).Where("id = ?", "customer").Update("needs_management", true).Error; err != nil {
		t.Fatal(err)
	}
	managedGroups, err := db.ManagedCustomerGroupIDs(database, tenant)
	if err != nil || !managedGroups[groupID] || !managedGroups[otherGroupID] {
		t.Fatalf("customer label did not reach both groups: %v %v", managedGroups, err)
	}
	request(http.MethodPost, "/management", "admin", unmark, http.StatusOK)
	inherited, err := db.ManagedViaGroupCustomerIDs(database, tenant, []string{"customer"})
	if err != nil || inherited["customer"] {
		t.Fatalf("derived group badge must not leave a group grant: %v %v", inherited, err)
	}
	if err := json.Unmarshal([]byte(request(http.MethodGet, "/groups", "admin", "", http.StatusOK)), &listedGroups); err != nil {
		t.Fatal(err)
	}
	for _, grp := range listedGroups {
		if grp.ID == groupID && (grp.NeedsManagementExplicit || !grp.NeedsManagement) {
			t.Fatalf("expected explicit=false and inherited=true for %s, got %+v", grp.ID, grp)
		}
	}
}

// A company account sits in every customer group. Marking one group must not
// list that account as a customer or spread the badge through it.
func TestCRMManagedGroupsIgnoreCompanyAccountsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupZaloMember{}, &models.PersonalZaloIdentityLink{}, &models.ZaloCustomer{},
		&models.CRMGroupOwner{}, &models.CRMGroupCustomerCode{}); err != nil {
		t.Fatal(err)
	}
	const tenant, foreign = "company-accounts-tenant", "company-accounts-other"
	createFacebookOAuthTenant(t, database, tenant)
	createFacebookOAuthTenant(t, database, foreign)
	channel := func(id, tenant, external, metadata string) models.Channel {
		return models.Channel{ID: id, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: external, Name: id, Metadata: metadata, CredentialsEncrypted: []byte("fixture")}
	}
	if err := database.Create(&[]models.Channel{
		channel("main", tenant, "300", `{"account_owners":[{"account_external_id":"302","user_id":"someone"}]}`),
		channel("bot", tenant, "301", "{}"),
		channel("stranger", foreign, "303", "{}"),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&[]models.CRMGroup{
		{ID: "managed", TenantID: tenant, ChannelID: "main", ZaloGroupID: "911", Name: "Managed", NeedsManagementExplicit: true},
		{ID: "company-only", TenantID: tenant, ChannelID: "main", ZaloGroupID: "912", Name: "Shares company accounts"},
		{ID: "shared", TenantID: tenant, ChannelID: "main", ZaloGroupID: "913", Name: "Shares a customer"},
		{ID: "no-metadata", TenantID: tenant, ChannelID: "bot", ZaloGroupID: "914", Name: "Other account", NeedsManagementExplicit: true},
	}).Error; err != nil {
		t.Fatal(err)
	}
	save := func(group, zaloGroup, channel, account string, ids ...string) {
		t.Helper()
		members := make([]models.CRMGroupZaloMember, 0, len(ids))
		for _, id := range ids {
			members = append(members, models.CRMGroupZaloMember{SenderID: id})
		}
		if err := db.SaveCRMGroupZaloMembers(database, tenant, group, zaloGroup, channel, account, time.Now(), true, members); err != nil {
			t.Fatal(err)
		}
	}
	edited := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	if err := database.Model(&models.CRMGroup{}).Where("id = ?", "managed").UpdateColumn("updated_at", edited).Error; err != nil {
		t.Fatal(err)
	}
	save("managed", "911", "main", "300", "301", "302", "303")
	var group models.CRMGroup
	if err := database.Take(&group, "id = ?", "managed").Error; err != nil || group.ManagementRosterAt == nil || !group.UpdatedAt.Equal(edited) {
		t.Fatalf("reading the roster edited the group: %+v %v", group, err)
	}
	save("company-only", "912", "main", "300", "301", "302")
	save("shared", "913", "main", "300", "301", "303")
	save("no-metadata", "914", "bot", "301", "300", "304")

	pending, err := db.ListManagedUnverifiedCustomers(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, customer := range pending {
		ids = append(ids, customer.ZaloUserID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"303", "304"}) {
		t.Fatalf("pending customers = %v", ids)
	}
	groups, err := db.ManagedCustomerGroupIDs(database, tenant)
	if err != nil || !groups["managed"] || !groups["shared"] || !groups["no-metadata"] || groups["company-only"] {
		t.Fatalf("managed groups = %v %v", groups, err)
	}
}

// Member lists of a personal Zalo account carry bare IDs. The pending list
// still names people, and keeps doing so when the gateway or a later member
// list has no profiles.
func TestCRMUnverifiedProfilesMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupZaloMember{}, &models.PersonalZaloIdentityLink{}, &models.ZaloCustomer{},
		&models.CRMGroupOwner{}, &models.CRMGroupCustomerCode{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "unverified-profiles-tenant"
	createFacebookOAuthTenant(t, database, tenant)
	if err := database.Create(&[]models.Channel{
		{ID: "pz", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "400", Name: "Zalo", Metadata: "{}", CredentialsEncrypted: []byte("fixture")},
		{ID: "oa", TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "500", Name: "OA", Metadata: "{}", CredentialsEncrypted: []byte("fixture")},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&[]models.CRMGroup{
		{ID: "one", TenantID: tenant, ChannelID: "pz", ZaloGroupID: "921", Name: "One", NeedsManagementExplicit: true},
		{ID: "two", TenantID: tenant, ChannelID: "pz", ZaloGroupID: "922", Name: "Two", NeedsManagementExplicit: true},
		{ID: "gmf", TenantID: tenant, ChannelID: "oa", ZaloGroupID: "gmf-1", Name: "GMF", NeedsManagementExplicit: true},
	}).Error; err != nil {
		t.Fatal(err)
	}
	save := func(group, zaloGroup, channel, account string, members ...models.CRMGroupZaloMember) {
		t.Helper()
		if err := db.SaveCRMGroupZaloMembers(database, tenant, group, zaloGroup, channel, account, time.Now(), true, members); err != nil {
			t.Fatal(err)
		}
	}
	bare := []models.CRMGroupZaloMember{{SenderID: "401"}, {SenderID: "402"}}
	save("one", "921", "pz", "400", bare...)
	save("two", "922", "pz", "400", bare[0])
	save("gmf", "gmf-1", "oa", "500", models.CRMGroupZaloMember{SenderID: "501", Name: "Khách OA", Avatar: "https://zalo.test/501.jpg"})

	var asked []string
	online := true
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"accounts": []map[string]string{{
				"id": "account", "tenantId": tenant, "channelId": "pz", "accountExternalId": "400", "zaloUid": "400",
			}}})
		case online && r.URL.Path == "/api/v1/accounts/account/profiles":
			asked = append(asked, r.URL.Query().Get("ids"))
			_ = json.NewEncoder(w).Encode(map[string]any{"account_external_id": "400", "profiles": []map[string]string{
				{"id": "401", "name": "Anh Tư", "avatar": "https://zalo.test/401.jpg"},
				{"id": "402", "name": "Chị Năm", "avatar": "javascript:alert(1)"},
				{"id": "999", "name": "Người lạ"},
			}})
		default:
			http.Error(w, "offline", http.StatusServiceUnavailable)
		}
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("f", 32))
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("tenant_id", tenant) })
	r.GET("/customers", ListCRMManagedUnverifiedCustomers(&config.Config{PersonalZaloGatewayBaseURL: gateway.URL}))
	list := func() map[string]db.ManagedUnverifiedCustomer {
		t.Helper()
		response := httptest.NewRecorder()
		r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/customers", nil))
		var body struct {
			Customers []db.ManagedUnverifiedCustomer `json:"customers"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || response.Code != http.StatusOK {
			t.Fatalf("%d %s", response.Code, response.Body)
		}
		people := make(map[string]db.ManagedUnverifiedCustomer)
		for _, customer := range body.Customers {
			people[customer.ZaloUserID] = customer
		}
		if len(people) != 3 {
			t.Fatalf("people = %+v", people)
		}
		return people
	}
	check := func(step string) {
		t.Helper()
		people := list()
		if p := people["401"]; p.Name != "Anh Tư" || p.Avatar != "https://zalo.test/401.jpg" || len(p.Groups) != 2 ||
			p.ChannelID != "pz" || p.ChannelType != "personal_zalo_import" || p.Groups[0].ZaloGroupID != "921" {
			t.Fatalf("%s: %+v", step, p)
		}
		if p := people["402"]; p.Name != "Chị Năm" || p.Avatar != "" {
			t.Fatalf("%s: %+v", step, p)
		}
		if p := people["501"]; p.Name != "Khách OA" || p.Avatar != "https://zalo.test/501.jpg" || p.ChannelType != "zalo_oa" {
			t.Fatalf("%s: %+v", step, p)
		}
	}
	check("first read")
	if !slices.Equal(asked, []string{"401,402"}) {
		t.Fatalf("asked the gateway for %v", asked)
	}
	online = false
	check("gateway offline")
	save("one", "921", "pz", "400", bare...)
	save("two", "922", "pz", "400", bare[0])
	check("bare member list")

	var members int64
	if err := database.Model(&models.CRMGroupZaloMember{}).Count(&members).Error; err != nil || members != 4 {
		t.Fatalf("members = %d %v", members, err)
	}
}
