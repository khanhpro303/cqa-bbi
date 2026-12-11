package handlers

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/workers"
)

func TestMySQLS062CartReplay(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.OrderCart{}, &models.OrderAction{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	const tenant = "s062-replay"
	createFacebookOAuthTenant(t, database, tenant)
	const signingKey = "local-test-0123456789abcdef01234"
	update, _ := findCartTool("order_cart_update")
	visor := cartProductLine{Name: "Kính LS2", Variants: []models.CachedProduct{
		{MA: "SP100001", TEN: "Kính LS2 - FF901 - Tinted", TEN_DONG_BO_WEB: "Kính LS2", THUOC_TINH_1: "FF901", THUOC_TINH_2: "Tinted", DON_GIA_BAN: 450000},
		{MA: "SP100002", TEN: "Kính LS2 - E71 - Đen", TEN_DONG_BO_WEB: "Kính LS2", THUOC_TINH_1: "E71", THUOC_TINH_2: "Đen", DON_GIA_BAN: 350000},
	}}
	deps := cartDeps{catalog: cartCatalog{
		bySKU: func(_ context.Context, sku string) (models.CachedProduct, bool) {
			for _, product := range visor.Variants {
				if product.MA == sku {
					return product, true
				}
			}
			return models.CachedProduct{}, false
		},
		search: func(context.Context, string, string, string) ([]cartProductLine, cartSearchMatch, error) {
			return []cartProductLine{visor}, cartFuzzyMatch, nil
		},
		line: func(context.Context, string) (cartProductLine, bool) { return visor, true },
	}}
	for _, channel := range []struct {
		name, mode string
		personal   bool
	}{
		{"Zalo cá nhân Internbot", "internbot", true},
		{"Zalo cá nhân Chatbot", "chatbot", true},
		{"Zalo OA", "", false},
	} {
		t.Run(channel.name, func(t *testing.T) {
			p := engine.GroupPermissionContext{TenantID: tenant, AgentType: "public",
				ChannelID: channel.name, ZaloGroupID: "S062", ZaloUserID: "222", GroupChat: true,
				PersonalZalo: channel.personal, PersonalZaloOrderScope: channel.mode, Simulate: channel.mode == "internbot",
				Groups: []engine.GroupPermission{{GroupID: "s062-crm",
					Resources: []engine.ResourcePermission{{Resource: resourceOrderCreate, IsEnabled: true, ScopeType: "own", AllBrands: true}}}},
			}
			key := chatOrderWorkKey(&p)
			seed := models.OrderCart{TenantID: tenant, WorkKey: key, ChannelID: p.ChannelID, AgentType: p.AgentType, ZaloUserID: p.ZaloUserID, ZaloGroupID: p.ZaloGroupID}
			_, _, err := orderactions.UpdateCart(ctx, seed, true, func(_ *models.OrderCart, state *orderactions.CartState) (bool, error) {
				state.PutPending(orderactions.CartPending{Request: "kính FF901", Quantity: 1, Op: orderactions.OpAdd, Need: orderactions.NeedLine,
					Options: []orderactions.CartOption{{Option: 1, Line: visor.Name}}})
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			oldCart, oldState, open := orderactions.OpenCart(ctx, tenant, key)
			if !open {
				t.Fatal("seed cart is missing")
			}
			apply := func(model string, items ...cartItemArgs) []string {
				t.Helper()
				p.CartReplyModel = model
				token, err := engine.SignPermissionToken(p, signingKey)
				if err != nil {
					t.Fatal(err)
				}
				verified, err := engine.VerifyPermissionToken(token, signingKey)
				if err != nil {
					t.Fatal(err)
				}
				body, failed := runCartTool(ctx, verified, update, cartArgs{Items: items}, deps)
				if failed {
					t.Fatalf("cart tool failed: %v", body)
				}
				problems, _ := body["problems"].([]string)
				return problems
			}
			// Replay the exact mistaken calls from noon and 13:02, plus
			// attempts to use a direct SKU or shared catalog line.
			for _, wrong := range []cartItemArgs{
				{PendingID: "p1", Option: 1, Quantity: qty(10)},
				{PendingID: "p1", Color: "đen"},
				{PendingID: "p1", Product: "kính E71", Color: "đen"},
				{SKU: visor.Variants[0].MA},
				{Product: "Kính FF901", Line: visor.Name, Color: "đen"},
			} {
				if problems := apply("E71", wrong); len(problems) != 1 || !strings.Contains(problems[0], "E71") {
					t.Fatalf("wrong write %+v lacked an E71 rejection: %v", wrong, problems)
				}
			}
			cart, state, open := orderactions.OpenCart(ctx, tenant, key)
			if !open || !reflect.DeepEqual(oldState, state) || !oldCart.ExpiresAt.Equal(cart.ExpiresAt) {
				t.Fatalf("rejected writes changed state or expiry: %+v, %+v", cart, state)
			}
			p.CartReplyModel = "E71"
			prompt := workers.AppendOrderCartContext(ctx, tenant, key, &p, "System")
			if !strings.Contains(prompt, "câu hỏi khách đang trả lời: E71") || !strings.Contains(prompt, "kính FF901") {
				t.Fatalf("prompt must carry E71 and show the existing cart: %s", prompt)
			}
			if problems := apply("E71", cartItemArgs{Product: "kính E71", Color: "đen", Quantity: qty(10)}); len(problems) != 0 {
				t.Fatal(problems)
			}
			_, state, _ = orderactions.OpenCart(ctx, tenant, key)
			if len(state.Lines) != 1 || state.Lines[0].SKU != visor.Variants[1].MA || state.Lines[0].Quantity != 10 ||
				!reflect.DeepEqual(oldState.Pending, state.Pending) {
				t.Fatalf("expected E71 black x10 beside an unchanged FF901 pending: %+v", state)
			}
			// Later the customer can still answer the genuine FF901 question.
			if problems := apply("FF901", cartItemArgs{PendingID: "p1", Option: 1, Color: "Tinted"}); len(problems) != 0 {
				t.Fatal(problems)
			}
			_, state, _ = orderactions.OpenCart(ctx, tenant, key)
			if len(state.Pending) != 0 || len(state.Lines) != 2 || state.Lines[1].SKU != visor.Variants[0].MA || state.Lines[1].Quantity != 1 {
				t.Fatalf("genuine FF901 continuation was broken: %+v", state)
			}
			if problems := apply("E71", cartItemArgs{SKU: visor.Variants[0].MA, Op: orderactions.OpSet, Quantity: qty(10)}); len(problems) != 1 {
				t.Fatalf("finished FF901 row could be changed by an E71 reply: %v", problems)
			}
		})
	}
}
