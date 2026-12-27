package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The owner asked for "một đơn nháp cho khách hàng MKT001, FF818 Đen bóng
// size XL" (27/12). The customer and the SKU were both in the cache, but the
// chat's lookups found neither, so no order was prepared.
func TestAppChatFindsWhatAnOrderNeedsMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	t.Setenv("ERP_EMBEDDING_FUZZY_ENABLED", "false")
	// Cloudify's own partner search does not list the customer.
	erp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/web/session/authenticate" {
			_, _ = w.Write([]byte(`{"result":{"uid":1,"session_id":"fixture"}}`))
			return
		}
		if r.URL.Path == "/rest_api/private/partner/search" {
			_, _ = w.Write([]byte(`{"code":200,"success":true,"count":1,"data":[{"MA":"LIVE01","HO_VA_TEN":"Khách mới"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"success":true,"count":0,"data":[]}`))
	}))
	t.Cleanup(erp.Close)
	create := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", f.tenant, "erp_api_url").Update("value_plain", erp.URL).Error; err != nil {
		t.Fatal(err)
	}
	create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "MKT001", HO_VA_TEN: "Marketing", DIEN_THOAI: "19003320"})
	create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "MKT0010", HO_VA_TEN: "Marketing kho"})
	// One name, of which Cloudify lists one customer.
	create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "LIVE01", HO_VA_TEN: "Khách mới"})
	create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "MKT0011", HO_VA_TEN: "Khách mua lẻ"})
	create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: "another-company", MA: "MKT002", HO_VA_TEN: "Marketing nơi khác"})
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", "another-company").Delete(&models.CachedCustomer{}) })
	for sku, size := range map[string]string{"SP462693": "M", "SP462705": "L", "SP462706": "XL"} {
		create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: f.tenant, MA: sku, MA_CHA: "SP462693", TEN: "Mũ LS2 FF818 " + size, TEN_DONG_BO_WEB: "LS2 FF818",
			THUOC_TINH_1: "Solid Gloss Black", THUOC_TINH_2: size, DON_GIA_BAN: 4490000, LIST_TEN_NHOM_VTHH: "Nguyên Đầu", NHAN_HIEU_NAME: "LS2"})
	}
	create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "SP000900", TEN: "Áo LS2 L", TEN_DONG_BO_WEB: "Áo LS2",
		THUOC_TINH_2: "L", DON_GIA_BAN: 1, LIST_TEN_NHOM_VTHH: "Nguyên Đầu", NHAN_HIEU_NAME: "LS2"})
	create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "SP002215", MA_CHA: "PK001", TEN: "Pinlock", TEN_DONG_BO_WEB: "Pinlock LS2",
		THUOC_TINH_1: "FF818", THUOC_TINH_2: "Clear", DON_GIA_BAN: 1, LIST_TEN_NHOM_VTHH: "Phụ kiện", NHAN_HIEU_NAME: "LS2"})
	for _, resource := range []string{"orders", "customers", "inventory", resourceOrderCreate} {
		f.scope(t, resource, "all")
	}
	create(&models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: f.tenant, GroupID: "private_bot", Resource: "products", IsEnabled: true, ScopeType: "all", ProductGroups: "Nguyên Đầu", AllBrands: true})

	owner := f.member(t, "Khải", "owner", "")
	call := func(tool string, args gin.H) (string, []map[string]any) {
		t.Helper()
		var got string
		_, _, cards := owner.ask(gin.H{"text": "tạo đơn"}, toolOnce(&got, tool, args))
		return got, cards
	}
	codes := func(text, field string) (out []string) {
		t.Helper()
		var body struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.NewDecoder(strings.NewReader(text)).Decode(&body); err != nil {
			t.Fatalf("%v: %s", err, text)
		}
		for _, row := range body.Data {
			out = append(out, row[field].(string))
		}
		return out
	}

	for search, want := range map[string]string{"MKT001": "MKT001 LIVE01", "mkt001": "MKT001 LIVE01", "marketing": "LIVE01 MKT001 MKT0010", "19003320": "LIVE01 MKT001",
		"live01": "LIVE01", "khách m": "LIVE01 MKT0011",
		"MKT_01": "LIVE01", "Khách mới": "LIVE01", "MKT002": "LIVE01"} {
		if got, _ := call("find_customer", gin.H{"search": search}); strings.Join(codes(got, "MA"), " ") != want {
			t.Errorf("find_customer %q = %s, want %s", search, got, want)
		}
	}

	for name, tc := range map[string]struct {
		args gin.H
		want string
	}{
		"parent":                 {gin.H{"parent_code": "SP462693", "size": "XL"}, "SP462706"},
		"SKU of the last answer": {gin.H{"parent_code": "SP462706"}, "SP462706"},
		"SKU and its size":       {gin.H{"parent_code": "SP462706", "size": "XL"}, "SP462706"},
		"SKU without a parent":   {gin.H{"parent_code": "SP000900", "size": "L"}, "SP000900"},
		"SKU, another size":      {gin.H{"parent_code": "SP462706", "size": "L"}, "SP462705"},
	} {
		got, _ := call("search_product_variants", tc.args)
		if strings.Join(codes(got, "ma"), " ") != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
	// A model name is not a parent code, and a line outside the grant reads
	// the same: the assistant is told how to go on, not that nothing exists.
	for _, code := range []string{"FF818", "PK001", "SP002215"} {
		got, _ := call("search_product_variants", gin.H{"parent_code": code, "search": "FF818", "color": "Đen bóng", "size": "XL"})
		got, _, _ = strings.Cut(got, "\n") // the product guide follows
		if !strings.Contains(got, "unknown_parent_code") || !strings.Contains(got, "search_products") || strings.Contains(got, "no_visible_match") {
			t.Errorf("parent %s = %s", code, got)
		}
	}
	// A known line without the size asked for is still an answer.
	if got, _ := call("search_product_variants", gin.H{"parent_code": "SP462693", "size": "6XL"}); strings.Contains(got, "unknown_parent_code") {
		t.Errorf("known parent = %s", got)
	}

	// The staff bot on Zalo reads the same; its empty results stay as they
	// were, and so does everything a customer's bot reads.
	zalo := func(agentType, resource string, args gin.H) string {
		t.Helper()
		if err := db.DB.Where(models.AppSetting{TenantID: f.tenant, SettingKey: "ai_agent_erp_token_public"}).
			Attrs(models.AppSetting{ID: pkg.NewUUID(), ValuePlain: "public-token-" + f.tenant}).FirstOrCreate(&models.AppSetting{}).Error; err != nil {
			t.Fatal(err)
		}
		grant := engine.GroupPermission{GroupID: "private_bot"}
		for _, name := range []string{"customers", "products"} {
			grant.Resources = append(grant.Resources, engine.ResourcePermission{Resource: name, IsEnabled: true, ScopeType: "all"})
		}
		token, err := engine.SignPermissionToken(engine.GroupPermissionContext{TenantID: f.tenant, AgentType: agentType, ZaloUserID: "z1",
			Groups: []engine.GroupPermission{grant}}, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		args["resource"] = resource
		body, _ := json.Marshal(args)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "tenantId", Value: f.tenant}}
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.Header.Set("X-Agent-Token", agentType+"-token-"+f.tenant)
		c.Request.Header.Set("X-Permission-Token", token)
		ERPQuery(c)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", agentType, resource, w.Code, w.Body)
		}
		return w.Body.String()
	}
	for agentType, want := range map[string][2]string{"private": {"MKT001 LIVE01", "SP462706"}, "public": {"LIVE01", ""}} {
		if got := codes(zalo(agentType, "customers", gin.H{"search": "MKT001"}), "MA"); strings.Join(got, " ") != want[0] {
			t.Errorf("%s customer = %v, want %s", agentType, got, want[0])
		}
		if got := codes(zalo(agentType, "product_variants", gin.H{"parent_code": "SP462706"}), "ma"); strings.Join(got, " ") != want[1] {
			t.Errorf("%s variant = %v, want %q", agentType, got, want[1])
		}
		if got := zalo(agentType, "product_variants", gin.H{"parent_code": "FF818"}); strings.Contains(got, "unknown_parent_code") {
			t.Errorf("%s unknown parent = %s", agentType, got)
		}
	}

	got, cards := call("draft_order_create", gin.H{"customer_code": "MKT001", "items": []gin.H{{"sku": "SP462706", "quantity": 1}}})
	if len(cards) != 1 || !strings.Contains(got, "waiting_confirmation") {
		t.Fatalf("cards = %v, the tool said %s", cards, got)
	}
}
