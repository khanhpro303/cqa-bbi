package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/reconciliation"
	"github.com/vietbui/chat-quality-agent/sepay"
)

type erpMCPTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	resource    string
}

func newERPMCPTool(name, description, resource string, required []string, fields ...string) erpMCPTool {
	properties := make(map[string]any, len(fields))
	for _, field := range fields {
		typ := "string"
		switch field {
		case "limit", "requested_quantity", "days":
			typ = "integer"
		case "exact_web_name", "include_stock":
			typ = "boolean"
		}
		properties[field] = gin.H{"type": typ}
	}
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return erpMCPTool{Name: name, Description: description, resource: resource, InputSchema: schema}
}

const erpLookupToolInstruction = " Khi lookup_outcome=no_visible_match, dừng tra mục đó. Nếu lượt Zalo có hướng dẫn tiếp nhận nhu cầu hàng hóa, dùng định dạng bàn giao của lượt; nếu không, dùng customer_message theo nội dung khách hỏi. Không yêu cầu gửi lại mã hoặc ảnh, không tra lại qua search_knowledge. Kết quả này không xác nhận tồn kho hay sự tồn tại của sản phẩm."
const erpVariantToolDescription = "Tra các biến thể trong một dòng đã xác định bằng parent_code. Với phụ kiện trong mã cha dùng chung nhiều mẫu, dùng search là tên phụ kiện và mã mẫu, ví dụ mái che MX436. Tool lọc trên Tên SKU và trả tên đầy đủ trong sku_name. Khi tra theo đúng tên dòng web, gửi search là tên dòng đó cùng exact_web_name=true. Dùng include_stock=true khi hỏi tồn. Điền color, size và brand theo thuộc tính khách yêu cầu."

var erpMCPTools = []erpMCPTool{
	promotionMCPTool(),
	catalogImageMCPTool(),
	customerDebtLookupTool(),
	customerDebtReminderTool(),
	kiotVietReconcileMCPTool(),
	newERPMCPTool("search_products", "Tìm dòng, mã cha và giá. search là tên hoặc mã khách hỏi. Chọn intent=price (giá), stock (tồn), sku (mã SKU) hoặc price_stock (cả giá và tồn). Tool này không trả tồn kho. Nếu cần tồn theo màu hay size, lấy mã cha rồi gọi search_product_variants với include_stock=true."+erpLookupToolInstruction, "products", []string{"search"}, "search", "limit", "intent", "exact_web_name", "color", "size", "brand", "parent_code"),
	newERPMCPTool("search_product_variants", erpVariantToolDescription+" include_stock đính kèm tồn khả dụng 1.KHO-TONG khi tra được. Biến thể thiếu ton_kho chưa có kết quả tồn."+erpLookupToolInstruction, "product_variants", []string{"parent_code"}, "search", "parent_code", "limit", "color", "size", "brand", "include_stock", "exact_web_name"),
	newERPMCPTool("inventory_by_sku", "Tra tồn khả dụng 1.KHO-TONG của MỘT biến thể. Khi khách đã cho biết số lượng cần mua, truyền requested_quantity để chỉ nhận trạng thái sufficient, insufficient hoặc unconfirmed; không suy ra hay nêu số tồn thực tế. Khi chỉ có tên dòng và thuộc tính màu/size, dùng search cùng exact_web_name=true và color/size/brand để phân giải đúng một SKU. Hỏi tồn của cả dòng thì dùng inventory_by_line."+erpLookupToolInstruction, "inventory", nil, "sku", "search", "limit", "parent_code", "exact_web_name", "color", "size", "brand", "requested_quantity"),
	newERPMCPTool("inventory_by_line", "Cộng tồn khả dụng 1.KHO-TONG của các SKU được phép xem thuộc dòng đã xác nhận (line_name là web_name chính xác, ví dụ LS2 FF818). Nếu tên còn mơ hồ, dùng search_products trước."+erpLookupToolInstruction, "inventory", []string{"line_name"}, "line_name"),
	newERPMCPTool(engine.ToolLookupIncomingStock, "Chọn đúng một trong sku, line_name (tên dòng chính xác) hoặc category (loại hàng, chỉ cho recently_received/all). Riêng recently_received có thể bỏ bộ lọc khi hỏi chung hàng mới về. Có thể lọc brand, color, size theo dòng hoặc loại. days là số ngày tra phiếu nhập, 1–31, mặc định 14. "+engine.IncomingStockGuard, "inventory", nil, "sku", "line_name", "color", "size", "brand", "mode", "category", "days"),
	newERPMCPTool("find_customer", "Tra thông tin khách hàng theo tên hoặc mã trong phạm vi được phép.", "customers", nil, "search", "limit", "partner_id"),
	newERPMCPTool("lookup_order", "Tra đơn trong phạm vi được phép. Khi khách hỏi còn đơn nào chưa đi/chưa gửi/chưa xuất phát hoặc chờ giao, truyền status_filter=not_dispatched, để trống search và partner_id. Chế độ này tra cả đơn cũ đang chờ xử lý hoặc chờ giao, bao gồm đơn chưa duyệt, và loại đơn đang giao, hoàn thành, đã hủy. customer_code là mã tài khoản cụ thể đã được cấp quyền, dùng khi khách chỉ rõ chi nhánh hoặc nhân viên tra đơn chưa đi theo khách. Chỉ truyền from_date và to_date theo YYYY-MM-DD khi người nhắn yêu cầu lọc ngày tạo đơn theo giờ Việt Nam, gồm hai đầu mốc và tối đa 31 ngày mỗi lần. Dùng search cho mã đơn, tên/mã khách khi là nhân viên, hoặc cách tra cũ. Câu hỏi chung về đơn phát sinh không có ngày hoặc mã đơn dùng search ‘đơn hàng’ để xem đơn tạo hôm nay. Kết quả có ngày hẹn giao khi ERP có dữ liệu.", "orders", nil, "search", "limit", "partner_id", "from_date", "to_date", "customer_code", "status_filter"),
	newERPMCPTool("lookup_debt", "Tra công nợ theo kỳ và khách hàng trong phạm vi được phép.", "debt", nil, "search", "limit", "partner_id"),
}

func erpMCPToolsForAgent(agentType string) []erpMCPTool {
	tools := append([]erpMCPTool{}, erpMCPTools...)
	if agentType == "private" {
		return slices.DeleteFunc(tools, isKiotVietReconcileTool)
	}
	tools = slices.DeleteFunc(tools, func(tool erpMCPTool) bool { return tool.Name == agents.ToolDraftDebtReminder })
	for i := range tools {
		switch tools[i].Name {
		case agents.ToolLookupCustomerDebt:
			tools[i] = customerDebtPublicLookupTool()
		case "search_product_variants":
			tools[i].Description = erpVariantToolDescription + " include_stock đính kèm trạng thái còn hàng/hết hàng (in_stock, stock_status) tại 1.KHO-TONG khi tra được. Biến thể thiếu trạng thái tồn chưa có kết quả tồn." + erpLookupToolInstruction
		case "inventory_by_sku":
			tools[i].Description = "Kiểm tra tồn tại 1.KHO-TONG của MỘT biến thể mà không nêu số tồn. Nếu khách hỏi còn bao nhiêu, hỏi họ cần mấy cái. Khi khách trả lời số lượng, gọi lại đúng mẫu/màu/size với requested_quantity để nhận quantity_status=sufficient, insufficient hoặc unconfirmed. Dùng sku khi đã biết chính xác SKU; nếu dùng tên dòng, bắt buộc exact_web_name=true và truyền color/size/brand đã xác nhận để phân giải đúng một SKU." + erpLookupToolInstruction
		case "inventory_by_line":
			tools[i].Description = "Kiểm tra tình trạng còn hàng hay hết hàng tại 1.KHO-TONG của các SKU được phép xem thuộc dòng đã xác nhận (line_name là web_name chính xác, ví dụ LS2 FF818; trả in_stock, stock_status; không nêu số lượng tồn). Nếu tên còn mơ hồ, dùng search_products trước." + erpLookupToolInstruction
		}
	}
	return tools
}

// erpMCPListedTools is the tools/list answer before the turn's agent narrows
// it. A knowledge preview token (an unverified guest, or a verified customer
// while ERP is off) reads documents and any explicitly signed complaint or
// KiotViet capability.
func erpMCPListedTools(tenantID, agentType string, preview, personalComplaint bool) []erpMCPTool {
	if preview {
		tools := []erpMCPTool{knowledgeMCPTool(tenantID)}
		if agentType == agents.TierPublic {
			tools = append(tools, kiotVietReconcileMCPTool())
		}
		if personalComplaint {
			tools = append(tools, complaintMCPTool())
		}
		return tools
	}
	tools := append(erpMCPToolsForAgent(agentType), listedOrderTools()...)
	if agentType != agents.TierPrivate {
		tools = slices.DeleteFunc(tools, func(tool erpMCPTool) bool { return isOrderApprovalTool(tool.Name) })
	}
	if !hasPromotionSource(tenantID) {
		tools = slices.DeleteFunc(tools, func(tool erpMCPTool) bool { return tool.Name == agents.ToolB2BPromotions })
	} else {
		for i := range tools {
			if tools[i].Name == agents.ToolB2BPromotions {
				tools[i].Description = engine.PromotionAdvice(tenantID, agentType)
				break
			}
		}
	}
	tools = append(tools, knowledgeMCPTool(tenantID), complaintMCPTool())
	tools = append(tools, agentPlaybookMCPTool())
	tools = append(tools, recommendTools(tenantID)...)
	tools = append(tools, deliveryMCPTool(tenantID), paymentAccountMCPTool(tenantID))
	if shipmentToolVisible(tenantID) {
		tools = append(tools, shipmentMCPTool(tenantID))
		if agentType == agents.TierPrivate {
			tools = append(tools, shipmentStaffMCPTools(tenantID)...)
		}
	}
	return tools
}

// personalZaloRefusedTool identifies order tools that require an explicit
// group order scope on Personal Zalo.
func personalZaloRefusedTool(name string) bool {
	_, cart := findCartTool(name)
	_, order := findOrderTool(name)
	return cart || order
}

const erpMCPToolContextKey = "erp_mcp_tool"

func ERPMCP(c *gin.Context) {
	started := time.Now()
	// This endpoint serves stateless JSON responses. An SSE GET stream is optional.
	if c.Request.Method == http.MethodGet {
		c.Header("Allow", http.MethodPost)
		c.Status(http.StatusMethodNotAllowed)
		return
	}

	tenantID := c.Param("tenantId")
	token := c.GetHeader("X-Agent-Token")
	preview := strings.HasPrefix(token, knowledgePreviewTokenPrefix)
	// innerERPToken is the tenant's ERP token the server reads ERP with for
	// a caller that holds a per-turn credential (console, task run, in-app
	// chat).
	var innerERPToken string
	var agentType string
	var personalComplaint bool
	permissionToken := c.GetHeader("X-Permission-Token")
	if strings.HasPrefix(token, agentConsoleERPTokenPrefix) {
		innerERPToken = authorizeAgentConsoleERP(c.Request.Context(), tenantID, token, permissionToken)
		if innerERPToken != "" {
			agentType = agents.TierPublic
		}
	} else if strings.HasPrefix(token, agentTaskERPTokenPrefix) {
		agentType, innerERPToken = authorizeAgentTaskERP(c.Request.Context(), tenantID, token, permissionToken)
	} else if strings.HasPrefix(token, appChatERPTokenPrefix) {
		agentType, innerERPToken = authorizeAppChatERP(c.Request.Context(), tenantID, token, permissionToken)
	} else if preview {
		if cfg, err := config.Load(); err == nil {
			agentType = resolveKnowledgePreviewAgent(cfg.EncryptionKey, tenantID, token)
			if agentType != "" && permissionToken != "" {
				p, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
				personalComplaint = err == nil && p.TenantID == tenantID && p.AgentType == agentType &&
					p.PersonalZalo && p.Complaints && p.ComplaintTurnID != ""
			}
		}
	} else if token != "" {
		agentType = resolveAgentType(tenantID, token)
	}
	if agentType == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"jsonrpc": "2.0", "id": nil, "error": gin.H{"code": -32700, "message": "Invalid JSON"}})
		return
	}

	var timing *erpToolTiming
	var trace *agentConsoleToolTrace
	var session *mcpSessionCall
	var toolName, toolStatus string
	fail := func(code int, message string) {
		if timing != nil {
			timing.outcome = "invalid_request"
		}
		trace.record(toolName, "error", nil)
		session.failed(message)
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": req.ID, "error": gin.H{"code": code, "message": message}})
	}
	if req.Version != "2.0" || req.Method == "" {
		fail(-32600, "Invalid JSON-RPC request")
		return
	}
	if len(req.ID) == 0 {
		c.Status(http.StatusAccepted)
		return
	}

	var turn mcpTurn
	var callArgs map[string]json.RawMessage
	reply := func(result gin.H) {
		// A turn refused or not readable now gets its error alone: no
		// guide or memory rides on a tool it could not use.
		if req.Method == "tools/call" && toolStatus != "blocked" && !turn.invalid && !turn.unavailable {
			result = withJITGuides(c.Request.Context(), tenantID, agentType, permissionToken, turn.permissions, toolName, result)
			if failed, _ := result["isError"].(bool); !failed {
				result = withJITMemories(c.Request.Context(), permissionToken, turn.permissions, toolName, callArgs, result)
			}
		}
		if timing != nil {
			timing.outcome = "ok"
			if failed, _ := result["isError"].(bool); failed {
				timing.outcome = "error"
			}
		}
		trace.record(toolName, toolStatus, result)
		session.done(toolStatus, result)
		c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	// A turn that runs as a specialist agent carries the agent's tool list
	// in its signed permission token: list and serve only those tools.
	turn = verifiedMCPTurn(tenantID, agentType, permissionToken)
	if p := turn.permissions; p != nil && p.ZaloGroupID != "" && db.DB != nil && !p.DryRun {
		_, ok, err := liveZaloGroupGrant(c.Request.Context(), p, false)
		switch {
		case err != nil:
			log.Printf("[erp-mcp] group grant check failed for group %s: %v", p.ZaloGroupID, err)
			turn.unavailable = true
		case !ok:
			turn = mcpTurn{invalid: true}
		}
	}
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := params.ProtocolVersion
		switch version {
		case "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			version = "2025-03-26"
		}
		reply(gin.H{"protocolVersion": version, "capabilities": gin.H{"tools": gin.H{}}, "serverInfo": gin.H{"name": "CQA ERP", "version": "1.0.0"}})
	case "ping":
		reply(gin.H{})
	case "tools/list":
		listed := turn.filter(erpMCPListedTools(tenantID, agentType, preview, personalComplaint))
		// A preview credential lists the guide tool only when the signed grant
		// gives it to a concrete agent.
		if preview && turn.permissions != nil &&
			turn.permissions.AgentKey != "" && turn.permissions.AgentGuideID != "" &&
			turn.permissions.ToolAllowed(agents.ToolReadAgentPlaybook) {
			listed = append(listed, agentPlaybookMCPTool())
		}
		listed = append(listed, visibleSePayLangflowTools(c.Request.Context(), turn.permissions)...)
		listed = append(listed, visibleDongNghiepMCPTools(c.Request.Context(), tenantID, agentType, turn)...)
		listed = append(listed, visibleInternalGroupMCPTools(c.Request.Context(), tenantID, agentType, turn)...)
		listed = append(listed, visibleCustomerEmailMCPTools(c.Request.Context(), tenantID, agentType, turn)...)
		listed = append(listed, visibleAgentTaskMCPTools(turn)...)
		listed = append(listed, visibleAgentMemoryMCPTools(agentType, preview, turn)...)
		listed = append(listed, visibleAssistantMCPTools(agentType, turn)...)
		listed = append(listed, visibleSecondBrainMCPTools(agentType, turn)...)
		listed = append(listed, visibleAppReadMCPTools(c.Request.Context(), tenantID, agentType, turn)...)
		listed = append(listed, visibleChartMCPTools(turn)...)
		if turn.permissions != nil && !engine.IncomingStockToolAllowed(turn.permissions) {
			listed = slices.DeleteFunc(listed, func(tool erpMCPTool) bool { return tool.Name == engine.ToolLookupIncomingStock })
		}
		if turn.permissions != nil && slices.ContainsFunc(listed, func(tool erpMCPTool) bool { return isCustomerDebtTool(tool.Name) }) {
			erpActive := customerDebtERPActive(c.Request.Context(), tenantID, agentType)
			listed = slices.DeleteFunc(listed, func(tool erpMCPTool) bool {
				return isCustomerDebtTool(tool.Name) && (!erpActive || !customerDebtToolAllowed(turn.permissions, tool.Name))
			})
		}
		if slices.ContainsFunc(listed, isCatalogImageTool) && !catalogImageMCPVisible(c.Request.Context(), tenantID, turn.permissions) {
			listed = slices.DeleteFunc(listed, isCatalogImageTool)
		}
		if slices.ContainsFunc(listed, isKiotVietReconcileTool) &&
			((preview && turn.permissions == nil) || !kiotVietMCPVisible(c.Request.Context(), tenantID, agentType, turn.permissions)) {
			listed = slices.DeleteFunc(listed, isKiotVietReconcileTool)
		}
		if !preview && !turn.invalid && agentType == agents.TierPublic {
			discovery := turn.permissions == nil && reconciliation.Discoverable(tenantID)
			for _, tool := range reconciliationMCPTools() {
				if discovery || reconciliation.AvailableForTurn(c.Request.Context(), turn.permissions, tool.Name) {
					listed = append(listed, tool)
				}
			}
		}
		if !preview && !turn.invalid && agentType == agents.TierPublic {
			// A customer with a sales mission: the agent's mission tools.
			listed = append(listed, salesMissionToolsForTurn(c.Request.Context(), tenantID, turn.permissions)...)
		}
		reply(gin.H{"tools": listed})
	case "tools/call":
		var params struct {
			Name      string                     `json:"name"`
			Arguments map[string]json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			fail(-32602, "Invalid tool parameters")
			return
		}
		toolName, callArgs = params.Name, params.Arguments
		trace = agentConsoleTraceForTurn(turn.permissions)
		if !turn.invalid {
			session = startMCPSessionCall(c, tenantID, agentType, permissionToken, turn.permissions, params.Name, params.Arguments, started)
		}
		timing = startERPToolTiming(c, started, params.Name, "mcp", turn.permissions)
		if timing != nil {
			defer timing.log()
		}
		if sepay.IsTool(params.Name) || params.Name == agents.SePayReportTool {
			reply(handleSePayLangflowTool(c.Request.Context(), turn.permissions, params.Name, params.Arguments))
			return
		}
		if agents.ToolWrites(params.Name) && agents.SePayLangflowWritesBlocked(c.Request.Context(), turn.permissions) {
			reply(erpMCPResult([]byte(`{"error":"sepay_read_only","message":"Lượt tra cứu SePay chỉ được đọc dữ liệu và trả lời trong cuộc trò chuyện này."}`), true))
			return
		}
		if turn.unavailable {
			reply(erpMCPResult([]byte(`{"error":"tool_unavailable","message":"Chưa dùng được công cụ lúc này. Vui lòng thử lại sau."}`), true))
			return
		}
		if refusal := turn.refuse(params.Name); refusal != "" {
			toolStatus = "blocked"
			for _, tool := range erpMCPTools {
				if tool.Name == params.Name && !isKiotVietReconcileTool(tool) {
					engine.RecordZaloERPReadOutcome(c.Request.Context(), turn.permissions, tool.Name, params.Arguments, true)
					break
				}
			}
			reply(erpMCPResult([]byte(refusal), true))
			return
		}
		if p := turn.permissions; p != nil && p.AgentTaskID != "" {
			if perms := agents.CustomerDataPermissions(params.Name); len(perms) > 0 {
				// The task's tree is marked before the read, so colleagues
				// without the right to this data do not read it there.
				if err := (agenttask.Store{DB: db.DB}).NoteDataRead(c.Request.Context(), tenantID, p.AgentTaskID, perms); err != nil {
					log.Printf("[erp-mcp] task %s: mark %s data: %v", p.AgentTaskID, params.Name, err)
					reply(erpMCPResult([]byte(`{"error":"tool_unavailable","message":"Chưa dùng được công cụ lúc này. Vui lòng thử lại sau."}`), true))
					return
				}
				// No chat waits for it: its reports take no slot from the ones
				// a chat does wait for.
				c.Request = c.Request.WithContext(pkg.WithCloudifyBackground(c.Request.Context()))
			}
		}
		// The same tool in a staff member's own chat; on a task it is one of
		// the task tools below.
		if params.Name == agents.ToolEmailCustomer && (turn.permissions == nil || turn.permissions.AgentTaskID == "") {
			reply(handleCustomerEmailTool(c.Request.Context(), tenantID, agentType, turn.permissions, params.Arguments))
			return
		}
		if agenttask.IsTool(params.Name) {
			reply(handleAgentTaskMCPTool(c.Request.Context(), tenantID, turn.permissions, params.Name, params.Arguments))
			return
		}
		if params.Name == knowledgeMCPToolName {
			result := handleKnowledgeTool(c.Request.Context(), tenantID, agentType, turn.knowledgeTags(), params.Arguments)
			if result["isError"] == false && (!preview || turn.permissions != nil && turn.permissions.DryRun && !turn.permissions.PersonalZalo) {
				// A live OA guest uses a document-only preview credential, but
				// only a signed turn with a handover lookup ID gets a receipt.
				engine.RecordUnansweredLookup(c.Request.Context(), turn.permissions)
			}
			reply(result)
			return
		}
		if params.Name == agents.ToolReadAgentPlaybook {
			reply(handleAgentPlaybookTool(c.Request.Context(), tenantID, agentType, permissionToken, turn.permissions, params.Arguments))
			return
		}
		if agents.IsMemoryTool(params.Name) {
			reply(handleAgentMemoryTool(c.Request.Context(), tenantID, turn.permissions, params.Name, params.Arguments))
			return
		}
		if params.Name == agents.ToolAppRead {
			reply(handleAppReadTool(c.Request.Context(), tenantID, agentType, turn.permissions, params.Arguments))
			return
		}
		if params.Name == agents.ToolDrawChart {
			reply(handleChartTool(turn, params.Arguments))
			return
		}
		if agents.IsAssistantTool(params.Name) {
			reply(handleAssistantTool(c.Request.Context(), tenantID, agentType, turn.permissions, params.Name, params.Arguments))
			return
		}
		if agents.IsSecondBrainTool(params.Name) {
			reply(handleSecondBrainTool(c.Request.Context(), tenantID, agentType, turn.permissions, params.Name, params.Arguments))
			return
		}
		// Internal work is CQA's own data: like memory it needs the verified
		// staff turn, not the tenant's ERP. Its scope check refuses the rest.
		if isDongNghiepMCPTool(params.Name) {
			reply(handleDongNghiepMCPTool(c.Request.Context(), tenantID, agentType, turn.permissions, params.Name, params.Arguments))
			return
		}
		if isInternalGroupMCPTool(params.Name) {
			reply(handleInternalGroupMCPTool(c.Request.Context(), tenantID, agentType, turn.permissions, params.Name, params.Arguments))
			return
		}
		if params.Name == complaintMCPToolName && (!preview || personalComplaint) {
			reply(handleComplaintTool(c.Request.Context(), tenantID, agentType, permissionToken, params.Arguments))
			return
		}
		if params.Name == agents.ToolReconcileKiotVietInvoices {
			reply(handleKiotVietReconcileTool(c.Request.Context(), tenantID, agentType, turn.permissions, params.Arguments))
			return
		}
		if preview {
			fail(-32602, "Tool unavailable in knowledge preview")
			return
		}
		if isCustomerDebtTool(params.Name) {
			reply(handleCustomerDebtTool(c.Request.Context(), tenantID, turn.permissions, params.Name, params.Arguments))
			return
		}
		if isSalesMissionTool(params.Name) {
			if turn.permissions == nil || agentType != agents.TierPublic {
				reply(erpMCPResult([]byte(`{"error":"forbidden_token"}`), true))
				return
			}
			reply(handleSalesMissionTool(c.Request.Context(), tenantID, turn.permissions, params.Name, params.Arguments))
			return
		}
		if params.Name == reconciliation.ToolName || params.Name == reconciliation.SummaryToolName {
			reply(handleReconciliationMCPTool(c.Request.Context(), turn.permissions, params.Name, params.Arguments))
			return
		}
		if params.Name == agents.ToolSearchProductByImage {
			reply(handleCatalogImageTool(c.Request.Context(), turn.permissions, params.Arguments))
			return
		}
		if params.Name == agents.ToolB2BPromotions {
			reply(handlePromotionTool(c.Request.Context(), turn.permissions, params.Arguments))
			return
		}
		if params.Name == agents.ToolLookupDelivery {
			reply(redactOrderToolPrices(c.Request.Context(), turn.permissions,
				handleDeliveryTool(c.Request.Context(), tenantID, agentType, c.GetHeader("X-Permission-Token"), params.Arguments)))
			return
		}
		if params.Name == agents.ToolLookupShipment {
			reply(redactOrderToolPrices(c.Request.Context(), turn.permissions,
				handleShipmentTool(c.Request.Context(), tenantID, agentType, c.GetHeader("X-Permission-Token"), params.Arguments)))
			return
		}
		if isShipmentStaffTool(params.Name) {
			reply(handleShipmentStaffTool(c.Request.Context(), tenantID, turn.permissions, params.Name, params.Arguments))
			return
		}
		if params.Name == agents.ToolLookupPaymentAccount {
			reply(handlePaymentAccountTool(c.Request.Context(), tenantID, agentType, c.GetHeader("X-Permission-Token"), params.Arguments))
			return
		}
		if isRecommendTool(params.Name) {
			result := handleRecommendTool(c.Request.Context(), tenantID, agentType, c.GetHeader("X-Permission-Token"), params.Name, params.Arguments)
			if params.Name == "customer_purchase_history" {
				result = redactOrderToolPrices(c.Request.Context(), turn.permissions, result)
			}
			reply(result)
			return
		}
		if tool, ok := findCartTool(params.Name); ok {
			reply(handleCartTool(c.Request.Context(), tenantID, agentType, c.GetHeader("X-Permission-Token"), tool, params.Arguments))
			return
		}
		if tool, ok := findOrderTool(params.Name); ok {
			reply(handleOrderDraftTool(c.Request.Context(), tenantID, agentType, c.GetHeader("X-Permission-Token"), tool, params.Arguments))
			return
		}
		for _, tool := range erpMCPTools {
			if tool.Name != params.Name {
				continue
			}
			recentLookupID := ""
			if tool.Name == engine.ToolLookupIncomingStock {
				if raw, ok := params.Arguments["mode"]; ok {
					var mode string
					modeErr := json.Unmarshal(raw, &mode)
					if modeErr != nil || mode != "planned" {
						// Clear older photo candidates before validating the new
						// request. Its lookup ID prevents a slow older request from
						// writing after this one.
						if trace != nil {
							trace.receiptRead.Store(false)
						}
						recentLookupID = engine.BeginRecentArrivalLookup(c.Request.Context(), turn.permissions)
					}
				}
			}
			body, err := erpMCPQuery(tool, params.Arguments)
			if err != nil {
				fail(-32602, err.Error())
				return
			}
			permissionToken := c.GetHeader("X-Permission-Token")
			if permissionToken == "" {
				reply(erpMCPResult([]byte(`{"error":"forbidden_token"}`), true))
				return
			}

			rec := httptest.NewRecorder()
			query, _ := gin.CreateTestContext(rec)
			query.Params = c.Params
			readCtx, asked := withTaskQuestion(c.Request.Context(), turn.permissions)
			query.Request = c.Request.Clone(readCtx)
			if innerERPToken != "" {
				// The external caller only receives the signed per-turn token.
				query.Request.Header.Set("X-Agent-Token", innerERPToken)
			}
			query.Request.Body = io.NopCloser(bytes.NewReader(body))
			query.Request.ContentLength = int64(len(body))
			query.Set(erpMCPToolContextKey, tool.Name)
			query.Set(recentArrivalLookupIDKey, recentLookupID)
			ERPQuery(query)
			if question := asked.text(); question != "" {
				reply(taskQuestionResult(turn.permissions, tool.Name, question))
				return
			}
			if rec.Code >= 500 {
				reply(erpMCPResult([]byte(`{"error":"erp_data_unavailable","message":"Chưa thể lấy dữ liệu ERP. Vui lòng thử lại sau."}`), true))
				return
			}
			result := rec.Body.Bytes()
			switch rec.Code {
			case http.StatusForbidden:
				toolStatus = "blocked"
				engine.RecordZaloERPReadOutcome(c.Request.Context(), turn.permissions, tool.Name, params.Arguments, true)
			case http.StatusOK:
				result = describeERPProductLookup(tool.resource, result)
				if unresolvedERPProductResult(tool.resource, result) {
					engine.RecordZaloProductLookupMiss(c.Request.Context(), turn.permissions)
					recordUnansweredLookup(c.Request.Context(), tenantID, agentType, permissionToken)
				} else {
					engine.RecordZaloERPReadOutcome(c.Request.Context(), turn.permissions, tool.Name, params.Arguments, false)
				}
			}
			out := erpMCPResult(result, rec.Code >= 400)
			if tool.Name == agents.ToolLookupOrder {
				out = redactOrderToolPrices(c.Request.Context(), turn.permissions, out)
			}
			reply(out)
			return
		}
		fail(-32602, "Unknown ERP tool")
	default:
		fail(-32601, "Method not found")
	}
}

// Label an empty scoped read without checking the unrestricted catalog. The
// caller gets the same outcome for an unknown product and an excluded one.
func describeERPProductLookup(resource string, body []byte) []byte {
	if resource != "products" && resource != "product_variants" && resource != "inventory" {
		return body
	}
	var result struct {
		Status          string            `json:"status"`
		Data            []json.RawMessage `json:"data"`
		Count           int               `json:"count"`
		RichInventory   bool              `json:"is_inventory_rich"`
		AvailableColors []string          `json:"available_colors"`
		AvailableSizes  []string          `json:"available_sizes"`
		AvailableBrands []string          `json:"available_brands"`
		QuantityStatus  string            `json:"quantity_status"`
		LookupOutcome   string            `json:"lookup_outcome"`
	}
	if json.Unmarshal(body, &result) != nil || result.Status != "success" || result.Data == nil ||
		len(result.Data) != 0 || result.Count != 0 || result.RichInventory ||
		len(result.AvailableColors)+len(result.AvailableSizes)+len(result.AvailableBrands) != 0 {
		return body
	}
	if result.QuantityStatus != "" || result.LookupOutcome == agentConsoleStockChoiceOutcome {
		return body
	}

	what := "thông tin sản phẩm"
	if resource == "inventory" {
		what = "tồn kho"
	}
	// Only pass fields independent of internal matches made before filtering.
	encoded, _ := json.Marshal(gin.H{
		"status": "success", "data": result.Data, "count": 0, "resource": resource,
		"lookup_outcome":   "no_visible_match",
		"customer_message": "Dạ em chưa xác nhận được " + what + " của mẫu này trong dữ liệu em có thể tra cứu. Anh/chị có thể hỏi nhân viên phụ trách để được kiểm tra thêm ạ.",
	})
	return encoded
}

func erpMCPResult(body []byte, failed bool) gin.H {
	return gin.H{"isError": failed, "content": []gin.H{{"type": "text", "text": string(body)}}}
}

func erpMCPQuery(tool erpMCPTool, args map[string]json.RawMessage) ([]byte, error) {
	payload := map[string]any{"resource": tool.resource}
	if tool.Name == engine.ToolLookupIncomingStock {
		if err := prepareIncomingStockQuery(args, payload); err != nil {
			return nil, err
		}
	}
	properties := tool.InputSchema["properties"].(map[string]any)
	for key, value := range args {
		property, ok := properties[key]
		if !ok {
			return nil, &erpMCPArgumentError{key}
		}
		var typed any
		switch property.(gin.H)["type"] {
		case "boolean":
			typed = new(bool)
		case "integer":
			typed = new(int)
		default:
			typed = new(string)
		}
		if bytes.Equal(value, []byte("null")) || json.Unmarshal(value, typed) != nil {
			return nil, &erpMCPArgumentError{key}
		}
		switch key {
		case "sku", "line_name":
			payload["search"] = typed
		default:
			payload[key] = typed
		}
	}
	if required, ok := tool.InputSchema["required"].([]string); ok {
		for _, key := range required {
			var value string
			if json.Unmarshal(args[key], &value) != nil || strings.TrimSpace(value) == "" {
				return nil, &erpMCPArgumentError{key}
			}
		}
	}
	if tool.Name == "inventory_by_sku" {
		if raw, ok := args["requested_quantity"]; ok {
			var quantity int
			if json.Unmarshal(raw, &quantity) != nil || quantity <= 0 {
				return nil, &erpMCPArgumentError{"requested_quantity"}
			}
		}
		var sku string
		if raw, ok := args["sku"]; ok {
			_ = json.Unmarshal(raw, &sku)
			if strings.TrimSpace(sku) == "" || (len(args) != 1 && !(len(args) == 2 && len(args["requested_quantity"]) > 0)) {
				return nil, &erpMCPArgumentError{"sku"}
			}
			payload["search"] = strings.TrimSpace(sku)
			payload["exact_sku"] = true
		} else if len(args["search"]) == 0 && len(args["parent_code"]) == 0 {
			return nil, &erpMCPArgumentError{"search"}
		}
	}
	if tool.Name == "search_product_variants" {
		var exactWebName bool
		if raw, ok := args["exact_web_name"]; ok {
			_ = json.Unmarshal(raw, &exactWebName)
		}
		if exactWebName {
			var search string
			if json.Unmarshal(args["search"], &search) != nil || strings.TrimSpace(search) == "" {
				return nil, &erpMCPArgumentError{"search"}
			}
			payload["search"] = strings.TrimSpace(search)
		}
	}
	return json.Marshal(payload)
}

type erpMCPArgumentError struct{ field string }

func (e *erpMCPArgumentError) Error() string { return "Invalid or missing argument: " + e.field }

// mcpTurn is the tool scope of the current chat turn. The zero value
// preserves legacy and preview callers that omit the permission token.
type mcpTurn struct {
	permissions *engine.GroupPermissionContext
	invalid     bool
	// unavailable: the group turn's live grant could not be read (a
	// database error). Its calls answer "not available yet", never a
	// refusal the model would pass on as "not allowed".
	unavailable bool
}

func verifiedMCPTurn(tenantID, agentType, permissionToken string) mcpTurn {
	if permissionToken == "" {
		return mcpTurn{}
	}
	cfg, err := config.Load()
	if err != nil {
		return mcpTurn{invalid: true}
	}
	p, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || p.TenantID != tenantID || p.AgentType != agentType {
		return mcpTurn{invalid: true}
	}
	return mcpTurn{permissions: p}
}

// filter keeps the tools the turn's agent may call.
func (t mcpTurn) filter(tools []erpMCPTool) []erpMCPTool {
	if t.invalid {
		return []erpMCPTool{}
	}
	if t.permissions == nil {
		return tools
	}
	out := make([]erpMCPTool, 0, len(tools))
	for _, tool := range tools {
		if tool.Name == agents.ToolReadAgentPlaybook && (t.permissions.AgentKey == "" || t.permissions.AgentGuideID == "") {
			continue
		}
		if isKiotVietReconcileTool(tool) && (t.permissions.VerifiedZaloCustomerID == "" || t.permissions.DryRun || t.permissions.Simulate) {
			continue
		}
		if isOrderApprovalTool(tool.Name) && !orderApprovalToolAllowed(t.permissions) {
			continue
		}
		if t.permissions.PersonalZalo && personalZaloRefusedTool(tool.Name) && !personalZaloMayDraftOrder(t.permissions, tool) {
			continue
		}
		if shipmentStaffToolHidden(t.permissions, tool.Name) {
			continue
		}
		if t.permissions.AgentTaskID != "" && !agents.ToolServesTasks(tool.Name) {
			continue
		}
		if t.permissions.ToolAllowed(tool.Name) && !(t.permissions.DryRun && agents.ToolWrites(tool.Name)) {
			out = append(out, tool)
		}
	}
	return out
}

// knowledgeTags are the answering agent's knowledge tags: search_knowledge
// reads only documents carrying one of them. None (no agent, or an agent
// without tags) searches every document the tier may read.
func (t mcpTurn) knowledgeTags() []string {
	if t.permissions == nil || t.permissions.AgentKey == "" {
		return nil
	}
	return t.permissions.KnowledgeTags
}

// refuse returns the tool result for a call the turn may not make, or "".
func (t mcpTurn) refuse(name string) string {
	if t.invalid {
		return `{"error":"forbidden_token"}`
	}
	if t.permissions == nil {
		return ""
	}
	if !t.permissions.ToolAllowed(name) || (t.permissions.AgentTaskID != "" && !agents.ToolServesTasks(name)) {
		return `{"error":"tool_not_allowed","message":"Công cụ này không thuộc phạm vi của trợ lý đang trả lời."}`
	}
	if refusal := refuseAppChatTool(t.permissions, name); refusal != "" {
		return refusal
	}
	// A dry run calls the memory tools in preview: they show what they would
	// keep and keep nothing (handleAgentMemoryTool).
	if t.permissions.DryRun && agents.ToolWrites(name) && !agents.IsMemoryTool(name) &&
		!(t.permissions.SalesSandboxMissionID != "" && isSalesMissionTool(name)) {
		return `{"error":"dry_run","message":"Đang chạy thử: công cụ ghi dữ liệu không được gọi."}`
	}
	if shipmentStaffToolHidden(t.permissions, name) {
		return `{"error":"dry_run","message":"Đang chạy thử: công cụ ghi dữ liệu không được gọi."}`
	}
	if t.permissions.PersonalZalo && personalZaloRefusedTool(name) {
		tool, cart := findCartTool(name)
		if !cart {
			tool, _ = findOrderTool(name)
		}
		if !personalZaloMayDraftOrder(t.permissions, tool) {
			return `{"error":"forbidden_scope","message":"Phiên chat này chưa có quyền thực hiện thao tác đơn hàng."}`
		}
	}
	return ""
}

// ERPMCPHandler serves the ERP MCP route in this process for the native
// agent runtime (agents/native.MCPClient): its tool calls take the same
// handler, tokens and checks as Langflow's calls over HTTP.
func ERPMCPHandler() http.Handler {
	router := gin.New()
	router.Use(gin.Recovery())
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	return router
}
