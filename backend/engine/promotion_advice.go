package engine

import "strings"

const (
	promotionAdvicePrivate = "Tra theo mã đại lý được phép. Nếu nhân viên chưa nói rõ đại lý, hỏi mã khách hàng. Nếu chỉ có tên, xác minh mã qua công cụ tra khách hàng trước khi tra chương trình."
	promotionAdvicePublic  = "Dùng mã đại lý đã liên kết của cuộc trò chuyện. Khi công cụ báo nhiều mã đã liên kết, hỏi khách đang đặt cho mã nào. Khi chưa xác minh được mã, hướng dẫn khách liên kết mã hoặc đề nghị nhân viên hỗ trợ."
	promotionFallbackGuide = `## Khi lượt chat chưa thể tra cứu khuyến mãi B2B

Chỉ áp dụng cho phần câu hỏi về khuyến mãi B2B hiện hành. Lượt này không tra được B2B. Không gọi công cụ hoặc dùng tài liệu cho phần này. Không kết luận có hay không có ưu đãi. Xử lý các phần khác theo hướng dẫn tương ứng.`
	promotionFallbackCode   = "Mã đại lý chưa được xác minh cho lượt này. Trả lời: “Để kiểm tra khuyến mãi B2B, anh/chị vui lòng xác minh hoặc liên kết mã đại lý với nhân viên phụ trách.”"
	promotionFallbackSource = "Trả lời: “Em chưa xác nhận được chương trình khuyến mãi B2B. Anh/chị vui lòng liên hệ nhân viên phụ trách để kiểm tra.” Không yêu cầu khách liên kết lại mã đại lý."
)

// PromotionTurnGuidance records what the channel knows about B2B for this turn.
// A zero value gives the safe response for a lookup that cannot run.
type PromotionTurnGuidance struct {
	Lookup            string
	MissingDealerCode bool
}

// PromotionAdvice returns the tenant-editable shared B2B promotion rules plus
// the fixed customer-code rule for the caller's security tier. Unknown tiers
// get the public rule and therefore never receive staff-only instructions.
func PromotionAdvice(tenantID, tier string) string {
	guide := TaskPromptText(tenantID, PromptB2BPromotions)
	suffix := promotionAdvicePublic
	if tier == "private" {
		suffix = promotionAdvicePrivate
	}
	return strings.TrimSpace(guide) + "\n\n" + suffix
}

// AddFallback adds safe guidance to turns without an available B2B lookup.
func (p PromotionTurnGuidance) AddFallback(input, prompt string) (string, string) {
	if p.Lookup != "" {
		return input, prompt
	}
	reply := promotionFallbackSource
	if p.MissingDealerCode {
		reply = promotionFallbackCode
	}
	guide := promotionFallbackGuide + "\n\n" + reply
	if strings.TrimSpace(prompt) == "" {
		// Keep the current message and its conversation boundary at the end
		// when the Langflow flow owns the system prompt.
		if !strings.Contains(input, guide) {
			input = guide + "\n\n" + input
		}
		return input, prompt
	}
	return AddPromotionAdvice(input, prompt, guide)
}

// AddPromotionAdvice adds guide to the real system prompt when one is
// supplied. When Langflow owns the system prompt, it adds the guide to the
// input instead so the flow's configured default remains active. An exact
// guide already present in either field is not added again.
func AddPromotionAdvice(input, prompt, guide string) (string, string) {
	guide = strings.TrimSpace(guide)
	if guide == "" || strings.Contains(input, guide) || strings.Contains(prompt, guide) {
		return input, prompt
	}
	if strings.TrimSpace(prompt) != "" {
		return input, prompt + "\n\n" + guide
	}
	return input + "\n\n" + guide, prompt
}
