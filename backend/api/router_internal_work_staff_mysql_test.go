package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestInternalWorkStaffListMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	tenant, other := pkg.NewUUID(), pkg.NewUUID()
	owner, admin, member, left := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.InternalWorkAssignmentGrant{}, &models.InternalWorkStaffProfile{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id IN ?", []string{tenant, other}).Delete(row)
		}
		db.DB.Where("id IN ?", []string{tenant, other}).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{owner, admin, member, left}).Delete(&models.User{})
	})
	for _, id := range []string{tenant, other} {
		insert(&models.Tenant{ID: id, Name: "Staff", Slug: id, Settings: "{}"})
	}
	for id, role := range map[string]string{owner: "owner", admin: "admin", member: "member", left: ""} {
		insert(&models.User{ID: id, Email: id + "@example.test", PasswordHash: "fixture", Name: "Staff"})
		if role != "" {
			insert(&models.UserTenant{UserID: id, TenantID: tenant, Role: role})
		}
	}
	insert(&models.InternalWorkStaffProfile{TenantID: tenant, UserID: admin, JobTitle: "Trưởng phòng", Department: "Sales", ManagerUserID: owner})
	insert(&models.InternalWorkStaffProfile{TenantID: tenant, UserID: member, Department: "Kho", ManagerUserID: left})
	insert(&models.InternalWorkStaffProfile{TenantID: tenant, UserID: left, Department: "Sales"})
	insert(&models.InternalWorkStaffProfile{TenantID: other, UserID: member, Department: "Another workspace"})
	insert(&models.InternalWorkAssignmentGrant{TenantID: tenant, GrantorUserID: admin, AssigneeUserID: member})
	insert(&models.InternalWorkAssignmentGrant{TenantID: tenant, GrantorUserID: admin, AssigneeUserID: left})

	middleware.SetJWTSecret("internal-work-staff-testing-secret")
	router := SetupRouter(&config.Config{RateLimitPerIP: 100})
	list := func(user string) *httptest.ResponseRecorder {
		t.Helper()
		token, err := middleware.GenerateAccessToken(user, user+"@example.test", false)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/"+tenant+"/managed-internal-work/staff", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	if res := list(member); res.Code != http.StatusForbidden {
		t.Fatalf("a member read everyone's settings: %d %s", res.Code, res.Body)
	}
	res := list(admin)
	if res.Code != http.StatusOK {
		t.Fatalf("list: %d %s", res.Code, res.Body)
	}
	type row struct {
		UserID     string   `json:"user_id"`
		JobTitle   string   `json:"job_title"`
		Department string   `json:"department"`
		Manager    string   `json:"manager_user_id"`
		Assignees  []string `json:"assignee_user_ids"`
	}
	var body struct {
		Staff       []row    `json:"staff"`
		Departments []string `json:"departments"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got := map[string]row{}
	for _, r := range body.Staff {
		got[r.UserID] = r
	}
	want := map[string]row{
		owner:  {UserID: owner, Assignees: []string{}},
		admin:  {UserID: admin, JobTitle: "Trưởng phòng", Department: "Sales", Manager: owner, Assignees: []string{member}},
		member: {UserID: member, Department: "Kho", Assignees: []string{}},
	}
	if len(body.Staff) != len(want) || !reflect.DeepEqual(got, want) {
		t.Fatalf("staff = %+v, want %+v", body.Staff, want)
	}
	if body.Departments == nil {
		t.Fatal("departments must be a list")
	}
}
