package handlers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// The simulated model decides the intent from natural customer messages. The
// cart, actions, concurrency and preview/receipt storage use real MySQL/Redis.
func TestMySQLCartCheckoutGatheringS062(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	address := os.Getenv("TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("checkout replay requires TEST_REDIS_ADDR")
	}
	client := redis.NewClient(&redis.Options{Addr: address})
	ctx := t.Context()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = client.Close()
	})
	if err := database.AutoMigrate(&models.OrderCart{}, &models.OrderAction{}, &models.AppSetting{}, &models.CachedProduct{}, &models.CachedCustomer{}, &models.CRMGroupOwner{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "s062-cart-gathering"
	createFacebookOAuthTenant(t, database, tenant)
	visor := models.CachedProduct{ID: uuid.NewString(), TenantID: tenant, MA: "SP206201", TEN: "Kính LS2 FF399 Clear", DON_GIA_BAN: 125000, DVT: "Cái"}
	if err := database.Create(&visor).Error; err != nil {
		t.Fatal(err)
	}
	stock := map[string]float64{visor.MA: 50}
	update, _ := findCartTool("order_cart_update")
	checkout, _ := findCartTool("order_cart_checkout")

	for _, mode := range []string{"oa", "chatbot", "internbot"} {
		t.Run(mode, func(t *testing.T) {
			permissions := engine.GroupPermissionContext{
				TenantID: tenant, AgentType: "public", ChannelID: mode, ZaloGroupID: "S062", ZaloUserID: "222",
				GroupChat: true, CustomerCode: "S062", PersonalZalo: mode != "oa", Simulate: mode == "internbot",
				Groups: []engine.GroupPermission{{GroupID: "s062-crm",
					Resources: []engine.ResourcePermission{{Resource: resourceOrderCreate, IsEnabled: true, ScopeType: "own", AllBrands: true}}}},
			}
			if permissions.PersonalZalo {
				permissions.PersonalZaloOrderScope = mode
			}
			workKey := chatOrderWorkKey(&permissions)
			seed := models.OrderCart{TenantID: tenant, WorkKey: workKey, ChannelID: mode, AgentType: "public", ZaloUserID: "222", ZaloGroupID: "S062"}
			initial, _, err := orderactions.UpdateCart(ctx, seed, true, func(_ *models.OrderCart, state *orderactions.CartState) (bool, error) {
				for _, size := range []string{"L", "XL", "M"} {
					state.PutPending(orderactions.CartPending{Request: "Quần LS2 Router Lady đen", Size: size, Quantity: 5, Need: orderactions.NeedVariant})
				}
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}

			var notifications atomic.Int32
			var classifications atomic.Int32
			deps := cartDeps{
				catalog: cartCatalog{bySKU: func(_ context.Context, sku string) (models.CachedProduct, bool) {
					return visor, sku == visor.MA
				}},
				freshStock: fixedStock(stock),
				notify: func(_ context.Context, _ *engine.GroupPermissionContext, text string) error {
					if !strings.Contains(text, visor.TEN) {
						t.Errorf("summary lacks visor: %s", text)
					}
					notifications.Add(1)
					return nil
				},
			}
			type verdict struct {
				intent        cartCheckoutIntent
				answersChoice bool
			}
			model := map[string]verdict{
				"lấy thêm giúp em 3 cái kính trắng FF399 ạ": {},
				"ok": {},
				"Khoan lên đơn, em đang coi thêm hàng":         {cartIntentDefer, false},
				"Gửi lại em danh sách coi thử nha":             {},
				"Vậy là đủ hàng bên chị rồi, lên giùm chị nha": {cartIntentFinish, false},
				"Thôi bỏ phần quần đó giúp em":                 {cartIntentFinish, true},
				"Đổi thành 2 kính nhé, em còn xem thêm":        {},
				"Em lấy vậy thôi, gửi lại hết để em duyệt ạ":   {cartIntentFinish, false},
			}
			deps.checkoutIntent = func(_ context.Context, text string, answersChoice bool) (cartCheckoutIntent, error) {
				classifications.Add(1)
				v, ok := model[text]
				if !ok || v.answersChoice != answersChoice {
					return "", fmt.Errorf("unexpected AI input %q, answersChoice=%v", text, answersChoice)
				}
				if v.intent == "" {
					return cartIntentWait, nil
				}
				return v.intent, nil
			}

			turn := func(text string) *engine.GroupPermissionContext {
				p := permissions
				p.TurnID = uuid.NewString()
				p.CartTurn = engine.NewCartTurn(ctx, p.TurnID, text)
				return &p
			}
			addText := "lấy thêm giúp em 3 cái kính trắng FF399 ạ"
			add := turn(addText)
			addArgs := cartArgs{Items: []cartItemArgs{{Product: "kính trắng FF399", SKU: visor.MA, Quantity: qty(3)}}}
			result, failed := runCartTool(ctx, add, update, addArgs, deps)
			if failed || result["problems"] != nil {
				t.Fatalf("S062 add failed: %v", result)
			}
			if reply, failed := runCartTool(ctx, add, update, addArgs, deps); failed || reply["message"] != "cart_update_already_applied" {
				t.Fatalf("duplicate addition: %v", reply)
			}
			_, state, _ := orderactions.OpenCart(ctx, tenant, workKey)
			if len(state.Lines) != 1 || state.Lines[0].Quantity != 3 || len(state.Pending) != 3 || state.CheckoutWaiting {
				t.Fatalf("unexpected cart after S062 addition: %+v", state)
			}
			unbound := *add
			unbound.CartTurn = &engine.CartTurn{ID: add.CartTurn.ID, Digest: "not-a-valid-digest"}
			if reply, failed := runCartTool(ctx, &unbound, checkout, cartArgs{}, deps); !failed || classifications.Load() != 0 {
				t.Fatalf("unbound evidence reached the model: %v", reply)
			}
			for _, text := range []string{addText, "ok", "Khoan lên đơn, em đang coi thêm hàng", "Gửi lại em danh sách coi thử nha"} {
				if reply, failed := runCartTool(ctx, turn(text), checkout, cartArgs{}, deps); !failed {
					t.Fatalf("checkout before customer finished %q: %v", text, reply)
				}
			}
			finishText := "Vậy là đủ hàng bên chị rồi, lên giùm chị nha"
			finish := turn(finishText)
			if reply, failed := runCartTool(ctx, finish, checkout, cartArgs{}, deps); !failed || !strings.Contains(fmt.Sprint(reply["message"]), "chờ") {
				t.Fatalf("checkout with unresolved lines: %v", reply)
			}
			if _, pending := pendingDraftForTest(t, ctx, tenant, workKey); pending || notifications.Load() != 0 || personalZaloPreparedOrder(ctx, finish) != "" {
				t.Fatal("there must be no confirmation or preview while questions remain")
			}
			_, state, _ = orderactions.OpenCart(ctx, tenant, workKey)
			if !state.CheckoutWaiting || len(state.Pending) != 3 {
				t.Fatalf("checkout intent or pending lines lost: %+v", state)
			}
			pauseText := "Khoan lên đơn, em đang coi thêm hàng"
			if reply, failed := runCartTool(ctx, turn(pauseText), checkout, cartArgs{}, deps); !failed {
				t.Fatalf("deferral sent a confirmation: %v", reply)
			}
			_, state, _ = orderactions.OpenCart(ctx, tenant, workKey)
			if state.CheckoutWaiting {
				t.Fatal("explicit deferral left old checkout intent armed")
			}
			if reply, failed := runCartTool(ctx, turn(finishText), checkout, cartArgs{}, deps); !failed {
				t.Fatalf("pending items must still be clarified: %v", reply)
			}
			_, state, _ = orderactions.OpenCart(ctx, tenant, workKey)
			answerText := "Thôi bỏ phần quần đó giúp em"
			answer := turn(answerText)
			var items []cartItemArgs
			for _, pending := range state.Pending {
				items = append(items, cartItemArgs{PendingID: pending.ID, Op: orderactions.OpRemove})
			}
			if reply, failed := runCartTool(ctx, answer, update, cartArgs{Items: items}, deps); failed || reply["problems"] != nil {
				t.Fatalf("S062 pending resolution: %v", reply)
			}

			args := cartArgs{}
			var wg sync.WaitGroup
			outcomes := make(chan string, 2)
			for range 2 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					body, failed := runCartTool(ctx, answer, checkout, args, deps)
					if failed {
						t.Errorf("concurrent checkout refused: %v", body)
					}
					outcomes <- fmt.Sprint(body["message"])
				}()
			}
			wg.Wait()
			close(outcomes)
			messages := map[string]int{}
			for message := range outcomes {
				messages[message]++
			}
			expected := map[string]string{"oa": "zalo_rich_message_sent_directly", "chatbot": "personal_zalo_confirmation_ready", "internbot": "personal_zalo_order_preview_ready"}[mode]
			if messages[expected] != 1 || messages["cart_checkout_already_staged"] != 1 {
				t.Fatalf("checkout did not stage exactly once: %v", messages)
			}

			draft, pending := pendingDraftForTest(t, ctx, tenant, workKey)
			if mode == "internbot" {
				var count int64
				if err := database.Model(&models.OrderAction{}).Where("cart_id = ?", initial.ID).Count(&count).Error; err != nil || count != 0 {
					t.Fatalf("Internbot made an order action: count=%d err=%v", count, err)
				}
				summary := personalZaloPreparedOrder(ctx, answer)
				if pending || notifications.Load() != 0 || !strings.Contains(summary, visor.TEN) ||
					!strings.Contains(summary, "Cloudify chưa thay đổi") || orderactions.UsesShortConfirmation(summary) ||
					db.RedisClient.Exists(ctx, personalZaloOrderReceiptKey(answer.TurnID)).Val() != 0 {
					t.Fatalf("Internbot preview escaped simulation: %q", summary)
				}
			} else if !pending || !strings.Contains(draft.Summary, visor.TEN) || strings.Contains(draft.Summary, "Router Lady") {
				t.Fatalf("invalid final draft: %+v", draft)
			}
			if mode == "chatbot" && personalZaloPreparedOrder(ctx, answer) != draft.Summary {
				t.Fatal("Zalo Chatbot did not prepare the current draft for the customer")
			}
			if mode == "oa" && notifications.Load() != 1 {
				t.Fatalf("OA sent %d confirmations", notifications.Load())
			}

			editText := "Đổi thành 2 kính nhé, em còn xem thêm"
			modify := turn(editText)
			if reply, failed := runCartTool(ctx, modify, update, cartArgs{Items: []cartItemArgs{{SKU: visor.MA, Quantity: qty(2), Op: orderactions.OpSet}}}, deps); failed || reply["problems"] != nil {
				t.Fatalf("correction failed: %v", reply)
			}
			if reply, failed := runCartTool(ctx, modify, checkout, cartArgs{}, deps); !failed {
				t.Fatalf("correction alone submitted a new checkout: %v", reply)
			}
			if _, pending := pendingDraftForTest(t, ctx, tenant, workKey); pending {
				t.Fatal("previous version is still pending after a correction")
			}
			if reply, failed := runCartTool(ctx, answer, checkout, cartArgs{}, deps); failed || reply["message"] != "cart_checkout_already_staged" {
				t.Fatalf("replayed checkout touched the corrected cart: %v", reply)
			}
			if draft != nil {
				if _, err := orderactions.Commit(ctx, draft.ID, permissions.ZaloUserID, nil, func(context.Context) (bool, error) { return true, nil }); !errors.Is(err, orderactions.ErrNotClaimable) {
					t.Fatalf("stale draft claim: %v", err)
				}
			}
			reopenText := "Em lấy vậy thôi, gửi lại hết để em duyệt ạ"
			reopen := turn(reopenText)
			unavailableStock := deps
			unavailableStock.freshStock = func(context.Context, []string) (engine.AvailableStock, bool) { return engine.AvailableStock{}, false }
			if reply, failed := runCartTool(ctx, reopen, checkout, cartArgs{}, unavailableStock); !failed || !strings.Contains(fmt.Sprint(reply["message"]), "Chưa kiểm tra được tồn kho") {
				t.Fatalf("checkout proceeded without a stock report: %v", reply)
			}
			if reply, failed := runCartTool(ctx, reopen, checkout, cartArgs{}, deps); failed || reply["message"] != expected {
				t.Fatalf("explicit final checkout of corrected version: %v", reply)
			}
			if mode != "internbot" {
				current, ok := pendingDraftForTest(t, ctx, tenant, workKey)
				if !ok || current.ID == draft.ID || !strings.Contains(current.Summary, "2 cái") {
					t.Fatalf("correction missing from new action: %+v", current)
				}
			}
		})
	}
}

func TestMySQLCartCheckoutRejectsSnapshotChangedDuringStockRead(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.OrderCart{}, &models.OrderAction{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	const tenant = "cart-stock-read-race"
	createFacebookOAuthTenant(t, database, tenant)
	seed := models.OrderCart{TenantID: tenant, WorkKey: "cart-stock-race"}
	cart, _, err := orderactions.UpdateCart(ctx, seed, true, func(_ *models.OrderCart, state *orderactions.CartState) (bool, error) {
		state.Apply(orderactions.CartLine{SKU: "A", Quantity: 1}, orderactions.OpAdd, 1)
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The stored price/stock snapshot was being prepared when the next
	// message changed the cart, so its resulting draft must never be saved.
	if _, _, err := orderactions.UpdateCart(ctx, seed, false, func(cart *models.OrderCart, _ *orderactions.CartState) (bool, error) {
		cart.Note = "Updated delivery address"
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	draft := &models.OrderAction{ID: uuid.NewString(), CartID: cart.ID, TenantID: tenant, WorkKey: seed.WorkKey}
	staged, err := orderactions.StageCartCheckout(ctx, cart, "original-message", draft, nil)
	if staged || !errors.Is(err, orderactions.ErrCartChanged) {
		t.Fatalf("stale snapshot staged=%v err=%v", staged, err)
	}
	if _, pending := pendingDraftForTest(t, ctx, tenant, seed.WorkKey); pending {
		t.Fatal("stale checkout created a confirmable action")
	}
}

// pendingDraftForTest is orderactions.Pending for a test that expects the
// read to work.
func pendingDraftForTest(t *testing.T, ctx context.Context, tenantID, workKey string) (*models.OrderAction, bool) {
	t.Helper()
	draft, ok, err := orderactions.Pending(ctx, tenantID, workKey)
	if err != nil {
		t.Fatalf("read the pending draft: %v", err)
	}
	return draft, ok
}
