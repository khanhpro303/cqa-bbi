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
	verify func(kiotviet.Credentials) (int64, error)
	lookup func(kiotviet.Credentials, string) (int64, error)
}

func (f fakeKiotVietAdminAPI) Verify(_ context.Context, input kiotviet.Credentials) (int64, error) {
	return f.verify(input)
}

func (f fakeKiotVietAdminAPI) LookupCustomer(_ context.Context, input kiotviet.Credentials, code string) (int64, error) {
	return f.lookup(input, code)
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

	tenantID, secondTenantID, customerID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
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
		db.DB.Delete(&models.ZaloCustomer{}, "id = ?", customerID)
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
		lookup: func(input kiotviet.Credentials, code string) (int64, error) {
			if input.ClientSecret != secret || code != "KH001" {
				return 0, kiotviet.ErrNotFound
			}
			return 789, nil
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
	request(http.MethodPut, settingsPath, "owner", `{"retailer":"fixture-shop","client_id":"different-client"}`, http.StatusBadRequest)
	request(http.MethodPost, settingsPath+"/test", "owner", `{"retailer":"fixture-shop","client_id":"fixture-client"}`, http.StatusOK)
	request(http.MethodPut, settingsPath, "owner", strings.ReplaceAll(configBody, secret, "wrong"), http.StatusUnprocessableEntity)
	if current := request(http.MethodGet, settingsPath, "owner", "", http.StatusOK); !strings.Contains(current, `"connected":true`) {
		t.Fatalf("failed save removed prior connection: %s", current)
	}

	link := `{"needs_management":true,"kiotviet_customer_code":"KH001"}`
	request(http.MethodPut, customerPath, "member", link, http.StatusForbidden)
	request(http.MethodPut, "/"+secondTenantID+"/customers/"+customerID, "owner", link, http.StatusNotFound)
	request(http.MethodPut, customerPath, "admin", `{"needs_management":true}`, http.StatusOK)
	readCustomer()
	if !customer.NeedsManagement || customer.KiotVietCustomerID != 0 {
		t.Fatal("label without a binding must still be persisted")
	}
	request(http.MethodPut, customerPath, "admin", strings.ReplaceAll(link, "KH001", "UNKNOWN"), http.StatusUnprocessableEntity)
	request(http.MethodPut, customerPath, "admin", link, http.StatusOK)
	readCustomer()
	if !customer.NeedsManagement || customer.KiotVietCustomerID != 789 || customer.KiotVietRetailerID != 100 || customer.KiotVietCustomerCode != "KH001" {
		t.Fatal("customer binding was not persisted")
	}
	request(http.MethodPut, customerPath, "admin", `{"needs_management":false,"kiotviet_customer_code":"KH001"}`, http.StatusOK)
	readCustomer()
	if customer.NeedsManagement || customer.KiotVietCustomerID != 0 || customer.KiotVietRetailerID != 0 || customer.KiotVietCustomerCode != "" {
		t.Fatal("unchecking the label did not clear the binding")
	}
	request(http.MethodDelete, settingsPath, "owner", "", http.StatusOK)
	request(http.MethodPut, customerPath, "owner", link, http.StatusConflict)
}
