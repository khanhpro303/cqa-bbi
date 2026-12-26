package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Staff asked "Kiểm tra tồn kho mã FF818 màu đen bóng" (26/12). The catalog
// stores "Solid Gloss Black", so the SQL colour filter misses, and the Astra
// hybrid step answered with its top SKU alone: one size out of six, reported
// as a complete result. A colour without a size must return every size of that
// colour, each with its own stock.
func TestMySQLVariantLookupByColourReturnsEverySize(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CachedProduct{}, &models.ERPAuditLog{}, &models.AIUsageLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant, parent, visorParent = "colour-without-size", "SP462693", "SP470001"
	createFacebookOAuthTenant(t, database, tenant)

	stock := map[string]float64{"GB-S": 0, "GB-M": 20, "GB-L": 24, "GB-XL": 47, "GB-XXL": 41, "GB-XXXL": 20}
	var products []models.CachedProduct
	add := func(sku, parent, name, colour, size, group, brand string) {
		products = append(products, models.CachedProduct{
			ID: sku, TenantID: tenant, MA: sku, MA_CHA: parent, TEN_DONG_BO_WEB: name,
			TEN: name + " - " + colour + " - " + size, THUOC_TINH_1: colour, THUOC_TINH_2: size,
			DON_GIA_BAN: 4490000, LIST_TEN_NHOM_VTHH: group, NHAN_HIEU_NAME: brand,
		})
	}
	for sku := range stock {
		add(sku, parent, "LS2 FF818", "Solid Gloss Black", strings.TrimPrefix(sku, "GB-"), "Mũ bảo hiểm", "LS2")
	}
	// Same product and colour, but a group outside the asker's stock grant.
	add("GB-OTHER", parent, "LS2 FF818", "Solid Gloss Black", "Kid", "Mũ trẻ em", "LS2")
	// Not the product asked about: another colour, web line or brand.
	add("GBR-M", parent, "LS2 FF818", "Solid Gloss Black Red", "M", "Mũ bảo hiểm", "LS2")
	add("PW-M", parent, "LS2 FF818", "Pearl White", "M", "Mũ bảo hiểm", "LS2")
	add("CARBON-M", parent, "LS2 FF818 Carbon", "Solid Gloss Black", "M", "Mũ bảo hiểm", "LS2")
	add("HJC-M", parent, "LS2 FF818", "Solid Gloss Black", "M", "Mũ bảo hiểm", "HJC")
	// One accessory parent holds visors of several models, none with a size.
	add("VISOR-FF818", visorParent, "Kính LS2", "Smoke", "", "Mũ bảo hiểm", "LS2")
	add("VISOR-FF800", visorParent, "Kính LS2", "Smoke", "", "Mũ bảo hiểm", "LS2")
	for _, product := range products {
		if _, ok := stock[product.MA]; !ok {
			stock[product.MA] = 8
		}
	}
	if err := database.Create(&products).Error; err != nil {
		t.Fatal(err)
	}

	// Astra ranks GB-XL first for the colour, close to its siblings. The bare
	// model code "FF818" ranks the visor of the same model first.
	var astraMatches atomic.Bool
	astra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(string(body), "findAndRerank") {
			_, _ = io.WriteString(w, `{"data":{"document":null}}`)
			return
		}
		ranked := []string{"GB-XL", "GB-XXL", "GB-L"}
		line, name := parent, "LS2 FF818 — Solid Gloss Black — "
		if !strings.Contains(string(body), "đen bóng") {
			ranked, line, name = []string{"VISOR-FF818"}, visorParent, "Kính LS2 FF818 — Smoke — "
		}
		relevance := 9.0
		if !astraMatches.Load() {
			relevance = -9
		}
		var documents, scores []map[string]any
		for i, sku := range ranked {
			documents = append(documents, map[string]any{"ma": sku, "ma_cha": line, "label": name + sku})
			scores = append(scores, map[string]any{"scores": map[string]any{"$rerank": relevance - float64(i), "$vector": 0.9 - float64(i)/500, "$bm25Rank": i + 1}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"documents": documents}, "status": map[string]any{"documentResponses": scores},
		})
	}))
	t.Cleanup(astra.Close)

	// The attribute-match task maps the customer's words to stored values. A
	// catalog code never needs a model: llmCalls counts every request.
	var llmReply atomic.Value
	var llmCalls atomic.Int32
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		llmCalls.Add(1)
		reply, _ := llmReply.Load().(string)
		if reply == "" {
			http.Error(w, "unavailable", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": reply}}}})
	}))
	t.Cleanup(llm.Close)

	erp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/web/session/authenticate" {
			_, _ = io.WriteString(w, `{"result":{"uid":1,"session_id":"colour-without-size"}}`)
			return
		}
		var rows []string
		for _, sku := range strings.Split(r.URL.Query().Get("LIST_MA_HANG"), ",") {
			rows = append(rows, fmt.Sprintf(`{"MA_HANG":%q,"TON_KHO_CHI_TIET":[{"TEN_KHO":"KHO-TONG","SO_LUONG_TON_KHA_DUNG":%v}]}`, sku, stock[sku]))
		}
		_, _ = io.WriteString(w, `{"code":200,"data":[`+strings.Join(rows, ",")+`],"MA_KHONG_TIM_THAY":[]}`)
	}))
	t.Cleanup(erp.Close)

	t.Setenv("ASTRA_DB_API_ENDPOINT", astra.URL)
	t.Setenv("ASTRA_DB_TOKEN", "fixture-astra-token")
	t.Setenv("ASTRA_DB_KEYSPACE", "default_keyspace")
	t.Setenv("ERP_EMBEDDING_FUZZY_ENABLED", "true")
	for key, value := range map[string]string{
		"ai_agent_erp_token_private": "fixture-private-token", "ai_agent_erp_token_public": "fixture-public-token",
		"erp_private_active": "true", "erp_integration_active": "true",
		"erp_api_url": erp.URL, "erp_api_db": "fixture", "erp_api_username": "fixture", "erp_api_password": "fixture",
		"ai_provider": "9router", "ai_model": "fixture-model", "ai_api_key_9router": "fixture-key", "ai_base_url_9router": llm.URL + "/v1",
	} {
		if err := database.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	// The stock grant names a product group and a brand, for staff through the
	// private_bot group, so each SKU's own group and brand decide whether its
	// stock is shown.
	lookup := func(t *testing.T, role, arguments string) productLookupPayload {
		t.Helper()
		resources := []engine.ResourcePermission{
			{Resource: "products", IsEnabled: true, ScopeType: "all", AllBrands: true},
			{Resource: "inventory", IsEnabled: true, ScopeType: "all", ProductGroups: []string{"Mũ bảo hiểm"}, Brands: []string{"LS2"}},
		}
		permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{
			TenantID: tenant, AgentType: role, ZaloUserID: "fixture-user",
			Groups: []engine.GroupPermission{{GroupID: map[string]string{"private": "private_bot", "public": "fixture-group"}[role], Resources: resources}},
		}, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_product_variants","arguments":` + arguments + `}}`
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", "fixture-"+role+"-token")
		req.Header.Set("X-Permission-Token", permission)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		var envelope struct {
			Result productLookupMCPResult `json:"result"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode MCP answer: %v: %s", err, res.Body.String())
		}
		return decodeProductLookupPayload(t, arguments, envelope.Result)
	}
	skus := func(payload productLookupPayload) []string {
		var out []string
		for _, row := range payload.Data {
			out = append(out, row["ma"].(string))
		}
		slices.Sort(out)
		return out
	}
	everyBlackSize := []string{"GB-L", "GB-M", "GB-OTHER", "GB-S", "GB-XL", "GB-XXL", "GB-XXXL"}
	// wantStock checks each row's stock field, and that the SKU outside the
	// grant is listed without one.
	wantStock := func(t *testing.T, payload productLookupPayload, field string, want func(quantity float64) any) {
		t.Helper()
		if got := skus(payload); !slices.Equal(got, everyBlackSize) {
			t.Fatalf("SKUs = %v, want every black size %v: %s", got, everyBlackSize, payload.Raw)
		}
		for _, row := range payload.Data {
			sku := row["ma"].(string)
			got, shown := row[field]
			if sku == "GB-OTHER" {
				if shown {
					t.Errorf("%s is outside the stock grant but shows %s = %v", sku, field, got)
				}
			} else if got != want(stock[sku]) {
				t.Errorf("%s %s = %v, want %v", sku, field, got, want(stock[sku]))
			}
		}
	}
	quantity := func(quantity float64) any { return quantity }

	for name, parentCode := range map[string]string{"parent code": parent, "model code that resolves to an accessory": "FF818"} {
		t.Run("colour without size, "+name, func(t *testing.T) {
			astraMatches.Store(true)
			before := llmCalls.Load()
			wantStock(t, lookup(t, "private", `{"parent_code":"`+parentCode+`","color":"đen bóng","include_stock":true}`), "ton_kho", quantity)
			if calls := llmCalls.Load() - before; calls != 0 {
				t.Errorf("the lookup made %d model calls, want none", calls)
			}
		})
	}

	t.Run("colour without size, customer", func(t *testing.T) {
		astraMatches.Store(true)
		payload := lookup(t, "public", `{"parent_code":"SP462693","color":"đen bóng","include_stock":true}`)
		wantStock(t, payload, "in_stock", func(quantity float64) any { return quantity > 0 })
		if strings.Contains(payload.Raw, "ton_kho") {
			t.Errorf("customer answer leaks the quantity: %s", payload.Raw)
		}
	})

	t.Run("colour without size, model fills in a size", func(t *testing.T) {
		astraMatches.Store(false)
		llmReply.Store("COLOR: Solid Gloss Black\nSIZE: XL\nBRAND: NONE")
		payload := lookup(t, "private", `{"parent_code":"SP462693","color":"đen bóng","include_stock":true}`)
		if got := skus(payload); !slices.Contains(got, "GB-S") || !slices.Contains(got, "GB-XXXL") {
			t.Fatalf("SKUs = %v, want every black size: %s", got, payload.Raw)
		}
	})

	t.Run("colour of an accessory without sizes", func(t *testing.T) {
		astraMatches.Store(true)
		payload := lookup(t, "private", `{"parent_code":"FF818","color":"khói","include_stock":true}`)
		if got := skus(payload); !slices.Equal(got, []string{"VISOR-FF818"}) {
			t.Fatalf("SKUs = %v, want the FF818 visor alone: %s", got, payload.Raw)
		}
	})

	t.Run("colour in a chosen web line, Astra picks its sibling line", func(t *testing.T) {
		astraMatches.Store(true)
		llmReply.Store("COLOR: Solid Gloss Black\nSIZE: NONE\nBRAND: NONE")
		payload := lookup(t, "private", `{"parent_code":"SP462693","search":"LS2 FF818 Carbon","exact_web_name":true,"color":"đen bóng","include_stock":true}`)
		if got := skus(payload); !slices.Equal(got, []string{"CARBON-M"}) {
			t.Fatalf("SKUs = %v, want the chosen line alone: %s", got, payload.Raw)
		}
	})

	t.Run("colour and size still pinpoint one SKU", func(t *testing.T) {
		astraMatches.Store(true)
		before := llmCalls.Load()
		payload := lookup(t, "private", `{"parent_code":"SP462693","color":"đen bóng","size":"cỡ lớn","include_stock":true}`)
		if got := skus(payload); !slices.Equal(got, []string{"GB-XL"}) || payload.Data[0]["ton_kho"] != 47.0 {
			t.Fatalf("SKUs = %v, want GB-XL with 47: %s", got, payload.Raw)
		}
		if !strings.Contains(payload.Raw, "astradb_hybrid_variants") || llmCalls.Load() != before {
			t.Errorf("colour and size must still resolve through Astra alone (model calls +%d): %s", llmCalls.Load()-before, payload.Raw)
		}
	})
}
