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

const promotionAdviceGuide = `Khi khách hỏi chương trình khuyến mãi, mua mấy món được tặng gì hoặc đặt hàng theo thể lệ tặng quà, hãy gọi lookup_b2b_promotions để tra cho mã đại lý đang hỏi. Có thể truyền tên dòng, mã SKU hoặc mã chương trình ở search. Chỉ truyền items khi biết đầy đủ SKU và số lượng khách muốn xét. Chỉ truyền subtotal_vnd khi biết giá trị đơn theo thể lệ. Chỉ dùng kết quả state=current của lượt này. Nêu điều kiện, quà và hạn áp dụng theo giờ Việt Nam. Khi chưa xác minh được thể lệ hoặc kết quả yêu cầu xác nhận, báo sẽ nhờ nhân viên kiểm tra. Không cam kết tồn quà, áp quà, cộng dồn ưu đãi hoặc ghi đơn từ kết quả tra cứu.`

func promotionMCPTool() erpMCPTool {
	tool := newERPMCPTool(agents.ToolB2BPromotions, promotionAdviceGuide, "products", nil, "search", "customer_code")
	properties := tool.InputSchema["properties"].(map[string]any)
	properties["items"] = gin.H{"type": "array", "description": "Các dòng mua đã xác định đúng SKU và số lượng", "maxItems": 50,
		"items": gin.H{"type": "object", "additionalProperties": false, "required": []string{"sku", "quantity"},
			"properties": gin.H{"sku": gin.H{"type": "string"}, "quantity": gin.H{"type": "integer", "minimum": 1}}}}
	properties["subtotal_vnd"] = gin.H{"type": "integer", "minimum": 0, "description": "Giá trị đơn VND đã xác định theo thể lệ, nếu biết"}
	return tool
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
		return result(gin.H{"error": "forbidden_scope", "message": "Tài khoản này chưa được phép tra khuyến mãi."}, true)
	}
	if !promotionToolAllowedForBot(ctx, permissions) {
		recordInternbotERPRead(ctx, permissions, agents.ToolB2BPromotions, raw, true)
		return result(gin.H{"error": "promotion_tool_disabled", "message": "Kênh này chưa thể tra khuyến mãi. Em nhờ nhân viên kiểm tra giúp mình."}, true)
	}
	var args struct {
		Search       string            `json:"search"`
		CustomerCode string            `json:"customer_code"`
		Items        []promotions.Item `json:"items"`
		SubtotalVND  *int64            `json:"subtotal_vnd"`
	}
	data, _ := json.Marshal(raw)
	if json.Unmarshal(data, &args) != nil || len(args.Search) > 300 || len(args.CustomerCode) > 100 || len(args.Items) > 50 || (args.SubtotalVND != nil && *args.SubtotalVND < 0) {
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
	if promotionService == nil || !promotionService.ConfiguredFor(permissions.TenantID) || !isERPActive(permissions.TenantID, permissions.AgentType) {
		return result(unavailable, false)
	}
	catalog, err := promotionService.Lookup(ctx, permissions.TenantID, promotions.LookupRequest{
		CustomerCode: code, Search: strings.TrimSpace(args.Search), Items: args.Items, SubtotalVND: args.SubtotalVND,
	})
	if err != nil || catalog.State != "current" {
		return result(unavailable, false)
	}
	catalog.Programs, err = scopePromotionProducts(ctx, permissions, catalog.Programs)
	if err != nil {
		return result(unavailable, false)
	}
	for i := range catalog.Programs {
		catalog.Programs[i].Audience = nil
	}
	body := gin.H{"state": "current", "programs": catalog.Programs, "customer_code": code,
		"message": "Điều kiện và quà cần được xác nhận khi chốt đơn."}
	if len(catalog.Programs) == 0 {
		body["message"] = "Hiện chưa có chương trình phù hợp với mã đại lý và mặt hàng này."
	}
	if len(catalog.Programs) > 10 {
		body["programs"] = catalog.Programs[:10]
		body["has_more"] = true
	}
	payload, _ := json.Marshal(body)
	if len(payload) > 30<<10 {
		return result(gin.H{"state": "search_required", "message": "Hãy tra theo một mã chương trình hoặc SKU cụ thể."}, false)
	}
	recordInternbotERPRead(ctx, permissions, agents.ToolB2BPromotions, raw, false)
	return erpMCPResult(payload, false)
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
		allowed := len(byProgram[i]) > 0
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
