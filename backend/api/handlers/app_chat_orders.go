package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Orders of the in-app chat are the drafts of the Zalo bots (buildOrderDraft)
// written by the same commit (orderactions.Commit). Only the confirmation is
// this chat's own: a button instead of a reply.

// appChatOrderChannel stands where a draft names its Zalo channel.
const appChatOrderChannel = orderactions.AppChannelID

func appChatOrderUser(userID string) string { return "app:" + userID }

// appChatOrderScope is scope as buildOrderDraft reads the chat of a draft.
func appChatOrderScope(scope engine.GroupPermissionContext) engine.GroupPermissionContext {
	scope.ChannelID, scope.ZaloUserID = appChatOrderChannel, appChatOrderUser(scope.StaffUserID)
	return scope
}

// appChatOrderProof is kept with the action: the order as it was when the
// member read the card.
type appChatOrderProof struct {
	Revision string `json:"revision,omitempty"`
}

func appChatCloudify(tenantID string, cfg *config.Config) (*pkg.CloudifyClient, error) {
	url, database, login, password, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil {
		return nil, err
	}
	if url == "" || login == "" || password == "" {
		return nil, appChatRefusal{"erp_credentials_missing", "Công ty chưa cấu hình tài khoản ERP."}
	}
	return &pkg.CloudifyClient{BaseURL: url, DB: database, Login: login, Password: password}, nil
}

func prepareAppChatOrder(ctx context.Context, person workspacePerson, granted *engine.GroupPermissionContext, name string,
	raw map[string]json.RawMessage) (appChatDraft, error) {
	tool, ok := findOrderTool(name)
	if !ok {
		return appChatDraft{}, appChatRefusal{"tool_not_allowed", "Công cụ này chưa dùng được."}
	}
	if !isERPActive(person.tenantID, agents.TierPrivate) {
		return appChatDraft{}, appChatRefusal{"erp_inactive", "Tích hợp ERP đang tắt."}
	}
	var args orderDraftArgs
	if !decodeToolArgs(raw, &args) {
		return appChatDraft{}, appChatRefusal{"invalid_arguments", "Tham số không hợp lệ."}
	}
	// A note on several lines could pass for lines of the card.
	args.Note, args.Reason = strings.Join(strings.Fields(args.Note), " "), strings.Join(strings.Fields(args.Reason), " ")
	cfg, err := config.Load()
	if err != nil {
		return appChatDraft{}, err
	}
	client, err := appChatCloudify(person.tenantID, cfg)
	if err != nil {
		return appChatDraft{}, err
	}
	scope := appChatOrderScope(*granted)
	var proof appChatOrderProof
	action, err := buildOrderDraft(ctx, &scope, tool, args, orderDraftDeps{
		checkOrderFamily: liveOrderFamilyCheck(client),
		findOrder: func(ctx context.Context, code string) (map[string]any, error) {
			row, err := findCloudifyOrderForDraft(ctx, client, code)
			if err == nil && row != nil {
				proof.Revision = cloudifyOrderRevision(row)
			}
			return row, err
		},
		checkDebtHold: liveOrderDebtHoldCheck, checkApprovalHold: liveApprovalDebtHoldCheck,
	})
	if err != nil {
		var refusal *orderDraftError
		if errors.As(err, &refusal) {
			writeAuditLog(person.tenantID, granted, tool.resource, orderAuditScope(&scope), nil, args.OrderCode, 400, 0, "")
		}
		return appChatDraft{}, err
	}
	// Cards stand on their own: confirming one does not depend on whether
	// another was prepared after it.
	action.WorkKey = "app-chat-order:" + action.ID
	if err := orderactions.Save(ctx, action); err != nil {
		return appChatDraft{}, err
	}
	writeAuditLog(person.tenantID, granted, tool.resource, orderAuditScope(&scope), nil, action.OrderCode, 200, 1, "")
	body := strings.TrimSpace(strings.Replace(action.Summary, orderactions.ConfirmationFooter(orderactions.DraftTTL), "", 1))
	body = strings.TrimPrefix(body, "📝 Xác nhận ")
	stored, err := json.Marshal(proof)
	return appChatDraft{Arguments: stored, RefID: action.ID, ExpiresAt: action.ExpiresAt,
		Card: appChatCard{Subject: strings.TrimSpace(action.OrderCode + " " + customerText(action.CustomerCode, action.CustomerName)), Body: body}}, err
}

// runAppChatOrder writes a confirmed draft with the checks a confirmed draft
// of personal Zalo gets (confirmPersonalZaloOrder).
func runAppChatOrder(ctx context.Context, cfg *config.Config, person workspacePerson, action models.AppChatAction) appChatOutcome {
	const changed = "Đơn đã thay đổi sau khi soạn thẻ này. Nhờ trợ lý soạn lại để xem nội dung mới."
	again := func(err error) appChatOutcome {
		log.Printf("[app-chat] order draft %s: %v", action.RefID, err)
		return appChatAgain()
	}
	var proof appChatOrderProof
	if err := json.Unmarshal(action.Arguments, &proof); err != nil {
		return again(errAppChatStored)
	}
	var draft models.OrderAction
	user := appChatOrderUser(person.userID)
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND zalo_user_id = ? AND channel_id = ?",
		action.RefID, person.tenantID, user, appChatOrderChannel).Take(&draft).Error; err != nil {
		return again(err)
	}
	if draft.Status != orderactions.StatusPending {
		return appChatOrderOutcome(draft.Status, orderactions.ConfirmedDraftReply(draft))
	}
	tool, ok := findOrderTool(action.Tool)
	if !ok {
		return appChatRefused(errAppChatStored.Error())
	}
	allowed := func(ctx context.Context) (bool, error) {
		return appChatOrderAllowed(ctx, person, tool, draft.CustomerCode)
	}
	if ok, err := allowed(ctx); err != nil {
		return again(err)
	} else if !ok {
		return appChatRefused(appChatNoOrderRight)
	}
	client, err := appChatCloudify(person.tenantID, cfg)
	if refusal := (appChatRefusal{}); errors.As(err, &refusal) {
		return appChatRefused(refusal.message)
	} else if err != nil {
		return again(err)
	}
	decline := func(text string) appChatOutcome {
		orderactions.Decline(ctx, draft.ID, user)
		return appChatRefused(text)
	}
	var existing []orderLine
	// unchanged reads the order again; the ERP cannot lock it.
	unchanged := func() (bool, error) {
		row, err := findCloudifyOrderForDraft(ctx, client, draft.OrderCode)
		if err != nil || row == nil {
			return false, err
		}
		_, existing = orderBodyFromRow(row)
		id, _ := orderRowID(row)
		return id == draft.OrderID && cloudifyOrderRevision(row) == proof.Revision, nil
	}
	if draft.Kind != orderactions.KindCreate {
		release, locked := orderactions.TryLockZaloOrderWrite(ctx, person.tenantID, draft.OrderCode)
		if !locked {
			return again(errors.New("the order is being written by someone else"))
		}
		defer release()
		if same, err := unchanged(); err != nil {
			return again(err)
		} else if !same {
			return decline(changed)
		}
	}
	if draft.Kind != orderactions.KindCancel {
		needed, err := personalZaloOrderStockNeeded(draft.Payload, existing)
		if err != nil {
			return again(err)
		}
		if len(needed) > 0 {
			stock, ok := freshAvailableStock(ctx, client, personalZaloOrderStockSKUs(draft.Payload, needed))
			if !ok {
				return again(errors.New("stock is unreadable"))
			}
			if sku := personalZaloOrderShortSKU(needed, stock.Quantities); sku != "" {
				return decline(fmt.Sprintf("Kho tổng hiện chưa đủ cho mã %s theo thẻ này. Nhờ trợ lý soạn lại với số lượng khác.", sku))
			}
		}
	}
	if draft.Kind == orderactions.KindUpdate {
		// The stock reads were slow.
		if same, err := unchanged(); err != nil {
			return again(err)
		} else if !same {
			return decline(changed)
		}
	}
	outcome, err := orderactions.Commit(ctx, draft.ID, user, client, allowed)
	switch {
	case errors.Is(err, orderactions.ErrNoLongerAllowed):
		return appChatRefused(appChatNoOrderRight)
	case errors.Is(err, orderactions.ErrNotClaimable):
		return appChatRefused("Thẻ này đã hết hạn hoặc đã được xử lý. Nhờ trợ lý soạn lại.")
	case errors.Is(err, orderactions.ErrHandedBack):
		return again(err)
	case err != nil:
		// The draft says what became of it.
		var now models.OrderAction
		if read := db.DB.WithContext(ctx).Where("id = ?", draft.ID).Take(&now).Error; read == nil && now.Status == orderactions.StatusPending {
			return again(err)
		}
		log.Printf("[app-chat] order draft %s: %v", draft.ID, err)
		return appChatOrderOutcome(orderactions.StatusUnknown, "")
	}
	draft.Status, draft.OrderCode = outcome.Status, outcome.OrderCode
	if draft.Kind == orderactions.KindCreate && outcome.Status == orderactions.StatusDone {
		return appChatDone(outcome.Message)
	}
	return appChatOrderOutcome(outcome.Status, orderactions.ConfirmedDraftReply(draft))
}

// appChatBlocked is a tool the member does not have, and what it takes.
type appChatBlocked struct {
	Tool string `json:"tool"`
	Why  string `json:"why"` // no_right, not_staff, erp_off or not_open
}

// appChatOrdersBlocked says why the member cannot create, edit or cancel
// orders here, by the same checks that leave the tools out (appChatToolNames).
func appChatOrdersBlocked(ctx context.Context, person workspacePerson) ([]appChatBlocked, error) {
	scope, err := engine.ResolvePrivateERPPermissions(ctx, person.tenantID)
	if err != nil {
		return nil, err
	}
	staff, err := appChatOrderStaff(ctx, person)
	if err != nil {
		return nil, err
	}
	active, out := isERPActive(person.tenantID, agents.TierPrivate), []appChatBlocked{}
	for _, name := range []string{"draft_order_create", "draft_order_update", "draft_order_cancel"} {
		tool, _ := findOrderTool(name)
		open, _ := orderactions.WriteScope(&scope, tool.resource)
		switch {
		case !agents.AppChatRuleFor(name).Allows(person.role, person.may):
			out = append(out, appChatBlocked{name, "no_right"})
		case !active:
			out = append(out, appChatBlocked{name, "erp_off"})
		case !open:
			out = append(out, appChatBlocked{name, "not_open"})
		case !staff:
			out = append(out, appChatBlocked{name, "not_staff"})
		}
	}
	return out, nil
}

// appChatOrdersNote tells the model what the member's page also says
// (ChatAbilities), so that a refused order comes with the way to open it.
func appChatOrdersNote(blocked []appChatBlocked) string {
	why := map[string]string{
		"no_right":  "tài khoản này chưa có quyền ghi Đơn hàng và xem CRM; quản trị viên cấp ở Người dùng",
		"erp_off":   "kết nối Cloudify cho bot nội bộ đang tắt; bật ở AI Engines, mục Cloudify ERP",
		"not_open":  "công ty chưa cho bot nội bộ ghi loại đơn này; mở ở AI Engines, mục Cloudify ERP, quyền của bot nội bộ",
		"not_staff": "tài khoản này chưa gắn với một nhân viên Zalo đang hoạt động; quản trị viên gắn ở Nhân viên Zalo",
	}
	if len(blocked) == 0 {
		return ""
	}
	lines := []string{"THAO TÁC ĐƠN HÀNG ĐANG KHÓA (khi được hỏi thì nói đúng lý do và nơi mở)"}
	for _, one := range blocked {
		lines = append(lines, "- "+appChatActionNames[one.Tool]+": "+why[one.Why])
	}
	return strings.Join(lines, "\n")
}

const appChatNoOrderRight = "Tài khoản này hiện không có quyền ghi đơn này. Đơn chưa thay đổi."

func appChatOrderOutcome(status, text string) appChatOutcome {
	switch status {
	case orderactions.StatusDone:
		return appChatDone(text)
	case orderactions.StatusUnknown, orderactions.StatusExecuting:
		if text == "" {
			text = "Chưa xác định được ERP đã ghi đơn hay chưa. Cần đối chiếu trên Cloudify trước khi làm lại."
		}
		return appChatOutcome{Status: appchat.Unknown, Text: text}
	}
	if text == "" {
		text = "Thẻ này đã hết hiệu lực. Nhờ trợ lý soạn lại."
	}
	return appChatRefused(text)
}

// appChatOrderAllowed is the member's live authority for a draft: their rights
// in the app, the staff list, and the staff bot's write scope for the customer.
func appChatOrderAllowed(ctx context.Context, member workspacePerson, tool erpMCPTool, customerCode string) (bool, error) {
	person := member
	var err error
	if person.agentTaskGrant, err = agentTaskPerson(ctx, member.tenantID, member.userID); err != nil {
		return false, err
	}
	scope, err := engine.ResolvePrivateERPPermissions(ctx, member.tenantID)
	if err != nil {
		return false, err
	}
	staff, err := appChatOrderStaff(ctx, person)
	if err != nil {
		return false, err
	}
	return staff && isERPActive(member.tenantID, agents.TierPrivate) && agents.AppChatRuleFor(tool.Name).Allows(person.role, person.may) &&
		personalZaloOrderAllowed(&scope, tool.resource, customerCode), nil
}

// appChatOrderDismissed closes the draft of a card the member put away.
func appChatOrderDismissed(ctx context.Context, action models.AppChatAction) {
	if action.RefID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	orderactions.Decline(ctx, action.RefID, appChatOrderUser(action.UserID))
}
