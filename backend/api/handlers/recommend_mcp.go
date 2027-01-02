package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/recommend"
)

// The recommender's MCP tools: recommend_products (combined top list,
// repurchase reminders, bought together, upsell, expand range, similar
// lines) and customer_purchase_history. Both read the customer's
// sales history, so the customer follows the same scope rules as
// lookup_order; candidate products follow the caller's product scope.

const (
	recommendMaxProducts  = 10
	historyDefaultMonths  = 12
	historyTopN           = 10
	historyRecentOrders   = 5
	recommendStockTimeout = 20 * time.Second
	// recommendStockMaxAge: the oldest stock report a suggestion may use
	// when Cloudify is slow (it is marked in stock_note).
	recommendStockMaxAge = 30 * time.Minute
)

func recommendMCPTool(tenantID string) erpMCPTool {
	return erpMCPTool{
		Name:        agents.ToolRecommendProducts,
		Description: engine.TaskPromptInstructions(tenantID, engine.PromptRecommendTool),
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"products": map[string]any{
					"type": "array", "maxItems": recommendMaxProducts,
					"items":       map[string]any{"type": "string"},
					"description": "Tên dòng, mã cha hoặc SKU của các sản phẩm đang bàn (ngoài giỏ hàng đang lên, giỏ được tự tính). Bỏ trống để gợi ý theo lịch sử nhập của khách.",
				},
				"goal":          map[string]any{"type": "string", "enum": recommend.Goals, "description": "all (mặc định: mọi nhóm), top (chỉ danh sách tổng hợp), reminder, cobuy, upsell, expand hoặc similar."},
				"customer_code": map[string]any{"type": "string", "description": "Mã khách hàng khi nhân viên tra hộ, hoặc khi khách có nhiều mã muốn chọn một. Khách tự hỏi thì bỏ trống."},
				"limit":         map[string]any{"type": "integer", "description": "Số dòng tối đa mỗi nhóm (1-10)."},
			},
			"additionalProperties": false,
		},
	}
}

func purchaseHistoryMCPTool(tenantID string) erpMCPTool {
	return erpMCPTool{
		Name:        agents.ToolPurchaseHistory,
		Description: engine.TaskPromptInstructions(tenantID, engine.PromptPurchaseHistoryTool),
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"customer_code": map[string]any{"type": "string", "description": "Mã khách hàng khi nhân viên tra hộ, hoặc khi khách có nhiều mã muốn chọn một. Khách tự hỏi thì bỏ trống."},
				"months":        map[string]any{"type": "integer", "description": "Số tháng gần nhất cần xem (1-24, mặc định 12)."},
			},
			"additionalProperties": false,
		},
	}
}

func recommendTools(tenantID string) []erpMCPTool {
	return []erpMCPTool{recommendMCPTool(tenantID), purchaseHistoryMCPTool(tenantID)}
}

func isRecommendTool(name string) bool {
	return name == agents.ToolRecommendProducts || name == agents.ToolPurchaseHistory
}

type recommendArgs struct {
	Products     []string `json:"products"`
	Goal         string   `json:"goal"`
	CustomerCode string   `json:"customer_code"`
	Limit        int      `json:"limit"`
	Months       int      `json:"months"`
}

// handleRecommendTool verifies the turn's token and runs one recommender
// tool.
func handleRecommendTool(ctx context.Context, tenantID, agentType, permissionToken, name string, rawArgs map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if permissionToken == "" {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	cfg, err := config.Load()
	if err != nil {
		return result(gin.H{"error": "unavailable"}, true)
	}
	permissions, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || permissions.TenantID != tenantID || permissions.AgentType != agentType {
		return result(gin.H{"error": "forbidden_token", "message": "Token phân quyền không hợp lệ hoặc đã hết hạn."}, true)
	}
	if !isERPActive(tenantID, agentType) {
		return result(gin.H{"error": "erp_inactive", "message": "Tích hợp ERP đang tắt."}, true)
	}
	var args recommendArgs
	if data, err := json.Marshal(rawArgs); err != nil || json.Unmarshal(data, &args) != nil {
		return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
	}
	codes, err := recommendCustomerCodes(permissions, args.CustomerCode, name == agents.ToolPurchaseHistory)
	if err != nil {
		writeAuditLog(tenantID, permissions, name, "", nil, args.CustomerCode, 403, 0, "")
		return result(gin.H{"status": "error", "message": err.Error()}, true)
	}
	if name == agents.ToolRecommendProducts {
		if allowed, _, _ := permissions.IsResourceAllowed("products"); !allowed {
			return result(gin.H{"status": "error", "message": "Tài khoản này không được tra cứu sản phẩm qua chatbot."}, true)
		}
	}
	// The fuzzy product match may call a model: log its cost to this chat.
	ctx = engine.WithAIUsageScope(ctx, erpUsageScope(permissions))
	inventoryAllowed, _, inventoryGroups := permissions.IsResourceAllowed("inventory")
	var stockVisible func(recommend.Variant) bool
	if inventoryBrands, allInventoryBrands := permissions.ResolveBrandFilter("inventory"); inventoryAllowed && (len(inventoryGroups) > 0 || !allInventoryBrands) {
		stockVisible = func(v recommend.Variant) bool {
			return engine.WarehouseProductAllowed(v.Groups, v.Brand, inventoryGroups, inventoryBrands, allInventoryBrands)
		}
	}
	var body gin.H
	if name == agents.ToolPurchaseHistory {
		allowed := recommendAllowed(permissions)
		body, err = runPurchaseHistory(ctx, tenantID, codes, args.Months, agentType == "private", allowed)
		// The AI summary covers every product: only a chat that may read
		// every product gets it.
		if err == nil && allowed == nil {
			addCustomerSummaries(ctx, tenantID, codes, body)
		}
	} else {
		ordersAllowed, _, _ := permissions.IsResourceAllowed("orders")
		in := recommendInput{
			TenantID: tenantID, Codes: codes, Products: args.Products, Goal: args.Goal, Limit: args.Limit,
			UseSalesStats: ordersAllowed,
			CartSKUs:      openCartSKUs(ctx, permissions), Allowed: recommendAllowed(permissions), Stock: liveStock(tenantID, cfg),
			ShowStock: !hideStockQuantity(permissions) && inventoryAllowed, HideStock: !inventoryAllowed, StockVisible: stockVisible,
		}
		body, err = runRecommendation(ctx, in)
	}
	if err != nil {
		writeAuditLog(tenantID, permissions, name, "", nil, strings.Join(codes, ","), 400, 0, "")
		return result(gin.H{"status": "error", "message": err.Error()}, true)
	}
	writeAuditLog(tenantID, permissions, name, "", nil, strings.Join(codes, ","), 200, 1, "")
	return result(body, false)
}

// recommendCustomerCodes returns whose history the turn may read. Both tiers
// need the "orders" resource. A customer reads their own codes (one of them
// when they name it); staff name a customer within their order scope, or
// read none (products only). required: the tool is useless without a
// customer (purchase history), so a missing orders permission is an error
// even when no code was named.
func recommendCustomerCodes(permissions *engine.GroupPermissionContext, requested string, required bool) ([]string, error) {
	requested = leadingCustomerCode(strings.TrimSpace(requested))
	allowed, scope, _ := permissions.IsResourceAllowed("orders")
	if !allowed {
		if requested != "" || required {
			return nil, errors.New("Tài khoản này không được xem lịch sử mua hàng của khách.")
		}
		return nil, nil
	}
	own := ownCustomerCodesLeading(permissions, permissions.TenantID)
	if permissions.AgentType != "private" {
		if requested == "" {
			return own, nil
		}
		if !codesContain(own, requested) {
			return nil, errors.New("Mã khách hàng này không thuộc tài khoản đang chat.")
		}
		return []string{requested}, nil
	}
	if requested == "" {
		return nil, nil
	}
	var allowedCodes []string
	if scope == "assigned" {
		var groupIDs []string
		for _, g := range permissions.Groups {
			groupIDs = append(groupIDs, g.GroupID)
		}
		allowedCodes, _ = resolveGroupCustomerCodes(permissions.TenantID, groupIDs)
	}
	if !isOrderAuthorized(requested, scope, own, allowedCodes) {
		return nil, errors.New("Bạn không có quyền xem lịch sử mua hàng của khách hàng này.")
	}
	return []string{requested}, nil
}

// recommendAllowed is the caller's product scope as a variant filter; nil
// when the products resource is not narrowed (full catalog).
func recommendAllowed(permissions *engine.GroupPermissionContext) func(recommend.Variant) bool {
	if _, _, _, filtered := productScope(permissions); !filtered {
		return nil
	}
	allowed := cartProductAllowed(permissions)
	return func(v recommend.Variant) bool {
		return allowed(models.CachedProduct{MA: v.SKU, MA_CHA: v.Parent, LIST_TEN_NHOM_VTHH: v.Groups, NHAN_HIEU_NAME: v.Brand})
	}
}

// openCartSKUs are the SKUs of the chat's open cart: the order being built.
func openCartSKUs(ctx context.Context, permissions *engine.GroupPermissionContext) []string {
	if permissions.ChannelID == "" || permissions.ZaloUserID == "" {
		return nil
	}
	workKey := engine.BuildSessionKey(permissions.ChannelID, permissions.ZaloUserID, permissions.ZaloGroupID)
	_, state, ok := orderactions.OpenCart(ctx, permissions.TenantID, workKey)
	if !ok {
		return nil
	}
	skus := make([]string, 0, len(state.Lines))
	for _, l := range state.Lines {
		skus = append(skus, l.SKU)
	}
	return skus
}

// liveStock reads main-warehouse stock through the cart's short cache; nil
// when Cloudify is not reachable. A suggestion may use a report up to
// recommendStockMaxAge old when a fresh one is not ready within the wait
// (recommendStockTimeout, or shorter for a pre-load, see withStockWait); it
// returns when the report was read.
func liveStock(tenantID string, cfg *config.Config) func(ctx context.Context) (map[string]float64, time.Time) {
	return func(ctx context.Context) (map[string]float64, time.Time) {
		client := cloudifyStockClient(tenantID, cfg)
		if client == nil {
			return nil, time.Time{}
		}
		wait := recommendStockTimeout
		if w, ok := ctx.Value(stockWaitKey{}).(time.Duration); ok && w > 0 && w < wait {
			wait = w
		}
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		totals, at, ok := cartStock.getRecent(ctx, tenantID, client, recommendStockMaxAge)
		if !ok {
			return nil, time.Time{}
		}
		return totals, at
	}
}

// cloudifyStockClient is the tenant's Cloudify client for stock reads, nil
// when it is not configured.
func cloudifyStockClient(tenantID string, cfg *config.Config) *pkg.CloudifyClient {
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil || erpURL == "" || erpLogin == "" || erpPassword == "" {
		return nil
	}
	return &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}
}

// stockWaitKey carries how long a stock read may hold the caller (the
// sales pre-load waits only a few seconds; the read goes on and fills the
// cache for the next call).
type stockWaitKey struct{}

func withStockWait(ctx context.Context, wait time.Duration) context.Context {
	return context.WithValue(ctx, stockWaitKey{}, wait)
}

type recommendInput struct {
	TenantID  string
	Codes     []string
	Products  []string
	CartSKUs  []string
	Goal      string
	Limit     int
	Allowed   func(recommend.Variant) bool
	Stock     func(ctx context.Context) (map[string]float64, time.Time)
	ShowStock bool
	// UseSalesStats allows tenant purchase aggregates for this caller.
	UseSalesStats bool
	// HideStock skips inventory lookup and stock-based filtering.
	HideStock bool
	// StockVisible limits stock flags to variants in the caller's
	// inventory scope (nil = all).
	StockVisible func(recommend.Variant) bool
	// Debug keeps scores and drop counts (the page's test console).
	Debug bool
}

func runRecommendation(ctx context.Context, in recommendInput) (gin.H, error) {
	s := recommend.LoadSettings(in.TenantID)
	if in.Limit > 0 {
		s.MaxPerStream = min(in.Limit, 10)
		s.TopN = min(in.Limit, 10)
	}
	goal := strings.ToLower(strings.TrimSpace(in.Goal))
	if goal != "" && !slices.Contains(recommend.Goals, goal) {
		return nil, errors.New("goal phải là một trong: " + strings.Join(recommend.Goals, ", ") + ".")
	}
	if len(in.Products) > recommendMaxProducts {
		in.Products = in.Products[:recommendMaxProducts]
	}
	catalog, err := recommend.LoadCatalog(ctx, in.TenantID, s.ExcludedGroups)
	if err != nil {
		return nil, errors.New("Chưa thể đọc danh mục sản phẩm. Vui lòng thử lại sau.")
	}
	var basket, unresolved []string
	seen := map[string]bool{}
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			basket = append(basket, k)
		}
	}
	// Products outside the caller's scope resolve like unknown ones.
	for _, sku := range in.CartSKUs {
		add(catalog.LineOfSKUFor(sku, in.Allowed))
	}
	for _, text := range in.Products {
		k := catalog.ResolveFor(text, in.Allowed)
		if k == "" {
			if _, maCha, _ := resolveMaChaFuzzy(ctx, in.TenantID, text, engine.ExcludeDKCopies); maCha != "" {
				k = catalog.ResolveFor(engine.RealParentOf(maCha), in.Allowed)
			}
		}
		if k == "" {
			unresolved = append(unresolved, text)
			continue
		}
		add(k)
	}
	profiles, purchases, historyRunID, err := recommend.LoadCustomerData(ctx, db.DB, in.TenantID, in.Codes)
	if err != nil {
		return nil, errors.New("Chưa thể đọc lịch sử mua hàng. Vui lòng thử lại sau.")
	}
	var stock map[string]float64
	var stockAt time.Time
	if !in.HideStock && in.Stock != nil {
		stock, stockAt = in.Stock(ctx)
	}
	var assoc *recommend.Assoc
	if in.UseSalesStats {
		assoc, err = recommend.LoadAssoc(ctx, db.DB, in.TenantID)
		if err != nil {
			// Bought-together rules are optional.
			log.Printf("[recommend] load co-occurrence tenant=%s: %v", in.TenantID, err)
		}
		// A refresh or source change during the request may have published
		// new rules. Use only the rules from the customer's snapshot.
		if assoc != nil && len(in.Codes) > 0 && assoc.RunID != historyRunID {
			assoc = nil
		}
	}
	if catalog.VectorLines() == 0 && len(purchases) == 0 && (assoc == nil || len(assoc.Pairs) == 0 || len(basket) == 0) {
		return nil, errors.New("Gợi ý sản phẩm chưa sẵn sàng: cần làm mới dữ liệu gợi ý sản phẩm.")
	}
	req := recommend.Request{
		Catalog: catalog, Settings: s, Purchases: purchases, Basket: basket, Assoc: assoc,
		Stock: stock, Allowed: in.Allowed, StockVisible: in.StockVisible, Goal: goal, Now: time.Now(),
	}
	if p := recommend.MergeProfiles(profiles, catalog.Dims); p != nil {
		req.Profile = p
	}
	res, err := recommend.Recommend(req)
	if errors.Is(err, recommend.ErrNoSignal) {
		msg := "Chưa có lịch sử nhập hàng của khách và chưa xác định được sản phẩm đang bàn. Hãy hỏi khách đang quan tâm mẫu nào rồi gọi lại với products."
		if len(purchases) > 0 {
			msg = "Khách có lịch sử nhập hàng nhưng các dòng đã nhập không còn trong danh mục gợi ý, và chưa xác định được sản phẩm đang bàn. Hãy hỏi khách đang quan tâm mẫu nào rồi gọi lại với products."
		}
		body := gin.H{"status": "no_signal", "message": msg}
		if len(unresolved) > 0 {
			body["unresolved_products"] = unresolved
		}
		return body, nil
	}
	if err != nil {
		log.Printf("[recommend] tenant %s: %v", in.TenantID, err)
		return nil, errors.New("Chưa thể gợi ý sản phẩm lúc này. Vui lòng thử lại sau.")
	}
	for _, list := range [][]recommend.Item{res.Top, res.Reminder, res.Cobuy, res.Upsell, res.Expand, res.Similar} {
		for i := range list {
			if !in.ShowStock || in.HideStock {
				list[i].Stock = nil
			}
			if in.HideStock {
				list[i].InStock = nil
			}
			if !in.Debug {
				// The weights behind the order are for the settings page.
				list[i].ScoreParts = nil
			}
		}
	}
	body := gin.H{
		"status":      "success",
		"top":         res.Top,
		"reminder":    res.Reminder,
		"cobuy":       res.Cobuy,
		"upsell":      res.Upsell,
		"expand":      res.Expand,
		"similar":     res.Similar,
		"based_on":    res.Query,
		"has_history": res.HasHistory,
	}
	if len(res.InFocus) > 0 {
		body["products_in_focus"] = res.InFocus
	}
	if len(unresolved) > 0 {
		body["unresolved_products"] = unresolved
	}
	if !res.StockChecked && !in.HideStock {
		body["stock_note"] = "Chưa kiểm tra được tồn kho lúc này: xác nhận còn hàng trước khi chốt."
	} else if res.StockChecked && !stockAt.IsZero() && time.Since(stockAt) > cartStockTTL {
		body["stock_note"] = "Tồn kho đọc lúc " + stockAt.In(pkg.VNLocation).Format("15:04") + " (chưa đọc lại được): xác nhận còn hàng trước khi chốt."
	}
	if in.Debug {
		dbg := gin.H{"anchors": res.Anchors, "cobuy_anchors": res.CobuyAnchors, "cycles": res.Cycles, "top_groups": res.TopGroups, "candidates": res.Candidates,
			"dropped": res.Dropped, "stock_checked": res.StockChecked, "customer_codes": in.Codes, "weights": s.Weights, "cobuy_loaded": assoc != nil}
		if req.Profile != nil && req.Profile.RFM != "" {
			dbg["rfm"] = gin.H{"score": req.Profile.RFM, "segment": req.Profile.RFMSegment, "recency_days": req.Profile.RecencyDays, "frequency": req.Profile.Frequency, "monetary": req.Profile.Monetary}
		}
		body["debug"] = dbg
	}
	return body, nil
}

// allowed is the caller's product scope (nil = all): purchases of products
// outside it, or no longer in the catalog to check, are left out.
func runPurchaseHistory(ctx context.Context, tenantID string, codes []string, months int, withAmounts bool, allowed func(recommend.Variant) bool) (gin.H, error) {
	if len(codes) == 0 {
		return gin.H{"status": "no_customer", "message": "Chưa xác định được khách hàng. Nhân viên cần truyền customer_code; khách cần xác thực tài khoản có mã khách hàng."}, nil
	}
	if months <= 0 {
		months = historyDefaultMonths
	}
	months = min(months, 24)
	s := recommend.LoadSettings(tenantID)
	catalog, err := recommend.LoadCatalog(ctx, tenantID, s.ExcludedGroups)
	if err != nil {
		return nil, errors.New("Chưa thể đọc danh mục sản phẩm. Vui lòng thử lại sau.")
	}
	profiles, purchases, _, err := recommend.LoadCustomerData(ctx, db.DB, tenantID, codes)
	if err != nil {
		return nil, errors.New("Chưa thể đọc lịch sử mua hàng. Vui lòng thử lại sau.")
	}
	now := time.Now()
	cutoff := now.AddDate(0, -months, 0)
	sum := recommend.Summarize(codes, purchases, catalog, months, historyTopN, historyRecentOrders, withAmounts, allowed, now)
	if sum.Orders == 0 {
		return gin.H{"status": "success", "message": "Không có đơn nhập hàng nào trong khoảng thời gian này.", "history": sum}, nil
	}
	body := gin.H{"status": "success", "history": sum}
	// Layer 1.2: the lines the customer buys on a cycle, most due first.
	cycles := recommend.CustomerCycles(purchases, catalog, allowed, cutoff, s, now)
	if len(cycles) > historyTopN {
		cycles = cycles[:historyTopN]
	}
	if len(cycles) > 0 {
		body["repurchase_cycles"] = cycles
	}
	// The tenant-wide RFM segment requires staff access to all products.
	if p := recommend.MergeProfiles(profiles, 0); withAmounts && allowed == nil && p != nil && p.RFM != "" {
		body["customer_segment"] = gin.H{"segment": p.RFMSegment, "rfm": p.RFM, "days_since_last_order": p.RecencyDays, "order_days_12m": p.Frequency, "sales_12m": p.Monetary}
	}
	return body, nil
}
