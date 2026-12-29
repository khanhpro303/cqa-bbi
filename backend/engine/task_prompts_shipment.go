package engine

// PromptShipmentTool is the description of the lookup_shipment MCP tool;
// PromptShipmentGuide is the "van-chuyen" guide an agent reads on demand.
// Both are editable in AI Engine like the other tool descriptions. The data
// comes from the shipment inbox that carrier webhooks (Goship for every
// carrier) keep current, so the tool answers without calling a carrier.
const (
	PromptShipmentTool  = "chatbot_shipment_tool"
	PromptShipmentGuide = "chatbot_shipment_guide"
	// Staff tools: assign_shipment gives an imported parcel its customer;
	// draft_shipment fills the web booking form for staff to check and book.
	PromptShipmentAssignTool = "chatbot_shipment_assign_tool"
	PromptShipmentDraftTool  = "chatbot_shipment_draft_tool"
)

var shipmentTaskPrompts = []TaskPrompt{
	{
		Key:         PromptShipmentTool,
		Group:       "chatbot",
		Title:       "Tra hành trình vận đơn (Goship và các hãng)",
		Description: "Mô tả công cụ lookup_shipment mà trợ lý đọc: vận đơn của hãng vận chuyển (qua Goship hoặc kết nối trực tiếp) và hành trình mới nhất do webhook cập nhật. Công cụ chỉ hiện với trợ lý được gán lookup_shipment khi trang Vận chuyển đang bật.",
		Instructions: `Tra vận đơn của hãng vận chuyển (GHN, GHTK, Viettel Post, J&T, Best, SPX... qua Goship hoặc kết nối trực tiếp) và hành trình mới nhất. Dữ liệu do hãng đẩy về theo thời gian thực, không cần hỏi lại hãng.
Mỗi vận đơn có ma_van_don, hang_van_chuyen, giai_doan (Đã tạo đơn, Đang lấy hàng, Đang vận chuyển, Đang giao, Đã giao, Giao chưa thành công, Đang hoàn hàng, Đã hoàn hàng, Đã hủy, Sự cố), trang_thai (tên trạng thái theo mã của hãng), cap_nhat_luc, link_tra_cuu và hanh_trinh (các mốc mới nhất trước).

Khi nào gọi:
- Hỏi hàng gửi qua hãng vận chuyển đi tới đâu, khi nào tới, đã giao chưa, vì sao chưa giao, bị hoàn hay thất lạc: truyền mã vận đơn hoặc mã đơn vào search nếu có.
- Hỏi chung "đơn ship của tôi" hay nhân viên cần danh sách đơn đang giao hoặc có sự cố: bỏ trống search, chọn status (active, problem, delivered...) và days.
- Nhân viên tra hộ khách thì truyền customer_code; khách tự hỏi thì bỏ trống.
- Hỏi đơn đã lên bảng kê giao của kho thì dùng lookup_delivery, không dùng công cụ này.
- Tra đúng mã vận đơn thì kết quả có thể gồm vận đơn shop chưa gắn với khách nào: với khách là dòng chua_gan_tai_khoan (chỉ có trạng thái), với nhân viên là dòng chua_gan_khach.`,
		DescribesTools: []string{"lookup_shipment"},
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
- Giai đoạn có can_xu_ly (giao chưa thành công, đang hoàn, sự cố, thất lạc): nêu trạng thái hiện có, xin lỗi, báo nhân viên sẽ kiểm tra. Nếu được cấp complaint_record và khách phàn nàn, ghi nhận khiếu nại kèm mã vận đơn.
- Không có vận đơn khớp: nói chưa thấy vận đơn với mã hoặc khoảng ngày vừa tra, hỏi lại mã vận đơn của hãng. Không đoán.
- Với khách: không nêu phí, tiền thu hộ hay thông tin nội bộ; chỉ nói về vận đơn của chính khách.
- Vận đơn chua_gan_tai_khoan (khách tra đúng mã nhưng shop chưa gắn vận đơn vào tài khoản của khách): chỉ nói trạng thái và hành trình, nói shop sẽ gắn vận đơn vào tài khoản; không đoán người nhận hay đơn hàng.
- Với nhân viên: có thể tóm tắt theo theo_giai_doan, ưu tiên vận đơn cần xử lý; vận đơn chua_gan_khach cần gán khách (assign_shipment nếu được cấp, hoặc trên trang Vận chuyển) trước khi nhóm Zalo nhận thông báo.`,
	},
	{
		Key:         PromptShipmentAssignTool,
		Group:       "chatbot",
		Title:       "Gán vận đơn cho khách (nhân viên)",
		Description: "Mô tả công cụ assign_shipment: nhân viên nhờ trợ lý gán vận đơn tạo ngoài CQA (trên Goship) cho khách, nhóm nhận tin và đơn hàng, hoặc sửa vận đơn đã gán nhầm khi chưa phát sinh tiền. Chỉ có ở lượt nhân viên có quyền ghi đơn hàng.",
		Instructions: `Gán vận đơn của hãng (tạo trên Goship hay hãng khác, ngoài CQA) cho khách hàng để nhóm Zalo của khách nhận thông báo hành trình; cũng dùng để sửa vận đơn đã gán nhầm khách, nhầm nhóm hay nhầm đơn.
Truyền code (mã vận đơn, mã Goship hoặc mã đơn mà vận đơn mang), customer_code; group (tên nhóm) và order_code khi nhân viên nói rõ. Không tự đoán khách hay nhóm: thiếu thì hỏi lại.
Kết quả: action = assigned (vừa gán), completed (bổ sung nhóm hoặc đơn), replaced (đã sửa gán nhầm), unchanged (đã đúng). Báo lại khách, nhóm và đơn đã gán.
Lỗi thường gặp: nhiều vận đơn khớp mã (hỏi mã cụ thể hơn trong danh sách trả về), khách có nhiều nhóm (hỏi nhóm), vận đơn đã tính phí hay đã có chứng từ (không sửa được qua trợ lý, nhờ người phụ trách sửa trên trang Vận chuyển).
Chỉ gán theo dõi hành trình; việc tính phí vận chuyển vẫn làm trên trang Vận chuyển.`,
		DescribesTools: []string{"assign_shipment"},
	},
	{
		Key:         PromptShipmentDraftTool,
		Group:       "chatbot",
		Title:       "Soạn sẵn vận đơn để nhân viên tạo",
		Description: "Mô tả công cụ draft_shipment: trợ lý điền sẵn form Tạo vận đơn trên trang Vận chuyển và gửi link; nhân viên mở link, xem giá cước rồi tự bấm Tạo. Công cụ không tạo vận đơn thật.",
		Instructions: `Soạn sẵn vận đơn mới khi nhân viên nhờ tạo đơn ship. Công cụ KHÔNG tạo vận đơn: nó trả link mở form Tạo vận đơn đã điền sẵn; nhân viên mở link, chọn giá cước rồi tự bấm Tạo.
Truyền customer_code, order_reference (mã đơn hàng), recipient (tên, số điện thoại, địa chỉ, tỉnh/thành, phường/xã) và parcel (tên hàng, cân nặng gram, kích thước cm, giá trị khai báo) theo đúng lời nhân viên; group khi nhân viên nói rõ. Thiếu thông tin bắt buộc thì hỏi lại, không tự bịa.
Gửi nguyên link trong kết quả cho nhân viên và nhắc kiểm tra lại trước khi bấm Tạo.`,
		DescribesTools: []string{"draft_shipment"},
	},
}
