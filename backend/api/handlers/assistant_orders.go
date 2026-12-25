package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// orderProposal is an order draft held for approval on the page: the draft a
// staff chat would hold, and the ERP order it was made from.
type orderProposal struct {
	Action models.OrderAction `json:"action"`
	// What the draft keeps out of its JSON.
	CustomerERPMA string  `json:"customer_erp_ma,omitempty"`
	DebtHold      *string `json:"debt_hold,omitempty"`
	// Revision is the ERP order as it was, for an edit or a cancellation.
	Revision string `json:"revision,omitempty"`
}

// assistantOrderWork starts the work key of the orders written for a tree of
// tasks. No chat has it, so no chat's draft replaces them, nor they a chat's.
func assistantOrderWork(rootID string) string { return "agent-task:" + rootID + ":" }

// orderERP opens the ERP for a kind of order change, when the company lets its
// internal assistant make it.
func (a assistantProposals) orderERP(ctx context.Context, t models.AgentTask, resource string) (*pkg.CloudifyClient, *engine.GroupPermissionContext, error) {
	scope, err := assistantOrderScope(ctx, t, resource)
	if err != nil {
		return nil, nil, err
	}
	erpURL, erpDB, login, password, err := loadCloudifyCredentials(t.TenantID, a.cfg)
	if err != nil {
		return nil, nil, err
	}
	if erpURL == "" || login == "" || password == "" {
		return nil, nil, notDone("công ty chưa cấu hình kết nối ERP.")
	}
	return &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: login, Password: password}, scope, nil
}

func assistantOrderScope(ctx context.Context, t models.AgentTask, resource string) (*engine.GroupPermissionContext, error) {
	if !isERPActive(t.TenantID, agents.TierPrivate) {
		return nil, notDone("công ty đang tắt tích hợp ERP cho trợ lý nội bộ.")
	}
	scope, err := engine.ResolvePrivateERPPermissions(ctx, t.TenantID)
	if err != nil {
		return nil, err
	}
	scope.AgentTaskID = t.ID
	// The narrower scopes go by the customers of a chat: a task has none.
	if allowed, customers := orderactions.WriteScope(&scope, resource); !allowed || customers != "all" {
		return nil, notDone("trợ lý nội bộ chưa được bật quyền %s trên ERP cho mọi khách: nhờ quản trị bật trong phân quyền ERP.", orderToolLabel(resource))
	}
	return &scope, nil
}

func (a assistantProposals) proposeOrder(ctx context.Context, t models.AgentTask, data []byte) (agenttask.Proposal, error) {
	var args struct {
		orderDraftArgs
		Action string `json:"action"`
	}
	if json.Unmarshal(data, &args) != nil {
		return agenttask.Proposal{}, notDone("tham số không hợp lệ: quantity là số nguyên, các ô khác là chữ.")
	}
	var tool erpMCPTool
	switch args.Action {
	case orderactions.KindCreate, orderactions.KindUpdate, orderactions.KindCancel:
		tool, _ = findOrderTool("draft_order_" + args.Action)
	default:
		return agenttask.Proposal{}, notDone("action phải là create, update hoặc cancel.")
	}
	client, scope, err := a.orderERP(ctx, t, tool.resource)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	if args.Action == orderactions.KindCreate {
		// An order goes by the short code: it must name one customer.
		customer, err := proposalCustomer(ctx, t.TenantID, leadingCustomerCode(args.CustomerCode))
		if err != nil {
			return agenttask.Proposal{}, err
		}
		args.CustomerCode = leadingCustomerCode(customer.MA)
	}
	var row map[string]any
	action, err := buildOrderDraft(ctx, scope, tool, args.orderDraftArgs, orderDraftDeps{
		checkOrderFamily: liveOrderFamilyCheck(client),
		checkDebtHold:    liveOrderDebtHoldCheck,
		findOrder: func(ctx context.Context, code string) (map[string]any, error) {
			var err error
			row, err = findCloudifyOrderForDraft(ctx, client, code)
			return row, err
		},
	})
	var refusal *orderDraftError
	if errors.As(err, &refusal) {
		return agenttask.Proposal{}, notDone("%s", refusal.message)
	}
	if err != nil {
		return agenttask.Proposal{}, err
	}
	if err := orderSettled(ctx, t, action.CustomerCode); err != nil {
		return agenttask.Proposal{}, err
	}
	draft := orderProposal{Action: *action, CustomerERPMA: action.CustomerERPMA, DebtHold: action.DebtHold}
	var existing []orderLine
	if row != nil {
		draft.Revision = cloudifyOrderRevision(row)
		_, existing = orderBodyFromRow(row)
	}
	if err := orderInStock(ctx, client, action.Payload, existing); err != nil {
		return agenttask.Proposal{}, err
	}
	writeAuditLog(t.TenantID, scope, tool.resource, "", nil, action.OrderCode, 200, 1, "")
	// The page has its own buttons: the chat's title and "nhắn XÁC NHẬN" go.
	_, text, _ := strings.Cut(strings.TrimSuffix(action.Summary, orderactions.ConfirmationFooter(orderactions.DraftTTL)), "\n")
	return agenttask.Proposal{Args: draft, Summary: orderProposalSummary(*action), Text: strings.TrimSpace(text)}, nil
}

func orderProposalSummary(action models.OrderAction) string {
	customer := customerText(action.CustomerCode, action.CustomerName)
	switch {
	case action.Kind == orderactions.KindUpdate:
		return fmt.Sprintf("Sửa đơn %s của %s", action.OrderCode, customer)
	case action.Kind == orderactions.KindCancel:
		return fmt.Sprintf("Huỷ đơn %s của %s", action.OrderCode, customer)
	case action.OrderCode != "":
		return fmt.Sprintf("Tạo đơn thêm cho %s, đơn gốc %s", customer, action.OrderCode)
	}
	return "Tạo đơn cho " + customer
}

// orderSettled refuses another order for a customer while one written for the
// same work may or may not be on the ERP.
func orderSettled(ctx context.Context, t models.AgentTask, customerCode string) error {
	var open int64
	err := db.DB.WithContext(ctx).Model(&models.OrderAction{}).Where("tenant_id = ? AND work_key LIKE ? AND customer_code = ? AND status IN ?",
		t.TenantID, assistantOrderWork(t.RootID)+"%", customerCode, []string{orderactions.StatusExecuting, orderactions.StatusUnknown}).Count(&open).Error
	if err == nil && open > 0 {
		err = notDone("lần ghi đơn trước của việc này cho khách %s chưa rõ kết quả. Người giao việc kiểm tra trên ERP rồi giao một việc mới nếu còn cần.", customerCode)
	}
	return err
}

// orderInStock refuses an order that takes more than the main warehouse can
// still promise, beyond the lines the order already has.
func orderInStock(ctx context.Context, client *pkg.CloudifyClient, payload string, existing []orderLine) error {
	needed, err := personalZaloOrderStockNeeded(payload, existing)
	if err != nil || len(needed) == 0 {
		return err
	}
	stock, ok := freshAvailableStock(ctx, client, personalZaloOrderStockSKUs(payload, needed))
	if !ok {
		return errors.New("available stock is unreadable")
	}
	sku := personalZaloOrderShortSKU(needed, stock.Quantities)
	if sku == "" {
		return nil
	}
	var left float64
	for code, quantity := range stock.Quantities {
		if strings.EqualFold(strings.TrimSpace(code), sku) {
			left += quantity
		}
	}
	return notDone("kho tổng không đủ hàng cho mã %s: cần thêm %s, còn đặt được %s.", sku, formatQuantity(needed[sku]), formatQuantity(max(0, left)))
}

// orderPricesHold refuses an order one of whose new lines has another selling
// price now than its approver read.
func orderPricesHold(ctx context.Context, tenantID, payload string, existing []orderLine) error {
	var body struct {
		Lines []orderLine `json:"DON_DAT_HANG_CHI_TIET"`
	}
	if err := json.Unmarshal([]byte(payload), &body); err != nil {
		return err
	}
	had := map[string]bool{}
	for _, line := range existing {
		had[strings.ToUpper(line.SKU)] = true
	}
	for _, line := range body.Lines {
		if had[strings.ToUpper(line.SKU)] {
			continue
		}
		var product models.CachedProduct
		if err := db.DB.WithContext(ctx).Select("don_gia_ban").Where("tenant_id = ? AND ma = ?", tenantID, line.SKU).Limit(1).Find(&product).Error; err != nil {
			return err
		}
		if product.DON_GIA_BAN != line.Price {
			return notDone("giá bán của %s đã đổi từ %s thành %s. Soạn lại đơn theo giá mới.", line.SKU, orderactions.FormatVND(line.Price), orderactions.FormatVND(product.DON_GIA_BAN))
		}
	}
	return nil
}

var orderResources = map[string]string{
	orderactions.KindCreate: resourceOrderCreate, orderactions.KindUpdate: resourceOrderUpdate, orderactions.KindCancel: resourceOrderCancel,
}

// carryOrder writes an approved order to the ERP, once: the draft's ID is its
// key among the order drafts, and a commit claims it.
func (a assistantProposals) carryOrder(ctx context.Context, t models.AgentTask, data []byte) (string, error) {
	var draft orderProposal
	if err := json.Unmarshal(data, &draft); err != nil {
		return "", notStarted(t, err)
	}
	action := draft.Action
	action.CustomerERPMA, action.DebtHold = draft.CustomerERPMA, draft.DebtHold
	action.WorkKey = assistantOrderWork(t.RootID) + action.ID
	resource := orderResources[action.Kind]
	client, release, err := a.orderReady(ctx, t, action, draft.Revision)
	if err != nil {
		return "", notStarted(t, err)
	}
	defer release()
	action.ExpiresAt = time.Now().Add(orderactions.DraftTTL)
	if err := orderactions.Save(ctx, &action); err != nil {
		return "", notStarted(t, err)
	}
	outcome, err := orderactions.Commit(ctx, action.ID, action.ZaloUserID, client, func(ctx context.Context) (bool, error) {
		err := mayPropose(ctx, t, agents.ToolProposeOrder)
		if err == nil {
			_, err = assistantOrderScope(ctx, t, resource)
		}
		var refused agenttask.ProposalRefused
		if errors.As(err, &refused) {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		// Commit only fails before it writes. What it handed back is closed.
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		orderactions.Decline(closeCtx, action.ID, action.ZaloUserID)
		if errors.Is(err, orderactions.ErrNoLongerAllowed) {
			err = notDone("quyền ghi đơn vừa bị tắt.")
		}
		return "", notStarted(t, err)
	}
	action.OrderCode = outcome.OrderCode
	switch outcome.Status {
	case orderactions.StatusDone:
		return orderDoneOutcome(action), nil
	case orderactions.StatusFailed:
		return "", notDone("ERP từ chối, đơn chưa được ghi.%s", orderRejection(ctx, action.ID))
	case orderactions.StatusFamilyChanged:
		return "", notDone("chưa lấy được mã cho đơn mới trên ERP. Soạn lại đơn sau ít phút.")
	case orderactions.StatusFamilyPending:
		// The orders of one customer in a day share a code.
		return "", notDone("khách %s còn đơn trước đó chờ duyệt trên ERP. Chờ duyệt xong, hoặc soạn sửa đúng đơn đang mở.", action.CustomerCode)
	}
	return "", errors.New("ERP không trả lời rõ nên đơn có thể đã được ghi. Kiểm tra trên ERP trước khi soạn lại")
}

func orderDoneOutcome(action models.OrderAction) string {
	switch action.Kind {
	case orderactions.KindUpdate:
		return fmt.Sprintf("Đã sửa đơn %s trên ERP.", action.OrderCode)
	case orderactions.KindCancel:
		return fmt.Sprintf("Đã huỷ đơn %s trên ERP.", action.OrderCode)
	}
	customer := customerText(action.CustomerCode, action.CustomerName)
	if action.OrderCode == "" {
		return fmt.Sprintf("Đã tạo đơn cho %s trên ERP (ERP chưa trả mã đơn).", customer)
	}
	return fmt.Sprintf("Đã tạo đơn %s cho %s trên ERP.", action.OrderCode, customer)
}

// orderRejection is what the ERP said when it refused an order, as staff would
// read it there.
func orderRejection(ctx context.Context, id string) string {
	var row models.OrderAction
	if err := db.DB.WithContext(ctx).Select("error").Where("id = ?", id).Limit(1).Find(&row).Error; err != nil {
		return ""
	}
	reason, ok := strings.CutPrefix(row.Error, pkg.ErrCloudifyRejected.Error()+": ")
	if !ok || strings.TrimSpace(reason) == "" || strings.Contains(reason, "://") {
		return "" // "://": our own failure to reach it, with its address
	}
	return " ERP báo: " + truncateRunes(strings.TrimSpace(reason), 300)
}

// orderReady checks an approved draft against the ERP right before it is
// written: still allowed, the order unchanged, prices as shown, stock enough.
// release lets go of the order it holds.
func (a assistantProposals) orderReady(ctx context.Context, t models.AgentTask, action models.OrderAction, revision string) (client *pkg.CloudifyClient, release func(), err error) {
	release = func() {}
	defer func() {
		if err != nil {
			release()
		}
	}()
	if client, _, err = a.orderERP(ctx, t, orderResources[action.Kind]); err != nil {
		return nil, release, err
	}
	if err = orderSettled(ctx, t, action.CustomerCode); err != nil {
		return nil, release, err
	}
	unchanged := func() ([]orderLine, error) {
		if action.Kind == orderactions.KindCreate {
			return nil, nil
		}
		row, err := findCloudifyOrderForDraft(ctx, client, action.OrderCode)
		if err != nil {
			return nil, err
		}
		if id, _ := orderRowID(row); id != action.OrderID || cloudifyOrderRevision(row) != revision {
			return nil, notDone("đơn %s đã thay đổi trên ERP từ lúc soạn. Đọc lại đơn rồi soạn bản mới.", action.OrderCode)
		}
		_, lines := orderBodyFromRow(row)
		return lines, nil
	}
	if action.Kind != orderactions.KindCreate {
		unlock, locked := orderactions.TryLockZaloOrderWrite(ctx, t.TenantID, action.OrderCode)
		if !locked {
			return nil, release, notDone("đơn %s đang có người khác ghi. Soạn lại sau ít phút.", action.OrderCode)
		}
		release = unlock
	}
	existing, err := unchanged()
	if err != nil {
		return nil, release, err
	}
	if err = orderPricesHold(ctx, t.TenantID, action.Payload, existing); err != nil {
		return nil, release, err
	}
	if err = orderInStock(ctx, client, action.Payload, existing); err != nil {
		return nil, release, err
	}
	if action.Kind == orderactions.KindUpdate {
		// The ERP cannot lock its order, and reading stock is slow.
		if _, err = unchanged(); err != nil {
			return nil, release, err
		}
	}
	return client, release, nil
}
