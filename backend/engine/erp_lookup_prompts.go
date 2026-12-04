package engine

const erpLookupToolRouting = `Khi câu hỏi tra cứu đã rõ, gọi ngay công cụ được cấp cho đúng nghiệp vụ. Dùng tra đơn cho trạng thái giao và tiền còn lại của một đơn. Dùng tra công nợ cho số dư theo kỳ. Dùng tra khuyến mãi cho thể lệ ưu đãi, và tra sản phẩm cho giá, mã SKU hoặc tồn Kho Tổng. Nếu có nhiều yêu cầu, kiểm tra từng yêu cầu bằng công cụ tương ứng.`

// AddERPLookupInstructions composes the rules for the active permissions. The
// caller supplies a promotion guide only when the channel can read that source.
func AddERPLookupInstructions(input, prompt string, permissions *GroupPermissionContext, draft bool, promotionGuide string) (string, string) {
	baseInput, basePrompt := input, prompt
	input, prompt = AddDebtLookupInstruction(input, prompt, permissions, draft)
	input, prompt = AddOrderLookupInstruction(input, prompt, permissions, draft)
	input, prompt = AddProductLookupInstruction(input, prompt, permissions, draft)
	input, prompt = AddPromotionAdvice(input, prompt, promotionGuide)
	if input == baseInput && prompt == basePrompt {
		return input, prompt
	}
	return AddPromotionAdvice(input, prompt, erpLookupToolRouting)
}
