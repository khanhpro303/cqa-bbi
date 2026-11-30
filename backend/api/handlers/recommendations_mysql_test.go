package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestRecommendCycleAndCobuyTablesMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CustomerRepurchase{}, &models.RecCobuy{}, &models.CachedCustomer{}, &models.CustomerTasteProfile{}); err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB = previousDB
		for _, m := range []any{&models.AppSetting{}, &models.CustomerRepurchase{}, &models.RecCobuy{}, &models.CustomerTasteProfile{}} {
			database.Where("tenant_id = ?", tenant).Delete(m)
		}
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	now := time.Now()
	ptr := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "recommend_active_run", ValuePlain: `{"run_id":"run-new"}`, CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&ptr).Error; err != nil {
		t.Fatal(err)
	}
	cyc := func(run, code, line, status string, urgency float64) models.CustomerRepurchase {
		return models.CustomerRepurchase{TenantID: tenant, RunID: run, CustomerCode: code, LineKey: line, OrderDays: 4, IntervalDays: 14, AvgQty: 5,
			LastOrderAt: now.AddDate(0, 0, -15), NextDueAt: now.AddDate(0, 0, -1), Status: status, Urgency: urgency, CreatedAt: now}
	}
	rows := []models.CustomerRepurchase{
		cyc("run-new", "KH1", "Fullface A", "overdue", 1), cyc("run-new", "KH2", "Half E", "due_soon", 0.6),
		cyc("run-new", "KH3", "Half F", "lapsed", 0.2), cyc("run-old", "KH9", "Fullface A", "overdue", 1),
	}
	if err := database.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	rules := []models.RecCobuy{
		{TenantID: tenant, RunID: "run-new", LineA: "Fullface A", LineB: "Half E", PairBaskets: 7, ABaskets: 10, BBaskets: 7, Confidence: 0.7, Lift: 1.3, CreatedAt: now},
		{TenantID: tenant, RunID: "run-old", LineA: "Fullface A", LineB: "Half F", PairBaskets: 9, ABaskets: 10, BBaskets: 9, Confidence: 0.9, Lift: 1.1, CreatedAt: now},
	}
	if err := database.Create(&rules).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	call := func(h gin.HandlerFunc, url string) (int, map[string]any) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, url, nil)
		c.Set("tenant_id", tenant)
		h(c)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	code, body := call(ListRepurchaseCycles, "/cycles?status=due")
	list, _ := body["cycles"].([]any)
	if code != 200 || len(list) != 2 || list[0].(map[string]any)["customer_code"] != "KH1" {
		t.Fatalf("due cycles %d %v", code, body)
	}
	if counts := body["counts"].(map[string]any); counts["overdue"] != float64(1) || counts["lapsed"] != float64(1) {
		t.Errorf("counts = %v (old run must not count)", counts)
	}
	if code, body = call(ListRepurchaseCycles, "/cycles?q=half"); len(body["cycles"].([]any)) != 2 {
		t.Errorf("search half = %v", body)
	}
	if code, _ = call(ListRepurchaseCycles, "/cycles?status=bogus"); code != 400 {
		t.Errorf("bad status code %d", code)
	}
	// The customer picker ("lines" is a reserved word in MySQL 8).
	prof := models.CustomerTasteProfile{TenantID: tenant, CustomerCode: "KH1", Orders: 4, Lines: 2, RFM: "R5F4M4", RFMSegment: "Khách VIP", UpdatedAt: now}
	if err := database.Create(&prof).Error; err != nil {
		t.Fatal(err)
	}
	code, body = call(ListRecommendCustomers, "/customers?q=kh")
	if cs, _ := body["customers"].([]any); code != 200 || len(cs) != 1 || cs[0].(map[string]any)["rfm_segment"] != "Khách VIP" || cs[0].(map[string]any)["lines"] != float64(2) {
		t.Errorf("customers %d %v", code, body)
	}
	code, body = call(ListCobuyRules, "/cobuy?q=fullface")
	got, _ := body["rules"].([]any)
	if code != 200 || len(got) != 1 || got[0].(map[string]any)["line_b"] != "Half E" {
		t.Errorf("rules %d %v", code, body)
	}
}
