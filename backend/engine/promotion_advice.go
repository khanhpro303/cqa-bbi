package engine

import "strings"

const (
	promotionAdvicePrivate = "Tra theo mã đại lý được phép. Nếu nhân viên chưa nói rõ đại lý, hỏi mã khách hàng. Nếu chỉ có tên, xác minh mã qua công cụ tra khách hàng trước khi tra chương trình."
	promotionAdvicePublic  = "Dùng mã đại lý đã liên kết của cuộc trò chuyện. Khi công cụ báo nhiều mã đã liên kết, hỏi khách đang đặt cho mã nào. Khi chưa xác minh được mã, hướng dẫn khách liên kết mã hoặc đề nghị nhân viên hỗ trợ."
)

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
