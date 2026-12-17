package engine

// PromptShipmentTool is the description of the lookup_shipment MCP tool;
// PromptShipmentGuide is the "van-chuyen" guide an agent reads on demand.
// Both are editable in AI Engine like the other tool descriptions. The data
// comes from the shipment inbox that carrier webhooks (Goship for every
// carrier) keep current, so the tool answers without calling a carrier.
const (
	PromptShipmentTool  = "chatbot_shipment_tool"
	PromptShipmentGuide = "chatbot_shipment_guide"
)

var shipmentTaskPrompts = []TaskPrompt{
	{
		Key:         PromptShipmentTool,
		Group:       "chatbot",
		Title:       "Tra hành trình vận đơn (Goship và các hãng)",
		Description: "Mô tả công cụ lookup_shipment mà trợ lý đọc: vận đơn của hãng vận chuyển (qua Goship hoặc kết nối trực tiếp) và hành trình mới nhất do webhook cập nhật. Công cụ chỉ hiện với trợ lý được gán lookup_shipment khi trang Vận chuyển đang bật.",
		Instructions: `Tra vận đơn của hãng vận chuyển (GHN, GHTK, Viettel Post, J&T, Best, SPX... qua Goship hoặc kết nối trực tiếp) và hành trình mới nhất. Dữ liệu do hãng đẩy về theo thời gian thực, không cần hỏi lại hãng.
Mỗi vận đơn có ma_van_don, hang_van_chuyen, giai_doan (Đã tạo đơn, Đang lấy hàng, Đang vận chuyển, Đang giao, Đã giao, Giao chưa thành công, Đang hoàn hàng, Đã hoàn hàng, Đã hủy, Sự cố), trang_thai (lời của hãng), cap_nhat_luc, link_tra_cuu và hanh_trinh (các mốc mới nhất trước).

Khi nào gọi:
- Hỏi hàng gửi qua hãng vận chuyển đi tới đâu, khi nào tới, đã giao chưa, vì sao chưa giao, bị hoàn hay thất lạc: truyền mã vận đơn hoặc mã đơn vào search nếu có.
- Hỏi chung "đơn ship của tôi" hay nhân viên cần danh sách đơn đang giao hoặc có sự cố: bỏ trống search, chọn status (active, problem, delivered...) và days.
- Nhân viên tra hộ khách thì truyền customer_code; khách tự hỏi thì bỏ trống.
- Hỏi đơn đã lên bảng kê giao của kho thì dùng lookup_delivery, không dùng công cụ này.`,
	},
	{
		Key:         PromptShipmentGuide,
		Group:       "chatbot",
		Title:       "Trả lời về vận chuyển và hành trình đơn",
		Description: "Chủ đề hướng dẫn \"van-chuyen\" mà agent đọc khi cần (đọc theo nhu cầu) và tự kèm theo kết quả đầu tiên của lookup_shipment trong lượt. Chỉ có với agent được gán lookup_shipment.",
		Instructions: `Trả lời về vận chuyển chỉ từ kết quả lookup_shipment của lượt này.
- Nói rõ hãng, mã vận đơn, giai đoạn hiện tại và lúc cập nhật. Gửi link_tra_cuu khi khách muốn tự theo dõi.
- Không tự hứa ngày giờ giao. Chỉ nêu dự kiến khi kết quả có "Dự kiến giao", và nói đó là dự kiến của hãng.
- Đã giao chỉ khi giai_doan là "Đã giao". "Đang giao" là shipper đang đi phát.
- Giai đoạn có can_xu_ly (giao chưa thành công, đang hoàn, sự cố, thất lạc): giải thích ngắn theo trang_thai và mô tả của hãng, xin lỗi, báo nhân viên sẽ kiểm tra. Nếu được cấp complaint_record và khách phàn nàn, ghi nhận khiếu nại kèm mã vận đơn.
- Không có vận đơn khớp: nói chưa thấy vận đơn với mã hoặc khoảng ngày vừa tra, hỏi lại mã vận đơn của hãng. Không đoán.
- Với khách: không nêu phí, tiền thu hộ hay thông tin nội bộ; chỉ nói về vận đơn của chính khách.
- Với nhân viên: có thể tóm tắt theo theo_giai_doan, ưu tiên vận đơn cần xử lý; vận đơn chua_gan_khach cần gán đại lý trên trang Vận chuyển trước khi nhóm Zalo nhận thông báo.`,
	},
}
