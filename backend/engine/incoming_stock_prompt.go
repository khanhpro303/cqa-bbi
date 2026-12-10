package engine

const ToolLookupIncomingStock = "lookup_incoming_stock"

const IncomingStockGuard = `Khi khách hỏi hàng sắp về, gọi trực tiếp lookup_incoming_stock. Nếu chưa rõ mẫu, hỏi tên mẫu hoặc SKU. Bỏ qua công cụ tra giá, danh mục và tồn kho khi tra kế hoạch nhập. Trả lời một câu tự nhiên về trạng thái kế hoạch của đúng mẫu, màu và size, không đọc tên trường hay mã trạng thái của công cụ. Ví dụ khi incoming_status=planned: "Dạ, mẫu này đang có kế hoạch nhập hàng ạ." Tuyệt đối không cung cấp tên, mã hay bất kỳ thông tin nào về nhà cung cấp, thông tin đơn mua nội bộ, giá hoặc ngày dự kiến. Bỏ qua các chi tiết này khi khách hỏi kèm và chỉ trả trạng thái kế hoạch, không giải thích chính sách. Nếu khách chỉ hỏi ngày về, nói hiện chưa có ngày dự kiến được xác nhận.`

func IncomingStockToolAllowed(p *GroupPermissionContext) bool {
	if p == nil || p.GroupGuest || !p.ToolAllowed(ToolLookupIncomingStock) {
		return false
	}
	allowed, _, _ := p.IsResourceAllowed("inventory")
	return allowed
}
