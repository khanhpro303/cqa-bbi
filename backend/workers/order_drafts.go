package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const (
	orderDraftDeclinedMessage = "Đã huỷ đơn nháp. Chưa có thay đổi nào trên hệ thống."
	orderDraftERPDownMessage  = "Chưa kết nối được hệ thống ERP nên chưa ghi đơn được. Bạn thử lại sau ít phút giúp mình nhé."
)

// orderDraftReplyTime reads a signed, original user message. A collected turn
// or a fallback to the server clock cannot authorize an ERP write.
func orderDraftReplyTime(payload ZaloWebhookPayload, groupID string) time.Time {
	event := "user_send_text"
	if groupID != "" {
		event = "user_send_group_text"
	}
	if !payload.SignatureVerified || payload.CollectedTurn || payload.EventName != event || payload.Message.MsgID == "" ||
		payload.Sender.ID == "" || (groupID != "" && payload.Recipient.ID != groupID) {
		return time.Time{}
	}
	ms, err := strconv.ParseInt(payload.Timestamp, 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}
	}
	at := time.UnixMilli(ms)
	if at.After(time.Now().Add(30 * time.Second)) {
		return time.Time{}
	}
	return at
}

func readOAOrderPaymentReport(ctx context.Context, chat orderactions.PaymentReportChat, payload ZaloWebhookPayload,
	customerCode, encryptionKey string) (string, bool) {
	chat.SentAt = orderDraftReplyTime(payload, chat.GroupID)
	paymentCode, reportsPayment := orderactions.ParsePaymentReport(payload.Message.Text)
	approvalCode, confirmsApproval := orderactions.ParsePaymentApprovalConfirmation(payload.Message.Text)
	if (!reportsPayment && !confirmsApproval) || chat.SentAt.IsZero() || chat.SenderID != payload.Sender.ID {
		return "", false
	}
	// ERP on and order_create in the sender's own scope: checked now and
	// again by orderactions around every Cloudify read and the write.
	chat.Allowed = func(ctx context.Context) (bool, error) {
		if on, err := publicERPActive(ctx, chat.TenantID); err != nil || !on {
			return false, err
		}
		permissions, err := engine.ResolvePermissionsWithGroup(ctx, chat.TenantID, chat.SenderID, customerCode, "public", chat.CRMGroupID)
		if err != nil {
			return false, err
		}
		allowed, scope := orderactions.WriteScope(&permissions, orderactions.ResourceOrderCreate)
		return allowed && scope == "own", nil
	}
	if allowed, err := chat.Allowed(ctx); err != nil {
		return orderactions.PaymentCheckUnavailable, true
	} else if !allowed {
		return "", false
	}
	if confirmsApproval {
		return orderactions.ConfirmReportedPayment(ctx, chat, approvalCode, encryptionKey, func() (orderactions.Writer, error) {
			erpURL, erpDB, login, password, err := loadCloudifyCredentials(chat.TenantID, &config.Config{EncryptionKey: encryptionKey})
			if err != nil {
				return nil, err
			}
			if erpURL == "" || login == "" || password == "" {
				return nil, errors.New("Cloudify credentials unavailable")
			}
			return &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: login, Password: password}, nil
		})
	}
	return orderactions.CheckReportedPayment(ctx, chat, paymentCode, encryptionKey)
}

// isPendingZaloOrderReply leaves eligible order replies on their existing
// route. It only reads state and cannot authorize a confirmation.
func isPendingZaloOrderReply(ctx context.Context, tenantID, workKey, groupID string, payload ZaloWebhookPayload, hasSession bool) (bool, error) {
	at := orderDraftReplyTime(payload, groupID)
	if at.IsZero() {
		return false, nil
	}
	text := strings.TrimSpace(payload.Message.Text)
	short, legacy := orderactions.ParseShortReply(text), orderactions.ParseReply(text)
	if short == orderactions.ReplyNone && (!hasSession || legacy == orderactions.ReplyNone) {
		return false, nil
	}
	draft, ok, err := orderactions.Pending(ctx, tenantID, workKey)
	if err != nil || !ok || draft.ZaloUserID != payload.Sender.ID || draft.ZaloGroupID != groupID || at.Before(draft.CreatedAt) {
		return false, err
	}
	if orderactions.UsesShortConfirmation(draft.Summary) {
		return short != orderactions.ReplyNone, nil
	}
	return legacy != orderactions.ReplyNone, nil
}

// handleOrderDraftReply runs before the intent classifier. New drafts accept
// only the shared explicit commands once their summary was sent.
func handleOrderDraftReply(ctx context.Context, cfg *config.Config, adapter *channels.ZaloOAAdapter, tenantID, workKey, zaloGroupID string,
	payload ZaloWebhookPayload, channel models.Channel, groupAccess engine.ZaloGroupAccess, mayConfirmNote, mayConfirmApproval func(context.Context, string) (bool, error)) (bool, error) {
	at := orderDraftReplyTime(payload, zaloGroupID)
	text, senderID := strings.TrimSpace(payload.Message.Text), payload.Sender.ID
	short, legacy := orderactions.ParseShortReply(text), orderactions.ParseReply(text)
	if at.IsZero() || (short == orderactions.ReplyNone && legacy == orderactions.ReplyNone) {
		return false, nil
	}
	draft, ok, err := orderactions.Pending(ctx, tenantID, workKey)
	if err != nil {
		// Nothing was sent or written yet: the turn is retried.
		return false, err
	}
	if !ok || draft.ZaloUserID != senderID || draft.ZaloGroupID != zaloGroupID || at.Before(draft.CreatedAt) {
		return false, nil
	}
	send := func(message string) error {
		if err := sendChatReply(ctx, adapter, zaloGroupID, senderID, message); err != nil {
			// The draft may already be settled; a retry must not run this turn again.
			return fmt.Errorf("send order draft reply: %w: %w", err, asynq.SkipRetry)
		}
		return nil
	}

	reply := legacy
	if orderactions.UsesShortConfirmation(draft.Summary) {
		reply = short
		if reply != orderactions.ReplyNone {
			delivered, err := orderactions.ConfirmationDeliveredBefore(ctx, draft.ID, at)
			if err != nil {
				// Nothing was sent or written yet: the turn is retried.
				return false, err
			}
			if !delivered {
				return true, send(orderactions.ConfirmationUnavailableText)
			}
		}
	} else if db.RedisClient != nil {
		if n, err := db.RedisClient.Exists(ctx, workKey+engine.PendingOptionsSuffix).Result(); err == nil && n > 0 {
			return false, nil
		}
	}
	if reply == orderactions.ReplyNone {
		return false, nil
	}

	if reply == orderactions.ReplyDecline {
		if !orderactions.Decline(ctx, draft.ID, senderID) {
			return false, nil
		}
		log.Printf("[order_draft] draft %s declined by %s", draft.ID, senderID)
		if draft.CartID != "" {
			return true, send(orderCartDeclinedMessage)
		}
		return true, send(orderDraftDeclinedMessage)
	}
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil || erpURL == "" || erpLogin == "" || erpPassword == "" {
		log.Printf("[order_draft] cannot commit draft %s: ERP credentials unavailable: %v", draft.ID, err)
		return true, send(orderDraftERPDownMessage)
	}
	client := &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}
	var protection struct {
		Revision string `json:"_cqa_oa_order_note_revision"`
	}
	if err := json.Unmarshal([]byte(draft.Payload), &protection); err != nil {
		return true, send(orderDraftERPDownMessage)
	}
	approval := orderactions.IsApprovalKind(draft.Kind)
	if draft.Kind == orderactions.KindUpdate || draft.Kind == orderactions.KindCancel || approval {
		release, locked := orderactions.TryLockZaloOrderWrite(ctx, tenantID, draft.OrderCode)
		if !locked {
			return true, send(orderDraftERPDownMessage)
		}
		defer release()
	}
	// The authority this confirmation needs: in a group, the sender's group
	// access unchanged since the message arrived; for an approval or a
	// protected note, the ERP permission. It admits the confirmation here and
	// runs again inside Commit after the Cloudify reads, before the write.
	var refused string
	allowed := func(ctx context.Context) (bool, error) {
		refused = ""
		if zaloGroupID != "" {
			if ok, err := currentOAGroupOrderDraftAllowed(ctx, channel, draft, groupAccess); err != nil || !ok {
				return false, err
			}
		}
		// Each ERP check answers yes, no, or "could not read" (an error,
		// which leaves the draft pending instead of declining it).
		var check func(context.Context, string) (bool, error)
		switch {
		case approval:
			refused = "Dạ quyền duyệt đơn đã thay đổi. Anh/chị kiểm tra lại quyền ERP và gửi yêu cầu mới giúp em ạ."
			if protection.Revision == "" || mayConfirmApproval == nil {
				return false, nil
			}
			check = mayConfirmApproval
		case protection.Revision != "":
			refused = "Dạ quyền sửa đơn đã thay đổi. Anh/chị liên hệ nhân viên để kiểm tra giúp em ạ."
			if mayConfirmNote == nil {
				return false, nil
			}
			check = mayConfirmNote
		default:
			return true, nil
		}
		ok, err := check(ctx, draft.CustomerCode)
		if err != nil || !ok {
			return false, err
		}
		refused = ""
		return true, nil
	}
	// A refused check declines the draft; a group that no longer admits the
	// sender gets no reply. A check that could not be read leaves the draft
	// pending for the next confirmation.
	stopped := func(err error) (bool, error) {
		if err != nil {
			log.Printf("[order_draft] draft %s: recheck the chat's authority: %v", draft.ID, err)
			return true, send(orderDraftERPDownMessage)
		}
		orderactions.Decline(ctx, draft.ID, senderID)
		if refused == "" {
			return true, nil
		}
		return true, send(refused)
	}
	if ok, err := allowed(ctx); err != nil || !ok {
		return stopped(err)
	}
	if protection.Revision != "" {
		checkCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		rows, err := client.SearchCustomEndpointWithBodyContext(checkCtx, "saorders/search", map[string]any{"SO_DON_HANG": draft.OrderCode})
		// The read waits on Cloudify: the authority is checked again before
		// anything it returned, or its failure, is acted on or answered.
		if ok, checkErr := allowed(ctx); checkErr != nil || !ok {
			return stopped(checkErr)
		}
		if err != nil {
			return true, send(orderDraftERPDownMessage)
		}
		if approval {
			rows = exactCloudifyOrderRows(rows, draft.OrderCode)
		}
		if len(rows) != 1 || orderactions.ZaloOrderNoteRevision(rows[0]) != protection.Revision {
			orderactions.Decline(ctx, draft.ID, senderID)
			if approval {
				return true, send("Dạ trạng thái đơn đã thay đổi sau khi soạn bản nháp. Anh/chị gửi lại yêu cầu để em đối chiếu trước khi duyệt ạ.")
			}
			return true, send("Dạ thông tin đơn đã thay đổi sau khi soạn bản nháp. Anh/chị gửi lại yêu cầu để em đối chiếu trước khi sửa ạ.")
		}
	}
	// The revision check and Commit's own reads wait on Cloudify.
	outcome, err := orderactions.Commit(ctx, draft.ID, senderID, client, allowed)
	switch {
	case errors.Is(err, orderactions.ErrNoLongerAllowed):
		// Commit declined the draft.
		if refused == "" {
			return true, nil
		}
		return true, send(refused)
	case errors.Is(err, orderactions.ErrNotClaimable):
		log.Printf("[order_draft] draft %s no longer pending when %s confirmed", draft.ID, senderID)
	case err != nil:
		log.Printf("[order_draft] commit draft %s failed before writing: %v", draft.ID, err)
		return true, send(orderDraftERPDownMessage)
	default:
		log.Printf("[order_draft] draft %s (%s) committed by %s: status=%s order=%s", draft.ID, draft.Kind, senderID, outcome.Status, outcome.OrderCode)
	}
	return true, send(outcome.Message)
}

// currentOAGroupOrderDraftAllowed binds a delayed confirmation to the group's
// current classification, sender membership, customer codes, channel switches
// and ERP write permission, and to the sender's group access when the
// confirmation arrived (arrival). A draft never carries authority across a
// CRM edit. A database error is returned as such, never as "no".
func currentOAGroupOrderDraftAllowed(ctx context.Context, channel models.Channel, draft *models.OrderAction, arrival engine.ZaloGroupAccess) (bool, error) {
	if draft == nil || draft.ZaloGroupID == "" || draft.ChannelID != channel.ID ||
		draft.TenantID != channel.TenantID || draft.ZaloUserID == "" || draft.CustomerCode == "" {
		return false, nil
	}
	latest, ok, err := engine.CurrentZaloGroupChannel(ctx, channel, draft.ZaloGroupID)
	if err != nil || !ok {
		return false, err
	}
	access, err := engine.ResolveZaloGroupAccess(ctx, latest, draft.ZaloGroupID, draft.ZaloUserID)
	if err != nil {
		return false, err
	}
	if !access.Allowed || access.Internal || !access.Matches(arrival) ||
		!slices.ContainsFunc(access.CustomerCodes, func(code string) bool {
			return sameOAOrderCustomerCode(code, draft.CustomerCode)
		}) {
		return false, nil
	}
	resource := orderactions.ResourceOrderUpdate
	switch draft.Kind {
	case orderactions.KindCreate:
		resource = orderactions.ResourceOrderCreate
	case orderactions.KindUpdate:
	default:
		return false, nil
	}
	if on, err := publicERPActive(ctx, latest.TenantID); err != nil || !on {
		return false, err
	}
	permissions, err := engine.ResolveCRMGroupERPPermissions(ctx, latest.TenantID, access.CRMGroupID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Archived since the access was read.
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !slices.Equal(permissions.CustomerCodes, access.CustomerCodes) {
		return false, nil
	}
	engine.LimitZaloGroupResources(&permissions)
	allowed, scope := orderactions.WriteScope(&permissions, resource)
	return allowed && scope == "own", nil
}

// publicERPActive reads the tenant's ERP switch for customer writes: the
// integration flag, or a configured ERP URL where the flag was never saved.
// A database error is returned as such, never as "off".
func publicERPActive(ctx context.Context, tenantID string) (bool, error) {
	settings, err := readTenantSettings(ctx, tenantID, "erp_integration_active", "erp_api_url")
	if err != nil {
		return false, err
	}
	if flag, configured := settings["erp_integration_active"]; configured {
		return flag.ValuePlain == "true", nil
	}
	return strings.TrimSpace(settings["erp_api_url"].ValuePlain) != "", nil
}

func sameOAOrderCustomerCode(left, right string) bool {
	left, _, _ = strings.Cut(strings.TrimSpace(left), " - ")
	right, _, _ = strings.Cut(strings.TrimSpace(right), " - ")
	return left != "" && strings.EqualFold(left, right)
}

// mayConfirmOAOrderApproval: the sender is active staff on this OA with the
// private ERP order_update grant covering the order's customer. An error
// means a part of that could not be read: the caller retries, never refuses.
func mayConfirmOAOrderApproval(ctx context.Context, tenantID, channelID, senderID, orderCustomer string) (bool, error) {
	if db.DB == nil || tenantID == "" || channelID == "" || senderID == "" || strings.TrimSpace(orderCustomer) == "" {
		return false, nil
	}
	var currentStaff models.ZaloWhitelist
	err := db.DB.WithContext(ctx).Where(
		"tenant_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL) AND zalo_user_id = ? AND status = ?",
		tenantID, channelID, senderID, "active",
	).First(&currentStaff).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the approving staff member: %w", err)
	}
	settings, err := readTenantSettings(ctx, tenantID, "erp_private_active", "erp_integration_active", "erp_api_url")
	if err != nil {
		return false, fmt.Errorf("read the private ERP switch: %w", err)
	}
	if flag, configured := settings["erp_private_active"]; configured {
		if flag.ValuePlain != "true" {
			return false, nil
		}
	} else if flag, configured := settings["erp_integration_active"]; configured {
		if flag.ValuePlain != "true" {
			return false, nil
		}
	} else if strings.TrimSpace(settings["erp_api_url"].ValuePlain) == "" {
		return false, nil
	}

	permissions, err := engine.ResolvePermissionsWithGroup(ctx, tenantID, senderID, "", "private", "")
	if err != nil {
		return false, err
	}
	allowed, scope := orderactions.WriteScope(&permissions, orderactions.ResourceOrderUpdate)
	if !allowed {
		return false, nil
	}
	switch scope {
	case "all":
		return true, nil
	case "assigned":
		var groupIDs []string
		if err := db.DB.WithContext(ctx).Model(&models.CRMGroupEmployee{}).
			Where("zalo_whitelist_id = ? AND group_id IN (?)", currentStaff.ID, db.ActiveCRMGroupIDs()).
			Pluck("group_id", &groupIDs).Error; err != nil {
			return false, fmt.Errorf("read the staff member's assigned groups: %w", err)
		}
		if len(groupIDs) == 0 {
			return false, nil
		}
		codes, err := db.ReadGroupCustomerCodes(ctx, tenantID, groupIDs)
		if err != nil {
			return false, fmt.Errorf("read the assigned groups' customer codes: %w", err)
		}
		want, _, _ := strings.Cut(strings.TrimSpace(orderCustomer), " - ")
		for _, assigned := range codes {
			code, _, _ := strings.Cut(strings.TrimSpace(assigned), " - ")
			if strings.EqualFold(code, want) {
				return true, nil
			}
		}
	}
	return false, nil
}

func exactCloudifyOrderRows(rows []map[string]any, orderCode string) []map[string]any {
	want := strings.TrimSpace(orderCode)
	matches := make([]map[string]any, 0, 1)
	for _, row := range rows {
		if strings.EqualFold(cloudifyOrderCode(row), want) {
			matches = append(matches, row)
		}
	}
	return matches
}

func cloudifyOrderCode(row map[string]any) string {
	for _, key := range []string{"MA_HOA_DON", "SO_DON_HANG"} {
		switch value := row[key].(type) {
		case string:
			if code := strings.TrimSpace(value); code != "" {
				return code
			}
		case []any:
			if len(value) > 1 {
				if code, ok := value[1].(string); ok && strings.TrimSpace(code) != "" {
					return strings.TrimSpace(code)
				}
			}
		}
	}
	return ""
}
