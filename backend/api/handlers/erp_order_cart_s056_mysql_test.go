package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// The S056 replay covers the exact three items from the customer message. The
// liner name misses the local lexical passes, so the cart must include its size
// in the hybrid lookup and verify the match against the full SKU name and size.
func TestMySQLS056CartResolvesHuskyLinerAndBothVisors(t *testing.T) {
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(
		&models.OrderCart{},
		&models.OrderAction{},
		&models.CachedProduct{},
		&models.CRMGroup{},
		&models.CRMGroupOwner{},
	); err != nil {
		t.Fatal(err)
	}

	const tenant = "s056-cart-replay"
	createFacebookOAuthTenant(t, database, tenant)
	products := []models.CachedProduct{
		{ID: "liner-xl", TenantID: tenant, MA: "SP462073", MA_CHA: "SP003115", TEN_DONG_BO_WEB: "Lót Bulldog", TEN: "Đệm Lót Mũ BULLDOG - Husky - XL", THUOC_TINH_1: "Husky", THUOC_TINH_2: "XL", DVT: "Bộ", DON_GIA_BAN: 250000, LIST_TEN_NHOM_VTHH: "Phụ kiện", NHAN_HIEU_NAME: "Bulldog"},
		{ID: "liner-xxl", TenantID: tenant, MA: "SP462074", MA_CHA: "SP003115", TEN_DONG_BO_WEB: "Lót Bulldog", TEN: "Đệm Lót Mũ BULLDOG - Husky - XXL", THUOC_TINH_1: "Husky", THUOC_TINH_2: "XXL", DVT: "Bộ", DON_GIA_BAN: 250000, LIST_TEN_NHOM_VTHH: "Phụ kiện", NHAN_HIEU_NAME: "Bulldog"},
		{ID: "liner-cobra", TenantID: tenant, MA: "SP400001", MA_CHA: "SP003115", TEN_DONG_BO_WEB: "Lót Bulldog", TEN: "Đệm Lót Mũ BULLDOG - Cobra - XL", THUOC_TINH_1: "Cobra", THUOC_TINH_2: "XL", DVT: "Bộ", DON_GIA_BAN: 250000, LIST_TEN_NHOM_VTHH: "Phụ kiện", NHAN_HIEU_NAME: "Bulldog"},
		{ID: "helmet-husky", TenantID: tenant, MA: "SP400002", MA_CHA: "SP400000", TEN_DONG_BO_WEB: "Bulldog Husky", TEN: "Mũ Bảo Hiểm BULLDOG Husky - Gloss Black - XL - có lót tháo rời", THUOC_TINH_1: "Gloss Black", THUOC_TINH_2: "XL", DVT: "Cái", DON_GIA_BAN: 1990000, LIST_TEN_NHOM_VTHH: "Mũ bảo hiểm", NHAN_HIEU_NAME: "Bulldog"},
		{ID: "restricted-liner", TenantID: tenant, MA: "SP400003", MA_CHA: "SP400004", TEN_DONG_BO_WEB: "Lót mẫu trưng bày", TEN: "Đệm Lót Mũ Bulldog Husky XL - mẫu trưng bày", THUOC_TINH_1: "Husky", THUOC_TINH_2: "XL", DON_GIA_BAN: 250000, LIST_TEN_NHOM_VTHH: "Trưng bày", NHAN_HIEU_NAME: "Bulldog"},
		{ID: "visor-clear", TenantID: tenant, MA: "SP462075", MA_CHA: "SP002859", TEN_DONG_BO_WEB: "Kính Bulldog", TEN: "Kính Chắn Gió Mũ BULLDOG - Husky - Clear", THUOC_TINH_1: "Husky", THUOC_TINH_2: "Clear", DVT: "Cái", DON_GIA_BAN: 300000, LIST_TEN_NHOM_VTHH: "Phụ kiện", NHAN_HIEU_NAME: "Bulldog"},
		{ID: "visor-tinted", TenantID: tenant, MA: "SP462076", MA_CHA: "SP002859", TEN_DONG_BO_WEB: "Kính Bulldog", TEN: "Kính Chắn Gió Mũ BULLDOG - Husky - Tinted", THUOC_TINH_1: "Husky", THUOC_TINH_2: "Tinted", DVT: "Cái", DON_GIA_BAN: 300000, LIST_TEN_NHOM_VTHH: "Phụ kiện", NHAN_HIEU_NAME: "Bulldog"},
	}
	if err := database.Create(&products).Error; err != nil {
		t.Fatal(err)
	}

	var hybridCalls atomic.Int32
	astra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/erp_product_bbi") {
			t.Errorf("unexpected Astra request: %s %s", req.Method, req.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		var payload struct {
			FindAndRerank struct {
				Sort map[string]string `json:"sort"`
			} `json:"findAndRerank"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Errorf("decode Astra request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if got := payload.FindAndRerank.Sort["$hybrid"]; got != "bộ lót bulldog husky XL" {
			t.Errorf("hybrid query=%q, want product name plus size", got)
		}
		hybridCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"documents": []map[string]any{{
				"ma": "SP462073", "ma_cha": "SP003115", "label": "Lót Bulldog — Đệm Lót Mũ BULLDOG - Husky - XL — Husky — XL",
			}}},
			"status": map[string]any{"documentResponses": []map[string]any{{
				"scores": map[string]any{"$rerank": 12.5, "$vector": 0.91, "$bm25Rank": 1},
			}}},
		})
	}))
	t.Cleanup(astra.Close)
	t.Setenv("ASTRA_DB_API_ENDPOINT", astra.URL)
	t.Setenv("ASTRA_DB_TOKEN", "fixture-astra-token")
	t.Setenv("ASTRA_DB_KEYSPACE", "default_keyspace")
	t.Setenv("ASTRA_DB_PRODUCT_COLLECTION", "erp_product_bbi")
	t.Setenv("ERP_EMBEDDING_FUZZY_ENABLED", "true")

	catalog := liveCartCatalog(tenant, nil)
	catalog.attributes = nil
	catalog.stock = func(context.Context) (map[string]float64, bool) {
		return map[string]float64{"SP462073": 10, "SP462075": 18, "SP462076": 0}, true
	}
	permissions := &engine.GroupPermissionContext{
		TenantID: tenant, AgentType: "public", ChannelID: "s056-personal-zalo", ZaloUserID: "s056-replay-user",
		ZaloGroupID: "s056-replay-group", GroupChat: true, PersonalZalo: true,
		PersonalZaloOrderScope: "internbot", Simulate: true,
		Groups: []engine.GroupPermission{{GroupID: "s056-crm", Resources: []engine.ResourcePermission{
			{Resource: resourceOrderCreate, IsEnabled: true, ScopeType: "own", AllBrands: true},
			{Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true, ProductGroups: []string{"Phụ kiện", "Mũ bảo hiểm"}},
		}}},
	}
	update, ok := findCartTool("order_cart_update")
	if !ok {
		t.Fatal("order_cart_update tool is missing")
	}
	note := "Đóng gói gửi khách"
	body, failed := runCartTool(t.Context(), permissions, update, cartArgs{
		Items: []cartItemArgs{
			{Product: "bộ lót bulldog husky", Size: "XL", Quantity: qty(1)},
			{Product: "kính bulldog husky", Color: "clear", Quantity: qty(1)},
			{Product: "kính bulldog husky", Color: "tinted", Quantity: qty(1)},
		},
		Note: &note,
	}, cartDeps{catalog: catalog})
	if failed {
		t.Fatalf("S056 cart update failed: %+v", body)
	}
	if problems, ok := body["problems"]; ok {
		t.Fatalf("S056 cart still has product problems: %+v", problems)
	}
	if questions, ok := body["new_questions"]; ok {
		t.Fatalf("S056 cart unexpectedly asks a question: %+v", questions)
	}
	if hybridCalls.Load() != 1 {
		t.Fatalf("hybrid calls=%d, want one liner fallback", hybridCalls.Load())
	}

	view, ok := body["cart"].(map[string]any)
	if !ok {
		t.Fatalf("cart view type=%T: %+v", body["cart"], body["cart"])
	}
	if view["stage"] != "stock_short" || view["note"] != note || view["total_quantity"] != 3 {
		t.Fatalf("cart summary=%+v", view)
	}
	lines, ok := view["lines"].([]map[string]any)
	if !ok || len(lines) != 3 {
		t.Fatalf("cart lines type=%T value=%+v", view["lines"], view["lines"])
	}
	bySKU := make(map[string]map[string]any, len(lines))
	for _, line := range lines {
		bySKU[line["sku"].(string)] = line
	}
	for _, sku := range []string{"SP462073", "SP462075", "SP462076"} {
		line := bySKU[sku]
		if line == nil || line["quantity"] != 1 {
			t.Fatalf("missing %s x1: %+v", sku, lines)
		}
	}
	if bySKU["SP462076"]["in_stock"] != false || bySKU["SP462076"]["warning"] != "Kho tổng hiện hết hàng" {
		t.Fatalf("tinted warning=%+v", bySKU["SP462076"])
	}

	_, state, open := orderactions.OpenCart(t.Context(), tenant, chatOrderWorkKey(permissions))
	if !open || len(state.Lines) != 3 || len(state.Pending) != 0 {
		t.Fatalf("persisted cart=%+v open=%v", state, open)
	}

	t.Run("ambiguous liners require a verified SKU choice", func(t *testing.T) {
		otherLiner := models.CachedProduct{
			ID: "second-liner", TenantID: tenant, MA: "SP400005", MA_CHA: "SP400006",
			TEN_DONG_BO_WEB: "Lót Bulldog phiên bản B", TEN: "Đệm Lót Mũ Bulldog Husky XL - phiên bản B",
			THUOC_TINH_1: "Husky", THUOC_TINH_2: "XL", DON_GIA_BAN: 250000,
			LIST_TEN_NHOM_VTHH: "Phụ kiện", NHAN_HIEU_NAME: "Bulldog",
		}
		if err := database.Create(&otherLiner).Error; err != nil {
			t.Fatal(err)
		}
		chat := *permissions
		chat.ZaloGroupID = "s056-variant-choice"
		key := chatOrderWorkKey(&chat)
		apply := func(item cartItemArgs) map[string]any {
			t.Helper()
			body, failed := runCartTool(t.Context(), &chat, update, cartArgs{Items: []cartItemArgs{item}}, cartDeps{catalog: catalog})
			if failed {
				t.Fatalf("cart update failed: %+v", body)
			}
			return body
		}
		apply(cartItemArgs{Product: "bộ lót bulldog husky", Size: "XL", Quantity: qty(1)})
		_, state, open := orderactions.OpenCart(t.Context(), tenant, key)
		if !open || len(state.Lines) != 0 || len(state.Pending) != 1 {
			t.Fatalf("expected a choice before adding: %+v", state)
		}
		pending := state.Pending[0]
		var selected int
		for _, option := range pending.Options {
			switch option.SKU {
			case "SP462073":
			case otherLiner.MA:
				selected = option.Option
			default:
				t.Fatalf("irrelevant or restricted option: %+v", option)
			}
		}
		if len(pending.Options) != 2 || selected == 0 {
			t.Fatalf("expected two verified liner SKUs: %+v", pending.Options)
		}
		if body := apply(cartItemArgs{PendingID: pending.ID, SKU: "SP400001"}); body["problems"] == nil {
			t.Fatal("cart accepted an unrelated SKU for the pending choice")
		}
		apply(cartItemArgs{PendingID: pending.ID, Option: selected})
		_, state, open = orderactions.OpenCart(t.Context(), tenant, key)
		if !open || len(state.Pending) != 0 || len(state.Lines) != 1 || state.Lines[0].SKU != otherLiner.MA || state.Lines[0].Quantity != 1 {
			t.Fatalf("cart did not add the selected variant: %+v", state)
		}
	})
}
