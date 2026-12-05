package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/kiotviet"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type fakeKiotVietAdminAPI struct {
	verify       func(kiotviet.Credentials) (int64, error)
	listBranches func(kiotviet.Credentials) ([]kiotviet.Branch, error)
}

func (f fakeKiotVietAdminAPI) Verify(_ context.Context, input kiotviet.Credentials) (int64, error) {
	return f.verify(input)
}

func (f fakeKiotVietAdminAPI) ListBranches(_ context.Context, input kiotviet.Credentials) ([]kiotviet.Branch, error) {
	return f.listBranches(input)
}

func TestKiotVietSettingsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = previousDB; _ = sqlDB.Close() })

	tenantID, secondTenantID, customerID, otherCustomerID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	// The Open API scopes default to disabled even for a pre-existing approved CRM customer.
	if err := db.DB.Exec(`CREATE TABLE IF NOT EXISTS zalo_customers (
		id CHAR(36) PRIMARY KEY, tenant_id CHAR(36) NOT NULL, zalo_user_id VARCHAR(255),
		name VARCHAR(255) NOT NULL, phone_number VARCHAR(20), avatar TEXT,
		verify_token VARCHAR(50), status VARCHAR(30) NOT NULL DEFAULT 'pending_verify',
		customer_code VARCHAR(50), created_at DATETIME(3) NOT NULL, updated_at DATETIME(3) NOT NULL
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Exec(`INSERT INTO zalo_customers (id, tenant_id, name, status, created_at, updated_at)
		VALUES (?, ?, 'CRM Fixture', 'approved', NOW(3), NOW(3))`, customerID, tenantID).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Delete(&models.ZaloCustomer{}, "id IN ?", []string{customerID, otherCustomerID})
		db.DB.Delete(&models.Tenant{}, "id IN ?", []string{tenantID, secondTenantID})
	})
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{tenantID, secondTenantID} {
		if err := db.DB.Create(&models.Tenant{ID: id, Slug: id, Name: "KiotViet Fixture", Settings: "{}"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var customer models.ZaloCustomer
	readCustomer := func() {
		t.Helper()
		if err := db.DB.Take(&customer, "id = ?", customerID).Error; err != nil {
			t.Fatal(err)
		}
	}
	readCustomer()
	if customer.NeedsManagement || customer.KiotVietRetailerID != 0 || customer.KiotVietCustomerID != 0 {
		t.Fatalf("legacy customer gained access: %+v", customer)
	}

	secret := pkg.NewUUID()
	const encryptionKey = "12345678123456781234567812345678"
	api := fakeKiotVietAdminAPI{
		verify: func(input kiotviet.Credentials) (int64, error) {
			if input.Retailer != "fixture-shop" || input.ClientID != "fixture-client" || input.ClientSecret != secret {
				return 0, kiotviet.ErrCredentials
			}
			return 100, nil
		},
		listBranches: func(input kiotviet.Credentials) ([]kiotviet.Branch, error) {
			if input.ClientSecret != secret || input.RetailerID != 100 {
				return nil, kiotviet.ErrCredentials
			}
			return []kiotviet.Branch{{ID: 789, Name: "Chi nhánh 1", Code: "CN001"}}, nil
		},
	}
	a := kiotVietAdmin{key: encryptionKey, client: api}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", c.GetHeader("X-Fixture-Role"))
	})
	settings := router.Group("/:tenantId/settings", middleware.RequireRole("owner", "admin"))
	settings.GET("", a.Get)
	settings.POST("/test", a.Test)
	settings.PUT("", a.Save)
	settings.DELETE("", a.Disconnect)
	router.GET("/:tenantId/branches", middleware.RequireRole("owner", "admin"), a.ListBranches)
	router.PUT("/:tenantId/customers/:id", middleware.RequireRole("owner", "admin"), a.UpdateCustomer)
	request := func(method, path, role, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Fixture-Role", role)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		response := rec.Body.String()
		if rec.Code != status {
			t.Fatalf("%s %s status=%d want=%d: %s", method, path, rec.Code, status, response)
		}
		if strings.Contains(response, secret) {
			t.Fatalf("secrets leaked in API response: %s", response)
		}
		return response
	}

	settingsPath := "/" + tenantID + "/settings"
	customerPath := "/" + tenantID + "/customers/" + customerID
	configBody := `{"retailer":"Fixture-Shop","client_id":"fixture-client","client_secret":"` + secret + `"}`
	request(http.MethodPut, settingsPath, "member", configBody, http.StatusForbidden)
	request(http.MethodPost, settingsPath+"/test", "admin", configBody, http.StatusOK)
	if response := request(http.MethodGet, settingsPath, "owner", "", http.StatusOK); response != `{"connected":false}` {
		t.Fatalf("test wrote configuration: %s", response)
	}
	request(http.MethodPut, settingsPath, "owner", configBody, http.StatusOK)
	var connection models.KiotVietConnection
	if err := db.DB.Take(&connection, "tenant_id = ?", tenantID).Error; err != nil {
		t.Fatal(err)
	}
	if connection.RetailerID != 100 || strings.Contains(string(connection.ClientSecretEncrypted), secret) {
		t.Fatal("expected retailer ID and encrypted credentials")
	}
	if creds, err := kiotVietCredentials(connection, encryptionKey); err != nil || creds.ClientSecret != secret {
		t.Fatal("saved secret did not decrypt")
	}
	if response := request(http.MethodGet, "/"+tenantID+"/branches", "admin", "", http.StatusOK); !strings.Contains(response, `"revision":"`+connection.Revision+`"`) || !strings.Contains(response, `"id":789`) || strings.Contains(response, "contact") {
		t.Fatalf("unexpected branch menu response: %s", response)
	}
	request(http.MethodPut, settingsPath, "owner", `{"retailer":"fixture-shop","client_id":"different-client"}`, http.StatusBadRequest)
	request(http.MethodPost, settingsPath+"/test", "owner", `{"retailer":"fixture-shop","client_id":"fixture-client"}`, http.StatusOK)
	request(http.MethodPut, settingsPath, "owner", strings.ReplaceAll(configBody, secret, "wrong"), http.StatusUnprocessableEntity)
	if current := request(http.MethodGet, settingsPath, "owner", "", http.StatusOK); !strings.Contains(current, `"connected":true`) {
		t.Fatalf("failed save removed prior connection: %s", current)
	}

	link := `{"needs_management":true,"kiotviet_branch_id":789,"kiotviet_branch_revision":"` + connection.Revision + `"}`
	request(http.MethodPut, customerPath, "member", link, http.StatusForbidden)
	request(http.MethodPut, "/"+secondTenantID+"/customers/"+customerID, "owner", link, http.StatusNotFound)
	request(http.MethodPut, customerPath, "admin", `{"needs_management":true}`, http.StatusOK)
	readCustomer()
	if !customer.NeedsManagement || customer.KiotVietBranchID != 0 {
		t.Fatal("label without a binding must still be persisted")
	}
	request(http.MethodPut, customerPath, "admin", `{"needs_management":true,"kiotviet_branch_id":789}`, http.StatusConflict)
	request(http.MethodPut, customerPath, "admin", strings.ReplaceAll(link, connection.Revision, "stale"), http.StatusConflict)
	request(http.MethodPut, customerPath, "admin", strings.ReplaceAll(link, "789", "999"), http.StatusUnprocessableEntity)
	request(http.MethodPut, customerPath, "admin", link, http.StatusOK)
	readCustomer()
	if !customer.NeedsManagement || customer.KiotVietBranchID != 789 || customer.KiotVietBranchRetailerID != 100 || customer.KiotVietBranchName != "Chi nhánh 1" || customer.KiotVietBranchCode != "CN001" {
		t.Fatal("branch binding was not persisted")
	}
	menuPath := "/" + tenantID + "/branches?customer_id=" + customerID
	if got := request(http.MethodGet, menuPath, "admin", "", http.StatusOK); !strings.Contains(got, `"assigned_branch_id":789`) {
		t.Fatalf("assigned branch missing: %s", got)
	}
	if got := request(http.MethodPut, customerPath, "admin", `{"needs_management":true}`, http.StatusOK); !strings.Contains(got, `"kiotviet_branch_id":789`) {
		t.Fatalf("label update cleared branch: %s", got)
	}
	if err := db.DB.Model(&customer).Updates(map[string]any{"kiotviet_branch_retailer_id": 200,
		"kiotviet_retailer_id": 200, "kiotviet_customer_id": 987}).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, menuPath, "admin", "", http.StatusOK); !strings.Contains(got, `"assigned_branch_id":0`) || !strings.Contains(got, `"id":789`) {
		t.Fatalf("previous retailer's branch was selected on the new retailer: %s", got)
	}
	request(http.MethodPut, customerPath, "admin", link, http.StatusOK)
	readCustomer()
	if customer.KiotVietBranchRetailerID != 100 || customer.KiotVietRetailerID != 200 || customer.KiotVietCustomerID != 987 {
		t.Fatal("new binding did not preserve the legacy retailer and customer pair")
	}
	if err := db.DB.Create(&models.ZaloCustomer{ID: otherCustomerID, TenantID: tenantID, Name: "Other",
		Status: "rejected", KiotVietBranchID: 789, KiotVietBranchRetailerID: 100}).Error; err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodPut, customerPath, "admin", link, http.StatusConflict); !strings.Contains(got, "kiotviet_branch_in_use") {
		t.Fatalf("unexpected duplicate branch error: %s", got)
	}
	request(http.MethodPut, customerPath, "admin", `{"needs_management":false,"kiotviet_branch_id":789}`, http.StatusOK)
	readCustomer()
	if customer.NeedsManagement || customer.KiotVietBranchID != 0 || customer.KiotVietBranchRetailerID != 0 || customer.KiotVietBranchName != "" || customer.KiotVietBranchCode != "" || customer.KiotVietRetailerID != 200 {
		t.Fatal("unchecking the label did not clear the binding")
	}
	request(http.MethodDelete, settingsPath, "owner", "", http.StatusOK)
	request(http.MethodPut, customerPath, "owner", link, http.StatusConflict)
}
