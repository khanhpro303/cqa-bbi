package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

func TestPersonalZaloGroupOrderToolsRespectEachERPGrant(t *testing.T) {
	orderCart, _ := findCartTool("order_cart_update")
	orderUpdate, _ := findOrderTool("draft_order_update")
	orderCancel, _ := findOrderTool("draft_order_cancel")
	p := engine.GroupPermissionContext{
		TenantID: "tenant", ChannelID: "channel", ZaloGroupID: "group", ZaloUserID: "sender",
		AgentType: "public", CustomerCode: "S062", PersonalZalo: true, TurnID: "turn",
		PersonalZaloOrderScope: "scope",
		Groups: []engine.GroupPermission{{GroupID: "crm", Resources: []engine.ResourcePermission{
			{Resource: "order_create", ScopeType: "own", IsEnabled: true},
			{Resource: "order_update", ScopeType: "own", IsEnabled: false},
			{Resource: "order_cancel", ScopeType: "own", IsEnabled: true},
		}}},
	}
	turn := mcpTurn{permissions: &p}
	tools := []erpMCPTool{orderCart, orderUpdate, orderCancel}
	if got := turn.filter(tools); len(got) != 1 || got[0].Name != orderCart.Name {
		t.Fatalf("group tools = %v", got)
	}
	if turn.refuse(orderCart.Name) != "" || turn.refuse(orderUpdate.Name) == "" || turn.refuse(orderCancel.Name) == "" {
		t.Fatal("tool calls and availability must enforce write resources independently")
	}
	p.Groups[0].Resources[1].IsEnabled = true
	if turn.refuse(orderUpdate.Name) != "" {
		t.Fatal("a scoped group with update permission must be allowed to draft the update")
	}
	p.AgentKey, p.AgentTools = "sales", []string{orderCart.Name}
	if turn.refuse(orderUpdate.Name) == "" {
		t.Fatal("ERP permissions must not bypass the answering agent's tool permissions")
	}
	p.DryRun = true
	if len(turn.filter(tools)) != 0 {
		t.Fatal("a dry run cannot access group order tools")
	}
	p.DryRun = false
	p.ZaloGroupID = ""
	if turn.refuse(orderCart.Name) != "" {
		t.Fatal("a verified 1:1 customer with create permission must be allowed to draft")
	}
	p.CustomerCode = ""
	if turn.refuse(orderCart.Name) == "" {
		t.Fatal("an unverified 1:1 customer must not be allowed to draft")
	}
	p.AgentType = "private"
	p.Groups[0].GroupID = "private_bot"
	p.Groups[0].Resources[0].ScopeType = "all"
	if turn.refuse(orderCart.Name) != "" {
		t.Fatal("a verified staff chat with explicit private ERP scope must be allowed to draft")
	}
}

func TestPersonalZaloGroupOrderMatchesOnlyDraftOwnerAndSourceGroup(t *testing.T) {
	now := time.Now()
	action := &models.OrderAction{ID: "12345678-abcd-40ef-a123-0123456789ab", TenantID: "tenant", ChannelID: "channel",
		ZaloGroupID: "group", ZaloUserID: "customer", CreatedAt: now}
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", ThreadID: "group", SenderID: "customer",
		ThreadType: personalZaloThreadGroup, SentAt: now.Add(time.Second)}
	for name, mutate := range map[string]func(*personalZaloChatbotRequest){
		"tenant":  func(req *personalZaloChatbotRequest) { req.TenantID = "elsewhere" },
		"channel": func(req *personalZaloChatbotRequest) { req.ChannelID = "elsewhere" },
		"sender":  func(req *personalZaloChatbotRequest) { req.SenderID = "different-customer" },
		"group":   func(req *personalZaloChatbotRequest) { req.ThreadID = "another-group" },
		"past":    func(req *personalZaloChatbotRequest) { req.SentAt = now.Add(-time.Second) },
	} {
		other := req
		mutate(&other)
		if personalZaloOrderMatches(action, other) {
			t.Errorf("allowed a confirmation with mismatched %s", name)
		}
	}
	direct := req
	direct.ThreadType, direct.ThreadID = personalZaloThreadUser, direct.SenderID
	if personalZaloOrderMatches(action, direct) {
		t.Fatal("a private message cannot confirm a draft from a group")
	}
	action.ZaloGroupID = ""
	if !personalZaloOrderMatches(action, direct) || personalZaloOrderMatches(action, req) {
		t.Fatal("a private draft can only be confirmed in the requester's direct chat")
	}
	direct.ThreadID = "different-user"
	if personalZaloOrderMatches(action, direct) {
		t.Fatal("a private message from a different thread cannot confirm the draft")
	}
}

func TestPersonalZaloOrderAcknowledgementOpensOnlyItsDraft(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "fixture"})
	cache := &catalogReplayRedis{values: make(map[string]string)}
	client.AddHook(cache)
	before := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = before; _ = client.Close() })

	now := time.Now()
	const id = "newest-draft"
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "bot",
		ThreadID: "chat", SenderID: "customer", MessageID: "message", DeliveryReceipt: "receipt",
		SentAt: now.Add(-time.Minute), DeliverySentAt: now}
	cache.values[personalZaloOrderSendKey(req.DeliveryReceipt)] = id + "\x00" + personalZaloDeliveryBinding(req)

	different := req
	different.ThreadID = "another-chat"
	if _, err := acknowledgePersonalZaloOrder(t.Context(), different, now); err != nil {
		t.Fatal(err)
	}
	if deliveredBeforeForTest(t, id, now) {
		t.Fatal("receipt from another chat opened the draft")
	}
	if handled, err := acknowledgePersonalZaloOrder(t.Context(), req, now); !handled || err != nil {
		t.Fatalf("valid receipt not handled: %t, %v", handled, err)
	}
	if deliveredBeforeForTest(t, id, now.Add(-time.Second)) ||
		!deliveredBeforeForTest(t, id, now.Add(time.Second)) ||
		deliveredBeforeForTest(t, "older-draft", now.Add(time.Second)) {
		t.Fatal("confirmation must follow the actual delivery of this draft")
	}
	req.DeliverySentAt = now.Add(time.Second)
	if _, err := acknowledgePersonalZaloOrder(t.Context(), req, now); err != nil ||
		!deliveredBeforeForTest(t, id, now) {
		t.Fatalf("a repeated receipt changed the original send time: %v", err)
	}
}

func TestPersonalZaloGroupOrderConfirmationSummaryAndStockDelta(t *testing.T) {
	action := &models.OrderAction{ID: "12345678-abcd-40ef-a123-0123456789ab", CartID: "cart",
		Summary: "Giỏ hàng\n1. FF805\n2. OF626" + orderactions.ConfirmationFooter(orderactions.CartDraftTTL)}
	summary := personalZaloOrderSummary(action, false)
	for _, want := range []string{"FF805", "OF626", orderactions.ConfirmationInstruction, "10 phút"} {
		if !strings.Contains(summary, want) {
			t.Errorf("confirmation is missing %q: %q", want, summary)
		}
	}
	if !strings.HasSuffix(summary, orderactions.ConfirmationFooter(orderactions.DraftTTL)) || strings.Count(summary, orderactions.ConfirmationInstruction) != 1 {
		t.Fatal("the same confirmation instruction must appear exactly once")
	}
	payload := "{\"DON_DAT_HANG_CHI_TIET\":[{\"MA_HANG\":\"sku1\",\"SO_LUONG\":4},{\"MA_HANG\":\"SKU2\",\"SO_LUONG\":1}]}"
	needed, err := personalZaloOrderStockNeeded(payload, []orderLine{{SKU: "SKU1", Quantity: 2}, {SKU: "SKU3", Quantity: 3}})
	if err != nil || len(needed) != 2 || needed["SKU1"] != 2 || needed["SKU2"] != 1 {
		t.Fatalf("stock delta = %v, %v", needed, err)
	}
	if got := personalZaloOrderShortSKU(needed, map[string]float64{"sku1": 2, "sku2": 0}); got != "SKU2" {
		t.Fatalf("stock shortage = %q", got)
	}
}

func TestPersonalZaloOrderInternbotPreviewStoresOnlySupervisorText(t *testing.T) {
	previousDB, previousRedis := db.DB, db.RedisClient
	cache := &catalogReplayRedis{values: make(map[string]string)}
	client := redis.NewClient(&redis.Options{Addr: "fixture"})
	client.AddHook(cache)
	// A simulation must be able to stage its summary without a database
	// connection. Any attempt to save a real action fails this test.
	db.DB, db.RedisClient = nil, client
	t.Cleanup(func() { db.DB, db.RedisClient = previousDB, previousRedis; _ = client.Close() })
	for _, tc := range []struct {
		group, kind string
	}{
		{"", orderactions.KindCreate},
		{"303", orderactions.KindUpdate},
	} {
		p := &engine.GroupPermissionContext{PersonalZalo: true, TenantID: "tenant", ChannelID: "channel",
			ZaloUserID: "202", ZaloGroupID: tc.group, PersonalZaloOrderScope: "scope", TurnID: internbotERPReadPrefix + tc.kind}
		action := &models.OrderAction{ID: "12345678-abcd-40ef-a123-0123456789ab", Kind: tc.kind,
			Summary: "📝 Xác nhận SỬA ĐƠN ĐH0123\n1. OF626" + orderactions.ConfirmationFooter(orderactions.DraftTTL)}
		if err := stagePersonalZaloOrder(t.Context(), p, action, ""); err != nil {
			t.Fatal(err)
		}
		text := preparedOrderForTest(t, p)
		if !strings.Contains(text, "OF626") || !strings.Contains(text, "giả lập") ||
			strings.Contains(text, "CQA-") || strings.Contains(text, orderactions.ConfirmationInstruction) || !action.ExpiresAt.IsZero() {
			t.Fatalf("unexpected simulated order: %+v, summary %q", action, text)
		}
		if _, exists := cache.values[personalZaloOrderReceiptKey(p.TurnID)]; exists {
			t.Fatal("simulation must not stage a real confirmation receipt")
		}
		if _, exists := cache.values[personalZaloOrderSourceKey(action.ID)]; exists {
			t.Fatal("simulation must not stage proof for a real write")
		}
	}
	if len(cache.values) != 2 {
		t.Fatalf("expected only the two preview texts, got %v", cache.values)
	}
}

func TestPersonalZaloOrderInternbotPreviewGoesToSupervisor(t *testing.T) {
	base := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", SenderID: "202", ThreadID: "303",
		ThreadType: personalZaloThreadGroup, MessageID: "message", AccountExternalID: "101",
		SourceName: "Nhóm khách S062", SenderName: "Người yêu cầu"}
	mode := personalZaloInternbotConfig{SupervisorGroupID: "404", Version: "version"}
	identity := personalZaloERPIdentity{ID: "identity", OrderScope: "scope"}
	cfg := &config.Config{EncryptionKey: "key"}
	grant := personalZaloDirectGrant{grantHash: "erp-grant", agentToken: "erp-token", turnID: "turn"}
	text := strings.Repeat("x", personalZaloOrderReplyLimit-34) + "\nCloudify chưa thay đổi."
	for _, threadType := range []string{personalZaloThreadUser, personalZaloThreadGroup} {
		req := base
		req.ThreadType = threadType
		source := req.SourceName
		if threadType == personalZaloThreadUser {
			req.ThreadID = req.SenderID
			source = "Chat riêng"
		} else {
			// The access the group turn arrived with, as the handler binds it.
			req.groupAccess = &engine.ZaloGroupAccess{Allowed: true, CRMGroupID: "crm", CustomerCodes: []string{"S062"}}
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		if got := replyPersonalZaloInternbotOrder(c, cfg, req, mode, identity, grant, text); got != http.StatusOK {
			t.Fatalf("status = %d, want 200", got)
		}
		var body struct {
			Delivery personalZaloInternbotDelivery `json:"internbot_delivery"`
			Reply    string                        `json:"reply"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Reply != "" {
			t.Fatalf("expected only a supervisor delivery: %s, %v", rec.Body, err)
		}
		delivery := body.Delivery
		if delivery.GroupID != mode.SupervisorGroupID || !strings.Contains(delivery.Text, "Giả lập đơn") ||
			!strings.Contains(delivery.Text, source) || !strings.Contains(delivery.Text, req.SenderName) ||
			!strings.HasSuffix(delivery.Text, text) || personalZaloUTF16Len(delivery.Text) > personalZaloTextLimit {
			t.Fatalf("unexpected supervisor draft: %+v", delivery)
		}
		var claims personalZaloInternbotClaims
		_, err := jwt.ParseWithClaims(delivery.Token, &claims, func(*jwt.Token) (any, error) {
			return personalZaloInternbotSigningKey(cfg.EncryptionKey), nil
		}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithSubject(personalZaloInternbotBinding(req)))
		if err != nil || claims.GroupID != mode.SupervisorGroupID || claims.GroupID == req.ThreadID ||
			claims.Digest != personalZaloIdentityDigest(delivery.Text) || claims.Permissions != grant.grantHash {
			t.Fatalf("unexpected delivery authorization: %+v, %v", claims, err)
		}
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	mode.SupervisorGroupID = base.ThreadID
	if got := replyPersonalZaloInternbotOrder(c, cfg, base, mode, identity, grant, "Bản giả lập"); got != http.StatusNoContent ||
		rec.Body.Len() > 0 {
		t.Fatal("an order preview must not be addressed to its source even if incorrectly configured as supervisor")
	}
}

func TestPersonalZaloGroupOrderWorkKeysIsolateSendersAndModes(t *testing.T) {
	p := engine.GroupPermissionContext{ChannelID: "channel", ZaloGroupID: "group", ZaloUserID: "first",
		PersonalZalo: true, PersonalZaloOrderScope: "chatbot"}
	seen := []string{chatOrderWorkKey(&p)}
	p.ZaloUserID = "second"
	seen = append(seen, chatOrderWorkKey(&p))
	p.ZaloUserID, p.PersonalZaloOrderScope = "first", "internbot"
	if slices.Contains(seen, chatOrderWorkKey(&p)) || seen[0] == seen[1] {
		t.Fatal("different personal Zalo users or modes share cart or draft state")
	}
}

// An Internbot preview runs the order tool but writes nothing to Cloudify:
// its ERP audit row says so, and a Chatbot draft's row does not.
func TestOrderAuditScopeMarksInternbotPreview(t *testing.T) {
	for _, tc := range []struct {
		p    *engine.GroupPermissionContext
		want string
	}{
		{&engine.GroupPermissionContext{PersonalZalo: true, TurnID: internbotERPReadPrefix + "turn"}, orderAuditScopeSimulated},
		{&engine.GroupPermissionContext{PersonalZalo: true, Simulate: true}, orderAuditScopeSimulated},
		{&engine.GroupPermissionContext{PersonalZalo: true, TurnID: "personal-zalo-erp:turn"}, ""},
		{&engine.GroupPermissionContext{TurnID: internbotERPReadPrefix + "turn"}, ""},
		{nil, ""},
	} {
		if got := orderAuditScope(tc.p); got != tc.want {
			t.Errorf("orderAuditScope(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestPersonalZaloGroupChatResource(t *testing.T) {
	for resource, want := range map[string]bool{
		"products": true, "product_variants": true, "inventory": true, "orders": true,
		resourceOrderCreate: true, resourceOrderUpdate: true,
		resourceOrderCancel: false, "customers": false, "debt": false,
	} {
		if got := personalZaloGroupChatResource(resource); got != want {
			t.Errorf("%s = %t, want %t", resource, got, want)
		}
	}
}

// deliveredBeforeForTest is orderactions.ConfirmationDeliveredBefore for a
// test whose Redis works.
func deliveredBeforeForTest(t *testing.T, id string, replyAt time.Time) bool {
	t.Helper()
	delivered, err := orderactions.ConfirmationDeliveredBefore(t.Context(), id, replyAt)
	if err != nil {
		t.Fatalf("read the delivery receipt: %v", err)
	}
	return delivered
}

func preparedOrderForTest(t *testing.T, p *engine.GroupPermissionContext) string {
	t.Helper()
	summary, err := personalZaloPreparedOrder(t.Context(), p)
	if err != nil {
		t.Fatalf("read the prepared order: %v", err)
	}
	return summary
}

// A turn whose draft cannot be read must not let the model's own text stand
// in for the confirmation: the customer is asked to try again.
func TestPersonalZaloPreparedOrderUnreadableDraftAsksToRetry(t *testing.T) {
	previousDB, previousRedis := db.DB, db.RedisClient
	cache := &catalogReplayRedis{values: make(map[string]string)}
	client := redis.NewClient(&redis.Options{Addr: "fixture"})
	client.AddHook(cache)
	db.DB, db.RedisClient = nil, client
	t.Cleanup(func() { db.DB, db.RedisClient = previousDB, previousRedis; _ = client.Close() })
	p := &engine.GroupPermissionContext{PersonalZalo: true, TenantID: "tenant", ChannelID: "channel",
		ZaloUserID: "202", PersonalZaloOrderScope: "scope", TurnID: "turn-unreadable"}
	if summary, err := personalZaloPreparedOrder(t.Context(), p); err != nil || summary != "" {
		t.Fatalf("a turn without a receipt prepared no order: %q, %v", summary, err)
	}
	cache.values[personalZaloOrderReceiptKey(p.TurnID)] = "12345678-abcd-40ef-a123-0123456789ab"
	if _, err := personalZaloPreparedOrder(t.Context(), p); err == nil {
		t.Fatal("an unreadable draft must be an error, not \"no order\"")
	}
	if got := personalZaloPreparedOrderReply(t.Context(), p); got != personalZaloOrderDeliveryUnavailable {
		t.Fatalf("reply = %q", got)
	}
}
