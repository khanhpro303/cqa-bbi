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
		Title:       "Gợi ý sản phẩm (tổng hợp, nhắc nhập lại, mua kèm, upsell)",
		Description: "Mô tả công cụ recommend_products mà trợ lý đọc: khi nào nên gợi ý thêm sản phẩm và cách nói với khách. Công cụ chỉ hiện với trợ lý được gán recommend_products. Thông số thuật toán (chu kỳ, mua kèm, trọng số điểm) chỉnh ở trang Gợi ý sản phẩm.",
		Instructions: `Gợi ý dòng sản phẩm phù hợp với khách dựa trên lịch sử nhập hàng của khách và các sản phẩm đang bàn trong cuộc chat (giỏ hàng đang lên được tự động tính).
Kết quả:
- top: danh sách tổng hợp đã xếp theo điểm (mua kèm, độ hợp, đến hạn nhập, giá bán). Ưu tiên dùng nhóm này.
- reminder: dòng khách nhập đều đặn và đã đến hạn nhập lại theo chu kỳ của chính khách (cycle cho biết khoảng bao nhiêu ngày một lần, lần cuối khi nào).
- cobuy: dòng các đại lý khác thường nhập kèm với sản phẩm đang bàn (bought_with).
- upsell (cùng loại nhưng cao cấp hơn hoặc mẫu mới), expand (nhóm hàng khách hay nhập nhưng chưa nhập dòng này), similar (gần giống, khi mẫu khách hỏi hết hàng hoặc khách muốn xem thêm).
Mỗi dòng có labels và reason giải thích vì sao được gợi ý, suggested_qty là số lượng nên đề xuất (theo các lần nhập gần đây của khách, hoặc mức phổ biến ở khách khác).

Khi nào gọi:
- Khách vừa thêm sản phẩm vào giỏ hoặc sắp chốt đơn: gọi một lần với goal=all, rồi gợi ý nhẹ nhàng 1–2 dòng đầu của top (thường là hàng mua kèm hoặc hàng đến hạn nhập).
- Khách hỏi "đợt này nên lấy gì", "có gì cần nhập không": gọi với goal=reminder hoặc goal=top, nhắc các dòng đến hạn kèm số lượng gợi ý.
- Khách hỏi "có mẫu nào giống/tốt hơn", hoặc mẫu khách hỏi đã hết hàng: gọi với goal=similar hoặc goal=upsell và truyền tên/mã mẫu đó vào products.
- Không gọi khi khách đang khiếu nại, đang tra công nợ hoặc đã nói không cần thêm.

Cách nói:
- Chỉ nêu tối đa 2 gợi ý mỗi lượt, kèm lý do ngắn bằng lời tự nhiên (ví dụ "mẫu này anh/chị thường lấy khoảng 2 tuần một lần, lần trước đã 16 ngày", "khách lấy mẫu A hay lấy kèm mẫu B"). Không chèo kéo, không lặp lại gợi ý khách đã từ chối.
- Số lượng gợi ý chỉ là đề xuất: hỏi khách có muốn lấy số đó không, không tự thêm vào giỏ khi khách chưa đồng ý.
- Chỉ dùng giá và tình trạng hàng trong kết quả. Khi khách muốn xem màu/size hoặc đặt, dùng search_product_variants với parent_code hoặc order_cart_update như bình thường.
- Không nói với khách về điểm số, tỉ lệ, thuật toán hay dữ liệu nội bộ (kể cả phân nhóm khách).`,
		DescribesTools: []string{"recommend_products"},
	},
	{
		Key:         PromptPurchaseHistoryTool,
		Group:       "chatbot",
		Title:       "Lịch sử nhập hàng của khách",
		Description: "Mô tả công cụ customer_purchase_history mà trợ lý đọc: tóm tắt khách đã nhập dòng nào, nhóm hàng nào, lần gần nhất khi nào. Công cụ chỉ hiện với trợ lý được gán customer_purchase_history.",
		Instructions: `Tra lịch sử nhập hàng của khách: tổng số đơn, nhóm hàng nhập nhiều, các dòng sản phẩm hay nhập (số lượng, lần nhập gần nhất), vài đơn gần đây và repurchase_cycles (dòng khách nhập theo chu kỳ: bao nhiêu ngày một lần, mỗi lần bao nhiêu, đến hạn chưa). Nhân viên tra thì có thêm customer_segment (phân nhóm RFM nội bộ, không nói với khách). Khách tự tra thì bỏ trống customer_code; nhân viên tra hộ thì truyền mã khách hàng.
Dùng khi khách hỏi "lần trước tôi lấy mẫu gì", muốn đặt lại như đơn cũ, hoặc khi cần hiểu khách hay nhập gì trước khi tư vấn. Trả lời ngắn, chỉ nêu phần khách hỏi. Dòng có still_sold=false là mẫu không còn trong danh mục bán: không mời đặt lại mẫu đó, có thể gọi recommend_products với goal=similar để tìm mẫu thay thế. ai_summary (nếu có) là ghi chú AI viết sẵn về khách cho sale: dùng để nắm nhanh, còn số lượng và ngày tháng thì theo số liệu gốc bên cạnh.`,
		DescribesTools: []string{"customer_purchase_history"},
	},
}
