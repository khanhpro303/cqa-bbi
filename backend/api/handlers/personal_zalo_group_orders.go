package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const personalZaloOrderReplyLimit = 1800

var personalZaloLegacyOrderCommand = regexp.MustCompile(`(?i)^(XÁC NHẬN|HỦY|HUỶ) (CQA-[0-9a-f]{12})$`)

// personalZaloGroupIdentity is the ERP identity of a turn in a personal Zalo
// group chat: the CRM customer group that the shared policy
// (engine.ResolveZaloGroupAccess) resolved for the sender, never a lookup of
// its own. The order scope (and so the order work key) stays the group's
// across code changes, so held orders keep their payment flow; a turn whose
// group changed codes is stopped by the live access checks instead.
func personalZaloGroupIdentity(channel models.Channel, req personalZaloChatbotRequest, access engine.ZaloGroupAccess) (personalZaloERPIdentity, error) {
	if req.ThreadType != personalZaloThreadGroup || !access.Allowed || access.Internal ||
		access.CRMGroupID == "" || len(access.CustomerCodes) == 0 {
		return personalZaloERPIdentity{}, nil
	}
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	if err != nil {
		return personalZaloERPIdentity{}, err
	}
	return personalZaloERPIdentity{
		AgentType: "public", ID: "crm-group:" + access.CRMGroupID, CRMGroupID: access.CRMGroupID,
		OrderScope: personalZaloIdentityDigest(strings.Join([]string{req.AccountExternalID, access.CRMGroupID, mode.Mode, mode.Version}, "\x00")),
	}, nil
}

func personalZaloOrderIdentity(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) (personalZaloERPIdentity, error) {
	if req.ThreadType == personalZaloThreadGroup {
		access, err := personalZaloArrivalAccess(req)
		if err != nil {
			return personalZaloERPIdentity{}, err
		}
		return personalZaloGroupIdentity(channel, req, access)
	}
	identity, err := resolvePersonalZaloERPIdentity(ctx, channel, req)
	if err != nil || identity.ID == "" {
		return identity, err
	}
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	if err != nil {
		return personalZaloERPIdentity{}, err
	}
	identity.OrderScope = personalZaloIdentityDigest(strings.Join(
		[]string{req.AccountExternalID, req.ThreadType, identity.AgentType, identity.ID, mode.Mode, mode.Version}, "\x00"))
	return identity, nil
}

func personalZaloMayDraftOrder(p *engine.GroupPermissionContext, tool erpMCPTool) bool {
	if p == nil || !p.PersonalZalo || p.DryRun || p.PersonalZaloOrderScope == "" ||
		p.ChannelID == "" || p.ZaloUserID == "" || p.TurnID == "" ||
		(tool.resource != resourceOrderCreate && tool.resource != resourceOrderUpdate) || !p.ToolAllowed(tool.Name) {
		return false
	}
	switch p.AgentType {
	case "public":
		if p.CustomerCode == "" {
			return false
		}
	case "private":
		if p.ZaloGroupID != "" || personalZaloOrderPreview(p) {
			return false
		}
	default:
		return false
	}
	allowed, _ := orderactions.WriteScope(p, tool.resource)
	return allowed
}

// Only the gateway signs this turn marker. Internbot previews may reuse the
// cart and ERP reads, but never get a confirmable draft in order_actions.
func personalZaloOrderPreview(p *engine.GroupPermissionContext) bool {
	return p.Simulate || strings.HasPrefix(p.TurnID, internbotERPReadPrefix)
}

// orderAuditScopeSimulated marks an ERP audit row written by an Internbot
// preview: the order tool ran, but nothing was saved or sent to Cloudify.
const orderAuditScopeSimulated = "simulated"

// orderAuditScope is the scope_applied of an order tool's audit row.
func orderAuditScope(p *engine.GroupPermissionContext) string {
	if p != nil && p.PersonalZalo && personalZaloOrderPreview(p) {
		return orderAuditScopeSimulated
	}
	return ""
}

func chatOrderWorkKey(p *engine.GroupPermissionContext) string {
	if !p.PersonalZalo {
		return engine.BuildSessionKey(p.ChannelID, p.ZaloUserID, p.ZaloGroupID)
	}
	// Isolate each requester and chatbot mode, including in shared group sessions.
	return "personal-zalo-order:" + personalZaloIdentityDigest(strings.Join(
		[]string{p.ChannelID, p.ZaloGroupID, p.ZaloUserID, p.PersonalZaloOrderScope}, "\x00"))
}

func personalZaloOrderSummary(action *models.OrderAction, preview bool) string {
	draftTTL := orderactions.DraftTTL
	if action.CartID != "" {
		draftTTL = orderactions.CartDraftTTL
	}
	summary := strings.TrimSuffix(action.Summary, orderactions.ConfirmationFooter(draftTTL))
	summary = strings.TrimSpace(redactPersonalZaloInternbotSecrets(summary))
	if preview {
		summary = strings.NewReplacer("📝 XÁC NHẬN ĐƠN HÀNG", "TẠO ĐƠN", "📝 Xác nhận TẠO ĐƠN", "TẠO ĐƠN",
			"📝 Xác nhận SỬA ĐƠN", "SỬA ĐƠN").Replace(summary)
		return summary + "\n\nĐây là bản giả lập. Cloudify chưa thay đổi."
	}
	return summary + "\n" + orderactions.ConfirmationFooter(orderactions.DraftTTL)
}

// internbotOwnerPricesNote tells the supervisors why the simulated order has
// no prices: the source group has an owner who gets them privately.
const internbotOwnerPricesNote = "Nhóm này có chủ nhóm nên bản gửi vào nhóm không có giá. Khi đơn được tạo trên Cloudify, chủ nhóm nhận riêng bản có giá và mã QR thanh toán."

func personalZaloOrderPreviewKey(turnID string) string { return "internbot-order-preview:" + turnID }
func personalZaloOrderReceiptKey(turnID string) string { return "personal-zalo-order-turn:" + turnID }
func personalZaloOrderSourceKey(id string) string      { return "personal-zalo-order-draft:" + id }

func stagePersonalZaloOrder(ctx context.Context, p *engine.GroupPermissionContext, action *models.OrderAction, revision string) error {
	preview := personalZaloOrderPreview(p)
	if db.RedisClient == nil || (!preview && (action.Kind == orderactions.KindUpdate || orderactions.IsApprovalKind(action.Kind)) && revision == "") {
		return errors.New("order draft state unavailable")
	}
	action.Summary = personalZaloOrderSummary(action, preview)
	if preview && orderPricesHidden(ctx, p) {
		action.Summary += "\n" + internbotOwnerPricesNote
	}
	if personalZaloUTF16Len(action.Summary) > personalZaloOrderReplyLimit {
		return refuse("Bản tóm tắt quá dài để gửi đủ từng dòng trên Zalo. Hãy làm rõ cách chia yêu cầu trước khi lên đơn.")
	}
	if preview {
		// Persist only the text to be delivered. There is no action to confirm.
		return db.RedisClient.Set(ctx, personalZaloOrderPreviewKey(p.TurnID), action.Summary, orderactions.DraftTTL).Err()
	}
	action.ExpiresAt = time.Now().Add(orderactions.DraftTTL)
	proof := "create"
	if revision != "" {
		proof = revision
	}
	if err := db.RedisClient.Set(ctx, personalZaloOrderSourceKey(action.ID), proof, orderactions.DraftTTL).Err(); err != nil {
		return err
	}
	if err := orderactions.Save(ctx, action); err != nil {
		return err
	}
	if err := db.RedisClient.Set(ctx, personalZaloOrderReceiptKey(p.TurnID), action.ID, orderactions.DraftTTL).Err(); err != nil {
		orderactions.Decline(ctx, action.ID, p.ZaloUserID)
		return err
	}
	return nil
}

func personalZaloOrderDraftResult(p *engine.GroupPermissionContext, action *models.OrderAction) gin.H {
	var result gin.H
	if personalZaloOrderPreview(p) {
		result = gin.H{"status": "success", "message": "personal_zalo_order_preview_ready",
			"note": "Đã soạn bản giả lập cho nhóm giám thị. Cloudify chưa thay đổi."}
	} else {
		result = gin.H{"status": "success", "message": "personal_zalo_confirmation_ready",
			"note": "Hệ thống sẽ gửi bản xác nhận cùng hướng dẫn XÁC NHẬN. Đơn chưa được ghi."}
	}
	addOrderDebtHoldResult(result, action)
	return result
}

// personalZaloPreparedOrder returns the summary of the order this turn
// prepared, or "" when it prepared none. A read error is returned as such:
// the turn did prepare a draft, and the model's own reply must not go out in
// place of a confirmation that could not be read.
func personalZaloPreparedOrder(ctx context.Context, p *engine.GroupPermissionContext) (string, error) {
	if p == nil || p.PersonalZaloOrderScope == "" || db.RedisClient == nil {
		return "", nil
	}
	if personalZaloOrderPreview(p) {
		value, err := db.RedisClient.Get(ctx, personalZaloOrderPreviewKey(p.TurnID)).Result()
		if err == redis.Nil {
			return "", nil
		}
		return value, err
	}
	value, err := db.RedisClient.Get(ctx, personalZaloOrderReceiptKey(p.TurnID)).Result()
	if err == redis.Nil {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the order receipt for turn %s: %w", p.TurnID, err)
	}
	// The model has already answered; a retry would run it again. Without the
	// summary the draft is not shown, and it cannot be confirmed unshown.
	action, ok, err := orderactions.Pending(ctx, p.TenantID, chatOrderWorkKey(p))
	if err != nil {
		return "", fmt.Errorf("read the prepared draft for turn %s: %w", p.TurnID, err)
	}
	if !ok || action.ID != value {
		return "", nil
	}
	return action.Summary, nil
}

// personalZaloPreparedOrderReply is what the customer sees for a turn that
// prepared an order: the draft's summary, or, when the draft could not be
// read, the same "try again" a failed confirmation delivery gets. Staging then
// finds no matching draft, so no confirmation is ever sent for it.
func personalZaloPreparedOrderReply(ctx context.Context, p *engine.GroupPermissionContext) string {
	summary, err := personalZaloPreparedOrder(ctx, p)
	if err != nil {
		log.Printf("[personal-zalo-order] %v", err)
		return personalZaloOrderDeliveryUnavailable
	}
	return summary
}

func personalZaloOrderSendKey(receipt string) string { return "personal-zalo-order-send:" + receipt }

func stagePersonalZaloOrderDelivery(ctx context.Context, p *engine.GroupPermissionContext, req personalZaloChatbotRequest, summary string) string {
	if p == nil || personalZaloOrderPreview(p) || db.RedisClient == nil {
		return ""
	}
	id, err := db.RedisClient.Get(ctx, personalZaloOrderReceiptKey(p.TurnID)).Result()
	if err != nil {
		return ""
	}
	// Without a receipt the reply goes out unstaged, and a confirmation of it
	// is answered as unavailable: never as a write.
	action, ok, err := orderactions.Pending(ctx, p.TenantID, chatOrderWorkKey(p))
	if err != nil {
		log.Printf("[personal-zalo-order] stage the draft delivery for turn %s: %v", p.TurnID, err)
	}
	if !ok || action.ID != id || action.Summary != summary {
		return ""
	}
	receipt := uuid.NewString()
	value := id + "\x00" + personalZaloDeliveryBinding(req)
	if err := db.RedisClient.Set(ctx, personalZaloOrderSendKey(receipt), value, orderactions.DraftTTL).Err(); err != nil {
		return ""
	}
	return receipt
}

func acknowledgePersonalZaloOrder(ctx context.Context, req personalZaloChatbotRequest, now time.Time) (bool, error) {
	if db.RedisClient == nil || req.DeliverySentAt.IsZero() {
		return false, nil
	}
	value, err := db.RedisClient.Get(ctx, personalZaloOrderSendKey(req.DeliveryReceipt)).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	id, subject, ok := strings.Cut(value, "\x00")
	if !ok || subject != personalZaloDeliveryBinding(req) || req.DeliverySentAt.Before(req.SentAt) ||
		req.DeliverySentAt.After(now.Add(30*time.Second)) {
		return true, nil
	}
	return true, orderactions.MarkConfirmationDelivered(ctx, id, req.DeliverySentAt)
}

func findCloudifyOrderForDraft(ctx context.Context, client *pkg.CloudifyClient, code string) (map[string]any, error) {
	rows, err := client.SearchCustomEndpointWithBodyContext(ctx, "saorders/search", map[string]any{"SO_DON_HANG": code})
	if err != nil {
		return nil, err
	}
	var found map[string]any
	for _, row := range rows {
		if !strings.EqualFold(orderRecordCode(row), code) {
			continue
		}
		if found != nil {
			return nil, errors.New("multiple Cloudify rows share the same order code")
		}
		found = row
	}
	return found, nil
}

func cloudifyOrderRevision(row map[string]any) string {
	body, lines := orderBodyFromRow(row)
	data, _ := json.Marshal([]any{body, lines, orderCustomerCode(row)})
	return personalZaloIdentityDigest(string(data))
}

func personalZaloOrderAllowed(p *engine.GroupPermissionContext, resource, customerCode string) bool {
	allowed, scope := orderactions.WriteScope(p, resource)
	customerCode = leadingCustomerCode(customerCode)
	if !allowed || customerCode == "" {
		return false
	}
	if p.AgentType == "public" {
		return codesContain(p.CustomerCodes, customerCode)
	}
	var assigned []string
	if scope == "assigned" {
		groupIDs := make([]string, 0, len(p.Groups))
		for _, group := range p.Groups {
			groupIDs = append(groupIDs, group.GroupID)
		}
		var err error
		assigned, err = resolveGroupCustomerCodes(p.TenantID, groupIDs)
		if err != nil {
			return false
		}
	}
	return isOrderAuthorized(customerCode, scope, p.CustomerCodes, assigned)
}

// A signed short reply can only act on a delivered draft for the same
// requester and conversation. Bind the inbound message before mutating it.
func readPersonalZaloOrderReply(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest, identity personalZaloERPIdentity,
	settings map[string]models.AppSetting, currentText string) (string, personalZaloDirectGrant, bool) {
	var grant personalZaloDirectGrant
	reply := orderactions.ParseShortReply(currentText)
	paymentCode, reportsPayment := orderactions.ParsePaymentReport(currentText)
	approvalCode, confirmsApproval := orderactions.ParsePaymentApprovalConfirmation(currentText)
	// currentText is the signed anchor bubble, including on a collected turn.
	// A payment report is the customer's word: in a group only a member who
	// is not staff gives it, as on the OA.
	paymentTurn := (reportsPayment || confirmsApproval) && identity.AgentType == "public" &&
		((req.ThreadType == personalZaloThreadGroup && req.groupAccess != nil && !req.groupAccess.Staff) ||
			(req.ThreadType == personalZaloThreadUser && req.ThreadID == req.SenderID))
	agentToken := personalZaloERPAgentToken(settings, identity.AgentType)
	if (reply == orderactions.ReplyNone && !paymentTurn) || identity.OrderScope == "" || agentToken == "" || db.RedisClient == nil {
		return "", grant, false
	}
	p, err := resolvePersonalZaloIdentityPermissions(ctx, req, identity)
	if err != nil {
		return "", grant, false
	}
	grant = personalZaloDirectGrant{grantHash: personalZaloPermissionsHash(p), agentToken: agentToken, turnID: "order-confirmation"}
	p.PersonalZaloOrderScope = identity.OrderScope
	workKey := chatOrderWorkKey(&p)
	if paymentTurn {
		chat := orderactions.PaymentReportChat{
			TenantID: req.TenantID, ChannelID: req.ChannelID, WorkKey: workKey,
			SenderID: req.SenderID, GroupID: p.ZaloGroupID, CRMGroupID: identity.CRMGroupID, CustomerCodes: p.CustomerCodes, SentAt: req.SentAt,
			// ERP on and order_create in the requester's own scope: checked
			// now and again by orderactions around every Cloudify read and
			// the write.
			Allowed: func(ctx context.Context) (bool, error) {
				settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID,
					append([]string{"ai_agent_erp_token_" + identity.AgentType, "ai_agent_erp_token"}, erpActivationKeys...)...)
				if err != nil {
					return false, err
				}
				if personalZaloERPAgentToken(settings, identity.AgentType) == "" || !erpActiveForRole(settings, identity.AgentType) {
					return false, nil
				}
				current, err := resolvePersonalZaloIdentityPermissions(ctx, req, identity)
				if errors.Is(err, errPersonalZaloGroupScopeChanged) {
					return false, nil
				}
				if err != nil {
					return false, err
				}
				allowed, scope := orderactions.WriteScope(&current, resourceOrderCreate)
				return allowed && scope == "own", nil
			},
		}
		allowed, err := chat.Allowed(ctx)
		if err != nil {
			grant.turnID = "order-payment-report"
			return orderactions.PaymentCheckUnavailable, grant, true
		}
		if !allowed {
			return "", grant, false
		}
		grant.turnID = "order-payment-report"
		if confirmsApproval {
			grant.turnID = "order-payment-approval-confirmation"
			message, handled := orderactions.ConfirmReportedPayment(ctx, chat, approvalCode, cfg.EncryptionKey, func() (orderactions.Writer, error) {
				erpURL, erpDB, login, password, err := loadCloudifyCredentials(chat.TenantID, cfg)
				if err != nil {
					return nil, err
				}
				if erpURL == "" || login == "" || password == "" {
					return nil, errors.New("Cloudify credentials unavailable")
				}
				return &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: login, Password: password}, nil
			})
			return message, grant, handled
		}
		message, handled := orderactions.CheckReportedPayment(ctx, chat, paymentCode, cfg.EncryptionKey)
		return message, grant, handled
	}
	bindingKey := "personal-zalo-order-reply:" + personalZaloIdentityDigest(workKey+"\x00"+req.MessageID)
	bound, err := db.RedisClient.Get(ctx, bindingKey).Result()
	if err != nil && err != redis.Nil {
		return "", grant, true
	}
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND work_key = ?", req.TenantID, workKey)
	var action models.OrderAction
	if bound != "" {
		err = query.Where("id = ?", bound).Take(&action).Error
	} else {
		err = query.Where("expires_at > ?", time.Now()).Order("created_at DESC, id DESC").Take(&action).Error
	}
	if err != nil || !personalZaloOrderMatches(&action, req) || !orderactions.UsesShortConfirmation(action.Summary) {
		return "", grant, bound != ""
	}
	delivered, err := orderactions.ConfirmationDeliveredBefore(ctx, action.ID, req.SentAt)
	if err != nil {
		// The draft may be fine: ask for the confirmation again, not a new draft.
		return personalZaloOrderCheckUnavailable, grant, true
	}
	if !delivered {
		return orderactions.ConfirmationUnavailableText, grant, true
	}
	if bound == "" {
		if stored, err := db.RedisClient.SetNX(ctx, bindingKey, action.ID, orderactions.CartDraftTTL).Result(); err != nil || !stored {
			return "", grant, true
		}
	}
	if action.Status == orderactions.StatusPending && !action.ExpiresAt.After(time.Now()) {
		return "Dạ bản nháp đã hết hạn. Anh/chị gửi lại yêu cầu giúp em ạ.", grant, true
	}
	if reply == orderactions.ReplyDecline {
		if action.Status == orderactions.StatusPending && orderactions.Decline(ctx, action.ID, req.SenderID) {
			return "Dạ em đã bỏ bản nháp. Cloudify chưa có thay đổi.", grant, true
		}
		return "", grant, true
	}
	return confirmPersonalZaloOrder(ctx, cfg, req, identity, p, &action), grant, true
}

func personalZaloOrderMatches(action *models.OrderAction, req personalZaloChatbotRequest) bool {
	groupID := req.ThreadID
	if req.ThreadType == personalZaloThreadUser {
		if req.ThreadID != req.SenderID {
			return false
		}
		groupID = ""
	}
	return action.TenantID == req.TenantID && action.ChannelID == req.ChannelID &&
		action.ZaloGroupID == groupID && action.ZaloUserID == req.SenderID &&
		!req.SentAt.Before(action.CreatedAt)
}

// personalZaloOrderDeliveryUnavailable answers a turn whose order
// confirmation cannot be shown or staged; nothing was written.
const personalZaloOrderDeliveryUnavailable = "Dạ chưa thể gửi bản xác nhận đơn. Anh/chị thử lại giúp em ạ."

// personalZaloOrderCheckUnavailable: something the confirmation needs could
// not be read now; the draft stays as it is.
const personalZaloOrderCheckUnavailable = "Dạ em chưa thể kiểm tra để ghi đơn. Anh/chị thử gửi lại câu xác nhận sau ít phút ạ."

func confirmPersonalZaloOrder(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest, identity personalZaloERPIdentity,
	p engine.GroupPermissionContext, action *models.OrderAction) string {
	const noPermission = "Dạ phiên chat này hiện chưa có quyền ghi hoặc xác minh kết quả ghi đơn."
	const changedOrder = "Dạ đơn đã thay đổi sau khi lên bản nháp. Anh/chị gửi lại yêu cầu để em kiểm tra và lập bản xác nhận mới ạ."
	approval := orderactions.IsApprovalKind(action.Kind)
	resource := resourceOrderCreate
	if action.Kind == orderactions.KindUpdate || approval {
		resource = resourceOrderUpdate
	}
	if action.AgentType != identity.AgentType || !personalZaloOrderAllowed(&p, resource, action.CustomerCode) ||
		(approval && !orderApprovalToolAllowed(&p)) ||
		(!approval && action.Kind != orderactions.KindCreate && action.Kind != orderactions.KindUpdate) {
		return noPermission
	}
	if action.Status != orderactions.StatusPending {
		return orderactions.ConfirmedDraftReply(*action)
	}
	if db.RedisClient == nil {
		return personalZaloOrderCheckUnavailable
	}
	proof, err := db.RedisClient.Get(ctx, personalZaloOrderSourceKey(action.ID)).Result()
	if err != nil {
		return personalZaloOrderCheckUnavailable
	}
	erpURL, erpDB, login, password, err := loadCloudifyCredentials(req.TenantID, cfg)
	if err != nil || erpURL == "" || login == "" || password == "" {
		return personalZaloOrderCheckUnavailable
	}
	client := &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: login, Password: password}

	var existing []orderLine
	readUnchangedOrder := func() (map[string]any, bool, error) {
		row, err := findCloudifyOrderForDraft(ctx, client, action.OrderCode)
		if err != nil || row == nil {
			return nil, false, err
		}
		id, _ := orderRowID(row)
		revision := orderactions.ZaloOrderNoteRevision(row)
		if !approval {
			revision = cloudifyOrderRevision(row)
		}
		return row, id == action.OrderID && revision == proof, nil
	}
	if action.Kind == orderactions.KindUpdate || approval {
		release, locked := orderactions.TryLockZaloOrderWrite(ctx, req.TenantID, action.OrderCode)
		if !locked {
			return personalZaloOrderCheckUnavailable
		}
		defer release()
	}
	if action.Kind == orderactions.KindUpdate {
		row, unchanged, err := readUnchangedOrder()
		if err != nil {
			return personalZaloOrderCheckUnavailable
		}
		if !unchanged {
			orderactions.Decline(ctx, action.ID, req.SenderID)
			return changedOrder
		}
		_, existing = orderBodyFromRow(row)
	}

	needed, err := personalZaloOrderStockNeeded(action.Payload, existing)
	if err != nil {
		return personalZaloOrderCheckUnavailable
	}
	if len(needed) > 0 {
		// Available stock of just these SKUs, read now in one LIST_MA_HANG
		// request, so the order never takes more than Cloudify can promise.
		stock, ok := freshAvailableStock(ctx, client, personalZaloOrderStockSKUs(action.Payload, needed))
		if !ok {
			return personalZaloOrderCheckUnavailable
		}
		if sku := personalZaloOrderShortSKU(needed, stock.Quantities); sku != "" {
			orderactions.Decline(ctx, action.ID, req.SenderID)
			return fmt.Sprintf("Dạ kho tổng hiện chưa đủ cho mã %s theo bản nháp. Anh/chị muốn điều chỉnh như thế nào ạ?", sku)
		}
	}

	// Cloudify search cannot lock the remote row. Check its revision again
	// after the slow stock reads to avoid applying a stale draft.
	if action.Kind == orderactions.KindUpdate || approval {
		_, unchanged, err := readUnchangedOrder()
		if err != nil {
			return personalZaloOrderCheckUnavailable
		}
		if !unchanged {
			orderactions.Decline(ctx, action.ID, req.SenderID)
			return changedOrder
		}
	}
	// Commit rechecks the chat right before the write, after the slow reads.
	outcome, err := orderactions.Commit(ctx, action.ID, req.SenderID, client, func(ctx context.Context) (bool, error) {
		return currentPersonalZaloOrderAllowed(ctx, req, identity, action, resource)
	})
	if errors.Is(err, orderactions.ErrNoLongerAllowed) {
		return noPermission
	}
	if errors.Is(err, orderactions.ErrNotClaimable) {
		return ""
	}
	if err != nil {
		return personalZaloOrderCheckUnavailable
	}
	action.Status, action.OrderCode = outcome.Status, outcome.OrderCode
	if action.Kind == orderactions.KindCreate && outcome.Status == orderactions.StatusDone {
		return outcome.Message
	}
	return orderactions.ConfirmedDraftReply(*action)
}

func personalZaloOrderStockNeeded(payload string, existing []orderLine) (map[string]float64, error) {
	var body struct {
		Lines []orderLine `json:"DON_DAT_HANG_CHI_TIET"`
	}
	if err := json.Unmarshal([]byte(payload), &body); err != nil {
		return nil, err
	}
	totals := make(map[string]float64)
	for _, line := range body.Lines {
		totals[strings.ToUpper(strings.TrimSpace(line.SKU))] += line.Quantity
	}
	for _, line := range existing {
		totals[strings.ToUpper(strings.TrimSpace(line.SKU))] -= line.Quantity
	}
	for sku, quantity := range totals {
		if sku == "" || quantity <= 0 {
			delete(totals, sku)
		}
	}
	return totals, nil
}

// personalZaloOrderStockSKUs are the SKUs of needed as the draft writes them
// (needed folds them to upper case; Cloudify matches the exact code).
func personalZaloOrderStockSKUs(payload string, needed map[string]float64) []string {
	var body struct {
		Lines []orderLine `json:"DON_DAT_HANG_CHI_TIET"`
	}
	_ = json.Unmarshal([]byte(payload), &body)
	skus := make([]string, 0, len(needed))
	seen := map[string]bool{}
	for _, line := range body.Lines {
		sku := strings.TrimSpace(line.SKU)
		key := strings.ToUpper(sku)
		if _, want := needed[key]; want && !seen[key] {
			seen[key] = true
			skus = append(skus, sku)
		}
	}
	for key := range needed {
		if !seen[key] {
			skus = append(skus, key)
		}
	}
	return skus
}

func personalZaloOrderShortSKU(needed, stock map[string]float64) string {
	totals := make(map[string]float64, len(stock))
	for sku, total := range stock {
		totals[strings.ToUpper(strings.TrimSpace(sku))] += total
	}
	var short string
	for sku, qty := range needed {
		if totals[sku] < qty && (short == "" || sku < short) {
			short = sku
		}
	}
	return short
}

// Only the supervisor group receives the simulated operation.
func replyPersonalZaloInternbotOrder(c *gin.Context, cfg *config.Config, req personalZaloChatbotRequest, mode personalZaloInternbotConfig,
	identity personalZaloERPIdentity, grant personalZaloDirectGrant, text string) int {
	if text == "" || req.ThreadID == mode.SupervisorGroupID {
		return http.StatusNoContent
	}
	group := clipPersonalZaloInternbotText(strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(req.SourceName)), " "), 48)
	sender := clipPersonalZaloInternbotText(strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(req.SenderName)), " "), 48)
	source := "Chat riêng"
	if req.ThreadType == personalZaloThreadGroup {
		source = "Nhóm: " + firstNonEmpty(group, req.ThreadID)
	}
	message := fmt.Sprintf("Internbot · Giả lập đơn\n%s\nKhách: %s\n\n%s",
		source, firstNonEmpty(sender, req.SenderID), text)
	delivery, err := buildPersonalZaloInternbotDelivery(cfg.EncryptionKey, req, mode, identity, grant, message, nil)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	c.JSON(http.StatusOK, gin.H{"internbot_delivery": delivery})
	return http.StatusOK
}

// Revalidate after every Cloudify read. A group identity alone does not
// establish that the sender is still verified and belongs to the group.
func currentPersonalZaloOrderAllowed(ctx context.Context, req personalZaloChatbotRequest, identity personalZaloERPIdentity, action *models.OrderAction, resource string) (bool, error) {
	approval := orderactions.IsApprovalKind(action.Kind)
	// Re-resolve the live Chatbot channel. An Internbot channel cannot
	// confirm an order, including a stale draft created before a mode switch.
	// A database error is returned as such, never as "no".
	channel, enabled, err := personalZaloChatbotChannel(ctx, req)
	if err != nil || !enabled {
		return false, err
	}
	if approved, err := personalZaloThreadApproved(ctx, req); err != nil || !approved {
		return false, err
	}
	latest, err := personalZaloOrderIdentity(ctx, channel, req)
	if err != nil {
		return false, err
	}
	if latest.OrderScope != identity.OrderScope || latest.AgentType != action.AgentType {
		return false, nil
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID,
		append([]string{agentswitch.SettingKey, "ai_agent_erp_token_" + latest.AgentType, "ai_agent_erp_token"}, erpActivationKeys...)...)
	if err != nil {
		return false, err
	}
	if !personalZaloChatbotMasterEnabled(settings) || personalZaloERPAgentToken(settings, latest.AgentType) == "" {
		return false, nil
	}
	permission, err := resolvePersonalZaloIdentityPermissions(ctx, req, latest)
	if errors.Is(err, errPersonalZaloGroupScopeChanged) || errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if req.ThreadType == personalZaloThreadGroup {
		allowed, err := personalZaloGroupAccessForSideEffect(ctx, channel, req)
		if err != nil || !allowed || approval || !erpActiveForRole(settings, latest.AgentType) {
			return false, err
		}
		engine.LimitZaloGroupResources(&permission)
	}
	if !personalZaloOrderAllowed(&permission, resource, action.CustomerCode) ||
		(approval && (!orderApprovalToolAllowed(&permission) || !erpActiveForRole(settings, latest.AgentType))) {
		return false, nil
	}
	return true, nil
}
