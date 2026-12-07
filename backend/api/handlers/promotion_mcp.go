package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/promotions"
)

const promotionAdviceGuide = `Khi khách hỏi chương trình khuyến mãi, mua mấy món được tặng gì hoặc đặt hàng theo thể lệ tặng quà, hãy gọi lookup_b2b_promotions cho mã đại lý đang hỏi. Dùng source=web_dealer khi khách hỏi đặt hàng trên Web Dealer, source=mini_app khi hỏi Mini App, và bỏ trống source khi chưa rõ kênh. Nêu đúng kênh theo source của từng chương trình. Có thể tìm theo tên dòng, SKU hoặc mã chương trình. Chỉ truyền items khi biết đầy đủ SKU và số lượng. Chỉ truyền subtotal_vnd khi biết giá trị đơn theo thể lệ, với hóa đơn Web Dealer là tổng theo giá bán lẻ, bỏ hàng quà 0đ. Chỉ dùng chương trình từ nguồn state=current. Với chương trình theo hóa đơn Web Dealer, dùng một bậc cao nhất đạt ngưỡng. Nếu nguồn khách hỏi chưa xác minh được, hoặc thể lệ yêu cầu xác nhận, báo sẽ nhờ nhân viên kiểm tra. Nêu điều kiện, ưu đãi và hạn theo giờ Việt Nam. Việc phân bổ hàng mua, chọn ưu đãi, tồn quà và chốt đơn cần kiểm tra tại kênh đặt hàng. Không cộng dồn các chương trình từ kết quả tra cứu.`

func promotionMCPTool() erpMCPTool {
	tool := newERPMCPTool(agents.ToolB2BPromotions, promotionAdviceGuide, "products", nil, "search", "customer_code")
	properties := tool.InputSchema["properties"].(map[string]any)
	properties["source"] = gin.H{"type": "string", "enum": []string{promotions.SourceMiniApp, promotions.SourceWebDealer}, "description": "Kênh đặt hàng khách muốn tra. Bỏ trống để tra các nguồn đã kết nối."}
	properties["items"] = gin.H{"type": "array", "description": "Các dòng mua đã xác định đúng SKU và số lượng", "maxItems": 50,
		"items": gin.H{"type": "object", "additionalProperties": false, "required": []string{"sku", "quantity"},
			"properties": gin.H{"sku": gin.H{"type": "string"}, "quantity": gin.H{"type": "integer", "minimum": 1}}}}
	properties["subtotal_vnd"] = gin.H{"type": "integer", "minimum": 0, "description": "Giá trị đơn VND đã xác định theo thể lệ, nếu biết"}
	return tool
}

// PromotionPromptForTurn mirrors the read-time permission and availability checks.
func PromotionPromptForTurn(ctx context.Context, permissions *engine.GroupPermissionContext) engine.PromotionTurnGuidance {
	if permissions == nil || permissions.DryRun {
		return engine.PromotionTurnGuidance{}
	}
	if permissions.AgentType == agents.TierPublic && !hasLinkedPromotionDealerCode(permissions) {
		return engine.PromotionTurnGuidance{MissingDealerCode: true}
	}
	if (permissions.AgentType != agents.TierPublic && permissions.AgentType != agents.TierPrivate) ||
		permissions.GroupGuest || !permissions.ToolAllowed(agents.ToolB2BPromotions) {
		return engine.PromotionTurnGuidance{}
	}
	if allowed, _, _ := permissions.IsResourceAllowed("products"); !allowed {
		return engine.PromotionTurnGuidance{}
	}
	if !hasPromotionSource(permissions.TenantID) || !promotionToolAllowedForBot(ctx, permissions) || !isERPActive(permissions.TenantID, permissions.AgentType) {
		return engine.PromotionTurnGuidance{}
	}
	return engine.PromotionTurnGuidance{Lookup: engine.PromotionAdvice(permissions.TenantID, permissions.AgentType)}
}

func hasLinkedPromotionDealerCode(permissions *engine.GroupPermissionContext) bool {
	if len(permissions.CustomerCodes) == 0 {
		return leadingCustomerCode(permissions.CustomerCode) != ""
	}
	for _, code := range permissions.CustomerCodes {
		if leadingCustomerCode(code) != "" {
			return true
		}
	}
	return false
}

func promotionCustomerCode(permissions *engine.GroupPermissionContext, requested string) (string, error) {
	requested = leadingCustomerCode(requested)
	if permissions.AgentType == "private" {
		if requested == "" {
			return "", errors.New("Anh/chị muốn kiểm tra khuyến mãi cho mã khách hàng nào?")
		}
		if _, err := recommendCustomerCodes(permissions, requested, true); err != nil {
			return "", errors.New("Tài khoản này chưa được phép tra ưu đãi cho mã khách hàng đó.")
		}
		return requested, nil
	}
	// Choose only from the linked codes signed for this turn. A guessed code
	// or a code from someone else in the same group cannot authorize a lookup.
	signed := permissions.CustomerCodes
	if len(signed) == 0 {
		signed = []string{permissions.CustomerCode}
	}
	codes := make([]string, 0, len(signed))
	for _, code := range signed {
		if code = leadingCustomerCode(code); code != "" && !codesContain(codes, code) {
			codes = append(codes, code)
		}
	}
	if requested != "" && codesContain(codes, requested) {
		return requested, nil
	}
	if requested == "" && len(codes) == 1 {
		return codes[0], nil
	}
	if requested == "" && len(codes) > 1 {
		return "", errors.New("Anh/chị muốn kiểm tra khuyến mãi cho mã đại lý nào?")
	}
	return "", errors.New("Em cần mã đại lý đã xác minh để kiểm tra khuyến mãi cho mình.")
}

func handlePromotionTool(ctx context.Context, permissions *engine.GroupPermissionContext, raw map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if permissions == nil || permissions.GroupGuest {
		return result(gin.H{"error": "forbidden_token", "message": "Tra cứu khuyến mãi cần mã đại lý đã xác minh."}, true)
	}
	if allowed, _, _ := permissions.IsResourceAllowed("products"); !allowed {
		engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolB2BPromotions, raw, true)
		return result(gin.H{"error": "forbidden_scope", "message": "Tài khoản này chưa được phép tra khuyến mãi."}, true)
	}
	if !promotionToolAllowedForBot(ctx, permissions) {
		engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolB2BPromotions, raw, true)
		return result(gin.H{"error": "promotion_tool_disabled", "message": "Kênh này chưa thể tra khuyến mãi. Em nhờ nhân viên kiểm tra giúp mình."}, true)
	}
	var args struct {
		Search       string            `json:"search"`
		Source       string            `json:"source"`
		CustomerCode string            `json:"customer_code"`
		Items        []promotions.Item `json:"items"`
		SubtotalVND  *int64            `json:"subtotal_vnd"`
	}
	data, _ := json.Marshal(raw)
	if json.Unmarshal(data, &args) != nil || len(args.Search) > 300 || len(args.CustomerCode) > 100 || len(args.Items) > 50 ||
		(args.SubtotalVND != nil && *args.SubtotalVND < 0) || (args.Source != "" && args.Source != promotions.SourceMiniApp && args.Source != promotions.SourceWebDealer) {
		return result(gin.H{"error": "invalid_arguments", "message": "Tham số tra khuyến mãi không hợp lệ."}, true)
	}
	for _, item := range args.Items {
		if strings.TrimSpace(item.SKU) == "" || len(item.SKU) > 150 || item.Quantity <= 0 || item.Quantity > 1000000 {
			return result(gin.H{"error": "invalid_items", "message": "Cần SKU và số lượng hợp lệ cho mỗi dòng mua."}, true)
		}
	}
	code, err := promotionCustomerCode(permissions, args.CustomerCode)
	if err != nil {
		return result(gin.H{"state": "customer_code_required", "message": err.Error()}, true)
	}
	unavailable := gin.H{"state": "unavailable", "message": "Em nhờ nhân viên kiểm tra chương trình này cho mình."}
	if !hasPromotionSource(permissions.TenantID) || !isERPActive(permissions.TenantID, permissions.AgentType) {
		return result(unavailable, false)
	}
	request := promotions.LookupRequest{
		CustomerCode: code, Search: strings.TrimSpace(args.Search), Items: args.Items, SubtotalVND: args.SubtotalVND,
	}
	programs, states := lookupPromotionSources(ctx, permissions.TenantID, args.Source, request)
	if len(states) == 0 {
		return result(unavailable, false)
	}
	current, partial := false, false
	for _, state := range states {
		current = current || state == promotions.StateCurrent
		partial = partial || state != promotions.StateCurrent
	}
	if !current {
		unavailable["source_states"] = states
		return result(unavailable, false)
	}
	programs, err = scopePromotionProducts(ctx, permissions, programs)
	if err != nil {
		return result(unavailable, false)
	}
	for i := range programs {
		programs[i].Audience = nil
	}
	body := gin.H{"state": "current", "programs": programs, "customer_code": code, "source_states": states,
		"message": "Điều kiện và quà cần được xác nhận khi chốt đơn."}
	if len(programs) == 0 {
		body["message"] = "Hiện chưa có chương trình phù hợp với mã đại lý và mặt hàng này."
	}
	if partial {
		body["message"] = "Kết quả chỉ gồm nguồn đã kiểm tra. Nhờ nhân viên xác nhận khuyến mãi của nguồn chưa cập nhật."
	}
	if len(programs) > 10 {
		body["programs"] = programs[:10]
		body["has_more"] = true
	}
	payload, _ := json.Marshal(body)
	if len(payload) > 30<<10 {
		return result(gin.H{"state": "search_required", "message": "Hãy tra theo một mã chương trình hoặc SKU cụ thể."}, false)
	}
	engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolB2BPromotions, raw, false)
	return erpMCPResult(payload, false)
}

func lookupPromotionSources(ctx context.Context, tenantID, requested string, request promotions.LookupRequest) ([]promotions.Program, map[string]string) {
	states := map[string]string{}
	var catalogs [][]promotions.Program
	for _, jobType := range []string{PromotionJobType, WebDealerPromotionJobType} {
		source := promotionSourceForJob(jobType)
		if requested != "" && source.source != requested {
			continue
		}
		if !source.service.ConfiguredFor(tenantID) {
			if requested == source.source {
				states[source.source] = promotions.StateUnconfigured
			}
			continue
		}
		catalog, err := source.service.Lookup(ctx, tenantID, request)
		if err != nil {
			states[source.source] = promotions.StateUnavailable
			continue
		}
		states[source.source] = catalog.State
		if catalog.State == promotions.StateCurrent && len(catalog.Programs) > 0 {
			catalogs = append(catalogs, catalog.Programs)
		}
	}
	programs := []promotions.Program{}
	// Interleave sources so both can appear when the tool caps a broad search.
	for i := 0; len(catalogs) != 0; i++ {
		remaining := catalogs[:0]
		for _, catalog := range catalogs {
			programs = append(programs, catalog[i])
			if i+1 < len(catalog) {
				remaining = append(remaining, catalog)
			}
		}
		catalogs = remaining
	}
	return programs, states
}

// A rule is safe to show only if every SKU that it reveals is visible to this
// turn. Keeping a partial rule could change the purchase threshold or gift.
func scopePromotionProducts(ctx context.Context, permissions *engine.GroupPermissionContext, programs []promotions.Program) ([]promotions.Program, error) {
	_, _, _, restricted := productScope(permissions)
	if !restricted || len(programs) == 0 {
		return programs, nil
	}
	requested := map[string]bool{}
	byProgram := make([]map[string]bool, len(programs))
	for i, program := range programs {
		byProgram[i] = map[string]bool{}
		for _, condition := range program.Conditions {
			for _, group := range [][]string{condition.BuySKUs, condition.GiftSKUs, condition.DiscountSKUs} {
				for _, sku := range group {
					code := strings.ToUpper(strings.TrimSpace(sku))
					byProgram[i][code], requested[code] = true, true
				}
			}
		}
	}
	skus := make([]string, 0, len(requested))
	for sku := range requested {
		skus = append(skus, sku)
	}
	visible := map[string]bool{}
	allowed := cartProductAllowed(permissions)
	for start := 0; start < len(skus); start += 200 {
		var rows []models.CachedProduct
		batch := skus[start:min(start+200, len(skus))]
		if err := db.DB.WithContext(ctx).Select("ma", "list_ten_nhom_vthh", "nhan_hieu_name").Where("tenant_id = ? AND ma IN ?", permissions.TenantID, batch).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			if allowed(row) {
				visible[strings.ToUpper(strings.TrimSpace(row.MA))] = true
			}
		}
	}
	out := make([]promotions.Program, 0, len(programs))
	for i, program := range programs {
		allowed := len(byProgram[i]) > 0 || (program.Source == promotions.SourceWebDealer && program.Scope == "invoice" && program.PromotionType == "invoice_discount")
		for sku := range byProgram[i] {
			if !visible[sku] {
				allowed = false
				break
			}
		}
		if allowed {
			out = append(out, program)
		}
	}
	return out, nil
}
