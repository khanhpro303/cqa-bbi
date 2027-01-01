package engine

// Tool texts of the ERP tools: products, stock, orders, debt, customers.
const (
	PromptToolRouting             = "tool_routing"
	PromptToolSearchProducts      = "tool_search_products"
	PromptToolProductNotFound     = "tool_product_not_found"
	PromptToolProductVariants     = "tool_search_product_variants"
	PromptToolInventorySKU        = "tool_inventory_by_sku"
	PromptToolInventorySKUPublic  = "tool_inventory_by_sku_public"
	PromptToolInventoryLine       = "tool_inventory_by_line"
	PromptToolInventoryLinePublic = "tool_inventory_by_line_public"
	PromptToolIncomingStock       = "tool_lookup_incoming_stock"
	PromptToolProductByImage      = "tool_search_product_by_image"
	PromptToolPromotionsStaff     = "tool_lookup_b2b_promotions"
	PromptToolPromotionsPublic    = "tool_lookup_b2b_promotions_public"

	PromptToolFindCustomer       = "tool_find_customer"
	PromptToolLookupOrder        = "tool_lookup_order"
	PromptToolLookupDebt         = "tool_lookup_debt"
	PromptToolCustomerDebt       = "tool_lookup_customer_debt"
	PromptToolCustomerDebtPublic = "tool_lookup_customer_debt_public"
	PromptToolDebtReminder       = "tool_draft_debt_reminder"
	PromptToolKiotVietReconcile  = "tool_reconcile_kiotviet_invoices"
	PromptToolReconSummary       = "tool_lookup_reconciliation_summary"
	PromptToolReconSend          = "tool_send_reconciliation_statement"

	PromptToolCartUpdate     = "tool_order_cart_update"
	PromptToolCartView       = "tool_order_cart_view"
	PromptToolCartCheckout   = "tool_order_cart_checkout"
	PromptToolCartClear      = "tool_order_cart_clear"
	PromptToolOrderCreate    = "tool_draft_order_create"
	PromptToolOrderUpdate    = "tool_draft_order_update"
	PromptToolOrderCancel    = "tool_draft_order_cancel"
	PromptToolOrderApprove   = "tool_draft_order_approve"
	PromptToolOrderUnapprove = "tool_draft_order_unapprove"

	PromptToolComplaintRecord = "tool_complaint_record"
	PromptToolEmailCustomer   = "tool_email_customer"
	PromptToolMessageCustomer = "tool_message_customer"

	PromptToolSalesOffer = "tool_sales_mission_offer"
	PromptToolSalesClose = "tool_sales_mission_close"
	PromptToolSalesAsk   = "tool_sales_mission_ask_manager"
)

// Parts several ERP tool texts share.
const (
	// toolStockWarehouse is the one warehouse the stock tools read
	// (cloudify report "1.KHO-TONG").
	toolStockWarehouse = "1.KHO-TONG"
	toolRichMessage    = "Khi kết quả có message=zalo_rich_message_sent_directly, chỉ trả lời đúng [RICH_MESSAGE_SENT]."
	// toolOrderDraftOnly: a draft order tool never writes the ERP itself.
	toolOrderDraftOnly = "Tool chỉ tạo BẢN NHÁP: hệ thống tự gửi tóm tắt cho người dùng và chỉ ghi lên ERP khi chính họ nhắn XÁC NHẬN. " + toolRichMessage + " Không tự báo đơn đã tạo/sửa/huỷ."
	toolApprovalDraft  = "order_code là mã đơn đầy đủ, kể cả hậu tố nếu có. Hệ thống gửi bản nháp và chờ chính người yêu cầu nhắn XÁC NHẬN. Khi message=zalo_rich_message_sent_directly, chỉ trả [RICH_MESSAGE_SENT]."
	toolOrderLines     = "items chỉ liệt kê các dòng cần đổi, quantity là số lượng mới (0 để bỏ dòng). Ghi chú mặc định được thêm vào sau ghi chú đang có."
)

// What search_product_variants says about stock, by the caller's tier: a
// customer reads whether an item is in stock, never how many.
const (
	toolVariantArgs = "Dùng include_stock=true khi hỏi tồn. Điền color, size và brand theo thuộc tính khách yêu cầu."

	ToolVariantStockStaff  = toolVariantArgs + " include_stock đính kèm tồn khả dụng " + toolStockWarehouse + " khi tra được. Biến thể thiếu ton_kho chưa có kết quả tồn."
	ToolVariantStockPublic = toolVariantArgs + " include_stock đính kèm trạng thái còn hàng/hết hàng (in_stock, stock_status) tại " + toolStockWarehouse + " khi tra được. Biến thể thiếu trạng thái tồn chưa có kết quả tồn."
)

const (
	toolForStaff    = "Khi trả lời nhân viên: "
	toolForCustomer = "Khi trả lời khách hàng: "

	// Which text wins when a tool's own words and the rules of its lookup
	// (task_prompts_tools_rules.go) disagree.
	toolProductsFirst = " Khi trái nhau, bot theo mục Quy tắc chung khi tra sản phẩm."
	toolOrdersFirst   = " Khi trái nhau, bot theo mục Quy tắc chung khi tra đơn."
	toolDebtFirst     = " Khi trái nhau, bot theo mục Quy tắc chung khi tra công nợ."
)

var erpToolPrompts = []TaskPrompt{
	{
		Key: PromptToolRouting, Group: GroupBotTools, Kind: TaskKindTool, Title: "Chọn công cụ tra cứu theo câu hỏi",
		Description:    "Chọn đúng công cụ tra đơn, tra công nợ hay tra sản phẩm. Chỉ agent nhận mọi hướng dẫn trong prompt mỗi lượt mới đọc phần này; agent mặc định chọn công cụ theo lời dặn của từng công cụ.",
		Instructions:   `Khi câu hỏi tra cứu đã rõ, gọi ngay công cụ được cấp cho đúng nghiệp vụ. Dùng tra đơn cho trạng thái giao và tiền còn lại của một đơn. Dùng tra công nợ cho số dư theo kỳ. Dùng tra sản phẩm cho giá, mã SKU hoặc tồn Kho Tổng. Nếu có nhiều yêu cầu, kiểm tra từng yêu cầu bằng công cụ tương ứng.`,
		DescribesTools: []string{"lookup_order", "lookup_debt", "lookup_customer_debt", "search_products", "search_product_variants", "inventory_by_line", "inventory_by_sku"},
	},
	toolText(PromptToolSearchProducts, "search_products", "Tìm sản phẩm",
		"Tìm sản phẩm theo tên hoặc mã, và bước tiếp theo khi cần tồn kho."+toolProductsFirst,
		`Tìm dòng, mã cha và giá. {tham_so} Nếu cần tồn theo màu hay size, lấy mã cha rồi gọi search_product_variants {kem_ton}.`,
		fixedText("tham_so", "Cách truyền từ khóa và mục đích tra", "search là tên hoặc mã khách hỏi. Chọn intent=price (giá), stock (tồn), sku (mã SKU) hoặc price_stock (cả giá và tồn). Tool này không trả tồn kho."),
		fixedText("kem_ton", "Tham số lấy kèm tồn kho", "với include_stock=true"),
	),
	toolText(PromptToolProductNotFound, "search_products search_product_variants inventory_by_sku inventory_by_line", "Khi tra sản phẩm mà không thấy",
		"Nối sau mô tả của bốn công cụ tìm sản phẩm, tìm biến thể, tồn theo mã và tồn theo dòng.",
		`{khong_thay}, dừng tra mục đó. Nếu lượt Zalo có hướng dẫn tiếp nhận nhu cầu hàng hóa, dùng định dạng bàn giao của lượt; nếu không, {loi_nhan_san}. Không yêu cầu gửi lại mã hoặc ảnh, không tra lại qua search_knowledge. Kết quả này không xác nhận tồn kho hay sự tồn tại của sản phẩm.`,
		fixedText("khong_thay", "Dấu hiệu không tìm thấy trong kết quả", "Khi lookup_outcome=no_visible_match"),
		fixedText("loi_nhan_san", "Lời nhắn hệ thống soạn sẵn trong kết quả", "dùng customer_message theo nội dung khách hỏi"),
	),
	toolText(PromptToolProductVariants, "search_product_variants", "Tìm mẫu, biến thể (màu, size)",
		"Xem các biến thể của một dòng và cách tìm phụ kiện. Phần tồn kho hệ thống tự ghép: nhân viên thấy số tồn, khách chỉ thấy còn hay hết."+toolProductsFirst,
		`Tra các biến thể trong một dòng {ma_cha}. Với phụ kiện trong mã cha dùng chung nhiều mẫu, {tim_phu_kien}, ví dụ mái che MX436. {loc_ten} Khi tra theo đúng tên dòng web, {dung_ten_dong}. {ton_kho}`,
		fixedText("ma_cha", "Cách chỉ định dòng", "đã xác định bằng parent_code"),
		fixedText("tim_phu_kien", "Cách truyền tên phụ kiện", "dùng search là tên phụ kiện và mã mẫu"),
		fixedText("loc_ten", "Công cụ lọc theo trường nào", "Tool lọc trên Tên SKU và trả tên đầy đủ trong sku_name."),
		fixedText("dung_ten_dong", "Cách truyền đúng tên dòng web", "gửi search là tên dòng đó cùng exact_web_name=true"),
		fixedText("ton_kho", "Tham số tồn, màu, size và số tồn mà người hỏi được thấy", ToolVariantStockStaff),
	),
	toolText(PromptToolInventorySKU, "inventory_by_sku", "Tồn kho theo mã (nhân viên)",
		toolForStaff+"tra tồn của một biến thể."+toolProductsFirst,
		`Tra tồn khả dụng {kho} của MỘT biến thể. Khi khách đã cho biết số lượng cần mua, {kiem_so_luong}; không suy ra hay nêu số tồn thực tế. Khi chỉ có tên dòng và thuộc tính màu/size, {tim_theo_dong}. Hỏi tồn của cả dòng thì dùng inventory_by_line.`,
		fixedText("kho", "Kho hệ thống đang đọc", toolStockWarehouse),
		fixedText("kiem_so_luong", "Cách kiểm tra đủ số lượng", "truyền requested_quantity để chỉ nhận trạng thái sufficient, insufficient hoặc unconfirmed"),
		fixedText("tim_theo_dong", "Cách tra bằng tên dòng", "dùng search cùng exact_web_name=true và color/size/brand để phân giải đúng một SKU"),
	),
	toolText(PromptToolInventorySKUPublic, "inventory_by_sku", "Tồn kho theo mã (khách hàng)",
		toolForCustomer+"kiểm tra còn hàng và đủ số lượng. Khách không được biết số tồn, nên phần đó hệ thống giữ cố định."+toolProductsFirst,
		`Kiểm tra tồn tại {kho} của MỘT biến thể {khong_neu_so}. Nếu khách hỏi còn bao nhiêu, hỏi họ cần mấy cái. Khi khách trả lời số lượng, gọi lại đúng mẫu/màu/size {kiem_so_luong}. {tham_so}`,
		fixedText("kho", "Kho hệ thống đang đọc", toolStockWarehouse),
		fixedText("khong_neu_so", "Quy tắc không cho khách biết số tồn", "mà không nêu số tồn"),
		fixedText("kiem_so_luong", "Cách kiểm tra đủ số lượng", "với requested_quantity để nhận quantity_status=sufficient, insufficient hoặc unconfirmed"),
		fixedText("tham_so", "Cách tra bằng mã hoặc tên dòng", "Dùng sku khi đã biết chính xác SKU; nếu dùng tên dòng, bắt buộc exact_web_name=true và truyền color/size/brand đã xác nhận để phân giải đúng một SKU."),
	),
	toolText(PromptToolInventoryLine, "inventory_by_line", "Tồn kho theo dòng hàng (nhân viên)",
		toolForStaff+"tra tồn của cả một dòng."+toolProductsFirst,
		`Cộng tồn khả dụng {kho} của các SKU được phép xem thuộc dòng đã xác nhận {ten_dong}. Nếu tên còn mơ hồ, dùng search_products trước.`,
		fixedText("kho", "Kho hệ thống đang đọc", toolStockWarehouse),
		fixedText("ten_dong", "Cách truyền tên dòng", "(line_name là web_name chính xác, ví dụ LS2 FF818)"),
	),
	toolText(PromptToolInventoryLinePublic, "inventory_by_line", "Tồn kho theo dòng hàng (khách hàng)",
		toolForCustomer+"kiểm tra cả dòng còn hàng hay hết. Khách không được biết số tồn, nên phần đó hệ thống giữ cố định."+toolProductsFirst,
		`Kiểm tra tình trạng còn hàng hay hết hàng tại {kho} của các SKU được phép xem thuộc dòng đã xác nhận {ten_dong}. Nếu tên còn mơ hồ, dùng search_products trước.`,
		fixedText("kho", "Kho hệ thống đang đọc", toolStockWarehouse),
		fixedText("ten_dong", "Cách truyền tên dòng và điều khách được biết", "(line_name là web_name chính xác, ví dụ LS2 FF818; trả in_stock, stock_status; không nêu số lượng tồn)"),
	),
	toolText(PromptToolIncomingStock, ToolLookupIncomingStock, "Tra hàng mới về và sắp về",
		"Tra hàng mới về, hàng sắp về, và trả lời ra sao. Hệ thống tự thêm một câu về tham số ở đầu.",
		`Khi khách hỏi hàng mới về, vừa nhập hoặc xin ảnh nhiều mẫu mới về, bắt buộc gọi {tra_moi_ve} trước khi trả lời hoặc bàn giao nếu được cấp quyền. Ví dụ "cho chị xin ảnh mấy sản phẩm túi mới về" {vi_du_loai}, không đòi SKU. {tham_so} Khiếu nại, giao sai, thiếu hàng, đổi trả hoặc yêu cầu gặp người thật vẫn theo quy tắc riêng. Nếu hỏi cả hàng đã về và sắp về {tra_ca_hai}. Chỉ giới thiệu mẫu {mau_da_ve}, ưu tiên {con_hang} Phiếu nhập có thể là nhập lại, không khẳng định mẫu mới ra mắt. Khi khách xin ảnh và {gui_anh} {khong_hua_anh} Nếu khách xin ảnh {khong_co_anh}, dùng đúng định dạng bàn giao của phiên để nhờ nhân viên kiểm tra ảnh. Thiếu ảnh không phải thiếu sản phẩm. Không dùng dòng Nhu cầu hàng hóa khi chỉ thiếu ảnh. Khi không xin ảnh thì bỏ dòng này. Khi danh sách trống, nói chưa xác nhận được trong khoảng đã tra, không suy ra hết hàng. {con_nua}, chỉ nêu các mẫu tiêu biểu.
Khi khách hỏi hàng sắp về, gọi trực tiếp {tra_sap_ve}. Nếu chưa rõ mẫu, hỏi tên mẫu hoặc SKU. Bỏ qua công cụ tra giá, danh mục và tồn kho khi tra kế hoạch nhập. Trả lời một câu tự nhiên về trạng thái kế hoạch của đúng mẫu, màu và size, không đọc tên trường hay mã trạng thái của công cụ. Ví dụ {co_ke_hoach}: "Dạ, mẫu này đang có kế hoạch nhập hàng ạ." {bao_mat} Bỏ qua các chi tiết này khi khách hỏi kèm và chỉ trả trạng thái kế hoạch, không giải thích chính sách. Nếu khách chỉ hỏi ngày về, nói hiện chưa có ngày dự kiến được xác nhận.`,
		fixedText("tra_moi_ve", "Lệnh tra hàng mới về", `lookup_incoming_stock mode="recently_received"`),
		fixedText("vi_du_loai", "Tham số của ví dụ", `dùng category="túi"`),
		fixedText("tham_so", "Cách truyền mã, tên dòng, loại hàng", "Dùng sku cho mã chính xác (ví dụ SP457996), line_name cho tên dòng chính xác. Tự xác định loại hàng, thuộc tính và số ngày theo câu khách, không biến mã thành category."),
		fixedText("khong_hua_anh", "Hệ thống tự chọn và gửi ảnh", "Không tự chọn mã ảnh, không báo đã gửi, không hứa đủ ảnh mọi mẫu."),
		fixedText("tra_ca_hai", "Lệnh tra cả hàng đã về và sắp về", `dùng mode="all", tách recently_received và planned`),
		fixedText("mau_da_ve", "Mẫu nào trong kết quả là hàng đã về", "có trong recently_received"),
		fixedText("con_hang", "Mẫu nào còn hàng, mẫu nào chưa rõ", "in_stock=true. Thiếu in_stock là chưa rõ tồn."),
		fixedText("gui_anh", "Dấu hiệu để hệ thống gửi ảnh", "lần tra gần nhất có photo_count > 0, ghi đúng một dòng [RECENT_ARRIVAL_IMAGES] cuối phản hồi để hệ thống chọn ảnh theo quyền."),
		fixedText("khong_co_anh", "Kết quả không có ảnh", "mà photo_count=0"),
		fixedText("con_nua", "Kết quả bị cắt bớt", "Nếu truncated=true"),
		fixedText("tra_sap_ve", "Lệnh tra hàng sắp về", `lookup_incoming_stock với mode="planned" (mặc định), dùng sku hoặc line_name`),
		fixedText("co_ke_hoach", "Kết quả có kế hoạch nhập", "khi incoming_status=planned"),
		fixedText("bao_mat", "Thông tin nhập hàng không được nói với khách", "Tuyệt đối không cung cấp tên, mã hay bất kỳ thông tin nào về nhà cung cấp, thông tin đơn mua nội bộ, giá hoặc ngày dự kiến."),
	),
	toolText(PromptToolProductByImage, "search_product_by_image", "Tìm sản phẩm bằng ảnh",
		"Nhận diện sản phẩm từ ảnh trong cuộc chat.",
		`Tìm sản phẩm hoặc dòng hàng trong catalog từ ảnh khách hoặc nhân viên đã gửi. Chỉ dùng khi cần nhận diện sản phẩm để trả lời. {ma_anh} Bỏ qua khi chỉ cần đọc nội dung, xem tình trạng, ghi nhận hoặc lưu ảnh. {ket_qua}`,
		fixedText("ma_anh", "Cách chỉ định ảnh", "image_ref là mã ảnh trong danh sách của lượt hiện tại."),
		fixedText("ket_qua", "Kết quả gồm gì, chưa xác minh điều gì", "Kết quả là ứng viên tương tự, có mã cha để tra biến thể cả dòng qua search_product_variants khi cần; kết quả không xác minh size hay tồn."),
	),
	toolText(PromptToolPromotionsStaff, "lookup_b2b_promotions", "Khuyến mãi B2B: khi nhân viên hỏi",
		"Khi nhân viên hỏi khuyến mãi. Nối sau prompt Tra cứu khuyến mãi B2B.",
		`Khi nhân viên whitelist hỏi danh sách chung các CTKM đang chạy trên Web Dealer, kể cả hỏi “toàn bộ” hoặc “toàn bộ khách hàng”, gọi ngay lookup_b2b_promotions {tra_danh_sach} Mỗi chương trình dùng một dòng ngắn. Nếu chưa lấy được hết các trang hoặc danh sách dài hơn một tin nhắn, ghi tổng số và số mục liệt kê ở đầu câu trả lời rồi đề nghị cho xem tiếp. Nêu tên, mã, hạn và phạm vi {pham_vi}. Nếu người hỏi chỉ muốn CTKM áp dụng cho mọi đại lý, chỉ liệt kê {moi_dai_ly}. Kết quả danh sách không xác nhận quyền hưởng của một đại lý cụ thể.
Khi nhân viên muốn xem chi tiết, thể lệ hoặc điều kiện của một CTKM Web Dealer mà không nêu đại lý cụ thể (vd. “chi tiết 1” sau danh sách, hoặc trả lời “tất cả”), gọi lookup_b2b_promotions {tra_chi_tiet} và không hỏi mã khách. Nêu điều kiện, mức giảm hoặc quà, SKU áp dụng, hạn và phạm vi đối tượng. Nếu nhân viên đưa SKU và số lượng hoặc giá trị đơn mà không có mã khách, {uoc_tinh} để ước tính bậc đạt chung.
Chỉ hỏi mã khách khi yêu cầu là kiểm tra ưu đãi của một đại lý cụ thể và chưa có mã. Nếu đã có tên đại lý, xác minh mã bằng công cụ tra khách hàng. Với lượt tra riêng đại lý, {rieng_dai_ly} trong phạm vi được phép. Nếu chỉ hỏi danh sách chung mà chưa nêu kênh, hỏi kênh cần xem. Với yêu cầu xem danh sách chung của Mini App, giải thích {mini_app}.`,
		fixedText("tra_danh_sach", "Lệnh lấy danh sách chung và lấy trang tiếp", "với source=web_dealer, list_current=true, bỏ trống customer_code, items và subtotal_vnd. Khi hỏi toàn bộ, bỏ trống search. Nếu kết quả có next_offset, gọi tiếp cùng tham số và truyền catalog_offset bằng next_offset cho đến hết."),
		fixedText("pham_vi", "Trường cho biết phạm vi áp dụng", "từ all_customers: true là áp dụng cho tất cả đại lý đã xác minh, false là giới hạn đối tượng"),
		fixedText("moi_dai_ly", "Chương trình áp dụng mọi đại lý", "các mục all_customers=true"),
		fixedText("tra_chi_tiet", "Lệnh xem chi tiết một chương trình", "với source=web_dealer, list_current=true, details=true, search là mã CTKM (hoặc tên nếu chưa có mã)"),
		fixedText("uoc_tinh", "Tham số ước tính bậc", "truyền thêm items hoặc subtotal_vnd cùng details=true"),
		fixedText("rieng_dai_ly", "Tham số tra riêng một đại lý", "bỏ list_current và truyền customer_code"),
		fixedText("mini_app", "Giới hạn hiện tại của Mini App", "hiện chỉ tra được theo đại lý cụ thể"),
	),
	toolText(PromptToolPromotionsPublic, "lookup_b2b_promotions", "Khuyến mãi B2B: khi khách hỏi",
		"Khi khách hỏi khuyến mãi. Nối sau prompt Tra cứu khuyến mãi B2B.",
		`Khi khách hỏi khuyến mãi, gọi lookup_b2b_promotions ngay. Nếu khách chưa nêu mã đại lý cụ thể, {ma_da_lien_ket} Nếu khách chỉ rõ mã, {kiem_tra_quyen} Khi công cụ báo nhiều mã đã liên kết, hỏi khách đang đặt cho mã nào. Khi chưa xác minh được mã, hướng dẫn khách liên kết mã hoặc đề nghị nhân viên hỗ trợ.`,
		fixedText("ma_da_lien_ket", "Cách dùng mã đã liên kết", "bỏ trống customer_code để công cụ tự dùng mã đã liên kết của cuộc trò chuyện."),
		fixedText("kiem_tra_quyen", "Cách kiểm tra mã khách nêu", "truyền mã đó để công cụ kiểm tra quyền."),
	),

	toolText(PromptToolFindCustomer, "find_customer", "Tìm khách hàng",
		"Tìm thông tin khách hàng.",
		`Tra thông tin khách hàng theo tên hoặc mã trong phạm vi được phép.`),
	toolText(PromptToolLookupOrder, "lookup_order", "Tra đơn hàng",
		"Tra đơn, tra đơn chưa đi và lọc theo ngày. Cách trình bày kết quả nằm ở prompt Tra đơn hàng và trạng thái giao hàng."+toolOrdersFirst,
		`Tra đơn trong phạm vi được phép. Khi khách hỏi còn đơn nào chưa đi/chưa gửi/chưa xuất phát hoặc chờ giao, {loc_chua_di} {ma_khach}, dùng khi khách chỉ rõ chi nhánh hoặc nhân viên tra đơn chưa đi theo khách. Chỉ {loc_ngay} khi người nhắn yêu cầu lọc ngày tạo đơn {gioi_han_ngay}. {tim_kiem} Câu hỏi chung về đơn phát sinh không có ngày hoặc mã đơn {don_hom_nay}. {ket_qua}`,
		fixedText("loc_chua_di", "Bộ lọc đơn chưa đi", "truyền status_filter=not_dispatched, để trống search và partner_id. Chế độ này tra cả đơn cũ đang chờ xử lý hoặc chờ giao, bao gồm đơn chưa duyệt, và loại đơn đang giao, hoàn thành, đã hủy."),
		fixedText("ma_khach", "Tham số mã khách", "customer_code là mã tài khoản cụ thể đã được cấp quyền"),
		fixedText("loc_ngay", "Tham số ngày", "truyền from_date và to_date theo YYYY-MM-DD"),
		fixedText("gioi_han_ngay", "Giới hạn khoảng ngày", "theo giờ Việt Nam, gồm hai đầu mốc và tối đa 31 ngày mỗi lần"),
		fixedText("tim_kiem", "Cách truyền mã đơn, tên khách", "Dùng search cho mã đơn, tên/mã khách khi là nhân viên, hoặc cách tra cũ."),
		fixedText("don_hom_nay", "Cách xem đơn hôm nay", "dùng search ‘đơn hàng’ để xem đơn tạo hôm nay"),
		fixedText("ket_qua", "Kết quả có thêm gì", "Kết quả có ngày hẹn giao khi ERP có dữ liệu."),
	),
	toolText(PromptToolLookupDebt, "lookup_debt", "Tra công nợ theo kỳ",
		"Tra công nợ theo kỳ. Cách trả lời nằm ở prompt Tra cứu công nợ."+toolDebtFirst,
		`Tra công nợ theo kỳ và khách hàng trong phạm vi được phép.`),
	toolText(PromptToolCustomerDebt, "lookup_customer_debt", "Tra công nợ đến hạn (nhân viên)",
		toolForStaff+"tra khoản đến hạn của một khách. Cách trả lời nằm ở prompt Tra cứu công nợ."+toolDebtFirst,
		`Tra {ket_qua} của đúng một tài khoản. Truyền mã khách Cloudify chính xác từ ngữ cảnh hoặc find_customer. Chỉ báo số theo mốc ngày trong kết quả.`,
		fixedText("ket_qua", "Các số trong kết quả", "công nợ cuối kỳ hiện tại (closing_balance), khoản sắp đến hạn gần nhất (next_due_amount, next_due_date), số đã đến hạn hôm nay, quá hạn và chưa rõ hạn"),
	),
	toolText(PromptToolCustomerDebtPublic, "lookup_customer_debt", "Tra công nợ đến hạn (khách hàng)",
		toolForCustomer+"tra khoản đến hạn của chính họ. Cách trả lời nằm ở prompt Tra cứu công nợ."+toolDebtFirst,
		`Tra công nợ hiện tại của các mã khách đã xác thực trong phiên: {ket_qua}. {tham_so} Chỉ báo số theo mốc ngày trong kết quả. {khong_co_du_lieu}`,
		fixedText("khong_co_du_lieu", "Không có dữ liệu không có nghĩa là hết nợ", "Nếu không có dữ liệu trong phạm vi báo cáo, không khẳng định khách hết nợ."),
		fixedText("ket_qua", "Các số trong kết quả", "công nợ cuối kỳ (closing_balance), khoản sắp đến hạn gần nhất (next_due_amount, next_due_date), đến hạn hôm nay và quá hạn"),
		fixedText("tham_so", "Cách gọi", "Gọi không tham số."),
	),
	toolText(PromptToolDebtReminder, "draft_debt_reminder", "Soạn lời nhắc công nợ",
		"Soạn nháp nhắc nợ cho nhân viên. Mẫu tin nằm trong Tác vụ AI.",
		`Soạn bản nháp nhắc công nợ của đúng một khách bằng mẫu đã cấu hình trong Tác vụ AI và số liệu mới nhất Cloudify. Truyền mã khách chính xác. Trả lời nhân viên bằng bản nháp và hướng dẫn xem trước, gửi kèm Excel tại tác vụ Báo cáo công nợ. {chua_gui}`,
		fixedText("chua_gui", "Công cụ chỉ soạn, chưa gửi", "Không nói đã gửi."),
	),
	toolText(PromptToolKiotVietReconcile, "reconcile_kiotviet_invoices", "Đối soát đơn KiotViet",
		"Đối soát hóa đơn KiotViet cho khách và cách báo kết quả.",
		`Đối soát hóa đơn KiotViet trong chi nhánh đã gán cho khách hàng được xác thực và có nhãn Cần quản lý. {tham_so} Luôn tra lại cho lượt hiện tại và chỉ báo số liệu trả về. Thiếu số liệu thì nói rõ. {con_nua}, báo kết quả chưa đầy đủ và đề nghị thu hẹp khoảng ngày.`,
		fixedText("tham_so", "Cách tra theo mã hoặc theo ngày, giới hạn ngày", "Dùng invoice_code khi khách đưa mã hóa đơn, hoặc from_date/to_date theo YYYY-MM-DD cho tối đa 31 ngày. Nếu không có tham số, tra 7 ngày gần nhất."),
		fixedText("con_nua", "Kết quả bị cắt bớt", "Khi truncated=true"),
	),
	toolText(PromptToolReconSummary, "lookup_reconciliation_summary", "Tra kỳ đối soát",
		"Đọc số liệu đối soát để trả lời khách.",
		`Đọc các chỉ tiêu tổng quan được phép dùng để trả lời câu hỏi về một kỳ đối soát. Dùng khi khách hỏi số tiền, số liệu hoặc nội dung đối soát.`),
	toolText(PromptToolReconSend, "send_reconciliation_statement", "Gửi file đối soát",
		"Gửi PDF đối soát cho khách.",
		`Gửi PDF đối soát vào cuộc trò chuyện đang yêu cầu. Dùng khi khách muốn nhận file. {tu_kiem_tra}`,
		fixedText("tu_kiem_tra", "Điều công cụ tự kiểm tra", "Công cụ tự kiểm tra khách, nhóm và nơi nhận."),
	),

	toolText(PromptToolCartUpdate, "order_cart_update", "Thêm, sửa giỏ hàng",
		"Ghi món khách đặt vào giỏ.",
		`Ghi giỏ hàng của cuộc chat khi người dùng đặt hàng hoặc sửa đơn đang lên: thêm sản phẩm, đổi số lượng, bỏ sản phẩm, trả lời câu hỏi chọn sản phẩm. Gửi mọi sản phẩm của một tin nhắn trong một lần gọi. {ket_qua}`,
		fixedText("ket_qua", "Kết quả gồm gì, giá lấy từ đâu", "Kết quả trả về cả giỏ: stage (needs_choice, stock_short, ready, empty), lines, pending (câu cần hỏi người dùng, có options đánh số), changes, problems. Giá do hệ thống lấy từ ERP."),
	),
	toolText(PromptToolCartView, "order_cart_view", "Xem giỏ hàng",
		"Xem lại giỏ hàng đang lên.",
		`Xem giỏ hàng đang lên của cuộc chat (sản phẩm, số lượng, câu hỏi đang chờ, tạm tính).`),
	toolText(PromptToolCartCheckout, "order_cart_checkout", "Chốt đơn từ giỏ",
		"Gửi bản xác nhận để khách chốt giỏ.",
		`Kiểm tra ý định chốt cả giỏ từ tin nhắn thật của khách. Gọi khi khách nói gom xong, làm rõ mục chờ sau khi đã yêu cầu chốt, hoặc dặn khoan chốt giỏ đang chờ làm rõ. Có mục chưa rõ thì hỏi gộp trước khi gửi bản xác nhận. {xac_nhan}`,
		fixedText("xac_nhan", "Chỉ ghi ERP sau khi khách xác nhận, và cách trả lời khi hệ thống đã gửi bản xác nhận", "Hệ thống chỉ ghi ERP sau khi chính khách xác nhận bản đã nhận. "+toolRichMessage+" Không tự báo đơn đã được tạo."),
	),
	toolText(PromptToolCartClear, "order_cart_clear", "Xoá giỏ hàng",
		"Bỏ giỏ hàng đang lên.",
		`Huỷ giỏ hàng đang lên khi người dùng nói không đặt nữa.`),
	toolText(PromptToolOrderCreate, "draft_order_create", "Tạo đơn nháp (Zalo, bản cũ)",
		"Công cụ cũ, chỉ agent đã được cấp từ trước mới có. Agent mới đặt hàng qua giỏ.",
		`Tạo nháp đơn đặt hàng khi người dùng muốn đặt hàng. Khi khách chỉ rõ đơn muốn đặt thêm, {don_goc}. Trước đó phải xác định đúng SKU (màu, size) bằng search_product_variants. {ma_khach} {ban_nhap}`,
		fixedText("don_goc", "Tham số đơn gốc", "truyền parent_order_code"),
		fixedText("ma_khach", "Tham số mã khách, giá lấy từ đâu", "customer_code chỉ cần cho nhân viên đặt hộ khách; khách hàng tự đặt thì bỏ trống. Giá do hệ thống lấy từ ERP."),
		fixedText("ban_nhap", "Chỉ soạn nháp, ghi ERP khi có xác nhận", toolOrderDraftOnly),
	),
	toolText(PromptToolOrderUpdate, "draft_order_update", "Sửa đơn (Zalo)",
		"Soạn nháp sửa một đơn đã có.",
		`Tạo nháp sửa trực tiếp một đơn đặt hàng đã có khi khách muốn sửa đúng đơn đó (đổi số lượng, thêm hoặc bỏ dòng, thêm hoặc sửa ghi chú; nhân viên có thể đổi trạng thái). {dong_hang} Yêu cầu đặt thêm một đơn mới cùng mã gốc dùng order_cart_checkout {don_goc}. {ban_nhap}`,
		fixedText("dong_hang", "Cách truyền dòng hàng và ghi chú", toolOrderLines),
		fixedText("don_goc", "Tham số đơn gốc", "với parent_order_code"),
		fixedText("ban_nhap", "Chỉ soạn nháp, ghi ERP khi có xác nhận", toolOrderDraftOnly),
	),
	toolText(PromptToolOrderCancel, "draft_order_cancel", "Huỷ đơn (Zalo)",
		"Soạn nháp huỷ một đơn.",
		`Tạo nháp huỷ một đơn đặt hàng {cach_huy}. {ban_nhap}`,
		fixedText("cach_huy", "Huỷ là đổi trạng thái, không xoá", "(chuyển trạng thái sang Hủy, không xoá đơn)"),
		fixedText("ban_nhap", "Chỉ soạn nháp, ghi ERP khi có xác nhận", toolOrderDraftOnly),
	),
	toolText(PromptToolOrderApprove, "draft_order_approve", "Duyệt đơn đặt hàng",
		"Soạn việc duyệt đơn trên Cloudify cho nhân viên.",
		`Chỉ dùng khi nhân viên yêu cầu duyệt một đơn trên Cloudify. {ban_nhap}`,
		fixedText("ban_nhap", "Cách truyền mã đơn, chờ người yêu cầu xác nhận", toolApprovalDraft),
	),
	toolText(PromptToolOrderUnapprove, "draft_order_unapprove", "Huỷ duyệt đơn đặt hàng",
		"Soạn việc huỷ duyệt đơn trên Cloudify cho nhân viên.",
		`Chỉ dùng khi nhân viên yêu cầu hủy duyệt một đơn trên Cloudify để đưa về trạng thái chưa duyệt. {ban_nhap}`,
		fixedText("ban_nhap", "Cách truyền mã đơn, chờ người yêu cầu xác nhận", toolApprovalDraft),
	),

	toolText(PromptToolComplaintRecord, "complaint_record", "Ghi khiếu nại",
		"Ghi nhận khiếu nại của người đang chat.",
		`Ghi nhận vấn đề hoặc khiếu nại người đang chat báo (kể cả khi họ hỏi lại vấn đề cũ) để nhân viên xử lý. {ket_qua} {bao_mat}`,
		fixedText("ket_qua", "Hệ thống tự phân biệt vấn đề cũ, mới và các kết quả", "Hệ thống tự quyết định đây là vấn đề cũ hay mới và báo nhân viên. Kết quả: action là created (vấn đề mới), followup (vấn đề cũ đang xử lý) hoặc reopened (vấn đề đã xử lý nhưng vẫn còn)."),
		fixedText("bao_mat", "Không đưa mã hồ sơ cho khách", "Không bao giờ đưa mã hay số nào của hồ sơ cho khách."),
	),
	toolText(PromptToolEmailCustomer, "email_customer", "Soạn và gửi mail cho khách (chat Zalo của nhân viên)",
		"Soạn mail cho khách trong chat của nhân viên. Cách viết mail nằm ở prompt Soạn mail cho khách.",
		`Soạn và gửi mail cho một khách hàng theo yêu cầu của nhân viên đang nhắn. {tim_file} Link Google Drive nhân viên gửi thì {dua_link}, không cần tìm. {luu_nhap} Hệ thống tự hiện nguyên văn mail, file kèm và câu hỏi duyệt ngay dưới câu trả lời của bạn: bạn chỉ viết một câu ngắn, không chép lại mail. Muốn sửa thì gọi draft lại, bản mới thay bản cũ. {gui_hoac_huy}`,
		fixedText("tim_file", "Cách tìm file nhân viên gửi hoặc file trong Google Drive", "action=files: liệt kê file nhân viên đã gửi vào chat riêng này 24 giờ qua, gọi trước khi soạn mail có kèm file để lấy file_id. action=drive: tìm file theo query trong thư mục Google Drive công ty đã kết nối (catalogue, bảng giá, chính sách...) để kèm; chỉ thấy file người này được Google Drive cho xem."),
		fixedText("dua_link", "Cách kèm link Google Drive", "đưa thẳng vào file_ids"),
		fixedText("luu_nhap", "Chỉ lưu nháp, chưa gửi", "action=draft: lưu bản nháp, CHƯA gửi."),
		fixedText("gui_hoac_huy", "Chỉ gửi khi nhân viên đồng ý, các kết quả, cách huỷ và nơi lấy địa chỉ nhận", "action=send: gửi bản nháp email_id, chỉ khi nhân viên đồng ý ở tin nhắn SAU tin đã soạn. status=sent là đã gửi; failed là chắc chắn chưa gửi, kèm reason; unconfirmed là chưa rõ, không gửi lại. action=cancel: bỏ bản nháp khi nhân viên không muốn gửi nữa. Địa chỉ nhận do hệ thống lấy từ email của khách trên ERP, không nhận địa chỉ người khác đưa vào."),
	),
	toolText(PromptToolMessageCustomer, "message_customer", "Gửi và hẹn giờ gửi tin nhắn (chat Zalo của nhân viên)",
		"Khi nhân viên nhờ bot gửi hộ một tin nhắn cho ai đó, ngay hoặc vào giờ họ hẹn. Chỉ có với nhân viên được trả lời khách ở trang Tin nhắn.",
		`Gửi ngay hoặc hẹn giờ gửi một tin nhắn cho một người hay một nhóm, thay nhân viên đang nhắn và ghi tên họ. Dùng khi họ nhờ chính bạn gửi tin; cần một đồng nghiệp làm việc gì đó và theo dõi tới khi xong thì mới là giao việc. {noi_nhan} {tim} {soan} {gio} {doi_huy} Hệ thống tự hiện tin, nơi nhận, giờ gửi và câu hỏi duyệt ngay dưới câu trả lời của bạn: bạn chỉ viết một câu ngắn, không chép lại tin. {gui_hoac_bo}`,
		fixedText("noi_nhan", "Gửi được tới đâu", "Người nhận là hội thoại có ở trang Tin nhắn, không phải danh sách nhân viên được giao việc. Tin đi từ tài khoản của chính hội thoại đó: Zalo riêng của người đang nhắn, Zalo công ty (cần thêm quyền Nhắn bằng Zalo công ty) hoặc trang của kênh khác; không gửi được bằng Zalo riêng của đồng nghiệp. Chỉ gửi chữ, không kèm file hay ảnh."),
		fixedText("tim", "Cách tìm người nhận", "action=find: tìm hội thoại theo tên khách hoặc tên nhóm trong query, lấy conversation_id. Nhiều hội thoại cùng tên thì nêu tên và kênh rồi hỏi gửi vào đâu, không tự đoán; không thấy thì nói là người đó chưa có hội thoại ở trang Tin nhắn."),
		fixedText("soan", "Chỉ lưu nháp, chưa gửi", "action=draft: lưu bản nháp với conversation_id và text, CHƯA gửi. Họ nhờ gửi một tin đã có trong chat này (\"gửi tin này\", \"gửi nội dung trên\": tin họ trích dẫn, tin bạn hay họ đã nhắn) thì truyền source_id thay cho text, không chép lại và không hỏi lại nội dung: ứng dụng tự lấy đủ nguyên văn tin gốc. source_id là mã tin gốc trong <tin_duoc_tra_loi>, hoặc lấy trong sources của kết quả find và scheduled. Họ trích dẫn đúng tin đó thì gửi nguyên như vậy. Họ không trích dẫn mà tin bạn đã nhắn có câu mở đầu hay câu hỏi dành cho chính họ thì bỏ source_id, chỉ viết phần cần gửi vào text; muốn sửa lời hay gửi một phần cũng vậy. Họ chỉ nhắn một mẩu trả lời (\"gửi đi\", một cái tên, một giờ) mà bạn không thấy câu hỏi trước đó thì gọi find và đọc sources rồi mới hỏi lại. Tin gốc quá dài thì phần duyệt chỉ hiện đoạn đầu, đoạn cuối và số ký tự, khi gửi vẫn đủ. Sửa thì gọi draft lại với đủ nội dung, bản mới thay bản cũ. Họ vừa đồng ý bản trước vừa nhờ tin mới thì gọi send cho bản trước rồi mới draft."),
		fixedText("gio", "Cách hẹn giờ", "Họ nêu giờ gửi thì bắt buộc truyền send_at (YYYY-MM-DD HH:MM theo giờ công ty, trong 30 ngày tới; giờ hiện tại là now trong kết quả find và scheduled), không được bỏ qua. Giờ chưa rõ (\"lát nữa\", \"chiều mai\") thì hỏi lại trước. Không nêu giờ thì bỏ trống: tin đi ngay khi họ đồng ý. Đến giờ ứng dụng tự gửi đúng nguyên văn, kể cả khi khách đã nhắn thêm. Không hẹn lặp lại được."),
		fixedText("doi_huy", "Đổi hoặc hủy tin đã hẹn", "action=scheduled: các tin chính họ đã hẹn và chưa gửi, kèm scheduled_id. Đổi giờ hay nội dung: draft với replaces là scheduled_id và chỉ phần cần đổi; muốn tin đó đi ngay thì thêm send_now=true. Hủy: action=cancel với scheduled_id. Cả hai cũng chờ họ đồng ý. Tin đã gửi không thu hồi được."),
		fixedText("gui_hoac_bo", "Chỉ làm khi nhân viên đồng ý, các kết quả và cách bỏ bản nháp", "action=send: thực hiện bản nháp draft_id, chỉ khi nhân viên đồng ý ở tin nhắn SAU tin đã soạn. status=sent là đã xong, nói đúng theo result; failed là chắc chắn chưa làm, kèm reason; unconfirmed là chưa rõ, không làm lại. action=discard: bỏ bản nháp khi họ không muốn nữa."),
	),

	toolText(PromptToolSalesOffer, "sales_mission_offer", "Nhiệm vụ bán hàng: hỏi giá được chào",
		"Hỏi hệ thống trước lúc giảm giá cho khách.",
		`Nhiệm vụ bán hàng: hỏi hệ thống trước khi chào khách một mức giá thấp hơn giá đang chào, và ghi lại giá khách trả. {tham_so} {duoc_chao}`,
		fixedText("tham_so", "Cách truyền giá", "price là giá mỗi đơn vị bạn định chào (VNĐ, ví dụ 1650000). customer_price là giá mỗi đơn vị khách vừa trả."),
		fixedText("duoc_chao", "Giá nào được nói với khách", "allowed=true thì được nói giá đó với khách; allowed=false thì không nói giá đó và làm theo message."),
	),
	toolText(PromptToolSalesClose, "sales_mission_close", "Nhiệm vụ bán hàng: kết thúc",
		"Kết thúc một nhiệm vụ bán hàng.",
		`Kết thúc nhiệm vụ bán hàng khi đã rõ kết quả. {dong_y} khi khách đồng ý rõ ràng {gia_so_luong} {tu_choi} khi khách từ chối dứt khoát. {can_quan_ly} khi cần người phụ trách. {ghi_chu}`,
		fixedText("dong_y", "Mã kết quả khách đồng ý", "outcome=agreed"),
		fixedText("gia_so_luong", "Cách truyền giá, số lượng và việc hệ thống tự làm", "giá (price, VNĐ mỗi đơn vị) và số lượng (quantity): hệ thống tự gửi bản xác nhận đơn cho khách hoặc báo quản lý. Lô theo cả dòng mà khách chỉ lấy một phần thì truyền items (từng mã và số lượng khách lấy); lấy cả lô thì bỏ items."),
		fixedText("tu_choi", "Mã kết quả khách từ chối", "outcome=declined"),
		fixedText("can_quan_ly", "Mã kết quả cần quản lý", "outcome=needs_manager"),
		fixedText("ghi_chu", "Ghi chú cho quản lý và cách trả lời khi hệ thống đã gửi bản xác nhận", "note là tóm tắt ngắn cho quản lý. "+toolRichMessage+" Không tự báo đơn đã được tạo."),
	),
	toolText(PromptToolSalesAsk, "sales_mission_ask_manager", "Nhiệm vụ bán hàng: xin ý kiến người phụ trách",
		"Xin ý kiến người phụ trách trong lúc đàm phán.",
		`Nhiệm vụ bán hàng: nhắn người phụ trách xin ý kiến khi khách đòi giá hoặc điều kiện bạn không được tự quyết. {tham_so} Sau khi hỏi, nói khách chờ một chút; {sau_do}`,
		fixedText("tham_so", "Cách truyền câu hỏi và giá", "question là câu hỏi ngắn, đủ ý (khách muốn gì, đổi lại khách cam kết gì). price là giá mỗi đơn vị khách đòi nếu có (VNĐ)."),
		fixedText("sau_do", "Việc hệ thống tự làm khi có trả lời", "khi người phụ trách trả lời, hệ thống tự nhắn tiếp cho khách. Mỗi lúc chỉ một câu hỏi chờ."),
	),
}
