package orderactions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm/clause"
)

const paymentConfirmationUnavailable = "Dạ em chưa có xác nhận hợp lệ cho mã đơn này. Anh/chị nhắn “đã thanh toán” kèm mã đơn để em kiểm tra lại ạ."

// ParsePaymentApprovalConfirmation requires a code so this cannot answer an
// unrelated create, update, or cancel confirmation.
func ParsePaymentApprovalConfirmation(text string) (string, bool) {
	if strings.ContainsAny(text, "?？\r\n") {
		return "", false
	}
	words := strings.Fields(strings.TrimRight(strings.TrimSpace(text), ".!"))
	if len(words) < 2 {
		return "", false
	}
	code := words[len(words)-1]
	prefix := normalize(strings.Join(words[:len(words)-1], " "))
	if (prefix != "xac nhan duyet" && prefix != "xac nhan duyet don") ||
		!paymentReportCode.MatchString(code) || !strings.ContainsAny(code, "0123456789") {
		return "", false
	}
	return code, true
}

type paymentApprovalOffer struct {
	ID        string                           `json:"id"`
	OfferedAt time.Time                        `json:"offered_at"`
	Orders    map[string]paymentApprovalChoice `json:"orders"`
}

type paymentApprovalChoice struct {
	ActionID   string `json:"action_id"`
	ERPOrderID int64  `json:"erp_order_id"`
}

func paymentApprovalOfferKey(chat PaymentReportChat) string {
	binding := strings.Join([]string{chat.TenantID, chat.ChannelID, chat.WorkKey, chat.SenderID, chat.GroupID}, "\x00")
	return fmt.Sprintf("zalo-payment-approval:%x", sha256.Sum256([]byte(binding)))
}

func savePaymentApprovalOffer(ctx context.Context, chat PaymentReportChat, orders []models.OrderAction) error {
	offer := paymentApprovalOffer{
		ID:        uuid.NewString(),
		OfferedAt: time.Now().Truncate(time.Millisecond),
		Orders:    make(map[string]paymentApprovalChoice, len(orders)),
	}
	for _, action := range orders {
		offer.Orders[strings.ToUpper(action.OrderCode)] = paymentApprovalChoice{ActionID: action.ID, ERPOrderID: action.OrderID}
	}
	raw, err := json.Marshal(offer)
	if err != nil {
		return err
	}
	if db.RedisClient == nil {
		return fmt.Errorf("payment approval state unavailable")
	}
	return db.RedisClient.Set(ctx, paymentApprovalOfferKey(chat), raw, DraftTTL).Err()
}

// ConfirmReportedPayment approves only a held order that was explicitly
// offered to the same requester. Commit rechecks debt after claiming the
// approval; the requester's authority (paymentChatCurrent) is checked
// before each Cloudify read, after it, and immediately before the write.
// An empty reply with handled=true drops the turn without a reply.
func ConfirmReportedPayment(ctx context.Context, chat PaymentReportChat, code, encryptionKey string, newWriter func() (Writer, error)) (string, bool) {
	if db.RedisClient == nil || db.DB == nil || code == "" || newWriter == nil {
		return paymentConfirmationUnavailable, true
	}
	key := paymentApprovalOfferKey(chat)
	raw, err := db.RedisClient.Get(ctx, key).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		// An unread offer is not "no offer": the customer is asked to try
		// again, not to report the payment anew.
		return PaymentCheckUnavailable, true
	}
	var offer paymentApprovalOffer
	if err != nil || json.Unmarshal([]byte(raw), &offer) != nil || offer.ID == "" || !chat.SentAt.After(offer.OfferedAt) {
		return paymentConfirmationUnavailable, true
	}
	choice := offer.Orders[strings.ToUpper(code)]
	if choice.ActionID == "" || choice.ERPOrderID <= 0 {
		return paymentConfirmationUnavailable, true
	}
	actions, err := findHeldPaymentOrders(ctx, chat, code)
	if err != nil {
		return PaymentCheckUnavailable, true
	}
	if len(actions) != 1 || actions[0].ID != choice.ActionID {
		return paymentConfirmationUnavailable, true
	}
	action := actions[0]
	release, locked := TryLockZaloOrderWrite(ctx, action.TenantID, action.OrderCode)
	if !locked {
		return paymentConfirmationUnavailable, true
	}
	defer release()
	if current, err := paymentChatCurrent(ctx, chat); err != nil || !current {
		return paymentCheckReply(err), true
	}

	orderCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	order, err := readPaymentOrder(orderCtx, action, encryptionKey)
	cancel()
	// What Cloudify returned is shown only to a requester still entitled.
	if current, err := paymentChatCurrent(ctx, chat); err != nil || !current {
		return paymentCheckReply(err), true
	}
	if err != nil || order.ID != choice.ERPOrderID {
		return PaymentCheckUnavailable, true
	}
	if closed := closedPaymentOrderMessage(order); closed != "" {
		return closed, true
	}
	if order.ApprovalStatus != ApprovalStatusPending {
		return PaymentCheckUnavailable, true
	}
	writer, err := newWriter()
	if err != nil || writer == nil {
		return paymentConfirmationUnavailable, true
	}
	// Consume the particular offer so two codes from one reply menu cannot
	// both be claimed, even if they use different order locks.
	consumed, err := db.RedisClient.Eval(ctx,
		`if redis.call("GET",KEYS[1]) == ARGV[1] then return redis.call("DEL",KEYS[1]) end return 0`,
		[]string{key}, raw).Int()
	if err != nil {
		// Whether the offer was consumed is unknown; nothing was written.
		return PaymentCheckUnavailable, true
	}
	if consumed != 1 {
		return paymentConfirmationUnavailable, true
	}
	reply, handedBack := commitPaymentApproval(ctx, chat, action, order.ID, order.Code, writer)
	if handedBack {
		// Nothing was written and the approval is pending again: the offer
		// comes back for the rest of its life, unless a newer one replaced it.
		if ttl := DraftTTL - time.Since(offer.OfferedAt); ttl > 0 {
			if err := db.RedisClient.SetNX(context.WithoutCancel(ctx), key, raw, ttl).Err(); err != nil {
				// The customer is told to try again; without the offer the
				// retry is answered with how to report the payment anew.
				log.Printf("[payment-approval] restore the offer for order %s: %v", action.OrderCode, err)
			}
		}
	}
	return reply, true
}

// commitPaymentApproval reports handedBack when the requester's authority
// could not be read before the write: nothing was written and the approval
// is pending again (ErrHandedBack).
func commitPaymentApproval(ctx context.Context, chat PaymentReportChat, source models.OrderAction, orderID int64, orderCode string, writer Writer) (string, bool) {
	// One durable approval action per originally held create. Use a separate
	// work key so this approval never replaces a live chat's ordinary draft.
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("zalo-payment-approval:"+source.ID)).String()
	now := time.Now()
	approval := models.OrderAction{
		ID: id, TenantID: source.TenantID, WorkKey: "zalo-payment-approval:" + source.ID,
		ChannelID: source.ChannelID, ZaloUserID: source.ZaloUserID, ZaloGroupID: source.ZaloGroupID,
		AgentType: "public", Kind: KindApprove, Status: StatusPending,
		CustomerCode: source.CustomerCode, CustomerERPMA: source.CustomerERPMA, CustomerName: source.CustomerName,
		OrderID: orderID, OrderCode: orderCode, Payload: "{}", ExpiresAt: now.Add(DraftTTL),
	}
	database := db.DB.WithContext(ctx)
	if err := database.Clauses(clause.OnConflict{DoNothing: true}).Create(&approval).Error; err != nil {
		return paymentConfirmationUnavailable, false
	}
	if err := database.Take(&approval, "id = ?", id).Error; err != nil || approval.OrderID != orderID ||
		approval.OrderCode != orderCode || approval.CustomerERPMA != source.CustomerERPMA {
		return paymentConfirmationUnavailable, false
	}
	switch approval.Status {
	case StatusPending:
		if approval.ExpiresAt.After(now) {
			break
		}
		fallthrough
	case StatusDebtHold, StatusDebtUnverified, StatusDeclined:
		// These states have not sent the Cloudify write and can be tried
		// again with a new successful payment check and customer offer.
		reset := database.Model(&models.OrderAction{}).Where("id = ? AND status = ?", approval.ID, approval.Status).
			Updates(map[string]any{"status": StatusPending, "expires_at": now.Add(DraftTTL), "error": ""})
		if reset.Error != nil || reset.RowsAffected != 1 {
			return paymentConfirmationUnavailable, false
		}
	case StatusDone:
		return fmt.Sprintf("Dạ đơn %s đang chờ duyệt lại trên Cloudify. Anh/chị liên hệ nhân viên để kiểm tra giúp em ạ.", orderCode), false
	default:
		// In particular, a timed-out or unverified write is never retried.
		if message := ConfirmedDraftReply(approval); message != "" {
			return message, false
		}
		return paymentConfirmationUnavailable, false
	}
	outcome, err := Commit(ctx, approval.ID, approval.ZaloUserID, writer, func(ctx context.Context) (bool, error) {
		return paymentChatCurrent(ctx, chat)
	})
	switch {
	case errors.Is(err, ErrNoLongerAllowed):
		return "", false
	case errors.Is(err, ErrHandedBack):
		return PaymentCheckUnavailable, true
	case err != nil:
		return paymentConfirmationUnavailable, false
	}
	return outcome.Message, false
}
