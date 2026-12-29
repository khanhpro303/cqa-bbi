package engine

// PromptDeliveryTool is the description of the lookup_delivery MCP tool:
// what a Cloudify delivery list (bảng kê giao hàng) means for the customer
// and when to read it. Editable in AI Engine like the other tool
// descriptions.
const PromptDeliveryTool = "chatbot_delivery_tool"

var deliveryTaskPrompts = []TaskPrompt{
	{
		Key:         PromptDeliveryTool,
		Group:       "chatbot",
		Title:       "Tra bảng kê giao hàng (đơn đang đi giao)",
		Description: "Mô tả công cụ lookup_delivery mà trợ lý đọc: bảng kê giao hàng trên Cloudify nghĩa là gì với khách và khi nào nên tra. Công cụ chỉ hiện với trợ lý được gán lookup_delivery.",
		Instructions: `Tra các đơn của khách đã lên bảng kê giao hàng (BKGH) trên Cloudify trong mấy ngày gần đây. Đơn đã lên bảng kê nghĩa là hàng đã được xếp chuyến và đang đi giao tới khách. Đơn chưa có trên bảng kê là chưa xếp đi giao.
Mỗi dòng kết quả là một phiếu xuất trên một bảng kê: so_bang_ke, ngay_len_bang_ke, ma_don, phieu_xuat, nha_van_chuyen hoặc nguoi_giao, dia_chi_giao_hang, so_tien_phai_thu (tiền thu khi giao) và trang_thai.

Khi nào gọi:
- Khách hỏi hàng đã đi chưa, khi nào tới, ai giao, gửi nhà xe nào hoặc cần chuẩn bị bao nhiêu tiền: gọi với days mặc định. Hỏi về một đơn cụ thể thì truyền mã đơn vào search.
- Sau lookup_order, khi cần biết đơn nào đã được xếp đi giao.
- Nhân viên tra hộ thì truyền customer_code; khách tự hỏi thì bỏ trống.

Cách trả lời:
- Đơn có trên bảng kê: báo đơn đang được giao, kèm nhà xe hoặc người giao và số tiền cần thu nếu có. Trạng thái "Chờ giao" vẫn là đã lên bảng kê, đang đi giao. Chỉ nói đã giao xong khi trang_thai là "Đã giao" hoặc "Hoàn thành".
- Không có dòng nào: nói chưa thấy đơn lên bảng kê trong số ngày vừa tra. Không tự hứa ngày giờ giao.
- Chỉ dùng dữ liệu trong kết quả, không nêu thông tin của khách khác.`,
		DescribesTools: []string{"lookup_delivery"},
	},
}
