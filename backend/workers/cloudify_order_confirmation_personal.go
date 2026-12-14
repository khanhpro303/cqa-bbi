package workers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
)

// PersonalOrderReply is a customer's message in a personal Zalo group linked
// to a CRM group. The caller has already checked that the sender is not staff.
type PersonalOrderReply struct {
	Channel        models.Channel
	CRMGroupID     string
	ZaloGroupID    string
	SenderID       string
	SenderName     string
	MessageID      string
	QuoteMessageID string
	Text           string
	At             time.Time
	// Previous is the group message just before this reply and Quoted the
	// message it quotes, each set only when the Zalo account itself sent it.
	Previous *PersonalOrderAnchor
	Quoted   *PersonalOrderAnchor
}

type PersonalOrderAnchor struct {
	Text   string
	SentAt time.Time
}

// PersonalOrderConfirmation is the outcome of CapturePersonalOrderConfirmation.
// Reply, when set, is the group message to send (an overdue-debt reminder).
type PersonalOrderConfirmation struct {
	Handled bool
	Reply   string
}

// CapturePersonalOrderConfirmation records a customer's confirmation of a new
// order notice that the personal Zalo Chatbot sent to the group, the same way
// OA group replies are recorded: the reply must point at one tracked notice,
// the order and the group's customer code must still match, and the AI
// (editable prompt "Xác nhận đơn") decides whether the message approves it.
func CapturePersonalOrderConfirmation(ctx context.Context, cfg *config.Config, r PersonalOrderReply) (PersonalOrderConfirmation, error) {
	text := strings.TrimSpace(r.Text)
	if db.DB == nil || cfg == nil || text == "" || len(r.Text) > 8000 || r.CRMGroupID == "" || r.ZaloGroupID == "" ||
		r.SenderID == "" || len(r.SenderID) > 255 || r.MessageID == "" || len(r.MessageID) > 255 ||
		len(r.QuoteMessageID) > 255 || r.At.IsZero() {
		return PersonalOrderConfirmation{}, nil
	}
	tx := db.DB.WithContext(ctx)
	keySum := sha256.Sum256([]byte(r.Channel.TenantID + "\x00" + r.Channel.ID + "\x00" + r.ZaloGroupID + "\x00" + r.MessageID))
	key := hex.EncodeToString(keySum[:])
	var previous int64
	if err := tx.Model(&models.CloudifyOrderConfirmation{}).Where("reply_key = ?", key).Count(&previous).Error; err != nil || previous > 0 {
		return PersonalOrderConfirmation{Handled: previous > 0}, err
	}

	var notices []models.CloudifyOrderConfirmation
	if err := tx.Model(&models.CloudifyOrderConfirmation{}).
		Select("id", "tenant_id", "channel_id", "group_id", "zalo_group_id", "order_id", "order_code", "customer_code", "customer_ma", "customer_erp_id", "delivered_at").
		Where("tenant_id = ? AND group_id = ? AND channel_id = ? AND zalo_group_id = ?", r.Channel.TenantID, r.CRMGroupID, r.Channel.ID, r.ZaloGroupID).
		Where("outbound_message_id = '' AND confirmed_at IS NULL AND delivered_at <= ?", r.At.UTC().Add(2*time.Second)).
		Order("delivered_at DESC, id DESC").Limit(50).Find(&notices).Error; err != nil || len(notices) == 0 {
		return PersonalOrderConfirmation{}, err
	}
	notice := personalOrderNoticeForReply(notices, r)
	if notice == nil {
		return PersonalOrderConfirmation{}, nil
	}
	ma := notice.CustomerMA
	if ma == "" {
		ma = notice.CustomerCode
	}
	linked := func(ma string) (bool, error) {
		return personalGroupServesCustomer(db.DB.WithContext(ctx), r, ma)
	}
	if ok, err := linked(ma); err != nil || !ok {
		return PersonalOrderConfirmation{}, err
	}
	if matches, err := orderApprovalSnapshotMatches(tx, r.Channel.TenantID, *notice); err != nil || !matches {
		return PersonalOrderConfirmation{}, err
	}
	approved, err := classifyOrderApproval(ctx, cfg, r.Channel.TenantID, notice.OrderCode, text)
	if err != nil || !approved {
		return PersonalOrderConfirmation{}, err
	}
	// Recheck mutable CRM links after the AI call before accepting consent.
	if ok, err := linked(ma); err != nil || !ok {
		return PersonalOrderConfirmation{}, err
	}
	if matches, err := orderApprovalSnapshotMatches(tx, r.Channel.TenantID, *notice); err != nil || !matches {
		return PersonalOrderConfirmation{}, err
	}
	senderName := strings.TrimSpace(r.SenderName)
	if len(senderName) > 255 {
		senderName = senderName[:255]
	}
	result := tx.Model(&models.CloudifyOrderConfirmation{}).
		Where("tenant_id = ? AND id = ? AND confirmed_at IS NULL", r.Channel.TenantID, notice.ID).
		Updates(map[string]any{
			"confirmed_at": r.At.UTC(), "sender_id": r.SenderID, "sender_name": senderName,
			"message_id": r.MessageID, "quote_message_id": r.QuoteMessageID, "reply_key": key,
			"text": r.Text,
		})
	if result.Error != nil || result.RowsAffected != 1 {
		return PersonalOrderConfirmation{}, result.Error
	}
	realtime.Publish(ctx, r.Channel.TenantID, realtime.EventCloudifyOrdersUpdated)
	debtCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	reply, err := orderConfirmationDebtReply(debtCtx, cfg, *notice, linked)
	if err != nil {
		log.Printf("[cloudify-orders] debt reminder for personal Zalo confirmation %s failed: %v", notice.ID, err)
	}
	return PersonalOrderConfirmation{Handled: true, Reply: reply}, nil
}

// personalOrderNoticeForReply anchors a reply to one open notice: the one its
// quoted account message names, the one the reply itself names, or the
// notice the account sent just before the reply. Without Zalo message IDs
// from the gateway, the order code and the group's history stand in for
// OA's quote and history checks.
func personalOrderNoticeForReply(notices []models.CloudifyOrderConfirmation, r PersonalOrderReply) *models.CloudifyOrderConfirmation {
	named := func(text string) *models.CloudifyOrderConfirmation {
		var match *models.CloudifyOrderConfirmation
		for i := range notices {
			if !mentionsOrderCode(text, notices[i].OrderCode) {
				continue
			}
			if match != nil && !strings.EqualFold(match.OrderCode, notices[i].OrderCode) {
				return nil
			}
			if match == nil {
				match = &notices[i]
			}
		}
		return match
	}
	if r.QuoteMessageID != "" {
		if r.Quoted == nil {
			return nil
		}
		return named(r.Quoted.Text)
	}
	if match := named(r.Text); match != nil {
		return match
	}
	if r.Previous == nil {
		return nil
	}
	if match := named(r.Previous.Text); match != nil {
		return match
	}
	// A notice whose edited template leaves out the order code: the account's
	// message right before the reply must be that notice.
	latest := notices[0]
	if latest.DeliveredAt == nil || r.Previous.SentAt.IsZero() {
		return nil
	}
	if gap := r.Previous.SentAt.Sub(*latest.DeliveredAt); gap < -2*time.Minute || gap > 2*time.Minute {
		return nil
	}
	return &notices[0]
}

// personalGroupServesCustomer checks the CRM group is still linked to this
// personal Zalo group and still carries the order's customer code. On
// personal Zalo every non-staff member of a linked group speaks for its
// codes (the same rule as its ERP grant).
func personalGroupServesCustomer(tx *gorm.DB, r PersonalOrderReply, ma string) (bool, error) {
	var group models.CRMGroup
	err := tx.Select("id", "customer_code").
		Where("tenant_id = ? AND id = ? AND channel_id = ? AND CAST(zalo_group_id AS BINARY) = CAST(? AS BINARY)", r.Channel.TenantID, r.CRMGroupID, r.Channel.ID, r.ZaloGroupID).
		Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var codes []string
	if err := tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id = ?", r.Channel.TenantID, group.ID).
		Pluck("customer_code", &codes).Error; err != nil {
		return false, err
	}
	return includesCustomerCode(codes, group.CustomerCode, ma, true), nil
}
