package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestInternalWorkVisibilityAndLinkingMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CustomerCase{}, &models.ManagedInternalWork{}, &models.InternalWorkDeadline{}, &models.InternalWorkReminderSchedule{},
		&models.CustomerCaseEvent{}, &models.CustomerCaseAlert{}, &models.CRMGroup{}, &models.Conversation{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "work-access-test"
	createFacebookOAuthTenant(t, database, tenant)
	fixtures := []any{
		&models.User{ID: "chau", Name: "Châu", Email: "chau@example.test"},
		&models.UserTenant{UserID: "chau", TenantID: tenant, Role: "member"},
		&models.Channel{ID: "personal", TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo", Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&[]models.CustomerCase{
			{ID: "mine", TenantID: tenant, ChannelID: "personal", CaseKind: casework.Kind, AssigneeID: "chau", AssigneeName: "Châu", Images: "[]"},
			{ID: "other", TenantID: tenant, ChannelID: "personal", CaseKind: casework.Kind, AssigneeID: "other-user", Images: "[]"},
			{ID: "pending", TenantID: tenant, ChannelID: "personal", CaseKind: casework.Kind, AssigneeZaloID: "20003", AssigneeName: "Bbi - Châu", Images: "[]"},
			{ID: "complaint", TenantID: tenant, ChannelID: "personal", CaseKind: "complaint", AssigneeID: "chau", Images: "[]"},
		},
	}
	for _, row := range fixtures {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
		c.Set("user_id", "chau")
	})
	router.GET("/internal-work", InternalWorkOnly, ListCustomerCases)
	router.GET("/internal-work/:caseId", InternalWorkOnly, GetCustomerCase)
	router.PATCH("/internal-work/:caseId", InternalWorkOnly, UpdateCustomerCase)
	router.GET("/customer-cases/:caseId", middleware.RequirePermission("cases", "r"), GetCustomerCase)
	router.PUT("/channels/:channelId/internal-work-assignees", middleware.RequireRole("owner", "admin"), PutInternalWorkAssignees)

	request := func(role, method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Test-Role", role)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s %s = %d, want %d: %s", role, method, path, res.Code, status, res.Body.String())
		}
		return res
	}
	list := func(role string, want int) {
		t.Helper()
		res := request(role, http.MethodGet, "/internal-work?status=all", "", http.StatusOK)
		var response struct {
			Data   []customerCaseView
			Total  int
			Counts map[string]int
		}
		if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil || response.Total != want || len(response.Data) != want {
			t.Fatalf("list as %s = %+v, error = %v", role, response, err)
		}
		n := 0
		for _, count := range response.Counts {
			n += count
		}
		if n != want {
			t.Fatalf("status counts as %s = %d, want %d", role, n, want)
		}
	}

	list("admin", 3)
	list("member", 1)
	request("member", http.MethodGet, "/internal-work/mine", "", http.StatusOK)
	for _, id := range []string{"other", "pending", "complaint"} {
		request("member", http.MethodGet, "/internal-work/"+id, "", http.StatusNotFound)
		request("member", http.MethodPatch, "/internal-work/"+id, `{"status":"resolved"}`, http.StatusNotFound)
	}
	request("member", http.MethodGet, "/customer-cases/mine", "", http.StatusForbidden)
	request("member", http.MethodPatch, "/internal-work/mine", `{"assignee_name":"Người khác"}`, http.StatusForbidden)
	request("member", http.MethodPatch, "/internal-work/mine", `{"status":"resolved","resolution":"Đã báo kho"}`, http.StatusOK)
	request("admin", http.MethodGet, "/internal-work/pending", "", http.StatusOK)

	link := `{"assignees":[{"zalo_user_id":"20003","user_id":"chau"}]}`
	request("member", http.MethodPut, "/channels/personal/internal-work-assignees", link, http.StatusForbidden)
	request("admin", http.MethodPut, "/channels/personal/internal-work-assignees", link, http.StatusOK)
	list("member", 2)
	request("member", http.MethodGet, "/internal-work/pending", "", http.StatusOK)
}
