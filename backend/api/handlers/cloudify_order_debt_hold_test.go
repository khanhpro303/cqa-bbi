package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func TestCloudifyOrderDebtHoldSettingsAndPreviewMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ActivityLog{}, &models.Job{}, &models.OrderAction{}); err != nil {
		t.Fatal(err)
	}
	oldDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = oldDB })

	oldEvaluate, oldKey := evaluateOrderDebtHold, loadOrderDebtHoldEncryptionKey
	evaluateOrderDebtHold = func(_ context.Context, _ *gorm.DB, tenantID, encryptionKey, code string, settings customerdebt.HoldSettings) (customerdebt.Hold, error) {
		if tenantID != "debt-hold-tenant" || encryptionKey != "fixture-key" || code != "S084" ||
			settings.Mode != customerdebt.HoldModeStaffOnly || settings.MinOverdueDays != 7 {
			t.Fatalf("unexpected preview: tenant=%s key=%s code=%s settings=%+v", tenantID, encryptionKey, code, settings)
		}
		return customerdebt.Hold{
			Mode: settings.Mode, Reason: customerdebt.HoldReasonUnknownDue,
			UnknownDueAmount: 2_500_000_00, ClosingBalance: 2_500_000_00, Estimated: true,
		}, nil
	}
	loadOrderDebtHoldEncryptionKey = func() (string, error) { return "fixture-key", nil }
	t.Cleanup(func() {
		evaluateOrderDebtHold = oldEvaluate
		loadOrderDebtHoldEncryptionKey = oldKey
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", "debt-hold-tenant")
		c.Set("user_id", "manager-1")
		c.Set("user_email", "manager@example.test")
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
	})
	hold := router.Group("/hold", middleware.RequireRole("owner", "admin"))
	hold.GET("", GetCloudifyOrderDebtHold)
	hold.PUT("", SaveCloudifyOrderDebtHold)
	hold.POST("/test", TestCloudifyOrderDebtHold)

	request := func(role, method, target string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, target, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", role)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	if w := request("member", http.MethodGet, "/hold", nil); w.Code != http.StatusForbidden {
		t.Fatalf("member GET = %d, want 403: %s", w.Code, w.Body.String())
	}
	settings := customerdebt.HoldSettings{
		Mode: customerdebt.HoldModeStaffOnly, MinOverdueDays: 7, MinOverdueAmount: 1_000_000_00,
		ExemptCustomerCodes: []string{"S001"},
	}
	if w := request("admin", http.MethodPut, "/hold", settings); w.Code != http.StatusOK {
		t.Fatalf("admin PUT = %d: %s", w.Code, w.Body.String())
	} else if !bytes.Contains(w.Body.Bytes(), []byte(`"report_configured":false`)) ||
		!bytes.Contains(w.Body.Bytes(), []byte(`"report_issue":"not_configured"`)) {
		t.Fatalf("missing report diagnostics = %s", w.Body.String())
	}
	createFacebookOAuthTenant(t, database, "debt-hold-tenant")
	unknownDue := `{"reason":"unknown_due"}`
	if err := database.Create(&models.OrderAction{
		ID: "debt-hold-action", TenantID: "debt-hold-tenant", Kind: "create", Status: "pending",
		DebtHold: &unknownDue, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.Job{
		ID: "debt-report-job", TenantID: "debt-hold-tenant", Name: "Debt report",
		JobType: customerdebt.JobType, RulesConfig: `{"start_date":"2020-01-01"}`,
		InputChannelIDs: `[]`, Outputs: `[]`, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if w := request("owner", http.MethodGet, "/hold", nil); w.Code != http.StatusOK {
		t.Fatalf("owner GET = %d: %s", w.Code, w.Body.String())
	} else {
		var got cloudifyOrderDebtHoldResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Settings.Mode != settings.Mode ||
			got.Settings.MinOverdueDays != 7 || got.Settings.MinOverdueAmount != settings.MinOverdueAmount ||
			len(got.Settings.ExemptCustomerCodes) != 1 || got.Settings.ExemptCustomerCodes[0] != "S001" ||
			!got.Health.ReportConfigured || !got.Health.UnknownDueCountAvailable || got.Health.UnknownDueLast24Hours != 1 {
			t.Fatalf("loaded settings = %+v, err=%v", got, err)
		}
	}
	if w := request("admin", http.MethodPut, "/hold", customerdebt.HoldSettings{Mode: "invalid"}); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid PUT = %d, want 400: %s", w.Code, w.Body.String())
	}
	preview := cloudifyOrderDebtHoldTestBody{CustomerCode: "S084", Settings: &settings}
	if w := request("owner", http.MethodPost, "/hold/test", preview); w.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", w.Code, w.Body.String())
	} else if !bytes.Contains(w.Body.Bytes(), []byte(`"reason":"unknown_due"`)) ||
		!bytes.Contains(w.Body.Bytes(), []byte(`"unknown_due_amount":2500000.00`)) ||
		!bytes.Contains(w.Body.Bytes(), []byte(`"estimated":true`)) {
		t.Fatalf("preview body = %s", w.Body.String())
	}
}
