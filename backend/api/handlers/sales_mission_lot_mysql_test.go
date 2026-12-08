package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// The user's example: a lot that is the whole LS2 FF818 Storm III line,
// narrowed by colour, using only the available stock of the warehouses the
// manager allows. The check says where the stock is and what does not add
// up; the bot sells part of the lot by SKU and the confirmation has one line
// per SKU at the agreed price.
func TestSalesMissionLineLotMySQL(t *testing.T) {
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
	savedLive, savedStock := salesmissions.LiveLookup, salesmissions.LiveStock
	t.Cleanup(func() { salesmissions.LiveLookup, salesmissions.LiveStock = savedLive, savedStock })

	ctx := context.Background()
	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "sml-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}).Error)
	must(db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "S062", HO_VA_TEN: "Cửa hàng Minh Anh", CreatedAt: now, UpdatedAt: now}).Error)
	web := "LS2 FF818 Storm III"
	for _, p := range []models.CachedProduct{
		{MA: "FF818-DN-M", MA_CHA: "SP818", TEN_DONG_BO_WEB: web, TEN: "LS2 FF818 Storm III đen nhám M", THUOC_TINH_1: "Đen nhám", THUOC_TINH_2: "M", DON_GIA_BAN: 2_000_000, DVT: "Cái", LINK_ANH: "https://cdn.example/ff818-den.jpg"},
		{MA: "FF818-DN-L", MA_CHA: "SP818", TEN_DONG_BO_WEB: web, TEN: "LS2 FF818 Storm III đen nhám L", THUOC_TINH_1: "Đen nhám", THUOC_TINH_2: "L", DON_GIA_BAN: 2_000_000, DVT: "Cái"},
		{MA: "FF818-TR-L", MA_CHA: "SP818", TEN_DONG_BO_WEB: web, TEN: "LS2 FF818 Storm III trắng L", THUOC_TINH_1: "Trắng", THUOC_TINH_2: "L", DON_GIA_BAN: 2_100_000, DVT: "Cái", LINK_ANH: "false"},
		{MA: "FF818-XA-M", MA_CHA: "SP818", TEN_DONG_BO_WEB: web, TEN: "LS2 FF818 Storm III xanh M", THUOC_TINH_1: "Xanh", THUOC_TINH_2: "M", DON_GIA_BAN: 2_000_000, DVT: "Cái"},
		// The unpriced "_DK" copy holds real stock of FF818-DN-L.
		{MA: "FF818-DN-L_DK", MA_CHA: "SP818_DK", TEN_DONG_BO_WEB: web, TEN: "LS2 FF818 Storm III đen nhám L", THUOC_TINH_1: "false", THUOC_TINH_2: "false", DVT: "Cái"},
	} {
		p.ID, p.TenantID, p.CreatedAt, p.UpdatedAt = pkg.NewUUID(), tenant, now, now
		must(db.DB.Create(&p).Error)
	}
	for sku, price := range map[string]float64{"FF818-DN-M": 1_450_000, "FF818-TR-L": 1_550_000} {
		must(db.DB.Create(&models.ERPRawProduct{ID: pkg.NewUUID(), TenantID: tenant, MA: sku, MA_CHA: "SP818", DON_GIA_MUA_GAN_NHAT: price, CreatedAt: now, UpdatedAt: now}).Error)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.SalesMissionEvent{}, &models.SalesMission{}, &models.OrderAction{}, &models.CachedProduct{}, &models.ERPRawProduct{},
			&models.CachedCustomer{}, &models.Channel{}, &models.ERPAuditLog{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	rows := func(r ...pkg.WarehouseQty) pkg.SKUWarehouseStock { return pkg.SKUWarehouseStock{Rows: r} }
	stock := map[string]pkg.SKUWarehouseStock{
		"FF818-DN-M":    rows(pkg.WarehouseQty{Warehouse: "KHO-TONG", Available: 10}, pkg.WarehouseQty{Warehouse: "Kho NG", Available: 5}),
		"FF818-DN-L":    rows(pkg.WarehouseQty{Warehouse: "KHO-TONG", Available: 9}, pkg.WarehouseQty{Warehouse: "Kho HN", Available: 6}),
		"FF818-DN-L_DK": rows(pkg.WarehouseQty{Warehouse: "KHO-TONG", Available: 3}),
		"FF818-TR-L":    rows(pkg.WarehouseQty{Warehouse: "KHO-TONG", Available: 8}),
		"FF818-XA-M":    rows(pkg.WarehouseQty{Warehouse: "Kho HN", Available: 4}),
	}
	var asked []string
	salesmissions.LiveStock = func(_ context.Context, _ string, skus []string, _ bool) (map[string]pkg.SKUWarehouseStock, error) {
		asked = skus
		out := map[string]pkg.SKUWarehouseStock{}
		for _, s := range skus {
			if v, ok := stock[s]; ok {
				out[s] = v
			}
		}
		return out, nil
	}
	salesmissions.LiveLookup = nil

	// The line picker: one entry per line, the "_DK" copy line left out.
	_, body := agentsTestRequest(t, SalesMissionOptions, http.MethodGet, "?pick=line&q=FF818", tenant, "owner", nil)
	lines, _ := body["lines"].([]any)
	if len(lines) != 1 {
		t.Fatalf("lines = %v", body)
	}
	if l := lines[0].(map[string]any); l["code"] != "SP818" || l["name"] != web || l["variants"] != 4.0 || l["price_min"] != 2_000_000.0 || l["price_max"] != 2_100_000.0 {
		t.Fatalf("line = %v", l)
	}

	check := func(q map[string]any) map[string]any {
		t.Helper()
		q["lot_mode"], q["line_code"] = "line", "SP818"
		w, body := agentsTestRequest(t, SalesMissionLotCheck, http.MethodPost, "", tenant, "owner", q)
		if w.Code != http.StatusOK {
			t.Fatalf("lot check: %d %v", w.Code, body)
		}
		return body["lot"].(map[string]any)
	}
	sizeStock := func(lot map[string]any) map[string]any {
		out := map[string]any{}
		for _, raw := range lot["sizes"].([]any) {
			size := raw.(map[string]any)
			out[size["value"].(string)] = size["available"]
		}
		return out
	}
	issues := func(lot map[string]any) map[string]string {
		out := map[string]string{}
		for _, i := range lot["issues"].([]any) {
			m := i.(map[string]any)
			out[m["code"].(string)] = m["level"].(string) + ": " + m["message"].(string)
		}
		return out
	}

	// Two colours, default warehouse (main only): all usable stock goes in.
	lot := check(map[string]any{"lot_colors": []string{"đen nhám", "Trắng"}, "customer_code": "S062"})
	if lot["ok"] != true || lot["usable"] != 30.0 || lot["quantity"] != 30.0 || lot["elsewhere"] != 11.0 || lot["default_warehouses"] != true || lot["purchase_price"] != 1_550_000.0 {
		t.Fatalf("lot = %v", lot)
	}
	if got := len(lot["variants"].([]any)); got != 3 {
		t.Fatalf("variants = %d", got)
	}
	if sizes := sizeStock(lot); sizes["M"] != 10.0 || sizes["L"] != 20.0 {
		t.Fatalf("size availability in the main warehouse = %v", sizes)
	}
	// The colour picker shows a product photo per colour; "false" is no photo.
	images := map[string]any{}
	for _, c := range lot["colors"].([]any) {
		o := c.(map[string]any)
		images[o["value"].(string)] = o["image"]
	}
	if images["Đen nhám"] != "https://cdn.example/ff818-den.jpg" || images["Trắng"] != nil {
		t.Fatalf("colour images = %v", images)
	}
	for _, raw := range lot["variants"].([]any) {
		if v := raw.(map[string]any); v["sku"] == "FF818-DN-M" && v["image"] != "https://cdn.example/ff818-den.jpg" {
			t.Fatalf("variant image = %v", v)
		}
	}
	var colors []string
	for _, c := range lot["colors"].([]any) {
		o := c.(map[string]any)
		colors = append(colors, o["value"].(string)+"/"+jsonText(o["variants"])+"/"+jsonText(o["picked"]))
	}
	if strings.Join(colors, ",") != "Đen nhám/2/true,Trắng/1/true,Xanh/1/false" {
		t.Fatalf("colours = %v", colors)
	}
	is := issues(lot)
	for _, code := range []string{"stock_elsewhere", "copy_stock", "price_mixed"} {
		if is[code] == "" {
			t.Errorf("no %s issue: %v", code, is)
		}
	}
	if !strings.Contains(is["stock_elsewhere"], "Kho HN 6") || !strings.Contains(is["stock_elsewhere"], "Kho NG 5") {
		t.Errorf("elsewhere = %s", is["stock_elsewhere"])
	}
	if !strings.Contains(strings.Join(asked, ","), "FF818-DN-L_DK") {
		t.Fatalf("copy stock not read: %v", asked)
	}
	// Allowing Kho HN adds its stock; per-warehouse totals are listed.
	lot = check(map[string]any{"lot_colors": []string{"Đen nhám", "Trắng"}, "lot_warehouses": []string{"KHO-TONG", "Kho HN"}})
	if lot["usable"] != 36.0 || lot["elsewhere"] != 5.0 || lot["default_warehouses"] != false {
		t.Fatalf("with Kho HN = %v", lot)
	}
	var ws []string
	for _, w := range lot["warehouses"].([]any) {
		o := w.(map[string]any)
		ws = append(ws, o["name"].(string)+"/"+jsonText(o["allowed"])+"/"+jsonText(o["available"]))
	}
	if strings.Join(ws, ",") != "KHO-TONG/true/30,Kho HN/true/6,Kho NG/false/5" {
		t.Fatalf("warehouses = %v", ws)
	}
	// Even with only M picked, L shows its stock in the chosen color and warehouse.
	lot = check(map[string]any{"lot_colors": []string{"Đen nhám"}, "lot_sizes": []string{"M"}, "lot_warehouses": []string{"Kho HN"}})
	if sizes := sizeStock(lot); sizes["M"] != 0.0 || sizes["L"] != 6.0 {
		t.Fatalf("filtered size availability = %v", sizes)
	}
	if variants := lot["variants"].([]any); len(variants) != 1 || variants[0].(map[string]any)["sku"] != "FF818-DN-M" {
		t.Fatalf("unselected sizes entered the lot: %v", variants)
	}
	lot = check(map[string]any{"lot_colors": []string{"Trắng"}, "lot_sizes": []string{"M"}})
	if sizes := sizeStock(lot); sizes["M"] != 0.0 || sizes["L"] != 8.0 || issues(lot)["no_variant"] == "" {
		t.Fatalf("size availability with no picked SKU = %v, issues = %v", sizes, issues(lot))
	}
	for _, key := range []string{"variants", "warehouses"} {
		if rows, ok := lot[key].([]any); !ok || len(rows) != 0 {
			t.Fatalf("%s must be an empty array with no picked SKU: %v", key, lot[key])
		}
	}
	// More than a SKU's usable stock is refused; a colour with stock only in
	// a forbidden warehouse leaves an empty lot.
	lot = check(map[string]any{"lot_colors": []string{"Đen nhám"}, "lot_items": []map[string]any{{"sku": "FF818-DN-M", "quantity": 11}, {"sku": "FF818-DN-L", "quantity": 12}}})
	if lot["ok"] != false || !strings.Contains(issues(lot)["over_stock"], "FF818-DN-M (Đen nhám / M): lô 11, kho được dùng còn 10") {
		t.Fatalf("over stock = %v", issues(lot))
	}
	lot = check(map[string]any{"lot_colors": []string{"Xanh"}})
	if lot["ok"] != false || !strings.Contains(issues(lot)["empty_lot"], "Còn 4 cái ở kho chưa được chọn") {
		t.Fatalf("forbidden warehouse = %v", issues(lot))
	}
	if lot = check(map[string]any{"lot_sizes": []string{"XXL"}}); lot["ok"] != false || issues(lot)["no_variant"] == "" {
		t.Fatalf("no variant = %v", issues(lot))
	}

	// Saving: the floor may not go below the highest purchase price of the
	// lot's SKUs, and the lot must fit the stock.
	create := func(extra map[string]any) (int, map[string]any) {
		in := map[string]any{"customer_code": "S062", "lot_mode": "line", "line_code": "SP818", "lot_colors": []string{"Đen nhám", "Trắng"},
			"whole_lot": false, "opening_price": 1_800_000, "floor_price": 1_600_000, "brief": "Xả lô cuối năm."}
		for k, v := range extra {
			in[k] = v
		}
		w, body := agentsTestRequest(t, CreateSalesMission, http.MethodPost, "", tenant, "owner", in)
		return w.Code, body
	}
	if code, body := create(map[string]any{"floor_price": 1_500_000}); code != http.StatusUnprocessableEntity || body["field"] != "floor_price" || !strings.Contains(body["message"].(string), "1.550.000") {
		t.Fatalf("floor below purchase price: %d %v", code, body)
	}
	if code, body := create(map[string]any{"lot_items": []map[string]any{{"sku": "FF818-TR-L", "quantity": 9}}}); code != http.StatusUnprocessableEntity || body["field"] != "lot" {
		t.Fatalf("lot over stock: %d %v", code, body)
	}
	code, body := create(nil)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, body)
	}
	created := body["mission"].(map[string]any)
	missionID := created["id"].(string)
	if created["quantity"] != 30.0 || created["sku"] != "SP818" || created["product_name"] != web || created["list_price"] != 2_000_000.0 ||
		len(created["lot_items"].([]any)) != 3 || !strings.Contains(created["title"].(string), "30 LS2 FF818 Storm III") {
		t.Fatalf("mission = %v", created)
	}
	// A second lot on the same SKUs is flagged; the mission's own edit is not.
	if lot = check(map[string]any{"lot_colors": []string{"Trắng"}}); !strings.Contains(issues(lot)["overlap"], "FF818-TR-L") {
		t.Fatalf("overlap = %v", issues(lot))
	}
	if lot = check(map[string]any{"lot_colors": []string{"Trắng"}, "mission_id": missionID}); issues(lot)["overlap"] != "" {
		t.Fatalf("own lot is an overlap: %v", issues(lot))
	}

	// What the bot reads: the SKUs, not the floor, the purchase price or
	// where the stock is.
	missionTools := []string{agents.ToolSalesMissionOffer, agents.ToolSalesMissionClose}
	customer := engine.GroupPermissionContext{
		TenantID: tenant, AgentType: "public", CustomerCode: "S062", CustomerCodes: []string{"S062"}, ZaloUserID: "zalo-s062", ChannelID: channel,
		AgentKey: "sales", AgentTools: missionTools, TurnID: "turn-1",
	}
	p := customer
	block := salesmissions.PromptBlock(ctx, tenant, &p)
	for _, want := range []string{"- FF818-DN-L: Đen nhám / L: 12 cái", "- FF818-TR-L: Trắng / L: 8 cái", "cả dòng, mã dòng SP818", "items"} {
		if !strings.Contains(block, want) {
			t.Errorf("prompt lacks %q:\n%s", want, block)
		}
	}
	for _, secret := range []string{"1.600.000", "1600000", "1.550.000", "KHO-TONG", "Kho HN"} {
		if strings.Contains(block, secret) {
			t.Fatalf("prompt leaks %s:\n%s", secret, block)
		}
	}

	// Closing part of the lot: SKUs are required, then one order line each.
	var pushed string
	deps := salesMissionDeps{
		notify: func(_ context.Context, _ *engine.GroupPermissionContext, text string) error {
			pushed = text
			return nil
		},
		lotStock: func(_ context.Context, skus []string) map[string]pkg.SKUWarehouseStock {
			out := map[string]pkg.SKUWarehouseStock{}
			for _, s := range skus {
				out[s] = stock[s]
			}
			return out
		},
	}
	closeCall := func(args map[string]any) map[string]any {
		t.Helper()
		pc := customer
		pc.TurnID = "turn-2"
		args["mission_id"] = missionID
		raw := map[string]json.RawMessage{}
		for k, v := range args {
			b, _ := json.Marshal(v)
			raw[k] = b
		}
		res := runSalesMissionTool(ctx, tenant, &pc, agents.ToolSalesMissionClose, raw, deps)
		var got map[string]any
		must(json.Unmarshal([]byte(res["content"].([]gin.H)[0]["text"].(string)), &got))
		return got
	}
	if got := closeCall(map[string]any{"outcome": "agreed", "price": 1_800_000, "quantity": 17}); got["code"] != "items_required" {
		t.Fatalf("partial without items: %v", got)
	}
	if got := closeCall(map[string]any{"outcome": "agreed", "price": 1_800_000, "items": []map[string]any{{"sku": "FF818-XA-M", "quantity": 1}}}); got["code"] != "item_not_in_lot" {
		t.Fatalf("SKU outside the lot: %v", got)
	}
	got := closeCall(map[string]any{"outcome": "agreed", "price": 1_800_000, "quantity": 17,
		"items": []map[string]any{{"sku": "FF818-DN-L", "quantity": 12}, {"color": "Trắng", "size": "L", "quantity": 5}}})
	if got["message"] != "zalo_rich_message_sent_directly" {
		t.Fatalf("agreement: %v", got)
	}
	if !strings.Contains(pushed, "FF818-DN-L") || !strings.Contains(pushed, "FF818-TR-L") || !strings.Contains(pushed, "30.600.000") {
		t.Fatalf("confirmation: %s", pushed)
	}
	m, _, err := salesmissions.Get(ctx, tenant, missionID)
	must(err)
	if m.Status != salesmissions.StatusAwaitingConfirm || m.AgreedQuantity != 17 || len(m.AgreedItems) != 2 || m.AgreedItems[1].SKU != "FF818-TR-L" || m.AgreedItems[1].Quantity != 5 {
		t.Fatalf("after agreement: %+v", m)
	}
	var action models.OrderAction
	must(db.DB.Where("id = ?", m.OrderActionID).First(&action).Error)
	var payload struct {
		Lines []struct {
			SKU   string  `json:"MA_HANG"`
			Qty   float64 `json:"SO_LUONG"`
			Price float64 `json:"DON_GIA"`
			Note  string  `json:"GHI_CHU"`
		} `json:"DON_DAT_HANG_CHI_TIET"`
	}
	must(json.Unmarshal([]byte(action.Payload), &payload))
	if len(payload.Lines) != 2 || payload.Lines[0].SKU != "FF818-DN-L" || payload.Lines[0].Qty != 12 || payload.Lines[1].Price != 1_800_000 ||
		!strings.Contains(payload.Lines[0].Note, "[CQA:") || payload.Lines[1].Note != "" {
		t.Fatalf("draft payload: %s", action.Payload)
	}
	if text := salesmissions.AlertText(*m, "Chốt được", "", time.Now()); !strings.Contains(text, "FF818-TR-L") {
		t.Errorf("alert lacks the SKUs: %s", text)
	}

	// Stock that fell below the deal stops the confirmation.
	stock["FF818-DN-L"] = rows(pkg.WarehouseQty{Warehouse: "KHO-TONG", Available: 2})
	if _, err := buildSalesMissionDraft(ctx, &customer, *m, deps); err == nil || !strings.Contains(draftRefusal(err), "FF818-DN-L") {
		t.Fatalf("short stock: %v", err)
	}
	// Stock held only in a forbidden warehouse does not count.
	stock["FF818-DN-L"] = rows(pkg.WarehouseQty{Warehouse: "Kho NG", Available: 50})
	stock["FF818-DN-L_DK"] = rows()
	if _, err := buildSalesMissionDraft(ctx, &customer, *m, deps); err == nil {
		t.Fatalf("forbidden warehouse stock was used")
	}

	// A one-SKU lot follows the same warehouse rule, and "may sell part of
	// the lot" is kept (GORM used to write the column default, true).
	salesmissions.LiveLookup = func(_ context.Context, _ string, skus []string) (salesmissions.LiveProduct, error) {
		out := salesmissions.LiveProduct{Warehouses: map[string]pkg.SKUWarehouseStock{}}
		for _, s := range skus {
			out.Warehouses[s] = stock[s]
		}
		return out, nil
	}
	sku := map[string]any{"customer_code": "S062", "sku": "FF818-XA-M", "quantity": 3, "whole_lot": false, "opening_price": 1_900_000, "floor_price": 1_800_000}
	if w, body := agentsTestRequest(t, CreateSalesMission, http.MethodPost, "", tenant, "owner", sku); w.Code != http.StatusUnprocessableEntity || body["field"] != "quantity" {
		t.Fatalf("SKU lot over main-warehouse stock: %d %v", w.Code, body)
	}
	sku["lot_warehouses"] = []string{"Kho HN"}
	w, body := agentsTestRequest(t, CreateSalesMission, http.MethodPost, "", tenant, "owner", sku)
	if w.Code != http.StatusCreated {
		t.Fatalf("SKU lot from Kho HN: %d %v", w.Code, body)
	}
	var one models.SalesMission
	must(db.DB.Where("id = ?", body["mission"].(map[string]any)["id"]).Take(&one).Error)
	if one.WholeLot || one.LotMode != salesmissions.LotSKU || len(one.LotWarehouses) != 1 {
		t.Fatalf("SKU mission = %+v", one)
	}

	// The sales test console takes the same line lot on a sandbox mission:
	// the bot sees the SKUs, a partial deal shows a confirmation with one
	// line per SKU, and real lots never count the sandbox as an overlap.
	stock["FF818-DN-L"] = rows(pkg.WarehouseQty{Warehouse: "KHO-TONG", Available: 9}, pkg.WarehouseQty{Warehouse: "Kho HN", Available: 6})
	stock["FF818-DN-L_DK"] = rows(pkg.WarehouseQty{Warehouse: "KHO-TONG", Available: 3})
	// The console's tester ("user-1" in agentsTestRequest) is the sandbox's
	// person in charge, so they must belong to the tenant.
	var testers int64
	must(db.DB.Model(&models.User{}).Where("id = ?", "user-1").Count(&testers).Error)
	if testers == 0 {
		must(db.DB.Create(&models.User{ID: "user-1", Email: "lot-tester-" + tenant[:8] + "@example.com", PasswordHash: "x", CreatedAt: now, UpdatedAt: now}).Error)
		t.Cleanup(func() { db.DB.Where("id = ?", "user-1").Delete(&models.User{}) })
	}
	must(db.DB.Create(&models.UserTenant{UserID: "user-1", TenantID: tenant, Role: "member"}).Error)
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.UserTenant{}) })
	salesAgent, err := agents.SaveAgent(ctx, tenant, "user-1", agents.Agent{Key: "sale-lot", Name: "Sale thử lô", Kind: agents.KindSales, SystemPrompt: "Bạn là nhân viên sale."})
	must(err)
	t.Cleanup(func() {
		for _, m := range []any{&models.AIAgentRevision{}, &models.AIAgent{}, &models.SalesMissionQuestion{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	console := map[string]any{"agent_key": salesAgent.Key, "customer_code": "S062", "lot_mode": "line", "line_code": "SP818", "lot_colors": []string{"Đen nhám"},
		"lot_warehouses": []string{"KHO-TONG", "Kho HN"}, "whole_lot": false, "opening_price": 1_800_000, "floor_price": 1_600_000}
	console["lot_items"] = []map[string]any{{"sku": "FF818-DN-L", "quantity": 19}}
	if w, body := agentsTestRequest(t, CreateSalesConsoleSession, http.MethodPost, "", tenant, "owner", console); w.Code != http.StatusUnprocessableEntity || body["field"] != "lot" {
		t.Fatalf("console lot over stock: %d %v", w.Code, body)
	}
	console["lot_items"] = []map[string]any{{"sku": "FF818-DN-M", "quantity": 10}, {"sku": "FF818-DN-L", "quantity": 18}}
	w, body = agentsTestRequest(t, CreateSalesConsoleSession, http.MethodPost, "", tenant, "owner", console)
	if w.Code != http.StatusCreated {
		t.Fatalf("console line lot: %d %v", w.Code, body)
	}
	sb := body["state"].(map[string]any)["mission"].(map[string]any)
	sandboxID := sb["id"].(string)
	if sb["lot_mode"] != "line" || sb["quantity"] != 28.0 || len(sb["lot_items"].([]any)) != 2 || sb["whole_lot"] != false ||
		!strings.Contains(sb["bot_brief"].(string), "- FF818-DN-L: Đen nhám / L: 18 cái") || strings.Contains(sb["bot_brief"].(string), "Kho HN") {
		t.Fatalf("console mission = %v", sb)
	}
	if lot = check(map[string]any{"lot_colors": []string{"Đen nhám"}, "mission_id": missionID}); strings.Contains(issues(lot)["overlap"], "FF818-DN-M") {
		t.Fatalf("the sandbox counts as an overlap: %v", issues(lot))
	}
	tester := customer
	tester.ChannelID, tester.ZaloUserID, tester.DryRun, tester.SalesSandboxMissionID, tester.TurnID = "", "", true, sandboxID, "turn-console"
	tester.AgentKey = salesAgent.Key
	raw := map[string]json.RawMessage{}
	for k, v := range map[string]any{"mission_id": sandboxID, "outcome": "agreed", "price": 1_750_000, "quantity": 14,
		"items": []map[string]any{{"sku": "FF818-DN-M", "quantity": 4}, {"color": "đen nhám", "size": "L", "quantity": 10}}} {
		b, _ := json.Marshal(v)
		raw[k] = b
	}
	res := runSalesMissionTool(ctx, tenant, &tester, agents.ToolSalesMissionClose, raw, deps)
	var closed map[string]any
	must(json.Unmarshal([]byte(res["content"].([]gin.H)[0]["text"].(string)), &closed))
	if closed["message"] != "zalo_rich_message_sent_directly" {
		t.Fatalf("console agreement: %v", closed)
	}
	var preview models.SalesMissionEvent
	must(db.DB.Where("mission_id = ? AND kind = ?", sandboxID, salesmissions.EventConfirmPreview).Take(&preview).Error)
	if !strings.Contains(preview.Text, "FF818-DN-M") || !strings.Contains(preview.Text, "FF818-DN-L") || !strings.Contains(preview.Text, "24.500.000") {
		t.Fatalf("console confirmation: %s", preview.Text)
	}
	var drafts int64
	must(db.DB.Model(&models.OrderAction{}).Where("tenant_id = ? AND id <> ?", tenant, m.OrderActionID).Count(&drafts).Error)
	if drafts != 0 {
		t.Fatalf("the console wrote %d order drafts", drafts)
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
