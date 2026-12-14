package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// An accessory family can have many children sharing one web name.
// A model/accessory phrase therefore has to narrow TEN before LIMIT and before
// live-stock fan-out. This exercises an Internbot lookup with a synthetic catalog.
func TestInternbotVariantNameSearchFiltersBeforeLimitAndChecksMatchingStock(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")

	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "fixture@tcp(127.0.0.1:3306)/fixture",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	savedDB := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = savedDB
		pool, _ := database.DB()
		_ = pool.Close()
	})

	const parent = "FIXTURE-LS2-ACCESSORIES"
	matching := []models.CachedProduct{
		{MA: "FIXTURE-MX436-KNOB", MA_CHA: parent, TEN_DONG_BO_WEB: "Phụ Kiện LS2", TEN: "Phụ Kiện Sửa Chữa LS2 - MX436/MX702 - Nút vặn mái che", LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "LS2"},
		{MA: "FIXTURE-MX436-WASHER", MA_CHA: parent, TEN_DONG_BO_WEB: "Phụ Kiện LS2", TEN: "Phụ Kiện Sửa Chữa LS2 - MX436 - Long đền mái che", LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "LS2"},
		{MA: "FIXTURE-MX436-PAD", MA_CHA: parent, TEN_DONG_BO_WEB: "Phụ Kiện LS2", TEN: "Phụ Kiện Sửa Chữa LS2 - MX436 - Nhựa đệm mái che", LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "LS2"},
	}
	inventoryDenied := models.CachedProduct{
		MA: "FIXTURE-MX436-HJC", MA_CHA: parent, TEN_DONG_BO_WEB: "Phụ Kiện LS2",
		TEN:                "Phụ Kiện Sửa Chữa LS2 - MX436 - Mái che HJC",
		LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "HJC",
	}
	visibleMatches := append(append([]models.CachedProduct{}, matching...), inventoryDenied)
	distractors := []models.CachedProduct{
		{MA: "FIXTURE-FF900-HINGE", MA_CHA: parent, TEN_DONG_BO_WEB: "Phụ Kiện LS2", TEN: "Phụ Kiện LS2 - FF900 - Bản lề", LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "LS2"},
		{MA: "FIXTURE-FF900-CLIP", MA_CHA: parent, TEN_DONG_BO_WEB: "Phụ Kiện LS2", TEN: "Phụ Kiện LS2 - FF900 - Kẹp kính", LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "LS2"},
		{MA: "FIXTURE-MX4360", MA_CHA: parent, TEN_DONG_BO_WEB: "Phụ Kiện LS2", TEN: "Phụ Kiện Sửa Chữa LS2 - MX4360 - Mái che", LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "LS2"},
		{MA: "FIXTURE-OTHER-PARENT", MA_CHA: "FIXTURE-OTHER-ACCESSORIES", TEN_DONG_BO_WEB: "Phụ Kiện LS2", TEN: "Phụ Kiện Sửa Chữa LS2 - MX436 - Mái che", LIST_TEN_NHOM_VTHH: "Phụ Kiện", NHAN_HIEU_NAME: "LS2"},
	}
	bySKU := make(map[string]models.CachedProduct, len(visibleMatches)+len(distractors))
	for _, product := range append(append([]models.CachedProduct{}, visibleMatches...), distractors...) {
		bySKU[product.MA] = product
	}

	const callbackName = "fixture:mx436-variant-name"
	if err := database.Callback().Query().After("gorm:query").Register(callbackName, func(query *gorm.DB) {
		sql, vars := query.Statement.SQL.String(), query.Statement.Vars
		switch result := query.Statement.Dest.(type) {
		case *[]models.AppSetting:
			*result = []models.AppSetting{
				{SettingKey: "erp_integration_active", ValuePlain: "true"},
				{SettingKey: "erp_private_active", ValuePlain: "true"},
			}
		case *models.AppSetting:
			key := ""
			if len(vars) >= 2 {
				key, _ = vars[1].(string)
			}
			switch key {
			case "ai_agent_erp_token_public":
				result.ValuePlain = "fixture-public-token"
			case "erp_api_url":
				result.ValuePlain = "https://mx436-stock.test"
			case "erp_api_username":
				result.ValuePlain = "fixture-user"
			case "erp_api_db":
				result.ValuePlain = "fixture-db"
			}
			if strings.Contains(sql, "setting_key = 'erp_api_password'") {
				result.ValuePlain = os.Getenv("DB_PASSWORD")
			}
		case *[]models.CachedProduct:
			if containsFixtureVar(vars, parent) && strings.Contains(sql, "ma_cha = ?") {
				assertMX436NameFilterBeforeLimit(t, sql, vars)
				// These are the rows MySQL should return after applying the name
				// predicates. The distractors would occupy the early LIMIT slots
				// if filtering happened afterward.
				*result = append([]models.CachedProduct(nil), visibleMatches...)
				return
			}
			for sku, product := range bySKU {
				if strings.Contains(sql, "ma = ?") && containsFixtureVar(vars, stockFixtureTenant) && containsFixtureVar(vars, sku) {
					*result = []models.CachedProduct{product}
					return
				}
			}
			t.Errorf("unexpected MX436 catalog query: %s %v", sql, vars)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Callback().Query().Remove(callbackName) })

	stock := map[string]float64{"FIXTURE-MX436-KNOB": 3, "FIXTURE-MX436-WASHER": 0, "FIXTURE-MX436-PAD": 2}
	var stockCalls atomic.Int32
	var requestedMu sync.Mutex
	requested := make(map[string]int)
	previousTransport := http.DefaultTransport
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		body := `{"result":{"uid":1,"session_id":"mx436-fixture"}}`
		if req.URL.Path != "/web/session/authenticate" {
			if req.URL.Path != "/rest_api/private/danhmucvattuhanghoa/lay_ton_kho_san_pham" || req.Method != http.MethodGet {
				return nil, fmt.Errorf("unexpected MX436 stock request: %s %s", req.Method, req.URL.Path)
			}
			// One LIST_MA_HANG request; stockCalls counts the SKUs it carries.
			var rows []string
			for _, sku := range strings.Split(req.URL.Query().Get("LIST_MA_HANG"), ",") {
				available, ok := stock[sku]
				if !ok {
					return nil, fmt.Errorf("stock lookup escaped matching MX436 SKUs: %q", sku)
				}
				stockCalls.Add(1)
				requestedMu.Lock()
				requested[sku]++
				requestedMu.Unlock()
				rows = append(rows, fmt.Sprintf(`{"MA_HANG":%q,"TON_KHO_CHI_TIET":[{"TEN_KHO":"KHO-TONG","SO_LUONG_TON_KHA_DUNG":%v}]}`, sku, available))
			}
			body = `{"code":200,"data":[` + strings.Join(rows, ",") + `],"MA_KHONG_TIM_THAY":[]}`
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previousTransport })

	permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{
		TenantID:              stockFixtureTenant,
		ChannelID:             "fixture-internbot-mx436",
		ZaloUserID:            "fixture-customer",
		AgentType:             "public",
		PersonalZalo:          true,
		PersonalZaloSessionID: "fixture-internbot-session",
		TurnID:                internbotERPReadPrefix + "mx436",
		Simulate:              true,
		AgentKey:              "product-lookup",
		AgentTools:            []string{"search_product_variants"},
		Groups: []engine.GroupPermission{{GroupID: "fixture-product-group", Resources: []engine.ResourcePermission{
			{Resource: "products", IsEnabled: true, ScopeType: "own", ProductGroups: []string{"Phụ Kiện"}},
			{Resource: "inventory", IsEnabled: true, ScopeType: "own", ProductGroups: []string{"Phụ Kiện"}, Brands: []string{"LS2"}},
		}}},
	}, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}

	requestBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_product_variants","arguments":{"parent_code":"FIXTURE-LS2-ACCESSORIES","search":"mái che MX436","include_stock":true}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(requestBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Token", "fixture-public-token")
	req.Header.Set("X-Permission-Token", permission)
	res := httptest.NewRecorder()
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("MX436 MCP returned %d: %s", res.Code, res.Body.String())
	}
	var envelope struct {
		Result productLookupMCPResult `json:"result"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode MX436 MCP envelope: %v: %s", err, res.Body.String())
	}
	payload := decodeProductLookupPayload(t, "MX436 variant stock", envelope.Result)
	if len(payload.Data) != len(visibleMatches) {
		t.Fatalf("MX436 returned %d variants, want %d: %s", len(payload.Data), len(visibleMatches), payload.Raw)
	}

	wantNames := make(map[string]string, len(visibleMatches))
	for _, product := range visibleMatches {
		wantNames[product.MA] = product.TEN
	}
	for _, row := range payload.Data {
		sku, _ := row["ma"].(string)
		if row["name"] != "Phụ Kiện LS2" || row["sku_name"] != wantNames[sku] {
			t.Errorf("MX436 variant lost web/SKU names: %#v", row)
		}
		available, stockAllowed := stock[sku]
		if sku == inventoryDenied.MA {
			for _, field := range []string{"in_stock", "stock_status", "ton_kho"} {
				if _, ok := row[field]; ok {
					t.Errorf("inventory-forbidden MX436 variant has %s: %#v", field, row)
				}
			}
			continue
		}
		if !stockAllowed {
			t.Errorf("unexpected MX436 variant: %#v", row)
			continue
		}
		if available > 0 {
			if row["in_stock"] != true || row["stock_status"] != "còn hàng" {
				t.Errorf("in-stock MX436 variant lacks public status: %#v", row)
			}
		} else if row["in_stock"] != false || row["stock_status"] != "hết hàng" {
			t.Errorf("out-of-stock MX436 variant lacks public status: %#v", row)
		}
	}
	for _, unwanted := range []string{"FIXTURE-FF900-HINGE", "FIXTURE-FF900-CLIP", "FIXTURE-MX4360", "FIXTURE-OTHER-PARENT"} {
		if strings.Contains(payload.Raw, unwanted) {
			t.Errorf("MX436 response included unrelated SKU %s: %s", unwanted, payload.Raw)
		}
	}
	for _, leaked := range []string{`"ton_kho"`, `"TON_KHO"`} {
		if strings.Contains(payload.Raw, leaked) {
			t.Errorf("public MX436 response leaked %s: %s", leaked, payload.Raw)
		}
	}
	if stockCalls.Load() != int32(len(matching)) {
		t.Errorf("MX436 stock calls = %d, want %d", stockCalls.Load(), len(matching))
	}
	for sku := range stock {
		requestedMu.Lock()
		got := requested[sku]
		requestedMu.Unlock()
		if got != 1 {
			t.Errorf("MX436 stock calls for %s = %d, want 1", sku, got)
		}
	}
	requestedMu.Lock()
	deniedCalls := requested[inventoryDenied.MA]
	requestedMu.Unlock()
	if deniedCalls != 0 {
		t.Errorf("inventory-forbidden MX436 variant made %d stock calls", deniedCalls)
	}
}

func assertMX436NameFilterBeforeLimit(t *testing.T, sql string, vars []any) {
	t.Helper()
	lowerSQL := strings.ToLower(sql)
	namePredicate := strings.Index(lowerSQL, "lower(coalesce(ten")
	if namePredicate < 0 {
		namePredicate = strings.Index(lowerSQL, "lower(ten)")
	}
	limit := strings.Index(lowerSQL, "limit")
	if namePredicate < 0 || limit < 0 || namePredicate > limit || !strings.Contains(lowerSQL, "regexp") {
		t.Errorf("SKU-name REGEXP must narrow FIXTURE-LS2-ACCESSORIES before LIMIT: %s %v", sql, vars)
	}
	for _, token := range []string{"mái", "che", "mx436"} {
		found := false
		for _, value := range vars {
			pattern, ok := value.(string)
			if ok && strings.Contains(strings.ToLower(pattern), token) && strings.Contains(pattern, "[:alnum:]") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("SKU-name query lacks a whole-word predicate for %q: %s %v", token, sql, vars)
		}
	}
}
