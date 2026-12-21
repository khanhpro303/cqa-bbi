package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// Sales mission tools (package salesmissions). They are listed only on a
// signed customer turn answered by a specialist agent that has them, and only
// when the customer has a mission. The floor price never appears in a tool
// result: the agent learns only whether a price is allowed.

func salesMissionMCPTools() []erpMCPTool {
	price := func(desc string) map[string]any { return map[string]any{"type": "number", "description": desc} }
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return []erpMCPTool{
		{
			Name: agents.ToolSalesMissionOffer,
			Description: "Nhiệm vụ bán hàng: hỏi hệ thống trước khi chào khách một mức giá thấp hơn giá đang chào, và ghi lại giá khách trả. " +
				"price là giá mỗi đơn vị bạn định chào (VNĐ, ví dụ 1650000). customer_price là giá mỗi đơn vị khách vừa trả. " +
				"allowed=true thì được nói giá đó với khách; allowed=false thì không nói giá đó và làm theo message.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"mission_id":     str("mission_id của nhiệm vụ trong prompt."),
					"price":          price("Giá mỗi đơn vị bạn định chào khách (VNĐ)."),
					"customer_price": price("Giá mỗi đơn vị khách vừa trả (VNĐ), nếu có."),
					"note":           str("Ghi chú ngắn: khách nói gì, bạn đổi lấy điều kiện gì."),
				},
				"required":             []string{"mission_id"},
				"additionalProperties": false,
			},
		},
		{
			Name: agents.ToolSalesMissionClose,
			Description: "Kết thúc nhiệm vụ bán hàng khi đã rõ kết quả. outcome=agreed khi khách đồng ý rõ ràng giá (price, VNĐ mỗi đơn vị) và số lượng (quantity): " +
				"hệ thống tự gửi bản xác nhận đơn cho khách hoặc báo quản lý. Lô theo cả dòng mà khách chỉ lấy một phần thì truyền items (từng mã và số lượng khách lấy); lấy cả lô thì bỏ items. " +
				"outcome=declined khi khách từ chối dứt khoát. " +
				"outcome=needs_manager khi cần người phụ trách. note là tóm tắt ngắn cho quản lý." + cartRichMessageNote,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"mission_id": str("mission_id của nhiệm vụ trong prompt."),
					"outcome":    map[string]any{"type": "string", "enum": []string{salesmissions.OutcomeAgreed, salesmissions.OutcomeDeclined, salesmissions.OutcomeNeedsManager}},
					"price":      price("Giá chốt mỗi đơn vị (VNĐ), khi outcome=agreed."),
					"quantity":   map[string]any{"type": "integer", "description": "Số lượng chốt, khi outcome=agreed."},
					"items": map[string]any{
						"type":        "array",
						"description": "Chỉ cho lô theo cả dòng, khi khách lấy một phần lô: mỗi mã khách lấy. Dùng sku trong danh sách mã của nhiệm vụ (hoặc color và size).",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"sku":      str("Mã SKU trong danh sách mã của nhiệm vụ."),
								"color":    str("Màu, khi không có sku."),
								"size":     str("Size, khi không có sku."),
								"quantity": map[string]any{"type": "integer", "description": "Số lượng khách lấy của mã này."},
							},
							"required":             []string{"quantity"},
							"additionalProperties": false,
						},
					},
					"note": str("Tóm tắt cho quản lý: điều kiện đã thoả thuận, lý do từ chối hoặc việc cần người làm."),
				},
				"required":             []string{"mission_id", "outcome"},
				"additionalProperties": false,
			},
		},
		{
			Name: agents.ToolSalesMissionAsk,
			Description: "Nhiệm vụ bán hàng: nhắn người phụ trách xin ý kiến khi khách đòi giá hoặc điều kiện bạn không được tự quyết. " +
				"question là câu hỏi ngắn, đủ ý (khách muốn gì, đổi lại khách cam kết gì). price là giá mỗi đơn vị khách đòi nếu có (VNĐ). " +
				"Sau khi hỏi, nói khách chờ một chút; khi người phụ trách trả lời, hệ thống tự nhắn tiếp cho khách. Mỗi lúc chỉ một câu hỏi chờ.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"mission_id": str("mission_id của nhiệm vụ trong prompt."),
					"question":   str("Câu hỏi cho người phụ trách."),
					"price":      price("Giá mỗi đơn vị khách đòi, nếu câu hỏi về giá (VNĐ)."),
				},
				"required":             []string{"mission_id", "question"},
				"additionalProperties": false,
			},
		},
	}
}

func isSalesMissionTool(name string) bool {
	return name == agents.ToolSalesMissionOffer || name == agents.ToolSalesMissionClose || name == agents.ToolSalesMissionAsk
}

// salesMissionsForTurn returns the missions of the turn's customer that the
// turn's agent works on (salesmissions.TurnCodes). err: the customer could
// not be read, which is not "no missions".
func salesMissionsForTurn(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) ([]models.SalesMission, error) {
	return salesmissions.ForTurn(ctx, tenantID, p)
}

// salesMissionToolsForTurn are the mission tools tools/list adds for a turn.
//
// A test-console turn (DryRun) gets them only on its sandbox mission.
func salesMissionToolsForTurn(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) []erpMCPTool {
	if p == nil || (p.DryRun && p.SalesSandboxMissionID == "") {
		return nil
	}
	var tools []erpMCPTool
	askOff := agents.SalesSettings(ctx, tenantID).NoManagerQuestions
	for _, tool := range salesMissionMCPTools() {
		if tool.Name == agents.ToolSalesMissionAsk && askOff {
			continue
		}
		if p.AgentKey != "" && p.ToolAllowed(tool.Name) {
			tools = append(tools, tool)
		}
	}
	if len(tools) == 0 {
		return nil
	}
	// Offer the tools only for a turn known to have a mission. Missions that
	// cannot be read are not "no mission": the tools stay, and a call answers
	// mission_unavailable ("thử lại sau").
	missions, err := salesMissionsForTurn(ctx, tenantID, p)
	if err != nil {
		log.Printf("[sales-missions] list tools for tenant %s: %v", tenantID, err)
		return tools
	}
	if len(missions) == 0 {
		return nil
	}
	return tools
}

type salesMissionArgs struct {
	MissionID     string  `json:"mission_id"`
	Outcome       string  `json:"outcome"`
	Price         float64 `json:"price"`
	CustomerPrice float64 `json:"customer_price"`
	Quantity      int     `json:"quantity"`
	Note          string  `json:"note"`
	Question      string  `json:"question"`
	// Items: the SKUs a partial deal on a line lot takes.
	Items []salesmissions.ItemPick `json:"items"`
}

// salesMissionDeps are the outside calls closing a deal makes.
type salesMissionDeps struct {
	// freshStock re-reads the available main-warehouse stock of skus;
	// ok=false when unknown. Used only when lotStock is not set.
	freshStock func(ctx context.Context, skus []string) (engine.AvailableStock, bool)
	// lotStock re-reads every warehouse's stock of skus now; a SKU missing
	// from the answer could not be read.
	lotStock func(ctx context.Context, skus []string) map[string]pkg.SKUWarehouseStock
	// notify sends the order confirmation into the OA chat.
	notify func(ctx context.Context, p *engine.GroupPermissionContext, text string) error
	// checkDebtHold evaluates the exact customer account while stock is read.
	checkDebtHold orderDebtHoldCheck
}

func handleSalesMissionTool(ctx context.Context, tenantID string, p *engine.GroupPermissionContext, name string, rawArgs map[string]json.RawMessage) gin.H {
	cfg, _ := config.Load()
	deps := salesMissionDeps{
		notify: func(ctx context.Context, p *engine.GroupPermissionContext, text string) error {
			return sendPrivateOrdersPrompt(ctx, tenantID, p, text)
		},
		freshStock: func(ctx context.Context, skus []string) (engine.AvailableStock, bool) {
			if cfg == nil {
				return engine.AvailableStock{}, false
			}
			return freshAvailableStock(ctx, cloudifyStockClient(tenantID, cfg), skus)
		},
		lotStock: func(ctx context.Context, skus []string) map[string]pkg.SKUWarehouseStock {
			stock, err := salesMissionLiveStock(ctx, tenantID, skus, true)
			if err != nil {
				log.Printf("[sales-missions] stock before the order confirmation: %v", err)
			}
			return stock
		},
		checkDebtHold: liveOrderDebtHoldCheck,
	}
	return runSalesMissionTool(ctx, tenantID, p, name, rawArgs, deps)
}

func runSalesMissionTool(ctx context.Context, tenantID string, p *engine.GroupPermissionContext, name string, rawArgs map[string]json.RawMessage, deps salesMissionDeps) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	var args salesMissionArgs
	if data, err := json.Marshal(rawArgs); err != nil || json.Unmarshal(data, &args) != nil {
		return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
	}
	args.MissionID = strings.TrimSpace(args.MissionID)
	args.Note = truncateRunes(strings.TrimSpace(args.Note), 1000)
	// Only a mission of this turn's customer, for this agent: a mission id
	// from another chat is "not found", not "forbidden".
	missions, err := salesMissionsForTurn(ctx, tenantID, p)
	if err != nil {
		log.Printf("[sales-missions] %s for tenant %s: %v", name, tenantID, err)
		return result(gin.H{"error": "mission_unavailable", "message": "Chưa đọc được nhiệm vụ lúc này. Vui lòng thử lại sau."}, true)
	}
	idx := slices.IndexFunc(missions, func(m models.SalesMission) bool { return m.ID == args.MissionID })
	if idx < 0 {
		return result(gin.H{"error": "mission_not_found", "message": "Không có nhiệm vụ này cho khách đang chat."}, true)
	}
	turn := salesmissions.Turn{
		TurnID: firstNonEmpty(p.TurnID, uuid.NewString()), AgentKey: p.AgentKey, ChannelID: p.ChannelID,
		Simulate: p.Simulate || (p.PersonalZalo && personalZaloOrderPreview(p)),
	}
	simulated := func(body gin.H) gin.H {
		if turn.Simulate {
			body["simulated"] = true
			body["simulation_note"] = "Internbot: giả lập, chưa ghi gì cho nhiệm vụ."
		}
		return body
	}

	switch name {
	case agents.ToolSalesMissionAsk:
		chat := salesmissions.ChatAddress{ChannelID: p.ChannelID, UserID: p.ZaloUserID, GroupID: p.ZaloGroupID, PersonalZalo: p.PersonalZalo}
		r, err := salesmissions.Ask(ctx, tenantID, args.MissionID, salesmissions.AskInput{Question: args.Question, Price: args.Price, Chat: chat, Turn: turn})
		if err != nil {
			log.Printf("[sales-missions] ask on %s failed: %v", args.MissionID, err)
			return result(gin.H{"error": "mission_unavailable", "message": "Chưa hỏi được người phụ trách. Giữ giá đang chào."}, true)
		}
		return result(simulated(gin.H{"code": r.Code, "message": r.Message}), false)

	case agents.ToolSalesMissionOffer:
		d, m, err := salesmissions.Offer(ctx, tenantID, args.MissionID, args.Price, args.CustomerPrice, args.Note, turn)
		if err != nil {
			log.Printf("[sales-missions] offer on %s failed: %v", args.MissionID, err)
			return result(gin.H{"error": "mission_unavailable", "message": "Chưa kiểm tra được giá lúc này. Giữ giá đang chào."}, true)
		}
		return result(simulated(gin.H{
			"allowed": d.Allowed, "code": d.Code, "message": d.Message,
			"current_offer": m.CurrentOffer, "status": m.Status,
		}), false)

	case agents.ToolSalesMissionClose:
		switch args.Outcome {
		case salesmissions.OutcomeDeclined, salesmissions.OutcomeNeedsManager:
			m, err := salesmissions.Finish(ctx, tenantID, args.MissionID, args.Outcome, args.Note, turn)
			if err != nil {
				log.Printf("[sales-missions] finish %s failed: %v", args.MissionID, err)
				return result(gin.H{"error": "mission_unavailable", "message": "Chưa ghi được kết quả. Báo khách sẽ có nhân viên liên hệ."}, true)
			}
			return result(simulated(gin.H{"status": m.Status, "message": "Đã ghi kết quả và báo quản lý."}), false)
		case salesmissions.OutcomeAgreed:
		default:
			return result(gin.H{"error": "invalid_arguments", "message": "outcome phải là agreed, declined hoặc needs_manager."}, true)
		}
		if mission := missions[idx]; mission.CloseMode == salesmissions.CloseManager {
			probe := &models.OrderAction{
				TenantID: tenantID, AgentType: p.AgentType, CustomerCode: mission.CustomerCode,
				CustomerERPMA: orderCustomerERPMA(p, mission.CustomerCode),
			}
			holdResult := <-startOrderDebtHoldCheck(ctx, probe, deps.checkDebtHold)
			if storeOrderDebtHold(probe, holdResult.hold) == nil && holdResult.err == nil &&
				holdResult.hold.Reason == customerdebt.HoldReasonOverdueDebt {
				warning := strings.TrimSpace(orderactions.RenderDebtHold(probe, engine.PromptOrderDebtHoldStaff, false))
				if warning != "" {
					args.Note = strings.TrimSpace(strings.Join([]string{args.Note, warning}, "\n"))
				}
			}
		}
		d, m, err := salesmissions.Agree(ctx, tenantID, args.MissionID, args.Price, args.Quantity, args.Items, args.Note, turn)
		if err != nil {
			log.Printf("[sales-missions] agree on %s failed: %v", args.MissionID, err)
			return result(gin.H{"error": "mission_unavailable", "message": "Chưa chốt được lúc này. Báo khách sẽ xác nhận lại ngay."}, true)
		}
		if !d.Allowed {
			return result(simulated(gin.H{"allowed": false, "code": d.Code, "message": d.Message, "current_offer": m.CurrentOffer}), false)
		}
		if turn.Simulate {
			// Show the supervisor the confirmation the customer would get
			// (Agree returns the mission as agreed without saving it).
			if m.CloseMode == salesmissions.CloseCustomerConfirm && p.PersonalZalo {
				if action, err := buildSalesMissionDraft(ctx, p, m, deps); err == nil {
					if err := stagePersonalZaloOrder(ctx, p, action, ""); err == nil {
						return result(simulated(personalZaloOrderDraftResult(p, action)), false)
					}
				} else {
					return result(simulated(gin.H{"allowed": true, "message": "Giá chốt hợp lệ nhưng chưa lên được đơn: " + draftRefusal(err)}), false)
				}
			}
			return result(simulated(gin.H{"allowed": true, "message": "Giá chốt hợp lệ."}), false)
		}
		if m.CloseMode == salesmissions.CloseManager {
			return result(gin.H{"allowed": true, "status": m.Status,
				"message": "Đã chốt và báo quản lý tạo đơn. Cảm ơn khách và cho biết nhân viên sẽ gửi đơn ngay."}, false)
		}
		return result(salesMissionSendConfirmation(ctx, p, m, deps), false)
	}
	return result(gin.H{"error": "unknown_tool"}, true)
}

// salesMissionSendConfirmation sends the order confirmation at the agreed
// price, the same way the chat cart does: the order is written only when the
// customer answers XÁC NHẬN. When it cannot be sent the deal goes to staff.
func salesMissionSendConfirmation(ctx context.Context, p *engine.GroupPermissionContext, m models.SalesMission, deps salesMissionDeps) gin.H {
	handOver := func(reason string) gin.H {
		salesmissions.OrderNotPossible(ctx, m, reason)
		return gin.H{"allowed": true, "status": salesmissions.StatusNeedsManager,
			"message": "Đã chốt giá nhưng chưa gửi được bản xác nhận đơn (" + reason + "). Cảm ơn khách và cho biết nhân viên sẽ gửi đơn ngay."}
	}
	if m.Sandbox {
		// Sales test console: show the confirmation, send and save nothing.
		action, err := buildSalesMissionDraft(ctx, p, m, deps)
		if err != nil {
			return handOver(draftRefusal(err))
		}
		salesmissions.SandboxConfirmation(ctx, m, action.Summary)
		response := gin.H{
			"status":  "success",
			"message": "zalo_rich_message_sent_directly",
			"note":    "Đã soạn bản xác nhận thử nghiệm theo giá chốt.",
		}
		addOrderDebtHoldResult(response, action)
		return response
	}
	if p.ChannelID == "" || p.ZaloUserID == "" {
		return handOver("không xác định được cuộc chat")
	}
	if p.PersonalZalo && (p.PersonalZaloOrderScope == "" || !personalZaloOrderAllowed(p, resourceOrderCreate, m.CustomerCode)) {
		return handOver("kênh Zalo cá nhân này chưa bật lên đơn qua chatbot cho khách")
	}
	action, err := buildSalesMissionDraft(ctx, p, m, deps)
	if err != nil {
		return handOver(draftRefusal(err))
	}
	if p.PersonalZalo {
		if err := stagePersonalZaloOrder(ctx, p, action, ""); err != nil {
			return handOver(draftRefusal(err))
		}
		salesmissions.AttachOrder(ctx, m, action.ID, action.OrderCode)
		return personalZaloOrderDraftResult(p, action)
	}
	if err := orderactions.Save(ctx, action); err != nil {
		log.Printf("[sales-missions] save draft for %s: %v", m.ID, err)
		return handOver("lỗi lưu bản nháp đơn")
	}
	salesmissions.AttachOrder(ctx, m, action.ID, action.OrderCode)
	if deps.notify != nil {
		if err := deps.notify(ctx, p, action.Summary); err != nil {
			log.Printf("[sales-missions] confirmation push failed for %s (worker will resend): %v", p.ZaloUserID, err)
		} else if err := orderactions.MarkConfirmationDelivered(ctx, action.ID, time.Now()); err != nil {
			log.Printf("[sales-missions] confirmation receipt unavailable: %v", err)
		}
	}
	response := gin.H{
		"status":   "success",
		"draft_id": action.ID,
		"message":  "zalo_rich_message_sent_directly",
		"note":     "Đã gửi bản xác nhận đơn đúng giá chốt. Chờ khách nhắn XÁC NHẬN để ghi đơn.",
	}
	addOrderDebtHoldResult(response, action)
	return response
}

func draftRefusal(err error) string {
	var refusal *orderDraftError
	if errors.As(err, &refusal) {
		return refusal.message
	}
	return "lỗi hệ thống"
}

// buildSalesMissionDraft is the create draft of an agreed mission: the
// agreed quantity of each SKU (one line for a SKU lot, one per SKU taken
// from a line lot) at the agreed price, for the mission's customer. Stock is
// read again: each SKU must still be covered by the available stock of the
// warehouses the lot may use (its "_DK" copy included).
func buildSalesMissionDraft(ctx context.Context, p *engine.GroupPermissionContext, m models.SalesMission, deps salesMissionDeps) (*models.OrderAction, error) {
	if !codesContain(ownCustomerCodesLeading(p, p.TenantID), m.CustomerCode) {
		return nil, refuse("khách đang chat không phải %s", m.CustomerCode)
	}
	wanted := []salesmissions.LotItem{{SKU: m.SKU, Quantity: m.AgreedQuantity}}
	if salesmissions.IsLine(m) {
		wanted = m.AgreedItems
		if len(wanted) == 0 {
			wanted = salesmissions.MissionItems(m)
		}
	}
	if len(wanted) == 0 {
		return nil, refuse("lô chưa có mã nào")
	}
	skus := make([]string, 0, len(wanted))
	for _, it := range wanted {
		skus = append(skus, it.SKU)
	}
	var products []models.CachedProduct
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND ma IN ?", p.TenantID, skus).Find(&products).Error; err != nil {
		return nil, err
	}
	bySKU := make(map[string]models.CachedProduct, len(products))
	for _, pr := range products {
		bySKU[pr.MA] = pr
	}
	for _, it := range wanted {
		if _, ok := bySKU[it.SKU]; !ok {
			return nil, refuse("không tìm thấy mã %s trên ERP", it.SKU)
		}
	}
	holdProbe := &models.OrderAction{
		TenantID: p.TenantID, AgentType: p.AgentType, CustomerCode: m.CustomerCode,
		CustomerERPMA: orderCustomerERPMA(p, m.CustomerCode),
	}
	holdResult := startOrderDebtHoldCheck(ctx, holdProbe, deps.checkDebtHold)
	unit := func(pr models.CachedProduct) string { return strings.ToLower(firstNonEmpty(pr.DVT, "cái")) }
	if deps.lotStock != nil {
		copies := salesmissions.CopySKUs(ctx, p.TenantID, skus)
		read := append([]string{}, skus...)
		for _, c := range copies {
			read = append(read, c)
		}
		stock := deps.lotStock(ctx, read)
		rule := salesmissions.NewWarehouseRule(m.LotWarehouses)
		for _, it := range wanted {
			usable, ok := salesmissions.UsableStock(stock, rule, it.SKU, copies[it.SKU])
			if ok && float64(it.Quantity) > usable+1e-9 {
				return nil, refuse("kho được dùng không đủ %d %s mã %s", it.Quantity, unit(bySKU[it.SKU]), it.SKU)
			}
		}
	} else if deps.freshStock != nil && !salesmissions.IsLine(m) {
		if stock, ok := deps.freshStock(ctx, []string{m.SKU}); ok && float64(m.AgreedQuantity) > stock.Quantities[m.SKU] {
			return nil, refuse("kho tổng không đủ %d %s", m.AgreedQuantity, unit(bySKU[m.SKU]))
		}
	}
	action := &models.OrderAction{
		ID: uuid.NewString(), Kind: orderactions.KindCreate, TenantID: p.TenantID, AgentType: p.AgentType,
		WorkKey: chatOrderWorkKey(p), ChannelID: p.ChannelID, ZaloUserID: p.ZaloUserID, ZaloGroupID: p.ZaloGroupID,
		CustomerCode: m.CustomerCode, CustomerName: firstNonEmpty(m.CustomerName, cachedCustomerName(p.TenantID, m.CustomerCode)),
		CustomerERPMA: holdProbe.CustomerERPMA,
		ExpiresAt:     time.Now().Add(orderactions.DraftTTL),
	}
	note := draftTag(action.ID) + " Nhiệm vụ bán hàng: " + m.Title
	if len(m.LotWarehouses) > 0 {
		// Staff pick the goods from the warehouses the lot may use.
		note += " · Lấy hàng từ kho: " + strings.Join(m.LotWarehouses, ", ")
	}
	note = truncateRunes(note, 500)
	lines := make([]orderLine, 0, len(wanted))
	for i, it := range wanted {
		pr := bySKU[it.SKU]
		line := orderLine{SKU: pr.MA, Name: strings.TrimSpace(pr.TEN), Unit: strings.TrimSpace(pr.DVT), Quantity: float64(it.Quantity), Price: m.AgreedPrice}
		if i == 0 {
			// Cloudify keeps only line notes: the draft tag lives on line 1.
			line.Note = note
		}
		lines = append(lines, line)
	}
	body := map[string]any{
		"TINH_TRANG":                            orderactions.OrderStatusInProgress,
		orderactions.SupplementOrderParentField: "",
		"MA_KHACH_HANG":                         action.CustomerCode,
		"TEN_KHACH_HANG":                        action.CustomerName,
		"GHI_CHU":                               note,
		"DON_DAT_HANG_CHI_TIET":                 lines,
	}
	if err := applyOrderDebtHold(action, body, <-holdResult); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	action.Payload = string(payload)
	var b strings.Builder
	var total float64
	b.WriteString("📝 XÁC NHẬN ĐƠN HÀNG\n")
	fmt.Fprintf(&b, "Khách: %s\n\n", customerText(action.CustomerCode, action.CustomerName))
	for i, line := range lines {
		amount := line.Quantity * line.Price
		total += amount
		fmt.Fprintf(&b, "%d. %s (%s)\n   %s %s × %s = %s\n", i+1, firstNonEmpty(line.Name, line.SKU), line.SKU, formatQuantity(line.Quantity),
			strings.ToLower(firstNonEmpty(line.Unit, "cái")), orderactions.FormatVND(line.Price), orderactions.FormatVND(amount))
	}
	fmt.Fprintf(&b, "\nTổng: %s (giá đã thống nhất).\n", orderactions.FormatVND(total))
	b.WriteString(orderactions.ConfirmationFooter(orderactions.DraftTTL))
	action.Summary = b.String()
	appendOrderDebtHoldConfirmation(ctx, p, action, orderactions.ConfirmationFooter(orderactions.DraftTTL))
	return action, nil
}
