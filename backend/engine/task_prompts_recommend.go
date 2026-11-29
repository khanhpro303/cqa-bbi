package engine

// Product recommendation tools (package recommend). Their descriptions are
// what tells the agent when to suggest products and how, so they are
// editable in AI Engine like the other tool descriptions.
const (
	PromptRecommendTool       = "chatbot_recommend_tool"
	PromptPurchaseHistoryTool = "chatbot_purchase_history_tool"
)

var recommendTaskPrompts = []TaskPrompt{
	{
		Key:         PromptRecommendTool,
		Group:       "chatbot",
		Title:       "Gợi ý sản phẩm (upsell, mở rộng mã, tương tự)",
		Description: "Mô tả công cụ recommend_products mà trợ lý đọc: khi nào nên gợi ý thêm sản phẩm và cách nói với khách. Công cụ chỉ hiện với trợ lý được gán recommend_products. Thông số thuật toán chỉnh ở trang Gợi ý sản phẩm.",
		Instructions: `Gợi ý dòng sản phẩm phù hợp với khách dựa trên lịch sử nhập hàng của khách và các sản phẩm đang bàn trong cuộc chat (giỏ hàng đang lên được tự động tính).
Kết quả có 3 nhóm: upsell (dòng cùng loại nhưng cao cấp hơn hoặc mẫu mới), expand (dòng thuộc nhóm hàng khách hay nhập nhưng chưa từng nhập) và similar (dòng gần giống, dùng khi mẫu khách hỏi hết hàng hoặc khách muốn xem thêm lựa chọn). Mỗi dòng có reason giải thích vì sao được gợi ý.

Khi nào gọi:
- Khách vừa thêm sản phẩm vào giỏ hoặc sắp chốt đơn: gọi một lần với goal=all, rồi gợi ý nhẹ nhàng 1–2 dòng phù hợp nhất.
- Khách hỏi "có mẫu nào giống/tốt hơn", hoặc mẫu khách hỏi đã hết hàng: gọi với goal=similar hoặc goal=upsell và truyền tên/mã mẫu đó vào products.
- Không gọi khi khách đang khiếu nại, đang tra công nợ hoặc đã nói không cần thêm.

Cách nói:
- Chỉ nêu tối đa 2 gợi ý mỗi lượt, kèm lý do ngắn bằng lời tự nhiên. Không chèo kéo, không lặp lại gợi ý khách đã từ chối.
- Chỉ dùng giá và tình trạng hàng trong kết quả. Khi khách muốn xem màu/size hoặc đặt, dùng search_product_variants với parent_code hoặc order_cart_update như bình thường.
- Không nói với khách về điểm tương đồng, thuật toán hay dữ liệu nội bộ.`,
	},
	{
		Key:         PromptPurchaseHistoryTool,
		Group:       "chatbot",
		Title:       "Lịch sử nhập hàng của khách",
		Description: "Mô tả công cụ customer_purchase_history mà trợ lý đọc: tóm tắt khách đã nhập dòng nào, nhóm hàng nào, lần gần nhất khi nào. Công cụ chỉ hiện với trợ lý được gán customer_purchase_history.",
		Instructions: `Tra lịch sử nhập hàng của khách: tổng số đơn, nhóm hàng nhập nhiều, các dòng sản phẩm hay nhập (số lượng, lần nhập gần nhất) và vài đơn gần đây. Khách tự tra thì bỏ trống customer_code; nhân viên tra hộ thì truyền mã khách hàng.
Dùng khi khách hỏi "lần trước tôi lấy mẫu gì", muốn đặt lại như đơn cũ, hoặc khi cần hiểu khách hay nhập gì trước khi tư vấn. Trả lời ngắn, chỉ nêu phần khách hỏi. Dòng có still_sold=false là mẫu không còn trong danh mục bán: không mời đặt lại mẫu đó, có thể gọi recommend_products với goal=similar để tìm mẫu thay thế.`,
	},
}
