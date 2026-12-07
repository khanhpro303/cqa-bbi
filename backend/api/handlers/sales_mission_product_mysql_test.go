package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// The mission form reads the product from the ERP: the selling price is
// locked unless "Dùng giá khác", the floor may not go below the company's
// latest purchase price (which never reaches the bot), stock counts the
// "_DK" copy, and the bot sees what the customer last paid.
func TestSalesMissionProductFactsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })
	savedLive := salesmissions.LiveLookup
	t.Cleanup(func() { salesmissions.LiveLookup = savedLive })

	tenant := pkg.NewUUID()
	now := time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "smp-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error)
	for _, p := range []models.CachedProduct{
		{MA: "FF800-2205", MA_CHA: "SP800", TEN: "LS2 FF800 Storm 2205", DVT: "Cái", DON_GIA_BAN: 2_030_000},
		{MA: "FF800-2205_DK", MA_CHA: "SP800_DK", TEN: "LS2 FF800 Storm 2205", DVT: "Cái"},
	} {
		p.ID, p.TenantID, p.CreatedAt, p.UpdatedAt = pkg.NewUUID(), tenant, now, now
		must(db.DB.Create(&p).Error)
	}
	must(db.DB.Create(&models.ERPRawProduct{ID: pkg.NewUUID(), TenantID: tenant, MA: "FF800-2205", MA_CHA: "SP800", TEN: "LS2 FF800 Storm 2205",
		DON_GIA_BAN: 2_030_000, DON_GIA_MUA_GAN_NHAT: 1_450_000, CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "S062", HO_VA_TEN: "Cửa hàng Minh Anh", CreatedAt: now, UpdatedAt: now}).Error)
	run := pkg.NewUUID()
	must(db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "recommend_active_run", ValuePlain: `{"run_id":"` + run + `"}`, CreatedAt: now, UpdatedAt: now}).Error)
	for _, p := range []models.CustomerPurchase{
		{RunID: run, CustomerCode: "S062", SKU: "FF800-2205", OrderDate: now.AddDate(0, -3, 0), Quantity: 10, Amount: 18_000_000},
		// The latest line is on the "_DK" copy: it is the same product.
		{RunID: run, CustomerCode: "S062", SKU: "FF800-2205_DK", OrderDate: now.AddDate(0, -1, 0), Quantity: 20, Amount: 35_000_000, OrderRef: "SO-9"},
		{RunID: "old-run", CustomerCode: "S062", SKU: "FF800-2205", OrderDate: now, Quantity: 1, Amount: 1_000_000},
		{RunID: run, CustomerCode: "S999", SKU: "FF800-2205", OrderDate: now, Quantity: 1, Amount: 1_000_000},
	} {
		p.TenantID, p.SyncedAt = tenant, now
		must(db.DB.Create(&p).Error)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.SalesMissionEvent{}, &models.SalesMission{}, &models.CachedProduct{}, &models.ERPRawProduct{}, &models.CachedCustomer{}, &models.AppSetting{}, &models.CustomerPurchase{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	var asked []string
	salesmissions.LiveLookup = func(_ context.Context, _ string, skus []string) (salesmissions.LiveProduct, error) {
		asked = skus
		return salesmissions.LiveProduct{Stock: map[string]float64{"FF800-2205": 30, "FF800-2205_DK": 12}, ListPrice: 2_050_000}, nil
	}

	// The picker never offers the "_DK" copy.
	_, body := agentsTestRequest(t, SalesMissionOptions, http.MethodGet, "?product=FF800", tenant, "owner", nil)
	if raw, _ := json.Marshal(body["products"]); strings.Contains(string(raw), "_DK") || !strings.Contains(string(raw), "FF800-2205") {
		t.Fatalf("product options = %s", raw)
	}

	// The pickers list choices as soon as they open (empty q), and search
	// customers by phone too.
	_, body = agentsTestRequest(t, SalesMissionOptions, http.MethodGet, "?pick=customer&q=", tenant, "owner", nil)
	if raw, _ := json.Marshal(body["customers"]); !strings.Contains(string(raw), `"code":"S062"`) {
		t.Fatalf("customer choices = %s", raw)
	}
	_, body = agentsTestRequest(t, SalesMissionOptions, http.MethodGet, "?pick=product&q=", tenant, "owner", nil)
	if raw, _ := json.Marshal(body["products"]); strings.Contains(string(raw), "_DK") || !strings.Contains(string(raw), "FF800-2205") {
		t.Fatalf("product choices = %s", raw)
	}
	// Rows that share a code give one choice, named once (the user's
	// "S084 - S084 - Thuần" that flicked to "S084" after a pick).
	for _, c := range []models.CachedCustomer{{MA: "S084", HO_VA_TEN: ""}, {MA: "S084 - Thuần", HO_VA_TEN: "S084 - Thuần"}, {MA: "S0840", HO_VA_TEN: "Shop Lan"}} {
		c.ID, c.TenantID, c.CreatedAt, c.UpdatedAt = pkg.NewUUID(), tenant, now, now
		must(db.DB.Create(&c).Error)
	}
	_, body = agentsTestRequest(t, SalesMissionOptions, http.MethodGet, "?pick=customer&q=S084", tenant, "owner", nil)
	if got := jsonText(body["customers"]); got != `[{"code":"S084","name":"Thuần"},{"code":"S0840","name":"Shop Lan"}]` {
		t.Fatalf("S084 choices = %s", got)
	}
	_, body = agentsTestRequest(t, SalesMissionOptions, http.MethodGet, "?pick=customer&q=khong-co", tenant, "owner", nil)
	if body["cache_empty"] != false || len(body["customers"].([]any)) != 0 {
		t.Fatalf("no match = %v", body)
	}
	_, body = agentsTestRequest(t, SalesMissionOptions, http.MethodGet, "?pick=customer&q=", pkg.NewUUID(), "owner", nil)
	if body["cache_empty"] != true {
		t.Fatalf("empty cache = %v", body)
	}

	w, body := agentsTestRequest(t, SalesMissionProduct, http.MethodGet, "?sku=FF800-2205&customer=s062", tenant, "owner", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("product: %d %v", w.Code, body)
	}
	product := body["product"].(map[string]any)
	if product["list_price"] != 2_050_000.0 || product["live"] != true || product["purchase_price"] != 1_450_000.0 || product["stock"] != 42.0 || product["copy_sku"] != "FF800-2205_DK" {
		t.Fatalf("product facts = %v", product)
	}
	if strings.Join(asked, ",") != "FF800-2205,FF800-2205_DK" {
		t.Fatalf("live lookup asked %v", asked)
	}
	last, _ := product["customer_last"].(map[string]any)
	if last == nil || last["price"] != 1_750_000.0 || last["quantity"] != 20.0 || last["order_ref"] != "SO-9" {
		t.Fatalf("customer last purchase = %v", product["customer_last"])
	}
	if w, body := agentsTestRequest(t, SalesMissionProduct, http.MethodGet, "?sku=FF800-2205_DK", tenant, "owner", nil); w.Code != http.StatusUnprocessableEntity || body["field"] != "sku" {
		t.Fatalf("_DK copy accepted: %d %v", w.Code, body)
	}

	create := func(extra map[string]any) (int, map[string]any) {
		in := map[string]any{"customer_code": "S062", "sku": "FF800-2205", "quantity": 40, "opening_price": 1_700_000, "floor_price": 1_500_000, "list_price": 9_999}
		for k, v := range extra {
			in[k] = v
		}
		w, body := agentsTestRequest(t, CreateSalesMission, http.MethodPost, "", tenant, "owner", in)
		return w.Code, body
	}
	// Floor below the latest purchase price.
	if code, body := create(map[string]any{"floor_price": 1_400_000}); code != http.StatusUnprocessableEntity || body["field"] != "floor_price" || !strings.Contains(body["message"].(string), "1.450.000") {
		t.Fatalf("floor below purchase price: %d %v", code, body)
	}
	// The purchase price may not be written for the bot either.
	if code, body := create(map[string]any{"brief": "giá vốn 1.450.000 thôi"}); code != http.StatusUnprocessableEntity || body["field"] != "brief" {
		t.Fatalf("purchase price in brief: %d %v", code, body)
	}
	if code, body := create(map[string]any{"list_price_custom": true, "list_price": 0}); code != http.StatusUnprocessableEntity || body["field"] != "list_price" {
		t.Fatalf("custom list price without a price: %d %v", code, body)
	}

	// A typed list price is ignored unless "Dùng giá khác".
	code, body := create(nil)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, body)
	}
	mission := body["mission"].(map[string]any)
	if mission["list_price"] != 2_050_000.0 || mission["list_price_custom"] != false || mission["customer_last_price"] != 1_750_000.0 {
		t.Fatalf("mission = %v", mission)
	}
	var saved1 models.SalesMission
	must(db.DB.Where("id = ?", mission["id"]).Take(&saved1).Error)
	brief := salesmissions.Brief(saved1, time.UTC)
	if !strings.Contains(brief, "Khách mua mã này lần gần nhất: 1.750.000") || !strings.Contains(brief, "20 cái") {
		t.Fatalf("brief lacks the customer's last price:\n%s", brief)
	}
	for _, secret := range []string{"1.450.000", "1450000", "1,450,000"} {
		if strings.Contains(brief, secret) {
			t.Fatalf("brief leaks the purchase price:\n%s", brief)
		}
	}

	code, body = create(map[string]any{"list_price_custom": true, "list_price": 2_100_000})
	if code != http.StatusCreated || body["mission"].(map[string]any)["list_price"] != 2_100_000.0 {
		t.Fatalf("custom list price: %d %v", code, body)
	}

	// Without Cloudify the synced price is used and stock is unknown.
	salesmissions.LiveLookup = nil
	_, body = agentsTestRequest(t, SalesMissionProduct, http.MethodGet, "?sku=FF800-2205", tenant, "owner", nil)
	product = body["product"].(map[string]any)
	if product["list_price"] != 2_030_000.0 || product["live"] != false || product["stock"] != nil || product["customer_last"] != nil {
		t.Fatalf("offline product facts = %v", product)
	}
}
