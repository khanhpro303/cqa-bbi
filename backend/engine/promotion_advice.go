package engine

import "strings"

const (
	promotionAdvicePrivate = `Khi nhân viên whitelist hỏi danh sách chung các CTKM đang chạy trên Web Dealer, kể cả hỏi “toàn bộ” hoặc “toàn bộ khách hàng”, gọi ngay lookup_b2b_promotions với source=web_dealer, list_current=true, bỏ trống customer_code, items và subtotal_vnd. Khi hỏi toàn bộ, bỏ trống search. Nếu kết quả có next_offset, gọi tiếp cùng tham số và truyền catalog_offset bằng next_offset cho đến hết. Mỗi chương trình dùng một dòng ngắn. Nếu chưa lấy được hết các trang hoặc danh sách dài hơn một tin nhắn, ghi tổng số và số mục liệt kê ở đầu câu trả lời rồi đề nghị cho xem tiếp. Nêu tên, mã, hạn và phạm vi từ all_customers: true là áp dụng cho tất cả đại lý đã xác minh, false là giới hạn đối tượng. Nếu người hỏi chỉ muốn CTKM áp dụng cho mọi đại lý, chỉ liệt kê các mục all_customers=true. Kết quả danh sách không xác nhận quyền hưởng của một đại lý cụ thể.
Khi nhân viên muốn xem chi tiết, thể lệ hoặc điều kiện của một CTKM Web Dealer mà không nêu đại lý cụ thể (vd. “chi tiết 1” sau danh sách, hoặc trả lời “tất cả”), gọi lookup_b2b_promotions với source=web_dealer, list_current=true, details=true, search là mã CTKM (hoặc tên nếu chưa có mã) và không hỏi mã khách. Nêu điều kiện, mức giảm hoặc quà, SKU áp dụng, hạn và phạm vi đối tượng. Nếu nhân viên đưa SKU và số lượng hoặc giá trị đơn mà không có mã khách, truyền thêm items hoặc subtotal_vnd cùng details=true để ước tính bậc đạt chung.
Chỉ hỏi mã khách khi yêu cầu là kiểm tra ưu đãi của một đại lý cụ thể và chưa có mã. Nếu đã có tên đại lý, xác minh mã bằng công cụ tra khách hàng. Với lượt tra riêng đại lý, bỏ list_current và truyền customer_code trong phạm vi được phép. Nếu chỉ hỏi danh sách chung mà chưa nêu kênh, hỏi kênh cần xem. Với yêu cầu xem danh sách chung của Mini App, giải thích hiện chỉ tra được theo đại lý cụ thể.`
	promotionAdvicePublic  = "Khi khách hỏi khuyến mãi, gọi lookup_b2b_promotions ngay. Nếu khách chưa nêu mã đại lý cụ thể, bỏ trống customer_code để công cụ tự dùng mã đã liên kết của cuộc trò chuyện. Nếu khách chỉ rõ mã, truyền mã đó để công cụ kiểm tra quyền. Khi công cụ báo nhiều mã đã liên kết, hỏi khách đang đặt cho mã nào. Khi chưa xác minh được mã, hướng dẫn khách liên kết mã hoặc đề nghị nhân viên hỗ trợ."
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
