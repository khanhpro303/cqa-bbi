package engine

import (
	"context"
	"strings"
)

const (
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

// PromotionAdvice returns the shared B2B promotion rules plus the rules for the
// caller's security tier, as the tenant words both. Unknown tiers get the
// public rules and therefore never receive staff-only instructions.
func PromotionAdvice(tenantID, tier string) string {
	guide := TaskPromptText(tenantID, PromptB2BPromotions)
	rules := PromptToolPromotionsPublic
	if tier == "private" {
		rules = PromptToolPromotionsStaff
	}
	return strings.TrimSpace(guide) + "\n\n" + TenantToolText(context.Background(), tenantID, rules, nil)
}

func (p PromotionTurnGuidance) fallbackGuide() string {
	reply := promotionFallbackSource
	if p.MissingDealerCode {
		reply = promotionFallbackCode
	}
	return promotionFallbackGuide + "\n\n" + reply
}

// AddFallback adds safe guidance to turns without an available B2B lookup.
func (p PromotionTurnGuidance) AddFallback(input, prompt string) (string, string) {
	if p.Lookup != "" {
		return input, prompt
	}
	guide := p.fallbackGuide()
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
