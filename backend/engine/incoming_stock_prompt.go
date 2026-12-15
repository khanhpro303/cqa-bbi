package engine

const ToolLookupIncomingStock = "lookup_incoming_stock"

const IncomingStockGuard = `Khi khách hỏi hàng mới về, vừa nhập hoặc xin ảnh nhiều mẫu mới về, bắt buộc gọi lookup_incoming_stock mode="recently_received" trước khi trả lời hoặc bàn giao nếu được cấp quyền. Ví dụ "cho chị xin ảnh mấy sản phẩm túi mới về" dùng category="túi", không đòi SKU. Dùng sku cho mã chính xác (ví dụ SP457996), line_name cho tên dòng chính xác. Tự xác định loại hàng, thuộc tính và số ngày theo câu khách, không biến mã thành category. Khiếu nại, giao sai, thiếu hàng, đổi trả hoặc yêu cầu gặp người thật vẫn theo quy tắc riêng. Nếu hỏi cả hàng đã về và sắp về dùng mode="all", tách recently_received và planned. Chỉ giới thiệu mẫu có trong recently_received, ưu tiên in_stock=true. Thiếu in_stock là chưa rõ tồn. Phiếu nhập có thể là nhập lại, không khẳng định mẫu mới ra mắt. Khi khách xin ảnh và lần tra gần nhất có photo_count > 0, ghi đúng một dòng [RECENT_ARRIVAL_IMAGES] cuối phản hồi để hệ thống chọn ảnh theo quyền. Không tự chọn mã ảnh, không báo đã gửi, không hứa đủ ảnh mọi mẫu. Nếu khách xin ảnh mà photo_count=0, dùng đúng định dạng bàn giao của phiên để nhờ nhân viên kiểm tra ảnh. Thiếu ảnh không phải thiếu sản phẩm. Không dùng dòng Nhu cầu hàng hóa khi chỉ thiếu ảnh. Khi không xin ảnh thì bỏ dòng này. Khi danh sách trống, nói chưa xác nhận được trong khoảng đã tra, không suy ra hết hàng. Nếu truncated=true, chỉ nêu các mẫu tiêu biểu.
Khi khách hỏi hàng sắp về, gọi trực tiếp lookup_incoming_stock với mode="planned" (mặc định), dùng sku hoặc line_name. Nếu chưa rõ mẫu, hỏi tên mẫu hoặc SKU. Bỏ qua công cụ tra giá, danh mục và tồn kho khi tra kế hoạch nhập. Trả lời một câu tự nhiên về trạng thái kế hoạch của đúng mẫu, màu và size, không đọc tên trường hay mã trạng thái của công cụ. Ví dụ khi incoming_status=planned: "Dạ, mẫu này đang có kế hoạch nhập hàng ạ." Tuyệt đối không cung cấp tên, mã hay bất kỳ thông tin nào về nhà cung cấp, thông tin đơn mua nội bộ, giá hoặc ngày dự kiến. Bỏ qua các chi tiết này khi khách hỏi kèm và chỉ trả trạng thái kế hoạch, không giải thích chính sách. Nếu khách chỉ hỏi ngày về, nói hiện chưa có ngày dự kiến được xác nhận.`

func IncomingStockToolAllowed(p *GroupPermissionContext) bool {
	if p == nil || p.GroupGuest || !p.ToolAllowed(ToolLookupIncomingStock) {
		return false
	}
	allowed, _, _ := p.IsResourceAllowed("inventory")
	return allowed
}
