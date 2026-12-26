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

	"github.com/vietbui/chat-quality-agent/db/models"
)

// The bulk screen lists unlinked groups once each with their rule suggestion,
// and links each approved group to its own codes and bot; one bad row does not
// stop the others.
func TestBulkLinkPersonalZaloGroupsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.PersonalZaloInternbotRoster{},
		&models.Conversation{}, &models.PersonalZaloThreadApproval{}, &models.ActivityLog{}, &models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "bulk-crm"
	createFacebookOAuthTenant(t, database, tenant)
	now := time.Now()
	fixtures := []any{
		&[]models.Channel{
			{ID: "personal-a", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "101", Name: "Zalo A", IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: "{}"},
		},
		&[]models.Conversation{
			{ID: "chat-s062", TenantID: tenant, ChannelID: "personal-a", CustomerName: "S062 - LS22 Q7", ExternalConversationID: "group:9001", Metadata: "{}"},
			{ID: "chat-long", TenantID: tenant, ChannelID: "personal-a", CustomerName: "Anh Long Biên Hòa", ExternalConversationID: "group:9002", Metadata: "{}"},
			{ID: "chat-linked", TenantID: tenant, ChannelID: "personal-a", CustomerName: "Đã có", ExternalConversationID: "group:9003", Metadata: "{}"},
		},
		&[]models.CRMGroup{{ID: "linked", TenantID: tenant, ChannelID: "personal-a", ZaloGroupID: "9003", Name: "Đã có", CustomerCode: "S063"}},
		&[]models.CachedCustomer{
			{ID: "cc1", TenantID: tenant, MA: "S062", HO_VA_TEN: "Cửa hàng Minh Phát", CreatedAt: now, UpdatedAt: now},
			{ID: "cc2", TenantID: tenant, MA: "S063", HO_VA_TEN: "Đại lý Hoàng Long", CreatedAt: now, UpdatedAt: now},
			{ID: "cc3", TenantID: tenant, MA: "KH-001", HO_VA_TEN: "Shop Nón Xanh", CreatedAt: now, UpdatedAt: now},
			{ID: "cc4", TenantID: tenant, MA: "S062_1 - G Sports", HO_VA_TEN: "G Sports", CreatedAt: now, UpdatedAt: now},
			{ID: "cc5", TenantID: tenant, MA: "LS22 - LS2 Store", HO_VA_TEN: "LS2 Store", CreatedAt: now, UpdatedAt: now},
		},
		// 9101 has no synced chat yet.
		&models.PersonalZaloInternbotRoster{ChannelID: "personal-a", AccountExternalID: "101", CapturedAt: now,
			Groups: `[{"id":"9001","name":"S062 - LS22 Q7"},{"id":"9002","name":"Anh Long Biên Hòa"},{"id":"9003","name":"Đã có"},{"id":"9101","name":"KH 001 Nón Xanh"}]`},
	}
	for _, rows := range fixtures {
		if err := database.Create(rows).Error; err != nil {
			t.Fatal(err)
		}
	}

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", tenant) })
	router.GET("/suggestions", ListPersonalZaloLinkSuggestions)
	router.POST("/bulk", BulkLinkPersonalZaloGroups)
	router.POST("/ai", SuggestPersonalZaloLinkCodesAI)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}

	res := request(http.MethodGet, "/suggestions", "")
	var listed struct {
		Items         []personalZaloLinkCandidate `json:"items"`
		CustomerCount int                         `json:"customer_count"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &listed); res.Code != http.StatusOK || err != nil {
		t.Fatalf("list: %d %s", res.Code, res.Body)
	}
	byKey := map[string]personalZaloLinkCandidate{}
	for _, it := range listed.Items {
		byKey[it.Key] = it
	}
	if len(listed.Items) != 3 || listed.CustomerCount != 5 {
		t.Fatalf("items = %+v", listed.Items)
	}
	wantCodes := []string{"LS22 - LS2 Store", "S062", "S062_1 - G Sports"}
	s := byKey["id:9001"].Suggestion
	if s == nil || s.Source != groupCodeSourceCode {
		t.Errorf("S062 suggestion = %+v", s)
	} else {
		codes := make([]string, 0, len(s.Customers))
		for _, customer := range s.Customers {
			codes = append(codes, customer.Code)
		}
		slices.Sort(codes)
		if !slices.Equal(codes, wantCodes) {
			t.Errorf("S062 and LS22 suggestions = %v, want %v", codes, wantCodes)
		}
	}
	if s := byKey["id:9101"].Suggestion; s == nil || s.Customers[0].Code != "KH-001" {
		t.Errorf("roster group suggestion = %+v", s)
	}
	if s := byKey["id:9002"].Suggestion; s != nil {
		t.Errorf("no rule match expected for chat-long: %+v", s)
	}

	// The AI is asked about the group no rule matched.
	inputs := stubGroupCodeModel(t, func(string) (string, error) {
		return `{"groups":[{"so":1,"codes":["S063"],"confidence":"medium","reason":"Long gần với Hoàng Long"}]}`, nil
	})
	res = request(http.MethodPost, "/ai", `{"groups":[{"key":"id:9002","name":"Anh Long Biên Hòa"}]}`)
	var ai struct {
		Suggestions map[string]groupCodeSuggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &ai); res.Code != http.StatusOK || err != nil || len(*inputs) != 1 {
		t.Fatalf("ai: %d %s", res.Code, res.Body)
	}
	if s := ai.Suggestions["id:9002"]; len(s.Customers) != 1 || s.Customers[0].Code != "S063" || s.Source != groupCodeSourceAI {
		t.Fatalf("ai suggestion = %+v", s)
	}

	res = request(http.MethodPost, "/bulk", `{"items":[
		{"key":"id:9001","channel_id":"personal-a","zalo_group_id":"9001","name":"S062 - LS22 Q7","codes":["s062","S062_1 - G Sports","LS22 - LS2 Store"]},
		{"key":"id:9101","channel_id":"personal-a","zalo_group_id":"9101","name":"KH 001 Nón Xanh","codes":["KH-001","S063"]},
		{"key":"id:9002","channel_id":"personal-a","zalo_group_id":"9002","name":"Anh Long","codes":["S999"]},
		{"key":"id:9003","channel_id":"personal-a","zalo_group_id":"9003","name":"Đã có","codes":["S063"]},
		{"key":"no bot chosen","zalo_group_id":"9002","name":"x","codes":["S062"]}
	]}`)
	var out struct {
		Results []personalZaloBulkLinkResult `json:"results"`
		Linked  int                          `json:"linked"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); res.Code != http.StatusOK || err != nil || out.Linked != 2 || len(out.Results) != 5 {
		t.Fatalf("bulk: %d %s", res.Code, res.Body)
	}
	for i, want := range []string{"", "", "unknown_customer_code", "crm_group_already_linked", "invalid_request"} {
		if r := out.Results[i]; r.Error != want || r.OK != (want == "") {
			t.Errorf("result %d = %+v, want error %q", i, r, want)
		}
	}
	var g models.CRMGroup
	if err := database.Where("tenant_id = ? AND zalo_group_id = ?", tenant, "9001").Take(&g).Error; err != nil || g.CustomerCode != "S062" || g.ChannelID != "personal-a" {
		t.Fatalf("9001 group = %+v %v (code spelled as in ERP)", g, err)
	}
	if codes := groupCodesForTest(t, tenant, []string{g.ID}); !slices.Equal(codes, wantCodes) {
		t.Fatalf("9001 group codes = %v, want %v", codes, wantCodes)
	}
	if codes := groupCodesForTest(t, tenant, []string{out.Results[1].GroupID}); len(codes) != 2 {
		t.Fatalf("roster group codes = %v", codes)
	}
	res = request(http.MethodGet, "/suggestions", "")
	if err := json.Unmarshal(res.Body.Bytes(), &listed); err != nil || len(listed.Items) != 1 || listed.Items[0].Key != "id:9002" {
		t.Fatalf("after linking: %s", res.Body)
	}
}
