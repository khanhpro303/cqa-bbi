package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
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
// as a complete result. A request that leaves colour or size open must return
// every variant that fits it.
func TestMySQLVariantLookupWithOpenAttributeReturnsEveryMatch(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CachedProduct{}, &models.ERPAuditLog{}, &models.AIUsageLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant, parent = "open-attribute", "SP462693"
	createFacebookOAuthTenant(t, database, tenant)

	stock := map[string]float64{"GB-S": 0, "GB-M": 20, "GB-L": 24, "GB-XL": 47, "GB-XXL": 41, "GB-XXXL": 20}
	var products []models.CachedProduct
	add := func(sku, colour, size string) {
		products = append(products, models.CachedProduct{
			ID: sku, TenantID: tenant, MA: sku, MA_CHA: parent, TEN_DONG_BO_WEB: "LS2 FF818",
			TEN:          "Mũ Bảo Hiểm LS2 FF818 Storm III - " + colour + " - " + size,
			THUOC_TINH_1: colour, THUOC_TINH_2: size, DON_GIA_BAN: 4490000,
			LIST_TEN_NHOM_VTHH: "Mũ bảo hiểm", NHAN_HIEU_NAME: "LS2",
		})
	}
	for sku := range stock {
		add(sku, "Solid Gloss Black", strings.TrimPrefix(sku, "GB-"))
	}
	add("PW-M", "Pearl White", "M")
	add("PW-F", "Pearl White", "Freesize")
	add("GB-F", "Solid Gloss Black", "Freesize")
	stock["PW-M"], stock["PW-F"], stock["GB-F"] = 5, 6, 7
	if err := database.Create(&products).Error; err != nil {
		t.Fatal(err)
	}

	// Astra always ranks GB-XL first, close to its siblings.
	var pinpoints atomic.Int32
	astra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(string(body), "findAndRerank") {
			_, _ = io.WriteString(w, `{"data":{"document":null}}`)
			return
		}
		pinpoints.Add(1)
		var documents, scores []map[string]any
		for i, sku := range []string{"GB-XL", "GB-XXL", "GB-L"} {
			documents = append(documents, map[string]any{"ma": sku, "ma_cha": parent, "label": "LS2 FF818 — Solid Gloss Black — " + sku})
			scores = append(scores, map[string]any{"scores": map[string]any{"$rerank": 9 - float64(i), "$vector": 0.9 - float64(i)/500, "$bm25Rank": i + 1}})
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
			_, _ = io.WriteString(w, `{"result":{"uid":1,"session_id":"open-attribute"}}`)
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
	blackSizes := slices.Sorted(maps.Keys(stock))
	blackSizes = slices.DeleteFunc(blackSizes, func(sku string) bool { return !strings.HasPrefix(sku, "GB-") })

	t.Run("colour without size, staff", func(t *testing.T) {
		llmReply.Store("COLOR: Solid Gloss Black\nSIZE: NONE\nBRAND: NONE")
		payload := lookup(t, "private", `{"parent_code":"SP462693","color":"đen bóng","include_stock":true}`)
		if got := skus(payload); !slices.Equal(got, blackSizes) {
			t.Fatalf("SKUs = %v, want every black size %v: %s", got, blackSizes, payload.Raw)
		}
		for _, row := range payload.Data {
			if got, want := row["ton_kho"], stock[row["ma"].(string)]; got != want {
				t.Errorf("%v ton_kho = %v, want %v", row["ma"], got, want)
			}
		}
	})

	t.Run("colour without size, customer", func(t *testing.T) {
		llmReply.Store("COLOR: Solid Gloss Black\nSIZE: NONE\nBRAND: NONE")
		payload := lookup(t, "public", `{"parent_code":"SP462693","color":"đen bóng","include_stock":true}`)
		if got := skus(payload); !slices.Equal(got, blackSizes) {
			t.Fatalf("SKUs = %v, want every black size %v: %s", got, blackSizes, payload.Raw)
		}
		for _, row := range payload.Data {
			if got, want := row["in_stock"], stock[row["ma"].(string)] > 0; got != want {
				t.Errorf("%v in_stock = %v, want %v", row["ma"], got, want)
			}
		}
		if strings.Contains(payload.Raw, "ton_kho") {
			t.Errorf("customer answer leaks the quantity: %s", payload.Raw)
		}
	})

	t.Run("size without colour", func(t *testing.T) {
		llmReply.Store("COLOR: NONE\nSIZE: Freesize\nBRAND: NONE")
		payload := lookup(t, "private", `{"parent_code":"SP462693","size":"một cỡ"}`)
		if got, want := skus(payload), []string{"GB-F", "PW-F"}; !slices.Equal(got, want) {
			t.Fatalf("SKUs = %v, want both colours %v: %s", got, want, payload.Raw)
		}
	})

	t.Run("colour the matcher cannot map lists the choices", func(t *testing.T) {
		llmReply.Store("")
		payload := lookup(t, "private", `{"parent_code":"SP462693","color":"đen bóng","include_stock":true}`)
		if len(payload.Data) != 0 || !strings.Contains(payload.Raw, `"available_colors":["Pearl White","Solid Gloss Black"]`) {
			t.Fatalf("want no rows and the stored colours, got %s", payload.Raw)
		}
	})

	t.Run("colour and size still pinpoint one SKU", func(t *testing.T) {
		llmReply.Store("COLOR: Solid Gloss Black\nSIZE: XL\nBRAND: NONE")
		beforeAstra, beforeLLM := pinpoints.Load(), llmCalls.Load()
		payload := lookup(t, "private", `{"parent_code":"SP462693","color":"đen bóng","size":"XL","include_stock":true}`)
		if got := skus(payload); !slices.Equal(got, []string{"GB-XL"}) || payload.Data[0]["ton_kho"] != 47.0 {
			t.Fatalf("SKUs = %v, want GB-XL with 47: %s", got, payload.Raw)
		}
		if !strings.Contains(payload.Raw, "astradb_hybrid_variants") || pinpoints.Load() == beforeAstra || llmCalls.Load() != beforeLLM {
			t.Errorf("colour and size must still resolve through Astra alone (Astra +%d, LLM +%d): %s",
				pinpoints.Load()-beforeAstra, llmCalls.Load()-beforeLLM, payload.Raw)
		}
	})
}
