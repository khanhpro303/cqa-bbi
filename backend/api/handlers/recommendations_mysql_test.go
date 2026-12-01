package handlers

import (
	"context"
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
	"github.com/vietbui/chat-quality-agent/recommend"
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
	tables := []any{
		&models.AppSetting{}, &models.CustomerRepurchase{}, &models.RecCobuy{}, &models.RecLineStat{},
		&models.CachedCustomer{}, &models.CachedProduct{}, &models.RecSKUVector{},
		&models.CustomerPurchase{}, &models.CustomerTasteProfile{},
	}
	if err := database.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB = previousDB
		recommend.InvalidateCatalog(tenant)
		for _, m := range tables {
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
	profiles := []models.CustomerTasteProfile{
		{TenantID: tenant, CustomerCode: "KH1", RunID: "run-new", Dims: 4, Orders: 4, Lines: 2, Segments: `[{"group":"Fullface","share":0.75}]`, RecencyDays: 5, Frequency: 4, Monetary: 5_000_000, RFM: "R5F4M4", RFMSegment: "Khách VIP", UpdatedAt: now},
		{TenantID: tenant, CustomerCode: "KH2", RunID: "run-new", Dims: 0, Orders: 2, Lines: 1, Segments: `[{"group":"Half","share":1}]`, RecencyDays: 12, Frequency: 2, Monetary: 1_200_000, RFM: "R4F2M2", RFMSegment: "Khách mới / ít nhập", UpdatedAt: now},
		{TenantID: tenant, CustomerCode: "KH9", RunID: "run-old", Dims: 4, Orders: 9, Lines: 3, RFM: "R5F5M5", RFMSegment: "Khách VIP", UpdatedAt: now},
	}
	if err := database.Create(&profiles).Error; err != nil {
		t.Fatal(err)
	}
	cached := []models.CachedCustomer{
		{ID: pkg.NewUUID(), TenantID: tenant, MA: "KH1 - Minh Anh", HO_VA_TEN: "Minh Anh", REGION: "Miền Nam", CreatedAt: now, UpdatedAt: now},
		{ID: pkg.NewUUID(), TenantID: tenant, MA: "KH2", HO_VA_TEN: "Bảo Long", REGION: "Miền Bắc", CreatedAt: now, UpdatedAt: now},
	}
	if err := database.Create(&cached).Error; err != nil {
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
	// "lines" is a reserved word in MySQL: the picker query must quote it.
	code, body := call(ListRecommendCustomers, "/customers?q=KH1")
	if picked, _ := body["customers"].([]any); code != 200 || len(picked) != 1 || picked[0].(map[string]any)["lines"] != float64(2) {
		t.Fatalf("customer picker %d %v", code, body)
	}
	code, body = call(ListRecommendCustomerInsights, "/customer-insights")
	if items, _ := body["customers"].([]any); code != 200 || body["total"] != float64(2) || len(items) != 2 {
		t.Fatalf("customer insights %d %v", code, body)
	} else {
		first := items[0].(map[string]any)
		if first["customer_code"] != "KH1" || first["name"] != "Minh Anh" || first["region"] != "Miền Nam" || first["overdue_count"] != float64(1) {
			t.Errorf("first customer insight = %v", first)
		}
		if segs, _ := body["rfm_segments"].([]any); len(segs) != 2 || segs[0].(map[string]any)["segment"] != "Khách VIP" {
			t.Errorf("rfm_segments = %v", body["rfm_segments"])
		}
	}
	if code, body = call(ListRecommendCustomerInsights, "/customer-insights?q=Minh"); code != 200 || body["total"] != float64(1) {
		t.Errorf("search by cached customer name = %d %v", code, body)
	}
	if code, body = call(ListRecommendCustomerInsights, "/customer-insights?filter=due_soon"); code != 200 || body["total"] != float64(1) {
		t.Errorf("filter due_soon = %d %v", code, body)
	}
	if code, _ = call(ListRecommendCustomerInsights, "/customer-insights?filter=bogus"); code != 400 {
		t.Errorf("bad filter code %d", code)
	}
	code, body = call(ListRepurchaseCycles, "/cycles?status=due")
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
	code, body = call(ListCobuyRules, "/cobuy?q=fullface")
	got, _ := body["rules"].([]any)
	if code != 200 || len(got) != 1 || got[0].(map[string]any)["line_b"] != "Half E" {
		t.Errorf("rules %d %v", code, body)
	}

	ctx := context.Background()
	products := []models.CachedProduct{
		{ID: pkg.NewUUID(), TenantID: tenant, MA: "A1", MA_CHA: "PA", TEN_DONG_BO_WEB: "Fullface A", DON_GIA_BAN: 1_000_000},
		{ID: pkg.NewUUID(), TenantID: tenant, MA: "E1", MA_CHA: "PE", TEN_DONG_BO_WEB: "Half E", LIST_TEN_NHOM_VTHH: "Visible Group", DON_GIA_BAN: 500_000},
		{ID: pkg.NewUUID(), TenantID: tenant, MA: "E2", MA_CHA: "AA", TEN_DONG_BO_WEB: "Half E", LIST_TEN_NHOM_VTHH: "Hidden Group", DON_GIA_BAN: 600_000},
	}
	if err := database.Create(&products).Error; err != nil {
		t.Fatal(err)
	}
	in := recommendInput{TenantID: tenant, Products: []string{"A1"}, Goal: recommend.GoalCobuy, UseSalesStats: true}
	result, err := runRecommendation(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if items := result["cobuy"].([]recommend.Item); len(items) != 1 || items[0].Line != "Half E" {
		t.Fatalf("bought-together rules should work without vectors: %+v", items)
	}
	in.UseSalesStats = false
	if _, err := runRecommendation(ctx, in); err == nil {
		t.Fatal("product-only recommendation must not use sales rules as a fallback")
	}

	var purchases []models.CustomerPurchase
	for _, days := range []int{45, 75, 105} {
		purchases = append(purchases, models.CustomerPurchase{TenantID: tenant, RunID: "run-new", CustomerCode: "KH1", SKU: "A1",
			OrderDate: now.AddDate(0, 0, -days), Quantity: 3, SyncedAt: now})
	}
	purchases = append(purchases, models.CustomerPurchase{TenantID: tenant, RunID: "run-new", CustomerCode: "KH1", SKU: "E1",
		OrderDate: now.AddDate(0, 0, -4), Quantity: 3, SyncedAt: now})
	if err := database.Create(&purchases).Error; err != nil {
		t.Fatal(err)
	}
	history, err := runPurchaseHistory(ctx, tenant, []string{"KH1"}, 1, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if history["repurchase_cycles"] != nil {
		t.Fatalf("one-month history included an older cycle: %+v", history["repurchase_cycles"])
	}
	history, err = runPurchaseHistory(ctx, tenant, []string{"KH1"}, 6, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	cycles, _ := history["repurchase_cycles"].([]recommend.Cycle)
	if len(cycles) != 1 || cycles[0].Line != "Fullface A" {
		t.Fatalf("six-month history should include Fullface A's cycle: %+v", cycles)
	}
	// Staff whose product scope excludes A1 see neither its orders nor its
	// cycle.
	history, err = runPurchaseHistory(ctx, tenant, []string{"KH1"}, 6, true, func(v recommend.Variant) bool { return v.SKU == "E1" })
	if err != nil {
		t.Fatal(err)
	}
	sum := history["history"].(recommend.HistorySummary)
	if history["repurchase_cycles"] != nil || history["customer_segment"] != nil ||
		len(sum.TopLines) != 1 || sum.TopLines[0].Line != "Half E" || sum.TopLines[0].ParentCode != "PE" ||
		len(sum.TopGroups) != 1 || sum.TopGroups[0].Group != "Visible Group" {
		t.Fatalf("scoped history = %+v cycles %+v segment %+v", sum, history["repurchase_cycles"], history["customer_segment"])
	}
	fullHistory, err := runPurchaseHistory(ctx, tenant, []string{"KH1"}, 6, true, nil)
	if err != nil || fullHistory["customer_segment"] == nil {
		t.Fatalf("staff with full product scope should receive RFM: %v, %v", fullHistory, err)
	}
}
