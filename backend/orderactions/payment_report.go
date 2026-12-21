package orderactions

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

var (
	paymentReportPhrase = regexp.MustCompile(`^(?:da )?(?:(?:em|anh|chi|toi|minh|ben em) )?da (?:thanh toan|chuyen khoan)(?: roi)?(?: a)?$`)
	paymentReportCode   = regexp.MustCompile(`^[\p{L}0-9][\p{L}0-9_-]{0,63}$`)
)

// ParsePaymentReport recognizes a standalone payment report, optionally with
// an order code. Questions and partial or future payments go to the usual chat.
func ParsePaymentReport(text string) (code string, ok bool) {
	if strings.ContainsAny(text, "?？\r\n") {
		return "", false
	}
	text = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(text), ".!"))
	if paymentReportPhrase.MatchString(normalize(text)) {
		return "", true
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return "", false
	}
	if normalize(words[len(words)-1]) == "a" {
		words = words[:len(words)-1]
	}
	if len(words) < 2 {
		return "", false
	}
	code = words[len(words)-1]
	if !paymentReportCode.MatchString(code) || !strings.ContainsAny(code, "0123456789") {
		return "", false
	}
	words = words[:len(words)-1]
	if normalize(words[len(words)-1]) == "don" {
		words = words[:len(words)-1]
	} else if strings.IndexFunc(code, unicode.IsLetter) < 0 {
		return "", false
	}
	if !paymentReportPhrase.MatchString(normalize(strings.Join(words, " "))) {
		return "", false
	}
	return code, true
}

// PaymentReportChat is the verified requester's current chat and customer scope.
type PaymentReportChat struct {
	TenantID, ChannelID, WorkKey, SenderID, GroupID string
	// CRMGroupID is the CRM record the requester's ERP permissions come
	// from. In a Zalo group the shared policy must still resolve the group
	// to this record, so Allowed and the group check judge the same one.
	CRMGroupID    string
	CustomerCodes []string
	SentAt        time.Time
	// Allowed is the surface's live check of the requester's ERP authority
	// for this report (ERP on, order_create in their own scope): the same
	// check that admitted the message, run again wherever Cloudify was read
	// or is about to be written. A database error is returned as such.
	Allowed func(context.Context) (bool, error)
}

// groupCustomerNow is the shared group policy's live answer (a variable for tests).
var groupCustomerNow = engine.ZaloGroupCustomerNow

// paymentChatCurrent: before Cloudify is read for a payment report, before
// anything read is shown or offered, and right before the write, the
// requester must still hold the ERP authority their surface checked
// (chat.Allowed). In a group, a payment report is also the group customer's
// word: the shared group policy must still admit the sender as that
// customer, under the same codes and CRM record, on a channel that still
// serves the group.
// Otherwise the turn is dropped without a reply. A check that could not be
// read (a database error) is an error: the requester is asked to try again.
func paymentChatCurrent(ctx context.Context, chat PaymentReportChat) (bool, error) {
	if chat.Allowed == nil {
		return false, nil
	}
	if ok, err := chat.Allowed(ctx); err != nil || !ok {
		return false, err
	}
	if chat.GroupID == "" {
		return true, nil
	}
	return groupCustomerNow(ctx, chat.TenantID, chat.ChannelID, chat.GroupID, chat.CRMGroupID, chat.SenderID, chat.CustomerCodes)
}

// PaymentCheckUnavailable is the answer when a payment report could not be
// checked now (Cloudify or the chat's authority could not be read).
const PaymentCheckUnavailable = "Dạ em chưa xác minh được công nợ trên Cloudify. Anh/chị thử nhắn lại sau ít phút giúp em ạ."
const paymentOverdue = "Dạ Cloudify vẫn ghi nhận công nợ quá hạn. Đơn chưa được duyệt để soạn. Nếu anh/chị vừa thanh toán, vui lòng thử lại sau khi kế toán cập nhật ạ."
const paymentCandidateLimit = 4

// CheckReportedPayment verifies the debt of the pending orders before offering
// the customer a choice. The customer must explicitly confirm an order code.
// An empty reply with handled=true drops the turn without a reply.
func CheckReportedPayment(ctx context.Context, chat PaymentReportChat, code, encryptionKey string) (string, bool) {
	actions, err := findHeldPaymentOrders(ctx, chat, code)
	if err != nil {
		return PaymentCheckUnavailable, true
	}
	if len(actions) == 0 {
		if code == "" {
			return "", false
		}
		return "Dạ em chưa tìm thấy đơn này trong cuộc trò chuyện. Anh/chị kiểm tra lại mã đơn giúp em ạ.", true
	}
	if code != "" && len(actions) != 1 {
		return PaymentCheckUnavailable, true
	}
	more := len(actions) > paymentCandidateLimit
	if more {
		actions = actions[:paymentCandidateLimit]
	}
	if current, err := paymentChatCurrent(ctx, chat); err != nil || !current {
		return paymentCheckReply(err), true
	}
	message, offer := reportedPaymentReply(ctx, actions, more, encryptionKey)
	// The Cloudify reads take seconds: what they found is shown or offered
	// only while the sender is still the group's customer.
	if current, err := paymentChatCurrent(ctx, chat); err != nil || !current {
		return paymentCheckReply(err), true
	}
	if len(offer) > 0 && savePaymentApprovalOffer(ctx, chat, offer) != nil {
		return PaymentCheckUnavailable, true
	}
	return message, true
}

// paymentCheckReply answers a turn the chat's authority check stopped:
// nothing when it was refused, "try again" when it could not be read.
func paymentCheckReply(err error) string {
	if err != nil {
		return PaymentCheckUnavailable
	}
	return ""
}

// reportedPaymentReply reads Cloudify for the held orders: the reply, and the
// orders to offer for approval when their debt is verified clear.
func reportedPaymentReply(ctx context.Context, actions []models.OrderAction, more bool, encryptionKey string) (string, []models.OrderAction) {
	pending, message := pendingPaymentOrders(ctx, actions, encryptionKey)
	if message != "" {
		return message, nil
	}
	if len(pending) == 0 && !more {
		return "Dạ các đơn em tìm thấy đều đã được duyệt hoặc đã hủy trên Cloudify ạ.", nil
	}

	// One fresh ledger read per exact ERP customer, regardless of order count.
	// If a chat covers multiple customer accounts, the offer includes only
	// orders whose entire set of customer accounts was verified clear.
	checkAccounts := pending
	if len(pending) == 0 {
		checkAccounts = actions
	}
	debtCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	checked := make(map[string]bool, len(checkAccounts))
	for _, action := range checkAccounts {
		if checked[action.CustomerERPMA] {
			continue
		}
		checked[action.CustomerERPMA] = true
		hold, err := customerdebt.CheckApprovalHold(debtCtx, db.DB, action.TenantID, encryptionKey, action.CustomerERPMA)
		switch customerPaymentDebtStatus(hold, err) {
		case StatusDebtHold:
			return paymentOverdue, nil
		case StatusDebtUnverified:
			return PaymentCheckUnavailable, nil
		}
	}
	if len(pending) == 0 {
		return "Dạ anh/chị nhắn “đã thanh toán” kèm mã đơn để em kiểm tra đúng đơn cần duyệt ạ.", nil
	}
	lines := make([]string, 0, len(pending))
	for _, action := range pending {
		lines = append(lines, "XÁC NHẬN DUYỆT "+action.OrderCode)
	}
	intro := "Dạ Cloudify đã xác minh anh/chị hết công nợ quá hạn. Anh/chị dùng tin nhắn bên dưới để xác nhận duyệt đơn."
	if len(pending) > 1 {
		intro = "Dạ Cloudify đã xác minh anh/chị hết công nợ quá hạn. Anh/chị nhắn một trong các dòng bên dưới để chọn đơn cần duyệt."
	}
	message = intro + "\n" + strings.Join(lines, "\n")
	if more {
		message += "\nNếu cần duyệt đơn khác, anh/chị nhắn “đã thanh toán” kèm mã đơn đó giúp em ạ."
	}
	return message, pending
}

func findHeldPaymentOrders(ctx context.Context, chat PaymentReportChat, code string) ([]models.OrderAction, error) {
	if db.DB == nil || chat.TenantID == "" || chat.ChannelID == "" || chat.WorkKey == "" || chat.SenderID == "" || chat.SentAt.IsZero() {
		return nil, nil
	}
	var codes []string
	for _, customer := range chat.CustomerCodes {
		bare, _, _ := strings.Cut(strings.TrimSpace(customer), " - ")
		if bare != "" {
			codes = append(codes, bare)
		}
	}
	if len(codes) == 0 {
		return nil, nil
	}
	query := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND channel_id = ? AND work_key = ? AND zalo_user_id = ? AND zalo_group_id = ?",
			chat.TenantID, chat.ChannelID, chat.WorkKey, chat.SenderID, chat.GroupID).
		Where("kind = ? AND status = ? AND agent_type = ? AND customer_code IN ?", KindCreate, StatusDone, "public", codes).
		Where("confirmed_at <= ? AND order_code <> '' AND customer_erp_ma <> ''", chat.SentAt).
		Where("JSON_UNQUOTE(JSON_EXTRACT(debt_hold, '$.mode')) = ? AND JSON_UNQUOTE(JSON_EXTRACT(debt_hold, '$.blocked')) = 'true'", customerdebt.HoldModeOn)
	if code != "" {
		query = query.Where("order_code = ?", code)
	}
	var actions []models.OrderAction
	err := query.Order("confirmed_at DESC, id DESC").Limit(paymentCandidateLimit + 1).Find(&actions).Error
	return actions, err
}

func pendingPaymentOrders(ctx context.Context, actions []models.OrderAction, encryptionKey string) ([]models.OrderAction, string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var pending []models.OrderAction
	for _, action := range actions {
		order, err := readPaymentOrder(ctx, action, encryptionKey)
		if err != nil {
			return nil, PaymentCheckUnavailable
		}
		if closed := closedPaymentOrderMessage(order); closed != "" {
			if len(actions) == 1 {
				return nil, closed
			}
		} else if order.ApprovalStatus == ApprovalStatusPending {
			action.OrderID = order.ID
			pending = append(pending, action)
		} else {
			return nil, PaymentCheckUnavailable
		}
	}
	return pending, ""
}

func closedPaymentOrderMessage(order cloudifyorders.Order) string {
	switch {
	case cloudifyorders.NormalizeStatus(order.Status) == OrderStatusCancelled:
		return fmt.Sprintf("Dạ đơn %s đã được hủy trên Cloudify.", order.Code)
	case order.ApprovalStatus == ApprovalStatusApproved:
		return fmt.Sprintf("Dạ đơn %s đã được duyệt trên Cloudify.", order.Code)
	default:
		return ""
	}
}

func readPaymentOrder(ctx context.Context, action models.OrderAction, encryptionKey string) (cloudifyorders.Order, error) {
	order, err := cloudifyorders.LookupOrderApproval(ctx, db.DB, action.TenantID, encryptionKey, action.OrderCode)
	if err != nil {
		return order, err
	}
	if !strings.EqualFold(order.CustomerCode, action.CustomerCode) ||
		(strings.Contains(order.CustomerERPLabel, " - ") && !strings.EqualFold(order.CustomerERPLabel, action.CustomerERPMA)) ||
		(action.OrderID > 0 && order.ID != action.OrderID) {
		return cloudifyorders.Order{}, errors.New("Cloudify order identity changed")
	}
	return order, nil
}

func customerPaymentDebtStatus(hold customerdebt.Hold, err error) string {
	switch {
	case err != nil || hold.Mode != customerdebt.HoldModeOn:
		return StatusDebtUnverified
	case hold.Reason == customerdebt.HoldReasonOverdueDebt:
		return StatusDebtHold
	case hold.Reason != customerdebt.HoldReasonUnderThreshold || hold.Blocked:
		return StatusDebtUnverified
	default:
		return ""
	}
}
