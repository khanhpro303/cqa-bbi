package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// A small helmet catalog with the cases the customer asked about: "FF901"
// fits two lines (FF901 and FF901 Carbon), colours are stored in English,
// some variants are out of stock, and the visor has a single SKU.
var cartFixtureProducts = []models.CachedProduct{
	{MA: "F901-BK-L", TEN: "LS2 FF901 Black L", TEN_DONG_BO_WEB: "LS2 FF901", THUOC_TINH_1: "Black", THUOC_TINH_2: "L", DVT: "Cái", DON_GIA_BAN: 3990000},
	{MA: "F901-BK-M", TEN: "LS2 FF901 Black M", TEN_DONG_BO_WEB: "LS2 FF901", THUOC_TINH_1: "Black", THUOC_TINH_2: "M", DVT: "Cái", DON_GIA_BAN: 3990000},
	{MA: "F901-WH-L", TEN: "LS2 FF901 White L", TEN_DONG_BO_WEB: "LS2 FF901", THUOC_TINH_1: "White", THUOC_TINH_2: "L", DVT: "Cái", DON_GIA_BAN: 3990000},
	{MA: "C901-CB-L", TEN: "LS2 FF901 Carbon L", TEN_DONG_BO_WEB: "LS2 FF901 Carbon", THUOC_TINH_1: "Carbon Gloss", THUOC_TINH_2: "L", DVT: "Cái", DON_GIA_BAN: 7490000},
	{MA: "C901-CB-M", TEN: "LS2 FF901 Carbon M", TEN_DONG_BO_WEB: "LS2 FF901 Carbon", THUOC_TINH_1: "Carbon Gloss", THUOC_TINH_2: "M", DVT: "Cái", DON_GIA_BAN: 7490000},
	{MA: "S800-BK-L", TEN: "LS2 FF800 Storm Gloss Black L", TEN_DONG_BO_WEB: "LS2 FF800 Storm", THUOC_TINH_1: "Gloss Black", THUOC_TINH_2: "L", DVT: "Cái", DON_GIA_BAN: 2490000},
	{MA: "S800-RD-L", TEN: "LS2 FF800 Storm Red L", TEN_DONG_BO_WEB: "LS2 FF800 Storm", THUOC_TINH_1: "Red", THUOC_TINH_2: "L", DVT: "Cái", DON_GIA_BAN: 2490000},
	{MA: "KINH800", TEN: "Kính FF800 khói", TEN_DONG_BO_WEB: "Kính FF800", DVT: "Cái", DON_GIA_BAN: 350000},
	{MA: "NOPRICE1", TEN: "Hàng chưa giá", TEN_DONG_BO_WEB: "Hàng chưa giá", DVT: "Cái"},
}

var cartFixtureStock = map[string]float64{
	"F901-BK-L": 3, "F901-BK-M": 0, "F901-WH-L": 2, "C901-CB-L": 1, "C901-CB-M": 4,
	"S800-BK-L": 5, "S800-RD-L": 0, "KINH800": 9,
}

func fixtureCatalog() (cartCatalog, *int) {
	llmCalls := 0
	lines := groupCartLines(cartFixtureProducts)
	return cartCatalog{
		bySKU: func(_ context.Context, sku string) (models.CachedProduct, bool) {
			for _, p := range cartFixtureProducts {
				if strings.EqualFold(p.MA, sku) {
					return p, true
				}
			}
			return models.CachedProduct{}, false
		},
		search: func(_ context.Context, text, _, _ string) ([]cartProductLine, cartSearchMatch, error) {
			var found []cartProductLine
			for _, l := range lines {
				if strings.Contains(orderactions.Normalize(l.Name), orderactions.Normalize(text)) {
					found = append(found, l)
				}
			}
			if len(found) == 0 && (strings.Contains(orderactions.Normalize(text), "visor") || strings.Contains(orderactions.Normalize(text), "kinh")) {
				for _, l := range lines {
					if l.Name == "Kính FF800" {
						return []cartProductLine{l}, cartFuzzyMatch, nil
					}
				}
			}
			return found, cartNameMatch, nil
		},
		line: func(_ context.Context, name string) (cartProductLine, bool) {
			for _, l := range lines {
				if l.Name == name {
					return l, true
				}
			}
			return cartProductLine{}, false
		},
		stock: func(context.Context) (map[string]float64, bool) { return cartFixtureStock, true },
		attributes: func(_ context.Context, color, size string, colors, sizes []string) (string, string) {
			llmCalls++
			mapped := ""
			if orderactions.Normalize(color) == "den" {
				for _, c := range colors {
					if strings.Contains(c, "Black") {
						mapped = c
					}
				}
			}
			return mapped, ""
		},
	}, &llmCalls
}

func newFixtureResolver() (*cartResolver, *int) {
	catalog, calls := fixtureCatalog()
	return &cartResolver{catalog: catalog, allowed: func(models.CachedProduct) bool { return true }}, calls
}

func qty(n int) *int { return &n }

// The conversation from the customer's example: several products in one
// message, one of them ambiguous, then answers and corrections.
func TestCartConversation(t *testing.T) {
	r, llmCalls := newFixtureResolver()
	ctx := context.Background()
	var state orderactions.CartState

	// "lên đơn: FF800 Storm đen L 1 cái, kính FF800 1 cái, FF901 1 cái"
	out := []cartOutcome{
		r.apply(ctx, &state, cartItemArgs{Product: "FF800 Storm", Color: "đen", Size: "L", Quantity: qty(1)}),
		r.apply(ctx, &state, cartItemArgs{Product: "kính FF800", Quantity: qty(1)}),
		r.apply(ctx, &state, cartItemArgs{Product: "FF901", Quantity: qty(1)}),
	}
	if !strings.Contains(out[0].change, "LS2 FF800 Storm - Gloss Black - L: 1 cái") || *llmCalls != 1 {
		t.Fatalf("Storm should resolve through the colour matcher: %+v calls=%d", out[0], *llmCalls)
	}
	if !strings.Contains(out[1].change, "Kính FF800") {
		t.Fatalf("visor: %+v", out[1])
	}
	if out[2].pending != "p1" || len(state.Pending) != 1 {
		t.Fatalf("FF901 must wait for a choice: %+v", out[2])
	}
	p := state.Pending[0]
	if p.Need != orderactions.NeedLine || len(p.Options) != 2 || p.Options[0].Line != "LS2 FF901" || p.Options[1].Line != "LS2 FF901 Carbon" ||
		p.Options[0].Stock == nil || *p.Options[0].Stock != 5 || p.Options[1].PriceRange != "7.490.000đ" || p.Quantity != 1 {
		t.Fatalf("line question: %+v", p)
	}
	if state.Stage() != "needs_choice" {
		t.Fatal(state.Stage())
	}

	// "cái carbon" → the agent passes option 2; colour and size are still open.
	got := r.apply(ctx, &state, cartItemArgs{PendingID: "p1", Option: 2})
	if got.pending != "p1" {
		t.Fatalf("Carbon needs a size: %+v", got)
	}
	p = state.Pending[0]
	if p.Need != orderactions.NeedVariant || p.Line != "LS2 FF901 Carbon" || len(p.Options) != 2 || strings.Join(p.Sizes, ",") != "M,L" || p.Options[0].SKU != "C901-CB-M" || strings.Join(p.Colors, ",") != "Carbon Gloss" {
		t.Fatalf("variant question: %+v", p)
	}

	// "size M"
	got = r.apply(ctx, &state, cartItemArgs{PendingID: "p1", Size: "size M"})
	if !strings.Contains(got.change, "LS2 FF901 Carbon - Carbon Gloss - M: 1 cái") || len(state.Pending) != 0 || len(state.Lines) != 3 {
		t.Fatalf("answered: %+v %+v", got, state)
	}

	// "à FF800 Storm lấy 2 cái nhé", "bỏ kính đi"
	got = r.apply(ctx, &state, cartItemArgs{Product: "FF800 Storm", Op: "set", Quantity: qty(2)})
	if !strings.Contains(got.change, "thành 2 cái") || state.Lines[0].Quantity != 2 {
		t.Fatalf("correction: %+v", got)
	}
	got = r.apply(ctx, &state, cartItemArgs{Product: "kính", Op: "remove"})
	if !strings.HasPrefix(got.change, "Đã bỏ Kính FF800") || len(state.Lines) != 2 {
		t.Fatalf("remove: %+v", got)
	}
	// "thêm 1 cái Storm nữa" adds to the existing line, no new question.
	got = r.apply(ctx, &state, cartItemArgs{Product: "Storm", Quantity: qty(1)})
	if state.Lines[0].Quantity != 3 || len(state.Pending) != 0 {
		t.Fatalf("add to existing: %+v", got)
	}
	if state.Stage() != "ready" {
		t.Fatalf("stage %s", state.Stage())
	}
}

func TestCartVariantQuestions(t *testing.T) {
	r, _ := newFixtureResolver()
	ctx := context.Background()
	var state orderactions.CartState

	// Out-of-stock variants are not offered.
	got := r.apply(ctx, &state, cartItemArgs{Product: "LS2 FF901", Quantity: qty(1)})
	p := state.Pending[0]
	if got.pending == "" || p.Need != orderactions.NeedVariant || len(p.Options) != 2 || p.Options[0].SKU != "F901-BK-L" || p.Options[1].SKU != "F901-WH-L" {
		t.Fatalf("exact line name skips the line question and hides sold-out variants: %+v", p)
	}
	// A colour the line does not have is reported, and dropped from the
	// question so the next answer replaces it.
	r.apply(ctx, &state, cartItemArgs{PendingID: got.pending, Color: "xanh"})
	p = state.Pending[0]
	if !strings.Contains(p.Note, "không có màu xanh") || p.Color != "" {
		t.Fatalf("unknown colour: %+v", p)
	}
	// Answering by option number with a new quantity.
	r.apply(ctx, &state, cartItemArgs{PendingID: got.pending, Option: 2, Quantity: qty(2)})
	if len(state.Pending) != 0 || state.Lines[0].SKU != "F901-WH-L" || state.Lines[0].Quantity != 2 {
		t.Fatalf("option pick: %+v", state)
	}

	// More than the main warehouse holds: kept, flagged, checkout blocked.
	r.apply(ctx, &state, cartItemArgs{Product: "LS2 FF901 Carbon", Size: "L", Quantity: qty(3)})
	if state.Lines[1].SKU != "C901-CB-L" || !state.Lines[1].ShortStock() || state.Stage() != "stock_short" {
		t.Fatalf("short stock: %+v", state.Lines)
	}
}

func TestCartProblems(t *testing.T) {
	r, _ := newFixtureResolver()
	ctx := context.Background()
	var state orderactions.CartState
	for _, c := range []struct {
		item cartItemArgs
		want string
	}{
		{cartItemArgs{Product: "XYZ999"}, "Không tìm thấy sản phẩm khớp"},
		{cartItemArgs{SKU: "NOPE"}, "Không tìm thấy mã sản phẩm NOPE"},
		{cartItemArgs{Product: "Hàng chưa giá"}, "chưa có giá bán"},
		{cartItemArgs{Product: "kính", Op: "remove"}, "Không thấy \"kính\" trong giỏ hàng"},
		{cartItemArgs{Product: "FF800", Op: "set"}, "op=set cần quantity"},
		{cartItemArgs{Product: "FF800", Quantity: qty(0)}, "không hợp lệ"},
		{cartItemArgs{PendingID: "p9", Option: 1}, "Không còn câu hỏi p9"},
		{cartItemArgs{Product: "FF800", Op: "replace"}, "không hợp lệ"},
	} {
		got := r.apply(ctx, &state, c.item)
		if !strings.Contains(got.problem, c.want) {
			t.Errorf("%+v: want problem %q, got %+v", c.item, c.want, got)
		}
	}
	if len(state.Lines) != 0 || len(state.Pending) != 0 {
		t.Fatalf("problems must not change the cart: %+v", state)
	}

	// Two cart lines match a correction: ask which.
	r.apply(ctx, &state, cartItemArgs{SKU: "S800-BK-L", Quantity: qty(1)})
	r.apply(ctx, &state, cartItemArgs{SKU: "KINH800", Quantity: qty(1)})
	got := r.apply(ctx, &state, cartItemArgs{Product: "FF800", Op: "set", Quantity: qty(3)})
	if !strings.Contains(got.problem, "nhiều dòng khớp") {
		t.Fatalf("ambiguous correction: %+v", got)
	}

	// A single guessed line that carries the model code the customer typed
	// is taken without a "reply 1" question.
	got = r.apply(ctx, &state, cartItemArgs{Product: "visor 800", Quantity: qty(1)})
	if got.pending != "" || !strings.Contains(got.change, "Kính FF800") || !strings.Contains(got.change, "không cần hỏi xác nhận") {
		t.Fatalf("confident guess must be added: %+v %+v", got, state.Pending)
	}
	// A guess without the typed code ("FF901" vs a FF800 visor) is not
	// added: the bot says it did not find that product.
	got = r.apply(ctx, &state, cartItemArgs{Product: "kính đỏ FF901", Quantity: qty(1)})
	if got.pending == "" || !strings.Contains(state.Pending[0].Note, "không mang đúng mã") || len(state.Pending[0].Options) != 1 {
		t.Fatalf("unsure guess must ask: %+v %+v", got, state.Pending)
	}
	// Dropping a question.
	got = r.apply(ctx, &state, cartItemArgs{PendingID: state.Pending[0].ID, Op: "remove"})
	if !strings.Contains(got.change, "Đã bỏ yêu cầu") || len(state.Pending) != 0 {
		t.Fatalf("drop pending: %+v", got)
	}
}

func TestCartScope(t *testing.T) {
	catalog, _ := fixtureCatalog()
	onlyVisors := func(p models.CachedProduct) bool { return strings.HasPrefix(p.MA, "KINH") }
	r := &cartResolver{catalog: scopedCatalog(catalog, onlyVisors), allowed: onlyVisors}
	var state orderactions.CartState
	if got := r.apply(context.Background(), &state, cartItemArgs{Product: "FF901"}); !strings.Contains(got.problem, "Không tìm thấy") {
		t.Errorf("out-of-scope lines are invisible: %+v", got)
	}
	if got := r.apply(context.Background(), &state, cartItemArgs{SKU: "S800-BK-L"}); !strings.Contains(got.problem, "không nằm trong danh mục") {
		t.Errorf("out-of-scope SKU: %+v", got)
	}
}

func TestListedOrderTools(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range listedOrderTools() {
		names[tool.Name] = true
	}
	for _, want := range []string{"order_cart_update", "order_cart_view", "order_cart_checkout", "order_cart_clear", "draft_order_update", "draft_order_cancel"} {
		if !names[want] {
			t.Errorf("missing tool %s", want)
		}
	}
	if names["draft_order_create"] {
		t.Error("creating goes through the cart; draft_order_create is no longer advertised")
	}
	if _, ok := findOrderTool("draft_order_create"); !ok {
		t.Error("draft_order_create must still answer for flows with an old tool list")
	}
}

func TestBuildCartDraft(t *testing.T) {
	setupDraftFixture(t)
	permissions := draftPermissions("public",
		engine.ResourcePermission{Resource: resourceOrderCreate, IsEnabled: true, ScopeType: "own"},
	)
	cart := &models.OrderCart{ID: "cart-1", WorkKey: "zalo_session:channel-1:zalo-1", Note: "giao chiều"}
	state := orderactions.CartState{Lines: []orderactions.CartLine{
		{SKU: "SP462694", Name: "LS2 FF818 Black XL", Line: "LS2 FF818", Color: "Black", Size: "XL", Unit: "Cái", Quantity: 2, Price: 1},
		{SKU: "KINH01", Name: "Kính", Line: "Kính FF818", Unit: "Cái", Quantity: 1, Price: 1},
	}}
	deps := cartDeps{freshStock: fixedStock(map[string]float64{"SP462694": 5, "KINH01": 5})}
	action, err := buildCartDraft(context.Background(), permissions, "own", cart, state, deps)
	if err != nil {
		t.Fatal(err)
	}
	if action.CartID != "cart-1" || action.Kind != orderactions.KindCreate || action.CustomerCode != "KH125" || action.OrderCode != "" {
		t.Errorf("draft: %+v", action)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(action.Payload), &fields); err != nil || string(fields[orderactions.SupplementOrderParentField]) != `""` || fields["MA_HOA_DON"] != nil {
		t.Fatalf("daily numbering must wait for confirmation: %s", action.Payload)
	}
	for _, want := range []string{
		"📝 XÁC NHẬN ĐƠN HÀNG", "Khách: KH125 - Shop A",
		"1. LS2 FF818 - Black - XL (SP462694)\n   2 cái × 4.490.000đ = 8.980.000đ",
		"2. Kính FF818 (KINH01)\n   1 cái × 150.000đ = 150.000đ",
		"Tổng: 2 sản phẩm, 3 món. Tạm tính 9.130.000đ",
		"Ghi chú: giao chiều", orderactions.ConfirmationInstruction, "\"LS2 FF818 lấy 2 cái\"", "\"bỏ Kính FF818\"", "30 phút",
	} {
		if !strings.Contains(action.Summary, want) {
			t.Errorf("summary misses %q:\n%s", want, action.Summary)
		}
	}
	var body struct {
		Lines []orderLine `json:"DON_DAT_HANG_CHI_TIET"`
	}
	if err := json.Unmarshal([]byte(action.Payload), &body); err != nil || len(body.Lines) != 2 || body.Lines[0].Price != 4490000 {
		t.Errorf("prices come from the cache, not the cart: %s", action.Payload)
	}

	// Refusals: open questions, empty cart, not enough stock.
	refused := func(perms *engine.GroupPermissionContext, scope string, c *models.OrderCart, state orderactions.CartState, deps cartDeps, want string, forbid ...string) {
		t.Helper()
		_, err := buildCartDraft(context.Background(), perms, scope, c, state, deps)
		var refusal *orderDraftError
		if !errors.As(err, &refusal) || !strings.Contains(refusal.message, want) {
			t.Errorf("want refusal %q, got %v", want, err)
		}
		for _, bad := range forbid {
			if strings.Contains(refusal.message, bad) {
				t.Errorf("refusal leaked %q: %s", bad, refusal.message)
			}
		}
	}
	refused(permissions, "own", cart, orderactions.CartState{Lines: state.Lines, Pending: []orderactions.CartPending{{ID: "p1", Request: "FF901"}}}, deps, "Còn sản phẩm chờ")
	refused(permissions, "own", cart, orderactions.CartState{}, deps, "Giỏ hàng đang trống")
	// Public customer: hide remaining warehouse stock when short or zero.
	refused(permissions, "own", cart, state, cartDeps{freshStock: fixedStock(map[string]float64{"SP462694": 1, "KINH01": 5})}, "Kho tổng không đủ: LS2 FF818 Black XL (SKU SP462694) đặt 2 nhưng kho tổng không đủ số lượng", "kho tổng còn 1")
	refused(permissions, "own", cart, state, cartDeps{freshStock: fixedStock(map[string]float64{"SP462694": 0, "KINH01": 5})}, "Kho tổng không đủ: LS2 FF818 Black XL (SKU SP462694) hiện hết hàng ở kho tổng", "kho tổng còn 0")
	// A SKU Cloudify no longer knows (MA_KHONG_TIM_THAY) is named as such.
	refused(permissions, "own", cart, state, cartDeps{freshStock: func(_ context.Context, skus []string) (engine.AvailableStock, bool) {
		return engine.AvailableStock{Quantities: map[string]float64{"SP462694": 0, "KINH01": 5}, NotFound: map[string]bool{"SP462694": true}}, true
	}}, "LS2 FF818 Black XL (SKU SP462694) không còn trên hệ thống ERP")
	// The final check asks for exactly the cart's SKUs, in one call.
	var asked [][]string
	if _, err := buildCartDraft(context.Background(), permissions, "own", cart, state, cartDeps{freshStock: func(_ context.Context, skus []string) (engine.AvailableStock, bool) {
		asked = append(asked, append([]string(nil), skus...))
		return engine.AvailableStock{Quantities: map[string]float64{"SP462694": 5, "KINH01": 5}}, true
	}}); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || strings.Join(asked[0], ",") != "SP462694,KINH01" {
		t.Errorf("final stock check should ask once for the cart SKUs, asked %v", asked)
	}
	// Private staff: keeps exact remaining stock count.
	privatePermissions := draftPermissions("private",
		engine.ResourcePermission{Resource: resourceOrderCreate, IsEnabled: true, ScopeType: "all"},
	)
	privateCart := *cart
	privateCart.CustomerCode = "KH125"
	refused(privatePermissions, "all", &privateCart, state, cartDeps{freshStock: fixedStock(map[string]float64{"SP462694": 1, "KINH01": 5})}, "Kho tổng không đủ: LS2 FF818 Black XL (SKU SP462694) đặt 2, kho tổng còn 1")
}

func TestGroupCartLinesSkipsDKCopies(t *testing.T) {
	rows := []models.CachedProduct{
		{MA: "SP000557", MA_CHA: "SP000557", TEN_DONG_BO_WEB: "LS2 FF399", THUOC_TINH_1: "Solid Matt Black", DON_GIA_BAN: 5800000},
		{MA: "SP000556_DK", MA_CHA: "SP000557_DK", TEN_DONG_BO_WEB: "LS2 FF399", THUOC_TINH_1: "false"},
		{MA: "SP900_DK", MA_CHA: "SP900_DK", TEN_DONG_BO_WEB: "Only DK line", THUOC_TINH_1: "false"},
	}
	lines := groupCartLines(rows)
	if len(lines) != 1 || lines[0].Name != "LS2 FF399" || len(lines[0].Variants) != 1 || lines[0].Variants[0].MA != "SP000557" {
		t.Fatalf("lines = %#v; want one LS2 FF399 line with only SP000557", lines)
	}
}

// Hiding "_DK" copies can leave one visible SKU; it is added only when the
// asked colour fits it (or the line has no colour/size at all).
func TestPickVariantSoleSKUChecksAttributes(t *testing.T) {
	r := &cartResolver{allowed: func(models.CachedProduct) bool { return true }}
	ctx := context.Background()
	red := models.CachedProduct{MA: "SP1", MA_CHA: "SP1", THUOC_TINH_1: "Red", THUOC_TINH_2: "L", DON_GIA_BAN: 100}
	line := cartProductLine{Name: "Line", Variants: []models.CachedProduct{red}}

	if res := r.pickVariant(ctx, line, cartSpec{color: "Black"}); res.line != nil || res.pending == nil {
		t.Fatalf("sole Red SKU must not be added for Black: %#v", res)
	}
	if res := r.pickVariant(ctx, line, cartSpec{color: "Red"}); res.line == nil {
		t.Fatalf("sole Red SKU should be added for Red: %#v", res)
	}
	if res := r.pickVariant(ctx, line, cartSpec{}); res.line == nil {
		t.Fatalf("sole SKU should be added when nothing was asked: %#v", res)
	}
	plain := cartProductLine{Name: "Plain", Variants: []models.CachedProduct{{MA: "SP2", MA_CHA: "SP2", DON_GIA_BAN: 100}}}
	if res := r.pickVariant(ctx, plain, cartSpec{color: "Black"}); res.line == nil {
		t.Fatalf("a line without colour/size should still add its SKU: %#v", res)
	}
}

// The S062 case (2026-12-07): "thêm 1 kính đỏ FF901". Visors of every LS2
// helmet share one web line "Kính LS2" with the helmet model in thuoc_tinh_1
// and the tint in thuoc_tinh_2; FF901 repair parts live under "Phụ Kiện LS2".
func TestCartVisorByModelAndColour(t *testing.T) {
	products := []models.CachedProduct{
		{MA: "SP458557", MA_CHA: "SP002896", TEN: "Kính Chắn Gió Mũ LS2 - FF901 - Clear", TEN_DONG_BO_WEB: "Kính LS2", THUOC_TINH_1: "FF901", THUOC_TINH_2: "Clear", DON_GIA_BAN: 500000},
		{MA: "SP458558", MA_CHA: "SP002896", TEN: "Kính Chắn Gió Mũ LS2 - FF901 - Tinted", TEN_DONG_BO_WEB: "Kính LS2", THUOC_TINH_1: "FF901", THUOC_TINH_2: "Tinted", DON_GIA_BAN: 500000},
		{MA: "SP460288", MA_CHA: "SP002896", TEN: "Kính Chắn Gió Mũ LS2 - FF901 - Light-Tinted Electric Spray Red", TEN_DONG_BO_WEB: "Kính LS2", THUOC_TINH_1: "FF901", THUOC_TINH_2: "Light-Tinted Electric Spray Red", DON_GIA_BAN: 700000},
		{MA: "SP460289", MA_CHA: "SP002896", TEN: "Kính Chắn Gió Mũ LS2 - FF901 - Light-Tinted Electric Spray Blue", TEN_DONG_BO_WEB: "Kính LS2", THUOC_TINH_1: "FF901", THUOC_TINH_2: "Light-Tinted Electric Spray Blue", DON_GIA_BAN: 700000},
		{MA: "SP400001", MA_CHA: "SP002896", TEN: "Kính Chắn Gió Mũ LS2 - FF800 - Clear", TEN_DONG_BO_WEB: "Kính LS2", THUOC_TINH_1: "FF353/FF320/FF800", THUOC_TINH_2: "Clear", DON_GIA_BAN: 450000},
		{MA: "SP458560", MA_CHA: "SP001187", TEN: "Phụ Kiện Sửa Chữa LS2 - FF901 - Kính âm Tinted", TEN_DONG_BO_WEB: "Phụ Kiện LS2", THUOC_TINH_1: "FF901", THUOC_TINH_2: "Kính âm Tinted", DON_GIA_BAN: 200000},
		{MA: "SP458562", MA_CHA: "SP001187", TEN: "Phụ Kiện Sửa Chữa LS2 - FF901 - Chốt kính chắn", TEN_DONG_BO_WEB: "Phụ Kiện LS2", THUOC_TINH_1: "FF901", THUOC_TINH_2: "Chốt kính chắn", DON_GIA_BAN: 200000},
	}
	contains := func(p models.CachedProduct, words []string) bool {
		text := orderactions.Normalize(p.TEN_DONG_BO_WEB + " " + p.TEN + " " + p.MA)
		for _, w := range words {
			if !strings.Contains(text, orderactions.Normalize(w)) {
				return false
			}
		}
		return true
	}
	attrCalls := 0
	catalog := cartCatalog{
		bySKU: func(_ context.Context, sku string) (models.CachedProduct, bool) {
			for _, p := range products {
				if p.MA == sku {
					return p, true
				}
			}
			return models.CachedProduct{}, false
		},
		// Mirrors liveCartCatalog: any-order words first, then the fuzzy
		// matcher's single parent line.
		search: func(_ context.Context, text, _, _ string) ([]cartProductLine, cartSearchMatch, error) {
			var rows []models.CachedProduct
			for _, p := range products {
				if contains(p, cartSearchWords(text)) {
					rows = append(rows, p)
				}
			}
			if len(rows) > 0 {
				return groupCartLines(rows), cartNameMatch, nil
			}
			var parent []models.CachedProduct
			for _, p := range products {
				if p.MA_CHA == "SP002896" {
					parent = append(parent, p)
				}
			}
			return groupCartLines(parent), cartFuzzyMatch, nil
		},
		line: func(context.Context, string) (cartProductLine, bool) { return cartProductLine{}, false },
		attributes: func(_ context.Context, color, size string, colors, sizes []string) (string, string) {
			attrCalls++
			if orderactions.Normalize(color) != "do" {
				return "", ""
			}
			for _, c := range colors {
				if strings.HasSuffix(c, "Red") {
					return c, ""
				}
			}
			return "", ""
		},
	}
	r := &cartResolver{catalog: catalog, allowed: func(models.CachedProduct) bool { return true }}
	ctx := context.Background()

	var state orderactions.CartState
	got := r.apply(ctx, &state, cartItemArgs{Product: "kính FF901", Color: "đỏ", Quantity: qty(1)})
	if got.pending != "" || got.problem != "" || len(state.Lines) != 1 || state.Lines[0].SKU != "SP460288" {
		t.Fatalf("kính đỏ FF901 must add the red FF901 visor: %+v lines=%+v pending=%+v", got, state.Lines, state.Pending)
	}

	// The staff member's full name with a typo ("Spay"): the fuzzy line is
	// narrowed to the FF901 visors, then to the only one named "Red".
	state = orderactions.CartState{}
	got = r.apply(ctx, &state, cartItemArgs{Product: "Kính Chắn Gió Mũ LS2 - FF901 - Light-Tinted Electric Spay Red", Quantity: qty(2)})
	if got.pending != "" || len(state.Lines) != 1 || state.Lines[0].SKU != "SP460288" || state.Lines[0].Quantity != 2 {
		t.Fatalf("full visor name must add SP460288 x2: %+v lines=%+v pending=%+v", got, state.Lines, state.Pending)
	}

	// No colour: the FF901 visors are asked about, the repair parts and other
	// helmets' visors are not offered.
	state = orderactions.CartState{}
	got = r.apply(ctx, &state, cartItemArgs{Product: "kính FF901", Quantity: qty(1)})
	if got.pending == "" || len(state.Pending) != 1 || len(state.Pending[0].Options) != 4 {
		t.Fatalf("kính FF901 without colour must ask among the 4 FF901 visors: %+v %+v", got, state.Pending)
	}
	for _, o := range state.Pending[0].Options {
		if !strings.HasPrefix(o.SKU, "SP458") && !strings.HasPrefix(o.SKU, "SP460") {
			t.Fatalf("unexpected option %+v", o)
		}
	}
}

// fixedStock is a final stock check that answers the same quantities.
func fixedStock(quantities map[string]float64) func(context.Context, []string) (engine.AvailableStock, bool) {
	return func(context.Context, []string) (engine.AvailableStock, bool) {
		return engine.AvailableStock{Quantities: quantities}, true
	}
}
